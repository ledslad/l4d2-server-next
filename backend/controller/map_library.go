package controller

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"l4d2-manager-next/logic"
)

func mapLibraryRows(items []map[string]any, manager bool) []logic.LibraryEntry {
	rows := make([]logic.LibraryEntry, len(items))
	for i, item := range items {
		r := &rows[i]
		r.Name, _ = item["_manager_filename"].(string)
		r.ID, _ = item["id"].(string)
		r.WorkshopID, _ = item["workshop_id"].(string)
		r.Size, _ = item["size_bytes"].(int64)
		r.Library.Title, _ = item["workshop_title"].(string)
		if r.Library.Title == "" {
			r.Library.Title, _ = item["title"].(string)
		}
		r.Library.Campaigns, _ = item["campaigns"].([]string)
		r.Library.Chapters, _ = item["chapter_count"].(int)
	}
	logic.PopulateLibrary(rows, manager)
	return rows
}

func displayMapLibraryRows(items []map[string]any, manager bool) []logic.LibraryEntry {
	rows := mapLibraryRows(items, manager)
	logic.GroupLocalMapLibrary(rows)
	return rows
}

func ManagerMapLibrary(c *gin.Context) {
	items, err := servicePublicMaps("")
	if err != nil {
		FailWithError(c, http.StatusServiceUnavailable, "读取地图清单失败")
		return
	}
	c.Header("Cache-Control", "private, no-store")
	c.JSON(http.StatusOK, gin.H{"maps": displayMapLibraryRows(items, true)})
}

func libraryItem(c *gin.Context) (logic.LibraryEntry, bool) {
	policy := logic.GetMapSyncPolicy()
	var items []map[string]any
	var err error
	if policy.Enabled {
		items, err = allowlistedPublicMaps(policy)
	} else {
		items, err = servicePublicMaps("")
	}
	if err != nil {
		c.Status(http.StatusServiceUnavailable)
		return logic.LibraryEntry{}, false
	}
	rows := displayMapLibraryRows(shareVisibleItems(c, items), false)
	if policy.Revision != logic.GetMapSyncPolicy().Revision {
		c.Status(http.StatusServiceUnavailable)
		return logic.LibraryEntry{}, false
	}
	for _, row := range rows {
		if row.ID == c.Param("id") && row.Size > 0 {
			return row, true
		}
	}
	c.Status(http.StatusNotFound)
	return logic.LibraryEntry{}, false
}

func PublicMapDetail(c *gin.Context) {
	entry, ok := libraryItem(c)
	if !ok {
		return
	}
	detail, _ := logic.CachedMapGallery(entry.WorkshopID)
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, gin.H{"id": entry.ID, "library": entry.Library, "description": detail.Description, "tags": detail.Tags, "preview_count": len(detail.Previews)})
}

func PublicMapPicture(c *gin.Context) {
	index := -1
	if v, ok := c.GetQuery("index"); ok {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			c.Status(http.StatusBadRequest)
			return
		}
		index = n
	}
	// A picture needs the reviewed identity of just one file, not the full graph.
	names, err := serviceInstalledNames()
	if err != nil {
		c.Status(http.StatusServiceUnavailable)
		return
	}
	policy := logic.GetMapSyncPolicy()
	for _, name := range names {
		if strings.TrimSuffix(name, filepath.Ext(name)) != c.Param("id") || !shareVisible(c, name) {
			continue
		}
		candidate, _, err := mapSyncCandidateFor(name)
		if err != nil && !os.IsNotExist(err) {
			c.Status(http.StatusServiceUnavailable)
			return
		}
		if candidate.EntryID == "" || (policy.Enabled && policy.Entries[name] != candidate.EntryID) {
			break
		}
		if candidate.WorkshopID == "" {
			if index != -1 {
				break
			}
			if entry, ok := libraryItem(c); ok {
				serveLocalMapCover(c, entry.LocalCover, "public")
			}
			return
		}
		serveLibraryPicture(c, candidate.WorkshopID, index, strings.HasSuffix(c.FullPath(), "/thumbnail"))
		return
	}
	c.Status(http.StatusNotFound)
}

func RefreshMapLibrary(c *gin.Context) {
	if c.GetString("role") != "admin" {
		FailWithError(c, http.StatusForbidden, "需要管理员权限")
		return
	}
	var req struct {
		Name string `json:"name"`
		ID   string `json:"workshop_id"`
	}
	if c.ShouldBindJSON(&req) != nil || req.ID == "" || req.Name == "" {
		FailWithError(c, http.StatusBadRequest, "缺少地图身份")
		return
	}
	items, err := servicePublicMaps("")
	if err != nil {
		FailWithError(c, http.StatusServiceUnavailable, "读取地图清单失败")
		return
	}
	count := 0
	for _, r := range items {
		id, _ := r["workshop_id"].(string)
		if id == req.ID {
			if r["_manager_filename"] != req.Name {
				FailWithError(c, http.StatusConflict, "地图文件名不匹配或工坊编号不唯一")
				return
			}
			count++
		}
	}
	if count != 1 {
		FailWithError(c, http.StatusConflict, "地图身份已变化，请刷新")
		return
	}
	defer LogOp(c, fmt.Sprintf("刷新工坊地图 %s", req.ID))()
	if err := logic.RefreshMapGallery(c.Request.Context(), req.ID, true); err != nil {
		FailWithError(c, http.StatusBadGateway, "刷新失败，保留原有缓存")
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}
