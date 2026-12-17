package logic

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"l4d2-manager-next/consts"
)

const (
	mapCloudSyncInterval = 2 * time.Minute
	mapCloudSyncTimeout  = 30 * time.Minute
	mapCloudSyncStateVer = 1
)

var (
	ErrMapCloudSyncConfig       = errors.New("云同步配置无效")
	ErrMapCloudSyncInitialCheck = errors.New("首次同步或远端目录变更需要先预览并确认")
	mapCloudSyncStorePath       = func() string { return filepath.Join(consts.ManagerDataPath, "map_cloud_sync.json") }
	mapCloudSyncRuntime         = newMapCloudSyncWorker()
	mapCloudSyncStateMu         sync.Mutex
)

type MapCloudSyncConfig struct {
	Enabled  bool   `json:"enabled"`
	URL      string `json:"url"`
	Path     string `json:"path"`
	Username string `json:"username,omitempty"`
	Password string `json:"password,omitempty"`
}

type MapCloudSyncPublicConfig struct {
	Enabled     bool   `json:"enabled"`
	URL         string `json:"url"`
	Path        string `json:"path"`
	Username    string `json:"username,omitempty"`
	PasswordSet bool   `json:"password_set"`
}

type MapCloudSyncTask struct {
	Name      string    `json:"name"`
	Action    string    `json:"action"`
	Status    string    `json:"status"`
	Size      int64     `json:"size,omitempty"`
	Error     string    `json:"error,omitempty"`
	UpdatedAt time.Time `json:"updated_at"`
}

type MapCloudSyncStatus struct {
	Enabled            bool               `json:"enabled"`
	Running            bool               `json:"running"`
	InitialSyncPending bool               `json:"initial_sync_pending"`
	LastRunAt          *time.Time         `json:"last_run_at,omitempty"`
	LastSuccessAt      *time.Time         `json:"last_success_at,omitempty"`
	LastError          string             `json:"last_error,omitempty"`
	LocalFiles         int                `json:"local_files"`
	RemoteFiles        int                `json:"remote_files"`
	Uploaded           int                `json:"uploaded"`
	Deleted            int                `json:"deleted"`
	Tasks              []MapCloudSyncTask `json:"tasks"`
	Files              []MapCloudSyncTask `json:"files"`
}

type MapCloudSyncPreview struct {
	ConfigKey string             `json:"config_key"`
	Local     int                `json:"local_files"`
	Remote    int                `json:"remote_files"`
	Uploads   []MapCloudSyncTask `json:"uploads"`
	Deletes   []MapCloudSyncTask `json:"deletes"`
	Verify    []MapCloudSyncTask `json:"verify"`
}

type mapCloudSyncStore struct {
	Version     int                         `json:"version"`
	Config      MapCloudSyncConfig          `json:"config"`
	ApprovedKey string                      `json:"approved_key,omitempty"`
	Status      MapCloudSyncStatus          `json:"status"`
	Verified    map[string]mapCloudVerified `json:"verified,omitempty"`
}

type mapCloudVerified struct {
	Size          int64  `json:"size"`
	LocalModTime  int64  `json:"local_mod_time_ns"`
	RemoteModTime string `json:"remote_mod_time"`
	SHA256        string `json:"sha256"`
}

type mapCloudSyncWorker struct {
	mu      sync.Mutex
	started bool
	busy    bool
	trigger chan struct{}
}

func newMapCloudSyncWorker() *mapCloudSyncWorker {
	return &mapCloudSyncWorker{trigger: make(chan struct{}, 1)}
}

func GetMapCloudSyncConfig() (MapCloudSyncPublicConfig, error) {
	store, err := readMapCloudSyncStore()
	if err != nil {
		return MapCloudSyncPublicConfig{}, err
	}
	return publicMapCloudSyncConfig(store.Config), nil
}

func SetMapCloudSyncConfig(config MapCloudSyncConfig) (MapCloudSyncPublicConfig, error) {
	mapCloudSyncStateMu.Lock()
	defer mapCloudSyncStateMu.Unlock()
	config.URL = strings.TrimSpace(config.URL)
	config.Path = strings.Trim(strings.TrimSpace(config.Path), "/")
	config.Username = strings.TrimSpace(config.Username)
	if config.Password == "" {
		if old, err := readMapCloudSyncStore(); err == nil {
			config.Password = old.Config.Password
		}
	}
	if err := validateMapCloudSyncConfig(config); err != nil {
		return MapCloudSyncPublicConfig{}, err
	}
	store, err := readMapCloudSyncStore()
	if err != nil {
		return MapCloudSyncPublicConfig{}, err
	}
	oldKey := mapCloudSyncConfigKey(store.Config)
	newKey := mapCloudSyncConfigKey(config)
	store.Version = mapCloudSyncStateVer
	store.Config = config
	if oldKey != newKey {
		store.ApprovedKey = ""
		store.Verified = nil
		store.Status = MapCloudSyncStatus{Enabled: config.Enabled, InitialSyncPending: config.Enabled, Tasks: []MapCloudSyncTask{}}
	}
	if !config.Enabled {
		store.Status.Enabled = false
		store.Status.Running = false
	}
	if err := writeMapCloudSyncStore(store); err != nil {
		return MapCloudSyncPublicConfig{}, err
	}
	if config.Enabled && mapCloudSyncConfigKey(config) == mapCloudSyncConfigKey(store.Config) && store.ApprovedKey != "" {
		RequestMapCloudSync()
	}
	return publicMapCloudSyncConfig(config), nil
}

