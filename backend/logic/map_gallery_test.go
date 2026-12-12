package logic

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/url"
	"os"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"l4d2-manager-next/consts"
)

type galleryTestTransport func(*http.Request) (*http.Response, error)

func (f galleryTestTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func setupGalleryTest(t *testing.T, fn func(*http.Request) []byte) {
	t.Helper()
	oldDir, oldClient := consts.ManagerDataPath, galleryClient
	consts.ManagerDataPath = t.TempDir()
	galleryClient = &http.Client{Transport: galleryTestTransport(func(r *http.Request) (*http.Response, error) {
		data := fn(r)
		return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(data))}, nil
	})}
	t.Cleanup(func() {
		galleryDetails.Delete(galleryPath("123456"))
		workshopDependencyCache.Delete("123456")
		consts.ManagerDataPath, galleryClient = oldDir, oldClient
	})
}

func TestMapGalleryMetadataThenWarm(t *testing.T) {
	var metadata, pictures atomic.Int32
	var original bytes.Buffer
	if err := png.Encode(&original, image.NewRGBA(image.Rect(0, 0, 1024, 576))); err != nil {
		t.Fatal(err)
	}
	setupGalleryTest(t, func(r *http.Request) []byte {
		if r.URL.String() == workshopDependencyEndpoint+"?id=123456" {
			metadata.Add(1)
			return []byte(`{"id":"123456","title":" Map ","description":"desc","author_name":"Author","time_updated":123,"subscriptions":12345678901,"tags":[{"tag":" Campaign "}],"preview":"https://images.steamusercontent.com/cover","previews":[{"type":"video","url":"https://example.test/ignore"},{"type":"image","url":"https://accelerator.zhrradiantcos.top/?url=https%3A%2F%2Fimages.steamusercontent.com%2Fpart"},{"type":"image","url":"https://images.steamusercontent.com/cover"}],"required_items":[{"id":"654321","title":"Pack"},{"id":"654321"},{"id":"123456"},{"id":"bad"}]}`)
		}
		if r.URL.Host != "images.steamusercontent.com" {
			t.Errorf("untrusted fetch %s", r.URL)
		}
		pictures.Add(1)
		return original.Bytes()
	})
	ctx := t.Context()
	const id = "123456"
	if _, ok := CachedMapGallery(id); ok || !errors.Is(WarmMapGallery(ctx, id), os.ErrNotExist) {
		t.Fatal("cold read started a fetch")
	}
	for range 2 {
		if err := RefreshMapGallery(ctx, id, false); err != nil {
			t.Fatal(err)
		}
	}
	if metadata.Load() != 1 || pictures.Load() != 0 {
		t.Fatal("metadata phase queried images or bypassed TTL")
	}
	galleryDetails.Delete(galleryPath(id))
	d, ok := CachedMapGallery(id)
	if !ok || d.Title != "Map" || d.AuthorName != "Author" || d.UpdatedAt.Unix() != 123 || d.Subscriptions != 12345678901 || !slices.Equal(d.Tags, []string{"Campaign"}) || len(d.RequiredItems) != 1 || d.RequiredItems[0].ID != "654321" {
		t.Fatalf("cached detail %+v", d)
	}
	d.RequiredItems[0].ID = "changed"
	again, _ := CachedMapGallery(id)
	if again.RequiredItems[0].ID != "654321" {
		t.Fatal("mutable detail")
	}
	deps, ok := loadDependencyRecord(id)
	mem, loaded := workshopDependencyCache.Load(id)
	if !ok || !loaded || !slices.Equal(deps.ids, []string{"654321"}) || !slices.Equal(mem.(cachedWorkshopDependencies).ids, deps.ids) {
		t.Fatal("dependency caches not populated")
	}
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if err := WarmMapGallery(ctx, id); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if metadata.Load() != 1 || pictures.Load() != 2 {
		t.Fatalf("fetch counts: %d / %d", metadata.Load(), pictures.Load())
	}
	for _, i := range []int{-1, 1, 2} {
		for _, thumb := range []bool{false, true} {
			f, err := OpenCachedMapGalleryPicture(id, i, thumb)
			if err != nil {
				t.Fatal(err)
			}
			cfg, format, err := image.DecodeConfig(f)
			f.Close()
			if err != nil || thumb && (format != "jpeg" || cfg.Width != 512 || cfg.Height != 288) || !thumb && (format != "png" || cfg.Width != 1024) {
				t.Fatalf("unexpected image %s %+v %v", format, cfg, err)
			}
		}
	}
	if err := RefreshMapGallery(ctx, id, true); err != nil || metadata.Load() != 2 || pictures.Load() != 2 {
		t.Fatalf("force: %v", err)
	}
}

func TestMapGalleryInvalidRefreshAndMissingDependencies(t *testing.T) {
	response := `{"id":"123456","title":"valid","required_items":[{"id":"654321"}]}`
	setupGalleryTest(t, func(*http.Request) []byte { return []byte(response) })
	refresh := func() error { return RefreshMapGallery(t.Context(), "123456", true) }
	if err := refresh(); err != nil {
		t.Fatal(err)
	}
	response = `{"id":"123456","title":"updated"}`
	if err := refresh(); err != nil {
		t.Fatal(err)
	}
	response = `{"id":"999999","title":"wrong"}`
	if err := refresh(); err == nil {
		t.Fatal("wrong ID accepted")
	}
	d, ok := CachedMapGallery("123456")
	deps, found := loadDependencyRecord("123456")
	if !ok || d.Title != "updated" || !found || len(deps.ids) != 1 {
		t.Fatal("lost verified record")
	}
	response = `{"id":"123456","title":"updated","required_items":[]}`
	if err := refresh(); err != nil {
		t.Fatal(err)
	}
	if deps, ok = loadDependencyRecord("123456"); !ok || len(deps.ids) != 0 {
		t.Fatal("explicit empty list not persisted")
	}
}

func TestMapGalleryImageLimits(t *testing.T) {
	var active, peak atomic.Int32
	setupGalleryTest(t, func(*http.Request) []byte {
		n := active.Add(1)
		defer active.Add(-1)
		for old := peak.Load(); n > old; old = peak.Load() {
			if peak.CompareAndSwap(old, n) {
				break
			}
		}
		time.Sleep(5 * time.Millisecond)
		return []byte("not an image")
	})
	withUser := url.URL{Scheme: "https", User: url.User("foo"), Host: "images.steamusercontent.com", Path: "/a"}
	for _, src := range []string{"http://images.steamusercontent.com/a", "https://images.steamusercontent.com:9999/x", "https://images.steamusercontent.com.evil.test/", "https://accelerator.zhrradiantcos.top/?url=https://localhost/", withUser.String()} {
		if galleryImageURL(src) != "" {
			t.Errorf("accepted %s", src)
		}
	}
	var wg sync.WaitGroup
	for i := range 10 {
		wg.Go(func() {
			src := fmt.Sprintf("https://images.steamusercontent.com/%d", i)
			if err := cacheGalleryImage(t.Context(), src); err == nil {
				t.Error("invalid image accepted")
			}
		})
	}
	wg.Wait()
	if peak.Load() == 0 || peak.Load() > int32(cap(galleryImageSlots)) {
		t.Fatalf("peak downloads %d", peak.Load())
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if !errors.Is(RefreshMapGallery(ctx, "123456", true), context.Canceled) {
		t.Fatal("cancellation ignored")
	}
}
