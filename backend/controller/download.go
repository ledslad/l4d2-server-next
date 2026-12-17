package controller

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"l4d2-manager-next/consts"
	"l4d2-manager-next/db"
	"l4d2-manager-next/logic"
	"l4d2-manager-next/model"
	"log"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

type DOWNLOAD_STATUS = uint8

const (
	DOWNLOAD_STATUS_PENDING     DOWNLOAD_STATUS = iota // 等待下载
	DOWNLOAD_STATUS_IN_PROGRESS                        // 下载中
	DOWNLOAD_STATUS_COMPLETED                          // 下载完成
	DOWNLOAD_STATUS_FAILED                             // 下载失败
	steamCDNSlowWindow          = 60 * time.Second
	steamCDNMinTransferRate     = int64(1024 * 1024)
	downloadMaxAttempts         = 3
	downloadProgressWindow      = 15 * time.Second
	downloadMinWindowBytes      = 100 * 1024
	downloadStalledWindows      = 3
)

var (
	errDownloadStalled = errors.New("下载持续 45 秒没有足够进展")
	errSteamCDNTooSlow = errors.New("Steam CDN 持续 60 秒低于 1 MiB/s")
)

func isSlowSteamCDNTransfer(downloadedBytes int64, window time.Duration) bool {
	return downloadedBytes < steamCDNMinTransferRate*int64(window/time.Second)
}

type downloadTask struct {
	id                string          // 固定任务 ID，不受列表过滤或清理影响
	createdAt         time.Time       // 创建时间，不随下载开始/速度更新改变
	authCodeID        string          // 地图上传与下载授权码的任务归属
	url               string          // 下载链接
	referer           string          // 下载请求 Referer
	status            DOWNLOAD_STATUS // 状态
	message           string          // 错误消息
	importRejection   *logic.MapImportRejectedError
	progress          float64       // 进度
	cancel            chan struct{} // 取消信号通道
	done              chan struct{} // 下载和文件处理结束
	cancelled         bool          // 标记是否已取消
	downloadSpeed     float64       // 下载速度 (bytes/second)
	startTime         time.Time     // 下载开始时间
	lastUpdate        time.Time     // 上次更新时间
	downloadedBytes   int64         // 已下载字节数
	lastSecondBytes   int64         // 上一秒的下载字节数
	speedUpdateTimer  *time.Ticker  // 速度更新定时器
	mu                sync.RWMutex  // 读写锁，保护并发访问
	semaphore         chan struct{} // 并发控制信号量
	totalSize         int64         // 文件总大小
	filename          string        // 文件名
	preferredFilename string        // 优先使用的文件名
	workshopMeta      *logic.WorkshopMeta
	completedAt       time.Time
	mapTitle          string
	installedFiles    []string
}

// 新增下载任务
func NewDownloadTask(url string, semaphore chan struct{}) *downloadTask {
	return NewDownloadTaskWithFilename(url, "", semaphore)
}

func NewDownloadTaskWithFilename(url string, filename string, semaphore chan struct{}) *downloadTask {
	return NewDownloadTaskWithFilenameAndReferer(url, filename, "", semaphore)
}

func NewDownloadTaskWithFilenameAndReferer(url string, filename string, referer string, semaphore chan struct{}) *downloadTask {
	return newDownloadTask(url, filename, referer, nil, semaphore)
}

func newDownloadTask(url string, filename string, referer string, workshopMeta *logic.WorkshopMeta, semaphore chan struct{}) *downloadTask {
	return newDownloadTaskWithMetadataForOwner(url, filename, referer, workshopMeta, "", "", semaphore)
}

func newDownloadTaskForOwner(url, filename, referer, ownerID, taskID string, semaphore chan struct{}) *downloadTask {
	return newDownloadTaskWithMetadataForOwner(url, filename, referer, nil, ownerID, taskID, semaphore)
}

func newDownloadTaskWithMetadataForOwner(url, filename, referer string, workshopMeta *logic.WorkshopMeta, ownerID, taskID string, semaphore chan struct{}) *downloadTask {
	if taskID == "" {
		taskID = uuid.NewString()
	}
	if workshopMeta != nil {
		if workshopFilename := logic.WorkshopVPKFilename(workshopMeta.WorkshopID); workshopFilename != "" {
			filename = workshopFilename
		}
	}
	preferredFilename := cleanDownloadFilename(filename)
	res := &downloadTask{
		id:                taskID,
		createdAt:         time.Now(),
		authCodeID:        ownerID,
		url:               url,
		referer:           cleanDownloadHeaderValue(referer),
		status:            DOWNLOAD_STATUS_PENDING,
		cancel:            make(chan struct{}),
		done:              make(chan struct{}),
		cancelled:         false,
		downloadSpeed:     0,
		startTime:         time.Now(),
		lastUpdate:        time.Now(),
		downloadedBytes:   0,
		lastSecondBytes:   0,
		speedUpdateTimer:  time.NewTicker(5 * time.Second),
		semaphore:         semaphore,
		totalSize:         0, // 初始化文件总大小
		filename:          preferredFilename,
		preferredFilename: preferredFilename,
		workshopMeta:      workshopMeta,
	}

	// 启动协程下载文件
	go res.download()

	return res
}

