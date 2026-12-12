package controller

import (
	"net/http"
	"testing"
	"time"
)

func TestPartialRejectsChangedVersionOrRange(t *testing.T) {
	d := downloadPartial{etag: `"v1"`, total: 10}
	r := &http.Response{StatusCode: 206, Header: http.Header{}, ContentLength: 6}
	r.Header.Set("Content-Range", "bytes 4-9/10")
	for _, tag := range []string{`W/"v1"`, `"v2"`, ""} {
		r.Header.Set("ETag", tag)
		if d.matches(r, 4) {
			t.Fatal(tag)
		}
	}
	r.Header.Set("ETag", d.etag)
	if !d.matches(r, 4) || d.matches(r, 5) || downloadRetryAfter("8") != 8*time.Second {
		t.Fatal("incorrect resume or backoff")
	}
}