func publicMapCloudSyncConfig(config MapCloudSyncConfig) MapCloudSyncPublicConfig {
	return MapCloudSyncPublicConfig{Enabled: config.Enabled, URL: config.URL, Path: config.Path, Username: config.Username, PasswordSet: config.Password != ""}
}

func validateMapCloudSyncConfig(config MapCloudSyncConfig) error {
	if !config.Enabled && config.URL == "" && config.Path == "" {
		return nil
	}
	parsed, err := url.Parse(config.URL)
	if err != nil || parsed.Host == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" || (parsed.Scheme != "https" && parsed.Scheme != "http") {
		return fmt.Errorf("%w: WebDAV 地址必须是有效的 HTTP(S) 地址且不能包含账号、查询参数或片段", ErrMapCloudSyncConfig)
	}
	if parsed.Scheme == "http" {
		host := parsed.Hostname()
		ip := net.ParseIP(host)
		if !strings.EqualFold(host, "localhost") && (ip == nil || !ip.IsLoopback()) {
			return fmt.Errorf("%w: 非本机 WebDAV 必须使用 HTTPS", ErrMapCloudSyncConfig)
		}
	}
	if strings.ContainsAny(config.Path, "\\\x00") {
		return fmt.Errorf("%w: 远端目录不能包含反斜杠或控制字符", ErrMapCloudSyncConfig)
	}
	for _, segment := range strings.Split(config.Path, "/") {
		if segment == "." || segment == ".." {
			return fmt.Errorf("%w: 远端目录不能包含相对路径", ErrMapCloudSyncConfig)
		}
	}
	if config.Enabled && (config.URL == "" || config.Path == "") {
		return fmt.Errorf("%w: 启用同步时必须填写 WebDAV 地址和远端目录", ErrMapCloudSyncConfig)
	}
	return nil
}

func readMapCloudSyncStore() (mapCloudSyncStore, error) {
	store := mapCloudSyncStore{Version: mapCloudSyncStateVer, Status: MapCloudSyncStatus{Tasks: []MapCloudSyncTask{}}}
	data, err := os.ReadFile(mapCloudSyncStorePath())
	if os.IsNotExist(err) {
		return store, nil
	}
	if err != nil {
		return store, fmt.Errorf("读取云同步状态失败: %w", err)
	}
	if err := json.Unmarshal(data, &store); err != nil {
		return store, fmt.Errorf("解析云同步状态失败: %w", err)
	}
	if store.Version != mapCloudSyncStateVer {
		return store, fmt.Errorf("不支持的云同步状态版本 %d", store.Version)
	}
	if store.Status.Tasks == nil {
	}
	return store, nil
}