func cleanDownloadHeaderValue(value string) string {
	value = strings.TrimSpace(value)
	value = strings.ReplaceAll(value, "\r", "")
	value = strings.ReplaceAll(value, "\n", "")
	return value
}

func defaultDownloadUserAgent() string {
	return "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/124.0 Safari/537.36"
}

type downloadDialContextFunc func(context.Context, string, string) (net.Conn, error)

var (
	downloadNetworkDialer = &net.Dialer{
		Timeout:   30 * time.Second,
		KeepAlive: 30 * time.Second,
	}
	downloadHTTPTransport = newDownloadHTTPTransport(logic.GetSteamCDNIP, downloadNetworkDialer.DialContext)
	downloadHTTPClient    = &http.Client{Transport: downloadHTTPTransport}
)

func normalizeDownloadHostname(host string) string {
	return strings.TrimSuffix(strings.ToLower(strings.TrimSpace(host)), ".")
}

func isSteamCDNDownloadHost(host string) bool {
	return normalizeDownloadHostname(host) == logic.SteamCDNHost
}

func resolveDownloadDialAddress(address, steamCDNIP string) string {
	if steamCDNIP == "" {
		return address
	}

	host, port, err := net.SplitHostPort(address)
	if err != nil || !isSteamCDNDownloadHost(host) {
		return address
	}

	return net.JoinHostPort(steamCDNIP, port)
}

func newDownloadHTTPTransport(
	getSteamCDNIP func() string,
	dialContext downloadDialContextFunc,
) *http.Transport {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		return dialContext(ctx, network, resolveDownloadDialAddress(address, getSteamCDNIP()))
	}
	transport.Proxy = func(req *http.Request) (*url.URL, error) {
		if getSteamCDNIP() != "" && isSteamCDNDownloadHost(req.URL.Hostname()) {
			return nil, nil
		}
		return http.ProxyFromEnvironment(req)
	}
	return transport
}

func closeDownloadIdleConnections() {
	downloadHTTPTransport.CloseIdleConnections()
}

func cleanDownloadFilename(filename string) string {
	filename = strings.TrimSpace(filename)
	if filename == "" {
		return ""
	}
	filename = strings.ReplaceAll(filename, "\\", "/")
	filename = filepath.Base(filename)
	if filename == "." || filename == "/" {
		return ""
	}
	return sanitizeFilename(filename)
}

// 添加取消方法
func (dt *downloadTask) Cancel() {
	dt.mu.Lock()
	defer dt.mu.Unlock()

	if !dt.cancelled {
		dt.cancelled = true
		close(dt.cancel)
	}

	if dt.speedUpdateTimer != nil {
		dt.speedUpdateTimer.Stop()
	}
}

func (dt *downloadTask) markStarted() {
	dt.mu.Lock()
	defer dt.mu.Unlock()

	dt.status = DOWNLOAD_STATUS_IN_PROGRESS
	dt.importRejection = nil
	dt.message = ""
	dt.startTime = time.Now()
	dt.lastUpdate = dt.startTime
}

func (dt *downloadTask) markFailed(message string) {
	dt.mu.Lock()
	defer dt.mu.Unlock()

	dt.message = message
	dt.status = DOWNLOAD_STATUS_FAILED
	dt.lastUpdate = time.Now()
}

func (dt *downloadTask) markImportFailed(err error) {
	dt.mu.Lock()
	defer dt.mu.Unlock()
	dt.message = fmt.Sprintf("文件处理失败: %v", err)
	dt.status = DOWNLOAD_STATUS_FAILED
	dt.lastUpdate = time.Now()
	var rejection *logic.MapImportRejectedError
	if errors.As(err, &rejection) {
		dt.importRejection = rejection
	}
}

func (dt *downloadTask) getImportRejection() *logic.MapImportRejectedError {
	dt.mu.RLock()
	defer dt.mu.RUnlock()
	return dt.importRejection // immutable after publication
}

func (dt *downloadTask) updateProgress(downloaded, totalSize int64) {
	dt.mu.Lock()
	defer dt.mu.Unlock()

	dt.downloadedBytes = downloaded
	if totalSize > 0 {
		dt.progress = float64(downloaded) / float64(totalSize) * 100.0
	}
	dt.lastUpdate = time.Now()
}

func (dt *downloadTask) markCompleted() {
	dt.mu.Lock()
	defer dt.mu.Unlock()

	dt.progress = 100.0
	dt.status = DOWNLOAD_STATUS_COMPLETED
	dt.lastUpdate = time.Now()
	dt.completedAt = dt.lastUpdate
}

