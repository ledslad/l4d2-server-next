package controller

import (
	"encoding/json"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/gin-gonic/gin"
	"l4d2-manager-next/consts"
	"l4d2-manager-next/logic"
)

// This file is installed separately from the Manager sync policy. Absence is
// not equivalent to an explicit empty list: never expose an unconfigured view.
func ShareVisibility(c *gin.Context) {
	raw, err := os.ReadFile(filepath.Join(consts.ManagerDataPath, "share-hidden.json"))
	var patterns []string
	if err != nil || json.Unmarshal(raw, &patterns) != nil || patterns == nil {
		c.AbortWithStatus(503)
		return
	}
	for i, p := range patterns {
		p = strings.ToLower(strings.TrimSpace(p))
		if _, err := path.Match(p, "test.vpk"); err != nil || strings.ContainsAny(p, "/\\\x00") || !strings.HasSuffix(p, ".vpk") {
			c.AbortWithStatus(503)
			return
		}
		patterns[i] = p
	}
	c.Set("shareHidden", patterns)
	c.Header("Cache-Control", "no-store")
}

func shareVisible(c *gin.Context, name string) bool {
	for _, p := range c.GetStringSlice("shareHidden") {
		if match, _ := path.Match(p, strings.ToLower(name)); match {
			return false
		}
	}
	return true
}

func shareVisibleItems(c *gin.Context, items []map[string]any) []map[string]any {
	if _, ok := c.Get("shareHidden"); !ok {
		return items
	}
	visible := make([]map[string]any, 0, len(items))
	for _, item := range items {
		name, _ := item["_manager_filename"].(string)
		if !shareVisible(c, name) {
			continue
		}
		st, err := os.Lstat(filepath.Join(consts.AddonsBasePath, name))
		if err == nil && st.Mode().IsRegular() && st.Size() > 0 && st.Size() == item["size_bytes"] {
			visible = append(visible, item)
		}
	}
	return visible
}

func ShareMaps(c *gin.Context) {
	policy := logic.GetMapSyncPolicy()
	var items []map[string]any
	var err error
	if policy.Enabled {
		items, err = allowlistedPublicMaps(policy)
	} else {
		items, err = servicePublicMaps("")
	}
	if err != nil {
		c.Status(503)
		return
	}
	// Filter before grouping so references never include hidden parents or children.
	rows := displayMapLibraryRows(shareVisibleItems(c, items), true)
	for i := range rows {
		rows[i].Library.Description = ""
	}
	if policy.Revision != logic.GetMapSyncPolicy().Revision {
		c.Status(503)
		return
	}
	c.JSON(http.StatusOK, gin.H{"maps": rows, "generated_at": serviceNow(), "complete": true})
}

func ShareDetail(c *gin.Context) {
	entry, ok := libraryItem(c)
	if !ok {
		return
	}
	result := gin.H{"id": entry.ID, "campaigns": []gin.H{}}
	campaigns, err := logic.GetMapMissionDetail(entry.Name)
	if err != nil {
		result["manager_error"] = "战役章节暂时不可用"
	} else {
		list := make([]gin.H, 0, len(campaigns))
		for _, campaign := range campaigns {
			chapters := make([]gin.H, 0, len(campaign.Chapters))
			for _, ch := range campaign.Chapters {
				chapters = append(chapters, gin.H{"title": ch.Title, "code": ch.Code, "modes": ch.Modes})
			}
			list = append(list, gin.H{"title": campaign.Title, "chapters": chapters, "vpk_name": entry.Name})
		}
		result["campaigns"] = list
	}
	if d, ok := logic.CachedMapGallery(entry.WorkshopID); ok {
		// Preserve gallery indices; only filtered library edges may expose related items.
		d.RequiredItems = nil
		for _, ref := range entry.Library.Dependencies {
			d.RequiredItems = append(d.RequiredItems, logic.MapGalleryRequiredItem{ID: ref.WorkshopID, Title: ref.Title, SteamURL: ref.SteamURL})
		}
		result["workshop"] = d
	}
	c.JSON(200, result)
}

func ShareProgress(c *gin.Context) {
	code, data := publicProgressRead()
	if code != 200 {
		c.Status(code)
		return
	}
	rows := make([]gin.H, 0)
	for _, m := range data["maps"].([]gin.H) {
		if shareVisible(c, m["id"].(string)+".vpk") {
			rows = append(rows, m)
		}
	}
	c.JSON(200, gin.H{"maps": rows, "generated_at": data["generated_at"], "play_progress_available": data["play_progress_available"]})
}

func ShareStatus(c *gin.Context) {
	code, data := publicStatusRead()
	if id, _ := data["map_id"].(string); id != "" && !shareVisible(c, id+".vpk") {
		data = gin.H{"generated_at": data["generated_at"], "online": true, "players": data["players"], "max_players": data["max_players"]}
	}
	c.JSON(code, data)
}