func writeMapCloudSyncStore(store mapCloudSyncStore) error {
	if err := consts.EnsureManagerDataPath(); err != nil {
		return err
	}
	data, err := json.MarshalIndent(store, "", "  ")
	if err != nil {
		return err
	}
	temp, err := os.CreateTemp(filepath.Dir(mapCloudSyncStorePath()), ".map-cloud-sync-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(temp.Name())
	if err := temp.Chmod(0600); err != nil {
		temp.Close()
		return err
	}
	if _, err := temp.Write(data); err != nil {
		temp.Close()
		return err
	}
	if err := temp.Sync(); err != nil {
		temp.Close()
		return err
	}
	if err := temp.Close(); err != nil {
		return err
	}
	return os.Rename(temp.Name(), mapCloudSyncStorePath())
}

func mapCloudSyncConfigKey(config MapCloudSyncConfig) string {
	data, _ := json.Marshal(struct{ URL, Path string }{config.URL, config.Path})
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func MapCloudSyncStatusSnapshot() (MapCloudSyncStatus, error) {
	mapCloudSyncRuntime.mu.Lock()
	running := mapCloudSyncRuntime.busy
	mapCloudSyncRuntime.mu.Unlock()
	store, err := readMapCloudSyncStore()
	if err != nil {
		return MapCloudSyncStatus{}, err
	}
	status := store.Status
	status.Enabled = store.Config.Enabled
	status.Running = running && store.Config.Enabled
	status.InitialSyncPending = store.Config.Enabled && store.ApprovedKey != mapCloudSyncConfigKey(store.Config)
	if status.Tasks == nil {
		status.Tasks = []MapCloudSyncTask{}
	}
	status.Files = []MapCloudSyncTask{}
	if status.Enabled {
		local, err := snapshotMapVPKs(consts.AddonsBasePath)
		if err != nil {
			return MapCloudSyncStatus{}, err
		}
		status.LocalFiles = len(local)
		for name, file := range local {
			state := "pending"
			if cached := store.Verified[name]; cached.Size == file.Size && cached.LocalModTime == file.ModTimeNS && cached.SHA256 != "" {
				state = "verified"
			}
			status.Files = append(status.Files, MapCloudSyncTask{Name: name, Size: file.Size, Action: "verify", Status: state})
		}
		sort.Slice(status.Files, func(i, j int) bool { return status.Files[i].Name < status.Files[j].Name })
	}
	return status, nil
}

func PreviewMapCloudSync(ctx context.Context) (MapCloudSyncPreview, error) {
	store, err := readMapCloudSyncStore()
	if err != nil {
		return MapCloudSyncPreview{}, err
	}
	if err := validateMapCloudSyncConfig(store.Config); err != nil || !store.Config.Enabled {
		if err != nil {
			return MapCloudSyncPreview{}, err
		}
		return MapCloudSyncPreview{}, fmt.Errorf("云同步尚未启用")
	}
	client := newMapCloudSyncClient(store.Config)
	local, err := snapshotMapVPKs(consts.AddonsBasePath)
	if err != nil {
		return MapCloudSyncPreview{}, err
	}
	remote, err := client.list(ctx)
	if err != nil {
		return MapCloudSyncPreview{}, err
	}
	preview := MapCloudSyncPreview{
		ConfigKey: mapCloudSyncConfigKey(store.Config), Local: len(local), Remote: len(remote),
		Uploads: []MapCloudSyncTask{}, Deletes: []MapCloudSyncTask{}, Verify: []MapCloudSyncTask{},
	}
	for name, item := range local {
		remoteItem, exists := remote[name]
		if !exists || remoteItem.Size != item.Size {
			preview.Uploads = append(preview.Uploads, MapCloudSyncTask{Name: name, Action: "upload", Status: "pending", Size: item.Size})
		} else if !mapCloudSyncVerified(store.Verified[name], item, remoteItem) {
			preview.Verify = append(preview.Verify, MapCloudSyncTask{Name: name, Action: "verify", Status: "pending", Size: item.Size})
		}
	}
	for name, item := range remote {
		if _, exists := local[name]; !exists {
			preview.Deletes = append(preview.Deletes, MapCloudSyncTask{Name: name, Action: "delete", Status: "pending", Size: item.Size})
		}
	}
	sort.Slice(preview.Uploads, func(i, j int) bool {
		return strings.ToLower(preview.Uploads[i].Name) < strings.ToLower(preview.Uploads[j].Name)
	})
	sort.Slice(preview.Deletes, func(i, j int) bool {
		return strings.ToLower(preview.Deletes[i].Name) < strings.ToLower(preview.Deletes[j].Name)
	})
	sort.Slice(preview.Verify, func(i, j int) bool { return preview.Verify[i].Name < preview.Verify[j].Name })
	return preview, nil
}

func TestMapCloudSyncConnection(ctx context.Context) error {
	store, err := readMapCloudSyncStore()
	if err != nil {
		return err
	}
	if err := validateMapCloudSyncConfig(store.Config); err != nil {
		return err
	}
	if !store.Config.Enabled {
		return fmt.Errorf("请先启用云同步并保存 WebDAV 配置")
	}
	_, err = newMapCloudSyncClient(store.Config).list(ctx)
	return err
}

func ConfirmAndRequestMapCloudSync(ctx context.Context, configKey string) error {
	mapCloudSyncStateMu.Lock()
	defer mapCloudSyncStateMu.Unlock()
	store, err := readMapCloudSyncStore()
	if err != nil {
		return err
	}
	key := mapCloudSyncConfigKey(store.Config)
	if !store.Config.Enabled || key == "" || key != configKey {
		return ErrMapCloudSyncInitialCheck
	}
	store.ApprovedKey = key
	store.Status.InitialSyncPending = false
	if err := writeMapCloudSyncStore(store); err != nil {
		return err
	}
	return requestMapCloudSyncRun()
}

func RequestMapCloudSync() {
	select {
	case mapCloudSyncRuntime.trigger <- struct{}{}:
	default:
	}
}

func requestMapCloudSyncRun() error {
	store, err := readMapCloudSyncStore()
	if err != nil {
		return err
	}
	if !store.Config.Enabled || store.ApprovedKey != mapCloudSyncConfigKey(store.Config) {
		return nil
	}
	select {
	case mapCloudSyncRuntime.trigger <- struct{}{}:
	default:
	}
	return nil
}

func StartMapCloudSync(ctx context.Context) {
	mapCloudSyncRuntime.mu.Lock()
	if mapCloudSyncRuntime.started {
		mapCloudSyncRuntime.mu.Unlock()
		return
	}
	mapCloudSyncRuntime.started = true
	mapCloudSyncRuntime.mu.Unlock()
	go func() {
		defer func() {
			mapCloudSyncRuntime.mu.Lock()
			mapCloudSyncRuntime.started = false
			mapCloudSyncRuntime.busy = false
			mapCloudSyncRuntime.mu.Unlock()
		}()
		ticker := time.NewTicker(mapCloudSyncInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			case <-mapCloudSyncRuntime.trigger:
			}
			if ctx.Err() != nil {
				return
			}
			mapCloudSyncRuntime.mu.Lock()
			mapCloudSyncRuntime.busy = true
			mapCloudSyncRuntime.mu.Unlock()
			_ = runMapCloudSync(ctx)
			mapCloudSyncRuntime.mu.Lock()
			mapCloudSyncRuntime.busy = false
			mapCloudSyncRuntime.mu.Unlock()
		}
	}()
	_ = requestMapCloudSyncRun()
}

type mapVPKSnapshot struct {
	Path      string
	Size      int64
	ModTimeNS int64
}

type mapCloudRemoteItem struct {
	Size    int64
	ModTime string
}

func snapshotMapVPKs(root string) (map[string]mapVPKSnapshot, error) {
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil, fmt.Errorf("读取本地 VPK 目录失败: %w", err)
	}
	files := make(map[string]mapVPKSnapshot)
	for _, entry := range entries {
		if entry.IsDir() || !strings.EqualFold(filepath.Ext(entry.Name()), ".vpk") {
			continue
		}
		info, err := os.Lstat(filepath.Join(root, entry.Name()))
		if err != nil {
			return nil, fmt.Errorf("读取本地文件 %s 失败: %w", entry.Name(), err)
		}
		if !info.Mode().IsRegular() {
			continue
		}
		if strings.ContainsAny(entry.Name(), "/\\\x00") || entry.Name() == "." || entry.Name() == ".." {
			return nil, fmt.Errorf("本地 VPK 文件名无效: %s", entry.Name())
		}
		files[entry.Name()] = mapVPKSnapshotFromInfo(filepath.Join(root, entry.Name()), info)
	}
	return files, nil
}