// 定期更新下载速度
func (dt *downloadTask) updateSpeedPeriodically() {
	defer func() {
		if dt.speedUpdateTimer != nil {
			dt.speedUpdateTimer.Stop()
		}
	}()

	for {
		select {
		case <-dt.cancel:
			return
		case <-dt.done:
			return
		case <-dt.speedUpdateTimer.C:
			dt.mu.Lock()
			currentBytes := dt.downloadedBytes
			bytesInPeriod := currentBytes - dt.lastSecondBytes
			// 计算每秒平均速度 (5秒内下载的字节数 / 5)
			dt.downloadSpeed = float64(bytesInPeriod) / 5.0
			dt.lastSecondBytes = currentBytes
			dt.mu.Unlock()
		}
	}
}

// 执行实际的文件下载
func (dt *downloadTask) download() {
	defer close(dt.done)
	defer dt.speedUpdateTimer.Stop()
	select {
	case <-dt.cancel:
		dt.markFailed("下载已取消")
		return
	case dt.semaphore <- struct{}{}:
	}

	held := true
	defer func() {
		if held {
			<-dt.semaphore
		}
	}()

	if err := dt.validateOwner(); err != nil {
		dt.markFailed("授权码已失效，无法开始下载")
		return
	}

	taskContext, cancelTask := context.WithCancel(context.Background())
	defer cancelTask()
	go func() {
		select {
		case <-dt.cancel:
			cancelTask()
		case <-taskContext.Done():
		}
	}()

	dt.markStarted()
	go dt.updateSpeedPeriodically()

	var lastErr error
	partial := downloadPartial{dir: filepath.Join(consts.AddonsBasePath, "temp", uuid.NewString())}
	defer os.RemoveAll(partial.dir)
	for attempt := 0; attempt < downloadMaxAttempts; attempt++ {
		if attempt > 0 {
			<-dt.semaphore
			held = false
			wait := max((2*time.Second)<<(attempt-1), partial.retryAfter)
			dt.mu.Lock()
			dt.message = fmt.Sprintf("等待 %s 后恢复下载（%d/%d）", wait.Round(time.Second), attempt+1, downloadMaxAttempts)
			dt.mu.Unlock()
			delay := time.NewTimer(wait)
			select {
			case <-dt.cancel:
				delay.Stop()
				dt.markFailed("下载已取消")
				return
			case <-delay.C:
			}
			select {
			case <-dt.cancel:
				dt.markFailed("下载已取消")
				return
			case dt.semaphore <- struct{}{}:
				held = true
			}
			if err := dt.validateOwner(); err != nil {
				dt.markFailed("授权码已失效，无法开始下载")
				return
			}
			dt.mu.Lock()
			dt.downloadSpeed = 0
			dt.lastSecondBytes = dt.downloadedBytes
			dt.message = fmt.Sprintf("正在重新下载（第 %d/%d 次尝试）", attempt+1, downloadMaxAttempts)
			dt.mu.Unlock()
		}
		select {
		case <-dt.cancel:
			dt.markFailed("下载已取消")
			return
		default:
		}
		lastErr = dt.downloadAttempt(taskContext, &partial)
		if lastErr == nil {
			return
		}
	}
	select {
	case <-dt.cancel:
		dt.markFailed("下载已取消")
	default:
		dt.markFailed(fmt.Sprintf("下载失败（已尝试 %d 次）: %v", downloadMaxAttempts, lastErr))
	}
}

