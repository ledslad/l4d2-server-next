package logic

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
	"l4d2-manager-next/consts"
)

const maxGalleryImageBytes = 8 << 20

var galleryImageSlots = make(chan struct{}, 3)

func galleryImageURL(raw string) string {
	u, err := url.Parse(galleryHTTPS(raw))
	if err != nil {
		return ""
	}
	if strings.EqualFold(u.Host, "accelerator.zhrradiantcos.top") {
		u, err = url.Parse(galleryHTTPS(u.Query().Get("url")))
		if err != nil {
			return ""
		}
	}
	switch strings.ToLower(u.Host) {
	case "images.steamusercontent.com", "steamuserimages-a.akamaihd.net", "shared.fastly.steamstatic.com", "shared.akamai.steamstatic.com":
		u.Fragment = ""
		return u.String()
	}
	return ""
}

func gallerySource(d MapGalleryDetail, index int) string {
	if index == -1 {
		return galleryImageURL(d.Preview)
	}
	if index < 0 || index >= len(d.Previews) {
		return ""
	}
	p := d.Previews[index]
	if p.Type != "image" {
		return ""
	}
	if src := galleryImageURL(p.URL); src != "" {
		return src
	}
	return galleryImageURL(p.Thumb)
}

func galleryImagePath(src string, thumb bool) string {
	key := fmt.Sprintf("%x", sha256.Sum256([]byte(src)))
	if thumb {
		key += ".thumb.jpg"
	}
	return filepath.Join(consts.ManagerDataPath, "map-gallery", "images", key)
}

func galleryThumbnail(data []byte) ([]byte, error) {
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > 16384 || cfg.Height > 16384 || cfg.Width*cfg.Height > 20_000_000 {
		return nil, errors.New("invalid gallery image dimensions")
	}
	switch format {
	case "jpeg", "png", "gif", "webp":
	default:
		return nil, errors.New("unsupported gallery image type")
	}
	src, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	return encodeGalleryThumbnail(src)
}

func encodeGalleryThumbnail(src image.Image) ([]byte, error) {
	size := src.Bounds().Size()
	scale := min(1.0, 512.0/float64(size.X), 288.0/float64(size.Y))
	w := max(1, int(math.Round(float64(size.X)*scale)))
	h := max(1, int(math.Round(float64(size.Y)*scale)))
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.ApproxBiLinear.Scale(dst, dst.Bounds(), src, src.Bounds(), draw.Src, nil)
	var b bytes.Buffer
	err := jpeg.Encode(&b, dst, &jpeg.Options{Quality: 82})
	return b.Bytes(), err
}

func cacheGalleryImage(ctx context.Context, src string) error {
	original, thumb := galleryImagePath(src, false), galleryImagePath(src, true)
	return galleryDo(ctx, original, func() error {
		var data []byte
		if st, err := os.Lstat(original); err == nil && st.Mode().IsRegular() && st.Size() > 0 && st.Size() <= maxGalleryImageBytes {
			if small, err := os.Lstat(thumb); err == nil && small.Mode().IsRegular() && small.Size() > 0 {
				return nil
			}
			data, err = os.ReadFile(original)
			if err != nil {
				return err
			}
		}
		select {
		case galleryImageSlots <- struct{}{}:
			defer func() { <-galleryImageSlots }()
		case <-ctx.Done():
			return ctx.Err()
		}
		var err error
		if data == nil {
			data, err = galleryFetch(ctx, src, "image/*", maxGalleryImageBytes)
			if err != nil {
				return err
			}
		}
		small, err := galleryThumbnail(data)
		if err != nil {
			return err
		}
		if err = ctx.Err(); err != nil {
			return err
		}
		if err = os.MkdirAll(filepath.Dir(original), 0700); err != nil {
			return err
		}
		if err = atomicWriteFile(original, data, 0600); err != nil {
			return err
		}
		return atomicWriteFile(thumb, small, 0600)
	})
}

// EnsureMapGallery is for the authenticated route. A nil index requests metadata only.
func EnsureMapGallery(ctx context.Context, id string, index *int) error {
	if err := RefreshMapGallery(ctx, id, false); err != nil {
		return err
	}
	if index == nil {
		return nil
	}
	r, _ := galleryCached(id)
	src := gallerySource(r.Detail, *index)
	if src == "" {
		return os.ErrNotExist
	}
	return cacheGalleryImage(ctx, src)
}

// OpenCachedMapGalleryPicture never fetches or generates data. Caller closes the file.
func OpenCachedMapGalleryPicture(id string, index int, thumb bool) (*os.File, error) {
	r, ok := galleryCached(id)
	if !ok {
		return nil, os.ErrNotExist
	}
	src := gallerySource(r.Detail, index)
	if src == "" {
		return nil, os.ErrNotExist
	}
	path := galleryImagePath(src, thumb)
	st, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() || st.Size() <= 0 || st.Size() > maxGalleryImageBytes {
		return nil, os.ErrNotExist
	}
	return os.Open(path)
}