func mapVPKSnapshotFromInfo(filename string, info os.FileInfo) mapVPKSnapshot {
	return mapVPKSnapshot{Path: filename, Size: info.Size(), ModTimeNS: info.ModTime().UnixNano()}
}

func mapCloudSyncVerified(cached mapCloudVerified, local mapVPKSnapshot, remote mapCloudRemoteItem) bool {
	return remote.ModTime != "" && cached.Size == local.Size && cached.LocalModTime == local.ModTimeNS &&
		cached.RemoteModTime == remote.ModTime && cached.SHA256 != ""
}

func runMapCloudSync(ctx context.Context) error {
	mapCloudSyncStateMu.Lock()
	store, err := readMapCloudSyncStore()
	if err != nil {
		mapCloudSyncStateMu.Unlock()
		return err
	}
	if !store.Config.Enabled || store.ApprovedKey != mapCloudSyncConfigKey(store.Config) {
		mapCloudSyncStateMu.Unlock()
		return nil
	}
	started := time.Now()
	store.Status.Enabled = true
	store.Status.Running = true
	store.Status.LastRunAt = &started
	store.Status.LastError = ""
	err = writeMapCloudSyncStore(store)
	mapCloudSyncStateMu.Unlock()
	if err != nil {
		return err
	}

	client := newMapCloudSyncClient(store.Config)
	local, err := snapshotMapVPKs(consts.AddonsBasePath)
	if err != nil {
		return setMapCloudSyncRunError(err)
	}
	remote, err := client.list(ctx)
	if err != nil {
		return setMapCloudSyncRunError(err)
	}
	if !sameMapCloudSyncConfig(store.Config) {
		return setMapCloudSyncRunError(fmt.Errorf("同步配置在运行期间发生变化"))
	}
	store.Status.LocalFiles, store.Status.RemoteFiles = len(local), len(remote)
	if err := updateMapCloudSyncStatus(store.Config, func(status *MapCloudSyncStatus) {
		status.LocalFiles, status.RemoteFiles = len(local), len(remote)
	}); err != nil {
		return err
	}
	var syncFailures []string
	localHashes := make(map[string]string, len(local))
	if store.Verified == nil {
		store.Verified = make(map[string]mapCloudVerified)
	}

	// Upload newly installed files before checking existing same-size pairs.
	names := make([]string, 0, len(local))
	for name := range local {
		names = append(names, name)
	}
	sort.Slice(names, func(i, j int) bool {
		first, firstExists := remote[names[i]]
		second, secondExists := remote[names[j]]
		firstMatchesSize := firstExists && first.Size == local[names[i]].Size
		secondMatchesSize := secondExists && second.Size == local[names[j]].Size
		if firstMatchesSize != secondMatchesSize {
			return !firstMatchesSize
		}
		return names[i] < names[j]
	})

	for _, name := range names {
		source := local[name]
		if !sameMapCloudSyncConfig(store.Config) {
			return setMapCloudSyncRunError(fmt.Errorf("同步配置已关闭或发生变化"))
		}
		remoteItem, exists := remote[name]
		if exists && remoteItem.Size == source.Size {
			cached := store.Verified[name]
			if mapCloudSyncVerified(cached, source, remoteItem) {
				continue
			}
			localHash, hashErr := hashMapCloudFile(source.Path, source)
			if hashErr != nil {
				addMapCloudSyncTask(name, "upload", source.Size, hashErr)
				syncFailures = append(syncFailures, name+": "+hashErr.Error())
				continue
			}
			remoteHash, hashErr := client.digest(ctx, name)
			if hashErr != nil {
				addMapCloudSyncTask(name, "upload", source.Size, hashErr)
				syncFailures = append(syncFailures, name+": "+hashErr.Error())
				continue
			}
			if localHash == remoteHash {
				localHashes[name] = localHash
				continue
			}
		}
		if err := putMapCloudSyncTask(name, "upload", source.Size, "pending"); err != nil {
			return err
		}
		if err := client.upload(ctx, name, source); err != nil {
			addMapCloudSyncTask(name, "upload", source.Size, err)
			syncFailures = append(syncFailures, name+": "+err.Error())
			continue
		}
		if localHash, hashErr := hashMapCloudFile(source.Path, source); hashErr == nil {
			localHashes[name] = localHash
		} else {
			addMapCloudSyncTask(name, "upload", source.Size, hashErr)
			syncFailures = append(syncFailures, name+": "+hashErr.Error())
			continue
		}
		if err := finishMapCloudSyncTask(name, "upload"); err != nil {
			return err
		}
	}

	// Deletion is allowed only after a complete remote listing and a stable source snapshot.
	current, err := snapshotMapVPKs(consts.AddonsBasePath)
	if err != nil {
		return setMapCloudSyncRunError(err)
	}
	if !sameMapCloudSyncSnapshot(local, current) {
		return setMapCloudSyncRunError(fmt.Errorf("本地 VPK 清单在同步期间发生变化，已跳过云端清理"))
	}
	if !sameMapCloudSyncConfig(store.Config) {
		return setMapCloudSyncRunError(fmt.Errorf("同步配置已关闭或发生变化，已跳过云端清理"))
	}
	remote, err = client.list(ctx)
	if err != nil {
		return setMapCloudSyncRunError(err)
	}
	for name, item := range remote {
		if !sameMapCloudSyncConfig(store.Config) {
			return setMapCloudSyncRunError(fmt.Errorf("同步配置已关闭或发生变化，已停止云端清理"))
		}
		if _, exists := local[name]; exists {
			continue
		}
		if err := putMapCloudSyncTask(name, "delete", item.Size, "pending"); err != nil {
			return err
		}
		if err := client.remove(ctx, name); err != nil {
			addMapCloudSyncTask(name, "delete", item.Size, err)
			syncFailures = append(syncFailures, name+": "+err.Error())
			continue
		}
		if err := finishMapCloudSyncTask(name, "delete"); err != nil {
			return err
		}
	}

	final, err := snapshotMapVPKs(consts.AddonsBasePath)
	if err != nil {
		return setMapCloudSyncRunError(err)
	}
	if !sameMapCloudSyncSnapshot(local, final) {
		return setMapCloudSyncRunError(fmt.Errorf("本地 VPK 清单在同步期间发生变化，下一轮将继续核对"))
	}
	finalRemote, err := client.list(ctx)
	if err != nil {
		return setMapCloudSyncRunError(err)
	}
	mapCloudSyncStateMu.Lock()
	defer mapCloudSyncStateMu.Unlock()
	latest, err := readMapCloudSyncStore()
	if err != nil {
		return err
	}
	if latest.Config != store.Config {
		return fmt.Errorf("同步配置已关闭或发生变化")
	}
	store = latest
	if store.Verified == nil {
		store.Verified = make(map[string]mapCloudVerified)
	}
	store.Status.LastError = ""
	if len(syncFailures) > 0 {
		store.Status.LastError = strings.Join(syncFailures, "；")
	} else {
		store.Status.LastSuccessAt = timePtr(time.Now())
	}
	store.Status.LocalFiles = len(local)
	store.Status.Running = false
	store.Status.RemoteFiles = len(finalRemote)
	for name, source := range final {
		hash, ok := localHashes[name]
		if !ok {
			cached := store.Verified[name]
			if cached.Size == source.Size && cached.LocalModTime == source.ModTimeNS && cached.SHA256 != "" {
				hash, ok = cached.SHA256, true
			}
		}
		remoteItem, remoteExists := finalRemote[name]
		if ok && remoteExists && remoteItem.Size == source.Size && remoteItem.ModTime != "" {
			store.Verified[name] = mapCloudVerified{Size: source.Size, LocalModTime: source.ModTimeNS, RemoteModTime: remoteItem.ModTime, SHA256: hash}
		} else {
			delete(store.Verified, name)
		}
	}
	store.Status.Uploaded = countMapCloudSyncTasks(store.Status.Tasks, "upload", started)
	store.Status.Deleted = countMapCloudSyncTasks(store.Status.Tasks, "delete", started)
	store.Status.Tasks = slices.DeleteFunc(store.Status.Tasks, func(task MapCloudSyncTask) bool {
		_, exists := final[task.Name]
		if task.Status == "failed" && task.UpdatedAt.Before(started) {
			return true
		}
		return task.Action == "upload" && !exists
	})
	if err := writeMapCloudSyncStore(store); err != nil {
		return err
	}
	if len(syncFailures) > 0 {
		return fmt.Errorf("云同步部分失败: %s", store.Status.LastError)
	}
	return nil
}