// Only transient network and transfer errors are returned for retry. Local
// file errors, cancellation and rejected imports finish the task immediately.
func (dt *downloadTask) downloadAttempt(taskContext context.Context, partial *downloadPartial) error {
	downloadContext, cancelDownload := context.WithCancelCause(taskContext)
	defer cancelDownload(nil)
	req, err := http.NewRequestWithContext(downloadContext, http.MethodGet, dt.url, nil)
	if err != nil {
		dt.markFailed(fmt.Sprintf("创建下载请求失败: %v", err))
		return nil
	}
	req.Header.Set("User-Agent", defaultDownloadUserAgent())
	req.Header.Set("Accept-Encoding", "identity")
	offset := partial.prepare(req)
	if dt.referer != "" {
		req.Header.Set("Referer", dt.referer)
	}

	resp, cleanup, routeIP, err := executeDownloadRequest(req)
	if cleanup != nil {
		defer cleanup()
	}
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusPartialContent || (offset > 0 && resp.StatusCode == 416) {
		if !partial.matches(resp, offset) {
			partial.etag = ""
			return errors.New("续传版本或范围不匹配，将从头下载")
		}
	} else if resp.StatusCode != http.StatusOK {
		err := fmt.Errorf("HTTP错误: %d", resp.StatusCode)
		if resp.StatusCode == http.StatusRequestTimeout || resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500 {
			partial.retryAfter = downloadRetryAfter(resp.Header.Get("Retry-After"))
			if routeIP != "" && resp.StatusCode != 429 && partial.retryAfter == 0 {
				globalSteamCDNSelector.MarkFailed(routeIP)
			}
			return err
		}
		dt.markFailed(err.Error())
		return nil
	}
	if strings.HasPrefix(strings.ToLower(resp.Header.Get("Content-Type")), "image/") {
		dt.markFailed("下载链接返回了图片，请使用 L4D2 地图的下载链接")
		return nil
	}

	// 优先使用调用方指定的文件名；普通链接仍从响应头或 URL 推断。
	fileName := dt.preferredFilename
	if resp.StatusCode == 206 {
		fileName = partial.name
	} else {
		offset = 0
	}
	if fileName == "" {
		fileName = dt.determineFileName(resp)
	}
	fileName = cleanDownloadFilename(fileName)
	if fileName == "" {
		fileName = "downloaded_file"
	}
	dt.mu.Lock()
	dt.filename = fileName
	dt.mu.Unlock()

	// 创建本地文件
	tempDir := partial.dir
	filePath := filepath.Join(tempDir, fileName)
	err = os.MkdirAll(filepath.Dir(filePath), 0755)
	if err != nil {
		dt.markFailed(fmt.Sprintf("创建目录失败: %v", err))
		return nil
	}
	flags := os.O_WRONLY | os.O_CREATE | os.O_TRUNC
	if offset > 0 {
		flags = os.O_WRONLY | os.O_APPEND
	}
	file, err := os.OpenFile(filePath, flags, 0600)
	if err != nil {
		fmt.Printf("创建文件失败: %v\n", err)
		dt.markFailed(fmt.Sprintf("创建文件失败: %v", err))
		return nil
	}
	defer file.Close()

	// 获取文件总大小
	totalSize := resp.ContentLength
	if offset > 0 {
		totalSize = partial.total
	} else {
		partial.name = fileName
		partial.total = totalSize
		partial.etag = downloadStrongTag(resp.Header.Get("ETag"))
	}
	downloaded := offset

	// 保存文件总大小到任务结构体中
	dt.mu.Lock()
	dt.totalSize = totalSize
	dt.lastSecondBytes = offset
	dt.downloadedBytes = offset
	dt.progress = 0
	if totalSize > 0 {
		dt.progress = float64(offset) * 100 / float64(totalSize)
	}
	dt.mu.Unlock()

	var received atomic.Int64
	monitorContext, stopMonitor := context.WithCancel(downloadContext)
	defer stopMonitor()
	go monitorDownloadProgress(monitorContext, cancelDownload, &received, routeIP != "" && offset == 0 && partial.etag != "" && totalSize > 0)

	buffer := make([]byte, 8192)
	for {
		n, readErr := resp.Body.Read(buffer)
		if n > 0 {
			if _, err := file.Write(buffer[:n]); err != nil {
				dt.markFailed(fmt.Sprintf("写入文件失败: %v", err))
				return nil
			}
			downloaded += int64(n)
			received.Store(downloaded - offset)
			dt.updateProgress(downloaded, totalSize)
		}
		if taskContext.Err() != nil {
			dt.markFailed("下载已取消")
			return nil
		}
		if cause := context.Cause(downloadContext); cause != nil {
			if routeIP != "" {
				globalSteamCDNSelector.MarkFailed(routeIP)
			}
			return cause
		}
		if readErr == io.EOF && (totalSize < 0 || downloaded == totalSize) {
			break
		}
		if readErr != nil {
			if routeIP != "" {
				globalSteamCDNSelector.MarkFailed(routeIP)
			}
			if readErr == io.EOF {
				readErr = io.ErrUnexpectedEOF
			}
			return fmt.Errorf("读取下载数据失败: %w", readErr)
		}
	}
	stopMonitor()

	// Close before processing and surface any final write error.
	if err := file.Close(); err != nil {
		dt.markFailed(fmt.Sprintf("关闭下载文件失败: %v", err))
		return nil
	}

	signature, err := readMapFileSignature(filePath)
	if err != nil {
		dt.markImportFailed(err)
		return nil
	}
	if strings.HasPrefix(http.DetectContentType([]byte(signature)), "image/") {
		dt.markFailed("下载文件是图片，请检查工坊 ID 或下载链接")
		return nil
	}

	if taskContext.Err() != nil {
		dt.markFailed("下载已取消")
		return nil
	}
	// 下载完成后处理文件
	if err := dt.validateOwner(); err != nil {
		dt.markFailed("授权码已失效，无法安装下载的地图")
		return nil
	}
	if signature == vpkFileSignature && !strings.EqualFold(filepath.Ext(fileName), ".vpk") {
		fileName += ".vpk"
	}
	processedFiles, err := processMapFile(filePath, fileName, dt.workshopMeta)
	if err != nil {
		dt.markImportFailed(err)
		return nil
	}
	if len(processedFiles) == 1 && (signature == vpkFileSignature || strings.EqualFold(filepath.Ext(fileName), ".vpk")) {
		dt.mu.Lock()
		dt.filename = processedFiles[0]
		dt.mu.Unlock()
	}
	dt.saveSuccessfulInstall(processedFiles)
	dt.markCompleted()
	logic.RequestMapCloudSync()
	if dt.workshopMeta != nil {
		go logic.RefreshInstalledDependencies(dt.workshopMeta.WorkshopID)
	}
	return nil
}

