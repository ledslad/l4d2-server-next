package controller

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"l4d2-manager-next/logic"
)

// GetMapGallery runs behind Manager authentication. Only the local metadata can
// authorize a cache fill; no URL or upstream credential comes from the request.
func GetMapGallery(c *gin.Context) {
	name, err := logic.NormalizeMapVPKName(c.Query("name"))
	if err != nil {
		c.Status(http.StatusBadRequest)
		return
	}
	if c.Query("id") == "" && c.Query("kind") != "detail" && !c.Request.URL.Query().Has("index") {
		items, err := servicePublicMaps("")
		if err != nil {
			c.Status(http.StatusServiceUnavailable)
			return
		}
		for _, entry := range displayMapLibraryRows(items, false) {
			if entry.Name == name {
				serveLocalMapCover(c, entry.LocalCover, "private")
				return
			}
		}
		c.Status(http.StatusNotFound)
		return
	}
	meta := loadMapWorkshopMeta(name)
	if meta == nil || meta.WorkshopID != c.Query("id") {
		c.Status(http.StatusNotFound)
		return
	}
	id := meta.WorkshopID
	var picture *int
	if c.Query("kind") != "detail" {
		index := -1
		if v, ok := c.GetQuery("index"); ok {
			index, err = strconv.Atoi(v)
			if err != nil || index < 0 {
				c.Status(http.StatusBadRequest)
				return
			}
		}
		picture = &index
	}
	err = logic.EnsureMapGallery(c.Request.Context(), id, picture)
	if picture != nil {
		serveGalleryPicture(c, id, *picture, c.Query("size") == "thumb", "private", err)
		return
	}
	detail, ok := logic.CachedMapGallery(id)
	if !ok {
		c.Status(http.StatusBadGateway)
		return
	}
	data, err := json.Marshal(detail)
	if err != nil {
		c.Status(http.StatusInternalServerError)
		return
	}
	c.Header("Cache-Control", "private, max-age=300")
	c.Header("ETag", fmt.Sprintf(`"%x"`, sha256.Sum256(data)))
	c.Header("X-Content-Type-Options", "nosniff")
	c.Header("Content-Type", "application/json; charset=utf-8")
	http.ServeContent(c.Writer, c.Request, "", time.Time{}, bytes.NewReader(data))
}

// The caller has verified that the VPK is visible in this map library.
func serveLocalMapCover(c *gin.Context, digest, scope string) {
	data, err := logic.ReadCachedLocalMapCover(digest)
	if err != nil {
		c.Status(http.StatusNotFound)
		return
	}
	c.Header("Cache-Control", scope+", max-age=300")
	c.Header("Content-Type", "image/jpeg")
	c.Header("ETag", fmt.Sprintf(`"%s"`, digest))
	c.Header("X-Content-Type-Options", "nosniff")
	http.ServeContent(c.Writer, c.Request, "", time.Time{}, bytes.NewReader(data))
}

// The caller must first verify membership in the public library. -1 is the cover.
func serveLibraryPicture(c *gin.Context, workshopID string, index int, thumb bool) {
	serveGalleryPicture(c, workshopID, index, thumb, "public", nil)
}

func serveGalleryPicture(c *gin.Context, id string, index int, thumb bool, scope string, refreshErr error) {
	f, err := logic.OpenCachedMapGalleryPicture(id, index, thumb)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			c.Status(http.StatusInternalServerError)
		} else if refreshErr != nil && !errors.Is(refreshErr, os.ErrNotExist) {
			c.Status(http.StatusBadGateway)
		} else {
			c.Status(http.StatusNotFound)
		}
		return
	}
	defer f.Close()
	h := sha256.New()
	if _, err = io.Copy(h, f); err != nil {
		c.Status(http.StatusInternalServerError)
		return
	}
	if _, err = f.Seek(0, io.SeekStart); err != nil {
		c.Status(http.StatusInternalServerError)
		return
	}
	c.Header("Cache-Control", scope+", max-age=21600")
	c.Header("ETag", fmt.Sprintf(`"%x"`, h.Sum(nil)))
	c.Header("X-Preview-Cache", "HIT")
	c.Header("X-Content-Type-Options", "nosniff")
	http.ServeContent(c.Writer, c.Request, "", time.Time{}, f)
}