func sameMapCloudSyncConfig(expected MapCloudSyncConfig) bool {
	store, err := readMapCloudSyncStore()
	return err == nil && store.Config.Enabled && store.Config == expected
}

func sameMapCloudSyncSnapshot(left, right map[string]mapVPKSnapshot) bool {
	if len(left) != len(right) {
		return false
	}
	for name, item := range left {
		other, ok := right[name]
		if !ok || item.Size != other.Size || item.ModTimeNS != other.ModTimeNS {
			return false
		}
	}
	return true
}

func hashMapCloudFile(filename string, expected mapVPKSnapshot) (string, error) {
	file, err := os.Open(filename)
	if err != nil {
		return "", err
	}
	defer file.Close()
	before, err := os.Stat(filename)
	if err != nil {
		return "", err
	}
	if snapshot := mapVPKSnapshotFromInfo(filename, before); snapshot.Size != expected.Size || snapshot.ModTimeNS != expected.ModTimeNS {
		return "", fmt.Errorf("源文件在同步前发生变化")
	}
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return "", err
	}
	after, err := os.Stat(filename)
	if err != nil {
		return "", err
	}
	if snapshot := mapVPKSnapshotFromInfo(filename, after); snapshot.Size != expected.Size || snapshot.ModTimeNS != expected.ModTimeNS {
		return "", fmt.Errorf("源文件在校验期间发生变化")
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

func timePtr(value time.Time) *time.Time { return &value }

func updateMapCloudSyncStatus(config MapCloudSyncConfig, update func(*MapCloudSyncStatus)) error {
	mapCloudSyncStateMu.Lock()
	defer mapCloudSyncStateMu.Unlock()
	store, err := readMapCloudSyncStore()
	if err != nil {
		return err
	}
	if store.Config != config {
		return fmt.Errorf("同步配置已关闭或发生变化")
	}
	update(&store.Status)
	return writeMapCloudSyncStore(store)
}

func setMapCloudSyncRunError(err error) error {
	mapCloudSyncStateMu.Lock()
	defer mapCloudSyncStateMu.Unlock()
	store, readErr := readMapCloudSyncStore()
	if readErr == nil {
		store.Status.LastError = err.Error()
		_ = writeMapCloudSyncStore(store)
	}
	return err
}

func putMapCloudSyncTask(name, action string, size int64, status string) error {
	return updateMapCloudSyncTask(MapCloudSyncTask{Name: name, Action: action, Size: size, Status: status, UpdatedAt: time.Now()})
}

func addMapCloudSyncTask(name, action string, size int64, err error) {
	_ = updateMapCloudSyncTask(MapCloudSyncTask{Name: name, Action: action, Size: size, Status: "failed", Error: err.Error(), UpdatedAt: time.Now()})
}

func finishMapCloudSyncTask(name, action string) error {
	return updateMapCloudSyncTask(MapCloudSyncTask{Name: name, Action: action, Status: "done", UpdatedAt: time.Now()})
}

func updateMapCloudSyncTask(task MapCloudSyncTask) error {
	mapCloudSyncStateMu.Lock()
	defer mapCloudSyncStateMu.Unlock()
	store, err := readMapCloudSyncStore()
	if err != nil {
		return err
	}
	filtered := make([]MapCloudSyncTask, 0, len(store.Status.Tasks)+1)
	for _, old := range store.Status.Tasks {
		if old.Name != task.Name || old.Action != task.Action {
			filtered = append(filtered, old)
		}
	}
	filtered = append(filtered, task)
	store.Status.Tasks = filtered
	return writeMapCloudSyncStore(store)
}

func countMapCloudSyncTasks(tasks []MapCloudSyncTask, action string, since time.Time) int {
	count := 0
	for _, task := range tasks {
		if task.Action == action && task.Status == "done" && !task.UpdatedAt.Before(since) {
			count++
		}
	}
	return count
}

type mapCloudSyncClient struct {
	config MapCloudSyncConfig
	client *http.Client
}

func newMapCloudSyncClient(config MapCloudSyncConfig) *mapCloudSyncClient {
	return &mapCloudSyncClient{config: config, client: &http.Client{Timeout: mapCloudSyncTimeout}}
}

func (client *mapCloudSyncClient) targetURL(name string) (*url.URL, error) {
	base, err := url.Parse(client.config.URL)
	if err != nil {
		return nil, err
	}
	segments := append([]string{}, strings.Split(strings.Trim(client.config.Path, "/"), "/")...)
	if client.config.Path == "" {
		segments = nil
	}
	if name != "" {
		if filepath.Base(name) != name || strings.ContainsAny(name, "/\\\x00") || name == "." || name == ".." {
			return nil, fmt.Errorf("无效的远端文件名")
		}
		segments = append(segments, name)
	}
	baseSegments := strings.Split(strings.Trim(base.Path, "/"), "/")
	if base.Path == "" || base.Path == "/" {
		baseSegments = nil
	}
	baseSegments = append(baseSegments, segments...)
	base.Path = "/" + path.Join(baseSegments...)
	base.RawPath = ""
	return base, nil
}

func (client *mapCloudSyncClient) request(ctx context.Context, method string, target *url.URL, body io.Reader, headers map[string]string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, target.String(), body)
	if err != nil {
		return nil, err
	}
	if client.config.Username != "" {
		req.SetBasicAuth(client.config.Username, client.config.Password)
	}
	for name, value := range headers {
		req.Header.Set(name, value)
	}
	response, err := client.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("WebDAV %s 请求失败: %w", method, err)
	}
	return response, nil
}