func monitorDownloadProgress(ctx context.Context, cancel context.CancelCauseFunc, received *atomic.Int64, optimizedSteamRoute bool) {
	checks := time.NewTicker(downloadProgressWindow)
	defer checks.Stop()
	var lastBytes, lastSteamBytes int64
	var checksSinceSteamSample, consecutiveStalledWindows int
	for {
		select {
		case <-ctx.Done():
			return
		case <-checks.C:
		}
		current := received.Load()
		if current-lastBytes < downloadMinWindowBytes {
			consecutiveStalledWindows++
			if consecutiveStalledWindows == downloadStalledWindows {
				cancel(errDownloadStalled)
				return
			}
		} else {
			consecutiveStalledWindows = 0
		}
		lastBytes = current
		checksSinceSteamSample++
		if optimizedSteamRoute && checksSinceSteamSample == int(steamCDNSlowWindow/downloadProgressWindow) {
			if isSlowSteamCDNTransfer(current-lastSteamBytes, steamCDNSlowWindow) {
				cancel(errSteamCDNTooSlow)
				return
			}
			lastSteamBytes, checksSinceSteamSample = current, 0
		}
	}
}

func (dt *downloadTask) saveSuccessfulInstall(files []string) {
	var titles []string
	if dt.workshopMeta != nil && strings.TrimSpace(dt.workshopMeta.Title) != "" {
		titles = append(titles, dt.workshopMeta.Title)
	}
	if len(titles) == 0 {
		summaries := logic.GetMapSummaries(files)
		for _, file := range files {
			summary := summaries[file]
			if summary.Workshop != nil && strings.TrimSpace(summary.Workshop.Title) != "" {
				titles = append(titles, summary.Workshop.Title)
			} else if title := summary.Title; title != "" {
				titles = append(titles, title)
			} else {
				titles = append(titles, file)
			}
		}
	}
	title := strings.Join(titles, " / ")
	dt.mu.Lock()
	dt.mapTitle, dt.installedFiles = title, files
	dt.mu.Unlock()
	if err := logic.SaveMapDownload(model.MapDownloadTask{
		ID: dt.id, OwnerID: dt.authCodeID, Title: title, Filename: dt.GetFilename(),
		CreatedAt: dt.createdAt.UTC(), CompletedAt: time.Now().UTC(), Size: dt.GetTotalSize(),
	}, files); err != nil {
		log.Printf("persist map download %s: %v", dt.id, err)
	}
}

func (dt *downloadTask) displayFields() (string, []string, *time.Time) {
	dt.mu.RLock()
	defer dt.mu.RUnlock()
	title := dt.mapTitle
	if title == "" && dt.workshopMeta != nil {
		title = dt.workshopMeta.Title
	}
	if dt.completedAt.IsZero() {
		return title, dt.installedFiles, nil
	}
	at := dt.completedAt.UTC()
	return title, dt.installedFiles, &at
}

func executeDownloadRequest(req *http.Request) (*http.Response, func(), string, error) {
	fixedIP := logic.GetSteamCDNIP()
	if fixedIP != "" || !isSteamCDNDownloadHost(req.URL.Hostname()) {
		response, err := downloadHTTPClient.Do(req)
		return response, nil, "", err
	}

	attempted := make(map[string]bool, 2)
	for len(attempted) < 2 {
		selectedIP := globalSteamCDNSelector.Select(req.Context(), req.URL.String())
		if selectedIP == "" || attempted[selectedIP] {
			break
		}
		attempted[selectedIP] = true
		response, cleanup, err := executeDownloadRequestThroughIP(req, selectedIP)
		if err == nil {
			return response, cleanup, selectedIP, nil
		}
		cleanup()
		if req.Context().Err() != nil {
			return nil, nil, "", req.Context().Err()
		}
		globalSteamCDNSelector.MarkFailed(selectedIP)
	}

	response, err := downloadHTTPClient.Do(req)
	return response, nil, "", err
}

func executeDownloadRequestThroughIP(req *http.Request, ip string) (*http.Response, func(), error) {
	dialer := &net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second}
	transport := newDownloadHTTPTransport(func() string { return ip }, dialer.DialContext)
	cleanup := transport.CloseIdleConnections
	response, err := (&http.Client{Transport: transport}).Do(req.Clone(req.Context()))
	return response, cleanup, err
}

// 确定文件名
func (dt *downloadTask) determineFileName(resp *http.Response) string {
	// 1. 尝试从Content-Disposition获取
	contentDisposition := resp.Header.Get("Content-Disposition")
	if contentDisposition != "" {
		_, params, err := mime.ParseMediaType(contentDisposition)
		if err == nil {
			if filename, ok := params["filename"]; ok && filename != "" {
				return filename
			}
		}
	}

	// Decode only the final path component, including URLs with escaped dots.
	sourceURL, err := url.Parse(dt.url)
	if err == nil {
		escapedPath := sourceURL.EscapedPath()
		if name, err := url.PathUnescape(escapedPath[strings.LastIndexByte(escapedPath, '/')+1:]); err == nil {
			return name
		}
	}

	return ""
}

