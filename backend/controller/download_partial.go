package controller

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Owned by one download run, never reused across manual restarts.
type downloadPartial struct {
	dir, name, etag string
	total           int64
	retryAfter      time.Duration
}

func downloadStrongTag(tag string) string {
	tag = strings.TrimSpace(tag)
	if len(tag) < 3 || tag[0] != '"' || tag[len(tag)-1] != '"' || strings.ContainsAny(tag[1:len(tag)-1], "\"\r\n") {
		return ""
	}
	return tag
}

func (d *downloadPartial) prepare(req *http.Request) int64 {
	d.retryAfter = 0
	if d.etag == "" || d.total <= 0 {
		return 0
	}
	info, err := os.Lstat(filepath.Join(d.dir, d.name))
	if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() >= d.total {
		return 0
	}
	req.Header.Set("Range", fmt.Sprintf("bytes=%d-", info.Size()))
	req.Header.Set("If-Range", d.etag)
	return info.Size()
}

func (d *downloadPartial) matches(r *http.Response, offset int64) bool {
	return offset > 0 && r.StatusCode == 206 && d.etag != "" && downloadStrongTag(r.Header.Get("ETag")) == d.etag &&
		r.Header.Get("Content-Range") == fmt.Sprintf("bytes %d-%d/%d", offset, d.total-1, d.total) &&
		(r.ContentLength < 0 || r.ContentLength == d.total-offset) && (r.Header.Get("Content-Encoding") == "" || r.Header.Get("Content-Encoding") == "identity")
}

func downloadRetryAfter(v string) time.Duration {
	if n, e := strconv.Atoi(v); e == nil && n > 0 {
		return time.Duration(min(n, 3600)) * time.Second
	}
	if t, e := http.ParseTime(v); e == nil {
		return min(time.Hour, max(0, time.Until(t)))
	}
	return 0
}