type mapCloudMultiStatus struct {
	XMLName   xml.Name                  `xml:"multistatus"`
	Responses []mapCloudMultiStatusItem `xml:"response"`
}

type mapCloudMultiStatusItem struct {
	Href      string             `xml:"href"`
	PropStats []mapCloudPropStat `xml:"propstat"`
}

type mapCloudPropStat struct {
	Status string       `xml:"status"`
	Prop   mapCloudProp `xml:"prop"`
}

type mapCloudProp struct {
	Length   int64  `xml:"getcontentlength"`
	Modified string `xml:"getlastmodified"`
	Resource struct {
		Collection *struct{} `xml:"collection"`
	} `xml:"resourcetype"`
}

func (client *mapCloudSyncClient) list(ctx context.Context) (map[string]mapCloudRemoteItem, error) {
	target, err := client.targetURL("")
	if err != nil {
		return nil, err
	}
	if !strings.HasSuffix(target.Path, "/") {
		target.Path += "/"
	}
	body := strings.NewReader(`<?xml version="1.0" encoding="utf-8" ?><propfind xmlns="DAV:"><prop><getcontentlength/><getlastmodified/><resourcetype/></prop></propfind>`)
	response, err := client.request(ctx, "PROPFIND", target, body, map[string]string{"Depth": "1", "Content-Type": "application/xml; charset=utf-8"})
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusMultiStatus {
		return nil, fmt.Errorf("WebDAV 目录读取失败，HTTP %d", response.StatusCode)
	}
	var result mapCloudMultiStatus
	bodyBytes, err := io.ReadAll(io.LimitReader(response.Body, (16<<20)+1))
	if err != nil {
		return nil, fmt.Errorf("读取 WebDAV 目录清单失败: %w", err)
	}
	if len(bodyBytes) > 16<<20 {
		return nil, fmt.Errorf("WebDAV 目录清单超过大小限制")
	}
	if err := xml.Unmarshal(bodyBytes, &result); err != nil || result.XMLName.Local != "multistatus" || len(result.Responses) == 0 {
		if err == nil {
			err = fmt.Errorf("WebDAV 返回空或无效目录清单")
		}
		return nil, err
	}
	files := make(map[string]mapCloudRemoteItem)
	basePath := strings.TrimSuffix(target.EscapedPath(), "/") + "/"
	selfSeen := false
	for _, row := range result.Responses {
		href, err := url.Parse(row.Href)
		if err != nil || href.RawQuery != "" || href.Fragment != "" {
			return nil, fmt.Errorf("WebDAV 返回无效路径")
		}
		if href.Host != "" && !strings.EqualFold(href.Host, target.Host) {
			return nil, fmt.Errorf("WebDAV 返回其他主机的目录项")
		}
		requestPath := target.Path
		if !strings.HasSuffix(requestPath, "/") {
			requestPath += "/"
		}
		decodedPath, err := url.PathUnescape(href.EscapedPath())
		if err != nil {
			return nil, fmt.Errorf("WebDAV 返回无效路径编码")
		}
		decodedBase, _ := url.PathUnescape(basePath)
		if decodedPath == strings.TrimSuffix(decodedBase, "/") || decodedPath == requestPath {
			selfSeen = true
			continue
		}
		if !strings.HasPrefix(decodedPath, decodedBase) {
			return nil, fmt.Errorf("WebDAV 返回越界路径")
		}
		rel := strings.TrimPrefix(decodedPath, decodedBase)
		if rel == "" || strings.Contains(rel, "/") || strings.ContainsAny(rel, "\\\x00") || rel == "." || rel == ".." {
			continue
		}
		var prop mapCloudProp
		found := false
		for _, stat := range row.PropStats {
			if strings.Contains(stat.Status, " 2") {
				prop, found = stat.Prop, true
				break
			}
		}
		if !found {
			return nil, fmt.Errorf("WebDAV 目录项 %s 缺少有效属性", rel)
		}
		if prop.Resource.Collection != nil || !strings.EqualFold(filepath.Ext(rel), ".vpk") {
			continue
		}
		if prop.Length < 0 {
			return nil, fmt.Errorf("WebDAV 文件 %s 大小无效", rel)
		}
		if _, exists := files[rel]; exists {
			return nil, fmt.Errorf("WebDAV 返回重复文件名 %s", rel)
		}
		files[rel] = mapCloudRemoteItem{Size: prop.Length, ModTime: prop.Modified}
	}
	if !selfSeen {
		return nil, fmt.Errorf("WebDAV 目录清单缺少目录自身，拒绝清理")
	}
	return files, nil
}