// 获取下载状态
func (dt *downloadTask) GetStatus() DOWNLOAD_STATUS {
	dt.mu.RLock()
	defer dt.mu.RUnlock()
	return dt.status
}

// 获取下载进度 (0-100)
func (dt *downloadTask) GetProgress() float64 {
	dt.mu.RLock()
	defer dt.mu.RUnlock()
	return dt.progress
}

// 获取错误消息
func (dt *downloadTask) GetMessage() string {
	dt.mu.RLock()
	defer dt.mu.RUnlock()
	return dt.message
}

// 获取下载速度 (bytes/second)
func (dt *downloadTask) GetDownloadSpeed() float64 {
	dt.mu.RLock()
	defer dt.mu.RUnlock()
	return dt.downloadSpeed
}

// 获取文件总大小 (bytes)
func (dt *downloadTask) GetTotalSize() int64 {
	dt.mu.RLock()
	defer dt.mu.RUnlock()
	return dt.totalSize
}

// 获取文件名
func (dt *downloadTask) GetFilename() string {
	dt.mu.RLock()
	defer dt.mu.RUnlock()
	return dt.filename
}

// 格式化下载速度为可读字符串
func (dt *downloadTask) GetFormattedSpeed() string {
	speed := dt.GetDownloadSpeed()
	if speed < 1024 {
		return fmt.Sprintf("%.2f B/s", speed)
	} else if speed < 1024*1024 {
		return fmt.Sprintf("%.2f KB/s", speed/1024)
	} else if speed < 1024*1024*1024 {
		return fmt.Sprintf("%.2f MB/s", speed/(1024*1024))
	} else {
		return fmt.Sprintf("%.2f GB/s", speed/(1024*1024*1024))
	}
}

// 格式化文件大小为可读字符串
func (dt *downloadTask) GetFormattedSize() string {
	size := dt.GetTotalSize()
	if size <= 0 {
		return "未知大小"
	}
	if size < 1024 {
		return fmt.Sprintf("%d B", size)
	} else if size < 1024*1024 {
		return fmt.Sprintf("%.2f KB", float64(size)/1024)
	} else if size < 1024*1024*1024 {
		return fmt.Sprintf("%.2f MB", float64(size)/(1024*1024))
	} else {
		return fmt.Sprintf("%.2f GB", float64(size)/(1024*1024*1024))
	}
}

func splitURLString(urlString string) []string {
	urls := make([]string, 0)

	// 使用正则表达式匹配http和https开头的URL
	re := regexp.MustCompile(`(https?://[^\s\n\r]+)`)
	matches := re.FindAllString(urlString, -1)

	for _, match := range matches {
		// 清理URL，移除可能的尾随空白字符
		cleanURL := strings.TrimSpace(match)
		if cleanURL != "" {
			urls = append(urls, cleanURL)
		}
	}

	return urls
}

type downloader struct {
	tasks     []*downloadTask
	semaphore chan struct{} // 控制最大并发下载数的信号量
	mu        sync.RWMutex
}

func NewDownloader() *downloader {
	return &downloader{
		tasks:     make([]*downloadTask, 0),
		semaphore: make(chan struct{}, 3), // 允许最多3个并发下载
	}
}

func (d *downloader) AddTask(url string) {
	d.AddTaskWithFilename(url, "")
}

func (d *downloader) AddTaskWithFilename(url string, filename string) {
	d.AddTaskWithFilenameAndReferer(url, filename, "")
}

func (d *downloader) AddTaskWithFilenameAndReferer(url string, filename string, referer string) {
	d.AddTaskWithMetadata(url, filename, referer, nil)
}

func (d *downloader) AddTaskWithMetadata(url string, filename string, referer string, meta *logic.WorkshopMeta) {
	d.addTaskWithMetadataForOwner(url, filename, referer, meta, "")
}

func (d *downloader) addTaskForOwner(url, filename, referer, ownerID string) {
	d.addTaskWithMetadataForOwner(url, filename, referer, nil, ownerID)
}

func (d *downloader) addTaskWithMetadataForOwner(url, filename, referer string, meta *logic.WorkshopMeta, ownerID string) {
	task := newDownloadTaskWithMetadataForOwner(url, filename, referer, meta, ownerID, "", d.semaphore)
	d.mu.Lock()
	defer d.mu.Unlock()
	d.tasks = append(d.tasks, task)
}

func (d *downloader) GetTasksInfo() []map[string]any {
	return d.getTasksInfoForOwner("")
}

