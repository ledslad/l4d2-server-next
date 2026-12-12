package logic

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"
	"l4d2-manager-next/consts"
)

type MapGalleryPreview struct {
	Type  string `json:"type"`
	Thumb string `json:"thumb"`
	URL   string `json:"url"`
}

type MapGalleryRequiredItem struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	SteamURL string `json:"steam_url"`
}

type MapGalleryDetail struct {
	ID            string                   `json:"id"`
	Title         string                   `json:"title"`
	Description   string                   `json:"description"`
	Preview       string                   `json:"preview"`
	Previews      []MapGalleryPreview      `json:"previews,omitempty"`
	Tags          []string                 `json:"tags,omitempty"`
	SteamURL      string                   `json:"steam_url"`
	FileSizeHuman string                   `json:"file_size_human,omitempty"`
	UpdatedAt     time.Time                `json:"updated_at,omitempty"`
	Subscriptions int64                    `json:"subscriptions,omitempty"`
	Favorited     int64                    `json:"favorited,omitempty"`
	AuthorName    string                   `json:"author_name,omitempty"`
	AuthorAvatar  string                   `json:"author_avatar,omitempty"`
	AuthorURL     string                   `json:"author_url,omitempty"`
	AppName       string                   `json:"app_name,omitempty"`
	IsCollection  bool                     `json:"is_collection"`
	ChildrenTotal int                      `json:"children_total_count,omitempty"`
	RequiredItems []MapGalleryRequiredItem `json:"required_items,omitempty"`
}

type galleryRecord struct {
	Fetched time.Time        `json:"fetched"`
	Detail  MapGalleryDetail `json:"detail"`
}

const galleryTTL = 6 * time.Hour

var (
	galleryDetails  sync.Map // absolute cache path -> immutable galleryRecord
	galleryRequests singleflight.Group
	galleryClient   = &http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
)

func galleryPath(id string) string {
	return filepath.Join(consts.ManagerDataPath, "map-gallery", id+".json")
}

func galleryCached(id string) (galleryRecord, bool) {
	if len(id) > 20 || !isValidWorkshopID(id) {
		return galleryRecord{}, false
	}
	path := galleryPath(id)
	if v, ok := galleryDetails.Load(path); ok {
		return v.(galleryRecord), true
	}
	var r galleryRecord
	data, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(data, &r) != nil || r.Detail.ID != id || r.Detail.Title == "" || r.Fetched.IsZero() || r.Fetched.After(time.Now()) {
		return galleryRecord{}, false
	}
	actual, _ := galleryDetails.LoadOrStore(path, r)
	return actual.(galleryRecord), true
}

// CachedMapGallery never starts an HTTP request, even when the entry is stale.
func CachedMapGallery(id string) (MapGalleryDetail, bool) {
	r, ok := galleryCached(id)
	d := r.Detail
	d.Tags = slices.Clone(d.Tags)
	d.Previews = slices.Clone(d.Previews)
	d.RequiredItems = slices.Clone(d.RequiredItems)
	return d, ok
}

func galleryFetch(ctx context.Context, target, accept string, limit int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", accept)
	resp, err := galleryClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("workshop gallery: HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, errors.New("workshop gallery response too large")
	}
	return data, nil
}

func galleryHTTPS(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil {
		return ""
	}
	return u.String()
}