func (client *mapCloudSyncClient) upload(ctx context.Context, name string, expected mapVPKSnapshot) error {
	file, err := os.Open(expected.Path)
	if err != nil {
		return fmt.Errorf("打开源文件失败: %w", err)
	}
	defer file.Close()
	before, err := os.Stat(expected.Path)
	if err != nil {
		return err
	}
	if current := mapVPKSnapshotFromInfo(expected.Path, before); current.Size != expected.Size || current.ModTimeNS != expected.ModTimeNS {
		return fmt.Errorf("源文件已变化，未上传")
	}
	localHash := sha256.New()
	if _, err := io.Copy(localHash, file); err != nil {
		return fmt.Errorf("读取源文件失败: %w", err)
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return err
	}
	target, err := client.targetURL(name)
	if err != nil {
		return err
	}
	response, err := client.request(ctx, http.MethodPut, target, file, map[string]string{"Content-Type": "application/octet-stream"})
	if err != nil {
		return err
	}
	response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return fmt.Errorf("WebDAV 上传 %s 失败，HTTP %d", name, response.StatusCode)
	}
	after, err := os.Stat(expected.Path)
	if err != nil {
		return err
	}
	if current := mapVPKSnapshotFromInfo(expected.Path, after); current.Size != expected.Size || current.ModTimeNS != expected.ModTimeNS {
		return fmt.Errorf("源文件在上传期间发生变化")
	}
	currentHash, err := hashMapCloudFile(expected.Path, expected)
	if err != nil || hex.EncodeToString(localHash.Sum(nil)) != currentHash {
		return fmt.Errorf("源文件在上传期间发生变化")
	}
	remoteHash, err := client.digest(ctx, name)
	if err != nil {
		return fmt.Errorf("云端回读校验失败: %w", err)
	}
	if hex.EncodeToString(localHash.Sum(nil)) != remoteHash {
		return fmt.Errorf("云端 SHA-256 校验不符")
	}
	return nil
}

func (client *mapCloudSyncClient) digest(ctx context.Context, name string) (string, error) {
	target, err := client.targetURL(name)
	if err != nil {
		return "", err
	}
	response, err := client.request(ctx, http.MethodGet, target, nil, nil)
	if err != nil {
		return "", err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return "", fmt.Errorf("WebDAV 回读 %s 失败，HTTP %d", name, response.StatusCode)
	}
	hash := sha256.New()
	if _, err := io.Copy(hash, response.Body); err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

func (client *mapCloudSyncClient) remove(ctx context.Context, name string) error {
	target, err := client.targetURL(name)
	if err != nil {
		return err
	}
	response, err := client.request(ctx, http.MethodDelete, target, nil, nil)
	if err != nil {
		return err
	}
	response.Body.Close()
	if response.StatusCode != http.StatusNotFound && (response.StatusCode < 200 || response.StatusCode >= 300) {
		return fmt.Errorf("WebDAV 删除 %s 失败，HTTP %d", name, response.StatusCode)
	}
	return nil
}