func (d *downloader) getTasksInfoForOwner(ownerID string) []map[string]any {
	d.mu.RLock()
	tasks := append([]*downloadTask(nil), d.tasks...)
	d.mu.RUnlock()

	// Reverse insertion order first so legacy tasks without timestamps and ties
	// remain deterministic. Sort the complete list before the UI paginates it.
	for left, right := 0, len(tasks)-1; left < right; left, right = left+1, right-1 {
		tasks[left], tasks[right] = tasks[right], tasks[left]
	}
	sort.SliceStable(tasks, func(i, j int) bool {
		return tasks[i].createdAt.After(tasks[j].createdAt)
	})

	tasksInfo := make([]map[string]any, 0, len(tasks))
	seen := make(map[string]bool, len(tasks))
	for _, task := range tasks {
		if ownerID != "" && task.authCodeID != ownerID {
			continue
		}
		seen[task.id] = true
		title, files, completedAt := task.displayFields()
		tasksInfo = append(tasksInfo, map[string]any{
			"id":               task.id,
			"createdAt":        task.createdAt,
			"url":              task.url,
			"status":           task.GetStatus(),
			"progress":         task.GetProgress(),
			"message":          task.GetMessage(),
			"import_rejection": task.getImportRejection(),
			"downloadSpeed":    task.GetDownloadSpeed(),
			"formattedSpeed":   task.GetFormattedSpeed(),
			"totalSize":        task.GetTotalSize(),
			"formattedSize":    task.GetFormattedSize(),
			"filename":         task.GetFilename(),
			"title":            title, "installedFiles": files, "completedAt": completedAt,
		})
	}
	if db.ServiceDB != nil {
		query := db.ServiceDB.Where("hidden = ?", false)
		if ownerID != "" {
			query = query.Where("owner_id = ?", ownerID)
		}
		var history []model.MapDownloadTask
		if err := query.Order("created_at DESC").Find(&history).Error; err != nil {
			log.Printf("read map download history: %v", err)
		}
		for _, task := range history {
			if seen[task.ID] {
				continue
			}
			var files []string
			if err := json.Unmarshal([]byte(task.FilesJSON), &files); err != nil {
				log.Printf("read installed files for download %s: %v", task.ID, err)
			}
			tasksInfo = append(tasksInfo, map[string]any{
				"id": task.ID, "createdAt": task.CreatedAt, "completedAt": task.CompletedAt,
				"filename": task.Filename, "title": task.Title, "installedFiles": files,
				"url": "", "status": DOWNLOAD_STATUS_COMPLETED, "progress": 100,
				"totalSize": task.Size, "formattedSize": formatFileSize(task.Size),
			})
		}
		sort.SliceStable(tasksInfo, func(i, j int) bool {
			return tasksInfo[i]["createdAt"].(time.Time).After(tasksInfo[j]["createdAt"].(time.Time))
		})
	}
	return tasksInfo
}

func (d *downloader) CancelTask(index int) bool {
	d.mu.RLock()
	if index < 0 || index >= len(d.tasks) {
		d.mu.RUnlock()
		return false
	}
	task := d.tasks[index]
	d.mu.RUnlock()

	task.Cancel()
	return true
}

func (d *downloader) ClearFinishedTasks() {
	d.clearFinishedTasksForOwner("")
}

func (d *downloader) clearFinishedTasksForOwner(ownerID string) {
	if db.ServiceDB != nil {
		query := db.ServiceDB.Model(&model.MapDownloadTask{}).Where("hidden = ?", false)
		if ownerID != "" {
			query = query.Where("owner_id = ?", ownerID)
		}
		if err := query.Update("hidden", true).Error; err != nil {
			log.Printf("clear map download history: %v", err)
		}
	}
	d.mu.Lock()
	defer d.mu.Unlock()

	tasks := make([]*downloadTask, 0, len(d.tasks))
	for _, task := range d.tasks {
		status := task.GetStatus()
		if (ownerID != "" && task.authCodeID != ownerID) || status == DOWNLOAD_STATUS_IN_PROGRESS || status == DOWNLOAD_STATUS_PENDING {
			tasks = append(tasks, task)
		}
	}
	d.tasks = tasks
}

func (d *downloader) RestartTask(index int) bool {
	d.mu.Lock()
	defer d.mu.Unlock()

	if index < 0 || index >= len(d.tasks) {
		return false
	}

	d.restartTaskLocked(index)
	return true
}

func (d *downloader) restartTaskLocked(index int) {
	originalTask := d.tasks[index]
	taskURL := originalTask.url
	taskFilename := originalTask.preferredFilename
	taskReferer := originalTask.referer
	taskMeta := originalTask.workshopMeta

	originalTask.Cancel()
	d.tasks[index] = newDownloadTaskWithMetadataForOwner(taskURL, taskFilename, taskReferer, taskMeta, originalTask.authCodeID, originalTask.id, d.semaphore)
}

var Downloader *downloader

func init() {
	Downloader = NewDownloader()
}

type ParseWorkshopDownloadRequest struct {
	URL string `json:"url"`
}

type ParseDownloadLinkRequest struct {
	URL string `json:"url"`
}

func ParseDownloadLink(c *gin.Context) {
	var req ParseDownloadLinkRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		FailWithError(c, http.StatusBadRequest, "参数错误: %v", err)
		return
	}
	if strings.TrimSpace(req.URL) == "" {
		FailWithError(c, http.StatusBadRequest, "链接不能为空")
		return
	}

	defer LogOp(c, "解析下载链接")()

	result, err := logic.ParseDownloadLink(req.URL)
	if err != nil {
		status := http.StatusBadGateway
		errMsg := err.Error()
		if strings.Contains(errMsg, "链接") ||
			strings.Contains(errMsg, "ID") ||
			strings.Contains(errMsg, "不支持") {
			status = http.StatusBadRequest
		}
		FailWithError(c, status, "解析链接失败: %v", err)
		return
	}
	rememberParsedWorkshopMetadata(result)

	c.JSON(http.StatusOK, result)
}

