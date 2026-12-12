package controller

import (
	"bytes"
	"l4d2-manager-next/logic"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestSlowSteamCDNTransferThreshold(t *testing.T) {
	if !isSlowSteamCDNTransfer(60*1024*1024-1, time.Minute) {
		t.Fatal("transfer below 1 MiB/s should be considered slow")
	}
	if isSlowSteamCDNTransfer(60*1024*1024, time.Minute) {
		t.Fatal("transfer at 1 MiB/s should not be considered slow")
	}
}

func newDownloadConcurrencyTestTask(status DOWNLOAD_STATUS) *downloadTask {
	return &downloadTask{
		url:       "https://example.invalid/test.vpk",
		status:    status,
		cancel:    make(chan struct{}),
		semaphore: make(chan struct{}, 1),
	}
}

func TestDownloadTaskConcurrentStateAccess(t *testing.T) {
	task := newDownloadConcurrencyTestTask(DOWNLOAD_STATUS_PENDING)

	var wg sync.WaitGroup
	for i := 0; i < 100; i++ {
		i := i
		wg.Add(2)

		go func() {
			defer wg.Done()
			switch i % 4 {
			case 0:
				task.markStarted()
			case 1:
				task.updateProgress(int64(i+1), 100)
			case 2:
				task.markFailed("test failure")
			default:
				task.markCompleted()
			}
		}()

		go func() {
			defer wg.Done()
			_ = task.GetStatus()
			_ = task.GetProgress()
			_ = task.GetMessage()
			_ = task.GetDownloadSpeed()
			_ = task.GetTotalSize()
			_ = task.GetFilename()
		}()
	}

	wg.Wait()
}

func TestDownloaderConcurrentTaskListAccess(t *testing.T) {
	downloader := NewDownloader()
	pendingTask := newDownloadConcurrencyTestTask(DOWNLOAD_STATUS_PENDING)
	completedTask := newDownloadConcurrencyTestTask(DOWNLOAD_STATUS_COMPLETED)

	downloader.tasks = append(downloader.tasks, pendingTask, completedTask)

	var wg sync.WaitGroup
	for i := 0; i < 100; i++ {
		wg.Add(3)

		go func() {
			defer wg.Done()
			_ = downloader.GetTasksInfo()
		}()

		go func() {
			defer wg.Done()
			downloader.ClearFinishedTasks()
		}()

		go func() {
			defer wg.Done()
			downloader.CancelTask(0)
		}()
	}

	wg.Wait()

	tasks := downloader.GetTasksInfo()
	if len(tasks) != 1 {
		t.Fatalf("remaining task count = %d, want 1", len(tasks))
	}
}

func TestDownloadStrongResume(t *testing.T) {
	setupDownloadConfigControllerTest(t)
	if err := logic.SetVPKTrimEnable(false); err != nil {
		t.Fatal(err)
	}
	_, addons := setupRemoveTestPaths(t)
	data := []byte{0x34, 0x12, 0xaa, 0x55, 1, 0, 0, 0, 1, 0, 0, 0, 0}
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("ETag", `"one"`)
		if calls.Add(1) == 1 {
			w.Header().Set("Content-Length", "13")
			w.Write(data[:4])
			return
		}
		if r.Header.Get("Range") != "bytes=4-" || r.Header.Get("If-Range") != `"one"` {
			t.Error("missing validated resume")
		}
		w.Header().Set("Content-Range", "bytes 4-12/13")
		w.WriteHeader(206)
		w.Write(data[4:])
	}))
	defer srv.Close()
	task := newDownloadTask(srv.URL, "resume.vpk", "", nil, make(chan struct{}, 1))
	defer task.Cancel()
	select {
	case <-task.done:
	case <-time.After(9 * time.Second):
		t.Fatal("timeout")
	}
	got, err := os.ReadFile(filepath.Join(addons, "resume.vpk"))
	if err != nil || !bytes.Equal(data, got) || calls.Load() != 2 {
		t.Fatalf("%v %v %s", err, got, task.GetMessage())
	}
}

func TestDownloadTaskRetriesInterruptedTransferFromBeginning(t *testing.T) {
	setupDownloadConfigControllerTest(t)
	if err := logic.SetVPKTrimEnable(false); err != nil {
		t.Fatal(err)
	}
	_, addons := setupRemoveTestPaths(t)
	vpk := []byte{0x34, 0x12, 0xaa, 0x55, 1, 0, 0, 0, 1, 0, 0, 0, 0}
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Header.Get("Range") != "" {
			t.Error("retry must begin from byte zero")
		}
		w.Header().Set("Content-Length", strconv.Itoa(len(vpk)))
		if requests.Add(1) == 1 {
			_, _ = w.Write(vpk[:4])
			return
		}
		_, _ = w.Write(vpk)
	}))
	defer server.Close()
	task := newDownloadTask(server.URL, "retry.vpk", "", nil, make(chan struct{}, 1))
	t.Cleanup(task.Cancel)
	select {
	case <-task.done:
	case <-time.After(8 * time.Second):
		t.Fatal("download did not finish")
	}
	data, err := os.ReadFile(filepath.Join(addons, "retry.vpk"))
	if task.GetStatus() != DOWNLOAD_STATUS_COMPLETED || requests.Load() != 2 || err != nil || !bytes.Equal(data, vpk) {
		t.Fatalf("requests=%d, status=%d, message=%q, file=%v, err=%v", requests.Load(), task.GetStatus(), task.GetMessage(), data, err)
	}
	if files, err := os.ReadDir(filepath.Join(addons, "temp")); err != nil || len(files) != 0 {
		t.Fatalf("partial attempt left temporary files: %v, %v", files, err)
	}
}