func fetchGalleryDetail(ctx context.Context, id string) (MapGalleryDetail, error) {
	select {
	case workshopDependencySlots <- struct{}{}:
		defer func() { <-workshopDependencySlots }()
	case <-ctx.Done():
		return MapGalleryDetail{}, ctx.Err()
	}
	data, err := galleryFetch(ctx, workshopDependencyEndpoint+"?id="+id, "application/json", 4<<20)
	if err != nil {
		return MapGalleryDetail{}, err
	}
	var payload struct {
		MapGalleryDetail
		Tags []struct {
			Tag string `json:"tag"`
		} `json:"tags"`
		TimeUpdated int64 `json:"time_updated"`
	}
	if err = json.Unmarshal(data, &payload); err != nil {
		return MapGalleryDetail{}, err
	}
	d := payload.MapGalleryDetail
	d.Title = strings.TrimSpace(d.Title)
	if d.ID != id || d.Title == "" || len(d.Previews) > 100 {
		return MapGalleryDetail{}, errors.New("invalid workshop gallery detail")
	}
	const steam = "https://steamcommunity.com/sharedfiles/filedetails/?id="
	d.SteamURL = steam + id
	d.Preview = galleryImageURL(d.Preview)
	d.AuthorURL = galleryHTTPS(d.AuthorURL)
	d.AuthorAvatar = galleryHTTPS(d.AuthorAvatar)
	if payload.TimeUpdated > 0 {
		d.UpdatedAt = time.Unix(payload.TimeUpdated, 0).UTC()
	}
	for i := range d.Previews {
		p := &d.Previews[i]
		p.URL = galleryHTTPS(p.URL)
		p.Thumb = galleryHTTPS(p.Thumb)
	}
	for _, item := range payload.Tags {
		if tag := strings.TrimSpace(item.Tag); tag != "" {
			d.Tags = append(d.Tags, tag)
		}
	}
	seen := map[string]bool{id: true}
	d.RequiredItems = d.RequiredItems[:0]
	for _, item := range payload.RequiredItems {
		item.ID = strings.TrimSpace(item.ID)
		if len(item.ID) > 20 || !isValidWorkshopID(item.ID) || seen[item.ID] {
			continue
		}
		seen[item.ID] = true
		item.Title = strings.TrimSpace(item.Title)
		item.SteamURL = steam + item.ID
		d.RequiredItems = append(d.RequiredItems, item)
	}
	return d, nil
}

func gallerySave(d MapGalleryDetail) error {
	r := galleryRecord{Fetched: time.Now().UTC(), Detail: d}
	data, err := json.Marshal(r)
	if err != nil {
		return err
	}
	path := galleryPath(d.ID)
	if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	// An omitted required_items field must not erase a verified dependency list.
	if !d.IsCollection && d.RequiredItems != nil {
		ids := make([]string, len(d.RequiredItems))
		for i, item := range d.RequiredItems {
			ids[i] = item.ID
		}
		if err = saveDependencyRecord(dependencyRecord{ID: d.ID, Required: ids, Verified: r.Fetched}); err != nil {
			return err
		}
		workshopDependencyCache.Store(d.ID, cachedWorkshopDependencies{ids: ids, expires: r.Fetched.Add(galleryTTL)})
	}
	if err = atomicWriteFile(path, data, 0600); err != nil {
		return err
	}
	galleryDetails.Store(path, r)
	return nil
}

// Gallery metadata and each distinct image have independent in-flight keys.
func galleryDo(ctx context.Context, key string, fn func() error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	result := galleryRequests.DoChan(key, func() (any, error) { return nil, fn() })
	select {
	case <-ctx.Done():
		return ctx.Err()
	case r := <-result:
		return r.Err
	}
}

// RefreshMapGallery only refreshes metadata and verified dependency records.
func RefreshMapGallery(ctx context.Context, id string, force bool) error {
	if len(id) > 20 || !isValidWorkshopID(id) {
		return errors.New("invalid workshop ID")
	}
	if !force {
		if r, ok := galleryCached(id); ok && time.Since(r.Fetched) < galleryTTL {
			return ctx.Err()
		}
	}
	return galleryDo(ctx, galleryPath(id), func() error {
		d, err := fetchGalleryDetail(ctx, id)
		if err != nil {
			return err
		}
		if err = ctx.Err(); err != nil {
			return err
		}
		return gallerySave(d)
	})
}

// WarmMapGallery consumes cached metadata only. A bad screenshot does not stop the album.
func WarmMapGallery(ctx context.Context, id string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	r, ok := galleryCached(id)
	if !ok {
		return os.ErrNotExist
	}
	var firstErr error
	seen := make(map[string]bool)
	for index := -1; index < len(r.Detail.Previews); index++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		src := gallerySource(r.Detail, index)
		if src == "" || seen[src] {
			continue
		}
		seen[src] = true
		if err := cacheGalleryImage(ctx, src); err != nil && firstErr == nil {
			firstErr = fmt.Errorf("gallery picture %d: %w", index, err)
		}
	}
	return firstErr
}