func ParseWorkshopDownloadLink(c *gin.Context) {
	var req ParseWorkshopDownloadRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		FailWithError(c, http.StatusBadRequest, "参数错误: %v", err)
		return
	}
	if strings.TrimSpace(req.URL) == "" {
		FailWithError(c, http.StatusBadRequest, "工坊链接不能为空")
		return
	}

	defer LogOp(c, "解析工坊链接")()

	result, err := logic.ParseWorkshopDownloadLink(req.URL)
	if err != nil {
		status := http.StatusBadGateway
		errMsg := err.Error()
		if strings.Contains(errMsg, "工坊链接") || strings.Contains(errMsg, "工坊 ID") {
			status = http.StatusBadRequest
		}
		FailWithError(c, status, "解析工坊链接失败: %v", err)
		return
	}

	c.JSON(http.StatusOK, result)
}

func AddDownloadTask(c *gin.Context) {
	// 下载任务创建时无法预知文件大小，只按使用率上限拦截，且不提供二次确认。
	if ok, _ := ensureUploadDiskSpace(c, 0, false); !ok {
		return
	}
	ownerID, ok := downloadRequestOwner(c)
	if !ok {
		return
	}

	url := c.PostForm("url")
	if url == "" {
		FailWithError(c, http.StatusBadRequest, "下载链接不能为空")
		return
	}
	filename := c.PostForm("filename")
	referer := c.PostForm("referer")
	var workshopMeta *logic.WorkshopMeta
	if rawMeta := strings.TrimSpace(c.PostForm("workshop_meta")); rawMeta != "" {
		var meta logic.WorkshopMeta
		if err := json.Unmarshal([]byte(rawMeta), &meta); err != nil {
			FailWithError(c, http.StatusBadRequest, "工坊元数据格式错误: %v", err)
			return
		}
		id := strings.TrimSpace(meta.WorkshopID)
		if _, err := strconv.ParseUint(id, 10, 64); err != nil || len(id) < 6 {
			FailWithError(c, http.StatusBadRequest, "工坊 ID 无效")
			return
		}
		meta.WorkshopID = id
		workshopMeta = &meta
	}
	if workshopMeta == nil {
		workshopMeta = getParsedWorkshopMetadata(url)
	}
	detail := "添加下载任务"
	if filename != "" {
		detail += ": " + filename
	}
	defer LogOp(c, detail)()

	// 识别切分多个http连接
	urls := splitURLString(url)
	if len(urls) == 0 {
		FailWithError(c, http.StatusBadRequest, "没有可用的 HTTP 下载链接")
		return
	}
	for _, singleURL := range urls {
		if len(urls) == 1 {
			Downloader.addTaskWithMetadataForOwner(singleURL, filename, referer, workshopMeta, ownerID)
		} else {
			Downloader.addTaskForOwner(singleURL, "", "", ownerID)
		}
	}
	c.String(http.StatusOK, "下载任务已添加")
}

func CancelDownloadTask(c *gin.Context) {
	ownerID, ok := downloadRequestOwner(c)
	if !ok {
		return
	}
	taskID, ok := downloadRequestTaskID(c)
	if !ok {
		return
	}
	defer LogOp(c, "取消下载任务: "+taskID)()
	if err := Downloader.cancelTaskForOwner(taskID, ownerID); err != nil {
		failDownloadTaskAccess(c, err)
		return
	}

	c.String(http.StatusOK, "下载任务已取消")
}

func ClearTasks(c *gin.Context) {
	ownerID, ok := downloadRequestOwner(c)
	if !ok {
		return
	}
	defer LogOp(c, "清理已完成/失败下载任务")()
	Downloader.clearFinishedTasksForOwner(ownerID)
	c.String(http.StatusOK, "下载任务已清空")
}

func GetDownloadTasksInfo(c *gin.Context) {
	ownerID, ok := downloadRequestOwner(c)
	if !ok {
		return
	}
	c.JSON(http.StatusOK, Downloader.getTasksInfoForOwner(ownerID))
}

func RestartDownloadTask(c *gin.Context) {
	ownerID, ok := downloadRequestOwner(c)
	if !ok {
		return
	}
	taskID, ok := downloadRequestTaskID(c)
	if !ok {
		return
	}
	defer LogOp(c, "重启下载任务: "+taskID)()
	if ok, _ := ensureUploadDiskSpace(c, 0, false); !ok {
		return
	}
	if err := Downloader.restartTaskForOwner(taskID, ownerID); err != nil {
		failDownloadTaskAccess(c, err)
		return
	}

	c.String(http.StatusOK, "下载任务已重新开始")
}
