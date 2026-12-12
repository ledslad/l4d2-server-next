package controller

import (
	"bytes"
	"encoding/json"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/gin-gonic/gin"
	"l4d2-manager-next/consts"
	"l4d2-manager-next/logic"
)

type galleryHTTPStub func(*http.Request) (*http.Response, error)

func (f galleryHTTPStub) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestMapGalleryHTTP(t *testing.T) {
	oldDir, oldAddons, oldTransport := consts.ManagerDataPath, consts.AddonsBasePath, http.DefaultTransport
	consts.ManagerDataPath, consts.AddonsBasePath = t.TempDir(), t.TempDir()
	t.Cleanup(func() {
		consts.ManagerDataPath, consts.AddonsBasePath, http.DefaultTransport = oldDir, oldAddons, oldTransport
	})
	const id = "12345678"
	if err := logic.SaveWorkshopMetaForVPK(filepath.Join(consts.AddonsBasePath, "Map.vpk"), logic.WorkshopMeta{WorkshopID: id}); err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	var img bytes.Buffer
	if err := png.Encode(&img, image.NewRGBA(image.Rect(0, 0, 40, 20))); err != nil {
		t.Fatal(err)
	}
	http.DefaultTransport = galleryHTTPStub(func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		if r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" {
			t.Error("forwarded Manager credentials")
		}
		var data []byte
		switch r.URL.String() {
		case "https://zhrradiant.com/wp-json/l4d2-workshop/v1/detail?id=" + id:
			data = []byte(`{"id":"12345678","title":"Map","preview":"https://images.steamusercontent.com/cover","previews":[{"type":"image","url":"https://images.steamusercontent.com/screenshot"}]}`)
		case "https://images.steamusercontent.com/cover", "https://images.steamusercontent.com/screenshot":
			data = img.Bytes()
		default:
			t.Errorf("unexpected gallery URL %v", r.URL)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(data))}, nil
	})
	get := func(q, tag string, handler gin.HandlerFunc, want int) *httptest.ResponseRecorder {
		t.Helper()
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest("GET", "/maps/gallery?"+q, nil)
		c.Request.Header.Set("Authorization", "Bearer test")
		c.Request.Header.Set("Cookie", "test=x")
		if tag != "" {
			c.Request.Header.Set("If-None-Match", tag)
		}
		handler(c)
		c.Writer.WriteHeaderNow()
		if w.Code != want {
			t.Fatalf("query %s: got %d, want %d", q, w.Code, want)
		}
		return w
	}
	public := func(c *gin.Context) { serveLibraryPicture(c, id, 0, true) }
	const base = "name=Map.vpk&id=" + id
	get("name=../Map.vpk&id="+id, "", GetMapGallery, 400)
	get("name=Map.vpk&id=999999", "", GetMapGallery, 404)
	get(base+"&index=-1", "", GetMapGallery, 400)
	get("", "", public, 404)
	if calls.Load() != 0 {
		t.Fatal("invalid or anonymous requests caused a fetch")
	}
	detail := get(base+"&kind=detail", "", GetMapGallery, 200)
	var d logic.MapGalleryDetail
	if json.Unmarshal(detail.Body.Bytes(), &d) != nil || d.ID != id || len(d.Previews) != 1 {
		t.Fatal(detail.Body.String())
	}
	get(base+"&kind=detail", detail.Header().Get("ETag"), GetMapGallery, 304)
	get("", "", public, 404)
	if calls.Load() != 1 {
		t.Fatal("public cache miss triggered image download")
	}
	cover := get(base, "", GetMapGallery, 200)
	if !bytes.Equal(cover.Body.Bytes(), img.Bytes()) || !strings.HasPrefix(cover.Header().Get("Cache-Control"), "private") {
		t.Fatal("invalid original or cache scope")
	}
	get("", "", func(c *gin.Context) { serveLibraryPicture(c, id, -1, false) }, 200)
	get(base+"&index=1", "", GetMapGallery, 404)
	thumb := get(base+"&size=thumb&index=0&url=ignore", "", GetMapGallery, 200)
	if thumb.Header().Get("Content-Type") != "image/jpeg" || thumb.Header().Get("ETag") == cover.Header().Get("ETag") {
		t.Fatal("invalid thumbnail")
	}
	pub := get("", "", public, 200)
	if !bytes.Equal(pub.Body.Bytes(), thumb.Body.Bytes()) || !strings.HasPrefix(pub.Header().Get("Cache-Control"), "public") {
		t.Fatal("public image differs")
	}
	if w := get("", thumb.Header().Get("ETag"), public, 304); w.Body.Len() != 0 || calls.Load() != 3 {
		t.Fatal("unexpected 304 body or upstream request")
	}
}
