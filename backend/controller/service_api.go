package controller

// Compatibility API for the former l4d2-service. The public paths and JSON
// shapes stay stable so LytVPK/AstrBot clients can switch from the standalone
// Python process to Next without changing their workflows.

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"l4d2-manager-next/consts"
	"l4d2-manager-next/db"
	"l4d2-manager-next/logic"
	"l4d2-manager-next/model"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

type serviceTaskPayload struct {
	ID        string  `json:"id"`
	Type      string  `json:"type"`
	Status    string  `json:"status"`
	Progress  float64 `json:"progress"`
	Message   string  `json:"message"`
	Input     any     `json:"input"`
	Result    any     `json:"result"`
	CreatedAt string  `json:"created_at"`
	UpdatedAt string  `json:"updated_at"`
}

func serviceJSONDecode(raw string) any {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	var value any
	if json.Unmarshal([]byte(raw), &value) != nil {
		return nil
	}
	return value
}

func serviceTaskOutput(row model.ServiceTask) serviceTaskPayload {
	return serviceTaskPayload{
		ID: row.ID, Type: row.Type, Status: row.Status, Progress: row.Progress,
		Message: row.Message, Input: serviceJSONDecode(row.InputJSON), Result: serviceJSONDecode(row.ResultJSON),
		CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt,
	}
}

func serviceNow() string { return time.Now().UTC().Format(time.RFC3339) }

func serviceCreateTask(taskType string, input any) (model.ServiceTask, error) {
	if db.ServiceDB == nil {
		return model.ServiceTask{}, errors.New("service database is unavailable")
	}
	raw, err := json.Marshal(input)
	if err != nil {
		return model.ServiceTask{}, err
	}
	now := serviceNow()
	row := model.ServiceTask{
		ID: uuid.NewString(), Type: taskType, Status: "pending", Progress: 0,
		Message: "", InputJSON: string(raw), CreatedAt: now, UpdatedAt: now,
	}
	if err := db.ServiceDB.Create(&row).Error; err != nil {
		return model.ServiceTask{}, err
	}
	return row, nil
}

func serviceUpdateTask(id string, status string, progress float64, message string, result any) error {
	if db.ServiceDB == nil {
		return errors.New("service database is unavailable")
	}
	updates := map[string]any{"status": status, "progress": progress, "message": message, "updated_at": serviceNow()}
	if result != nil {
		raw, err := json.Marshal(result)
		if err != nil {
			return err
		}
		updates["result_json"] = string(raw)
	}
	return db.ServiceDB.Model(&model.ServiceTask{}).Where("id = ?", id).Updates(updates).Error
}

func serviceGetTask(id string) (serviceTaskPayload, bool, error) {
	if db.ServiceDB == nil {
		return serviceTaskPayload{}, false, errors.New("service database is unavailable")
	}
	var row model.ServiceTask
	if err := db.ServiceDB.Where("id = ?", id).First(&row).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return serviceTaskPayload{}, false, nil
		}
		return serviceTaskPayload{}, false, err
	}
	return serviceTaskOutput(row), true, nil
}

func serviceListTasks(limit int) ([]serviceTaskPayload, error) {
	if db.ServiceDB == nil {
		return nil, errors.New("service database is unavailable")
	}
	if limit < 1 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	var rows []model.ServiceTask
	if err := db.ServiceDB.Order("created_at DESC").Limit(limit).Find(&rows).Error; err != nil {
		return nil, err
	}
	result := make([]serviceTaskPayload, 0, len(rows))
	for _, row := range rows {
		result = append(result, serviceTaskOutput(row))
	}
	return result, nil
}

func serviceInstalledNames() ([]string, error) {
	return readServiceMapNames(true)
}

func readServiceMapNames(foldCase bool) ([]string, error) {
	raw, err := os.ReadFile(consts.MapListFilePath)
	if err != nil {
		return nil, err
	}
	result := make([]string, 0)
	seen := make(map[string]struct{})
	for _, line := range strings.Split(string(raw), "\n") {
		name, err := logic.NormalizeMapVPKName(strings.TrimSpace(line))
		if err != nil {
			continue
		}
		key := name
		if foldCase {
			key = strings.ToLower(name)
		}
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		result = append(result, name)
	}
	return result, nil
}

func serviceWorkshopIDs(info logic.MapSummary) []string {
	ids := make([]string, 0, 1)
	if info.Workshop != nil && info.Workshop.WorkshopID != "" {
		ids = append(ids, info.Workshop.WorkshopID)
	}
	return ids
}

func serviceMapInfo(filename string) map[string]any {
	mapID := strings.TrimSuffix(filename, filepath.Ext(filename))
	summary := logic.GetMapSummaries([]string{filename})[filename]
	ids := serviceWorkshopIDs(summary)
	if registryIDs, err := logic.ServiceWorkshopIDsForMap(mapID, "installed"); err == nil {
		for _, id := range registryIDs {
			found := false
			for _, existing := range ids {
				if existing == id {
					found = true
					break
				}
			}
			if !found {
				ids = append(ids, id)
			}
		}
	}
	var size int64
	if info, err := os.Stat(filepath.Join(consts.AddonsBasePath, filename)); err == nil && !info.IsDir() {
		size = info.Size()
	}
	title := summary.Title
	if title == "" {
		title = mapID
	}
	var workshopTitle string
	if summary.Workshop != nil {
		workshopTitle = strings.TrimSpace(summary.Workshop.Title)
	}
	return map[string]any{
		"id": mapID, "workshop_id": firstString(ids), "workshop_ids": ids,
		"workshop_title": workshopTitle,
		"title":          title, "campaigns": summary.Campaigns, "chapter_count": summary.ChapterCount,
		"size": formatFileSize(size), "size_bytes": size, "error": summary.Error,
		"_manager_filename": filename,
	}
}

func firstString(values []string) any {
	if len(values) == 0 {
		return nil
	}
	return values[0]
}

func serviceMapMatches(info map[string]any, query string) bool {
	needle := strings.ToLower(strings.TrimSpace(query))
	if needle == "" {
		return true
	}
	// A numeric Workshop query is an exact primary association. Secondary
	// related IDs must not select and delete an unrelated installed VPK.
	if allServiceDigits(strings.TrimSpace(query)) {
		return strings.TrimSpace(fmt.Sprint(info["workshop_id"])) == strings.TrimSpace(query)
	}
	values := []string{fmt.Sprint(info["id"]), fmt.Sprint(info["title"]), fmt.Sprint(info["_manager_filename"])}
	if campaigns, ok := info["campaigns"].([]string); ok {
		values = append(values, campaigns...)
	}
	if ids, ok := info["workshop_ids"].([]string); ok {
		values = append(values, ids...)
	}
	for _, value := range values {
		if strings.Contains(strings.ToLower(value), needle) {
			return true
		}
	}
	return false
}

func servicePublicMaps(query string) ([]map[string]any, error) {
	names, err := serviceInstalledNames()
	if err != nil {
		return nil, err
	}
	result := make([]map[string]any, 0, len(names))
	for _, name := range names {
		info := serviceMapInfo(name)
		if query == "" || serviceMapMatches(info, query) {
			result = append(result, info)
		}
	}
	return result, nil
}

type serviceDeletedFile struct {
	Data    map[string]any
	ModTime time.Time
}

func serviceDeletedRecords(query string, limit int) ([]map[string]any, error) {
	return readServiceDeletedRecords(query, limit, false)
}

func readServiceDeletedRecords(query string, limit int, includeLibrary bool) ([]map[string]any, error) {
	dir := filepath.Join(consts.AddonsBasePath, "deleted-vpk-meta")
	entries, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return []map[string]any{}, nil
	}
	if err != nil {
		return nil, err
	}
	files := make([]serviceDeletedFile, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(strings.ToLower(entry.Name()), ".json") {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		data, readErr := os.ReadFile(path)
		if readErr != nil {
			continue
		}
		var record map[string]any
		if json.Unmarshal(data, &record) != nil {
			continue
		}
		stat, statErr := entry.Info()
		if statErr != nil {
			continue
		}
		files = append(files, serviceDeletedFile{Data: record, ModTime: stat.ModTime()})
	}
	sort.Slice(files, func(i, j int) bool { return files[i].ModTime.After(files[j].ModTime) })
	result := make([]map[string]any, 0, len(files))
	needle := strings.ToLower(strings.TrimSpace(query))
	for _, file := range files {
		record := file.Data
		values := []string{fmt.Sprint(record["id"]), fmt.Sprint(record["query"]), fmt.Sprint(record["filename"]), fmt.Sprint(record["workshop_id"])}
		for _, key := range []string{"titles", "maps", "workshop_ids"} {
			if list, ok := record[key].([]any); ok {
				for _, item := range list {
					values = append(values, fmt.Sprint(item))
				}
			}
		}
		if needle != "" {
			matched := false
			for _, value := range values {
				if strings.Contains(strings.ToLower(value), needle) {
					matched = true
					break
				}
			}
			if !matched {
				continue
			}
		}
		workshopID, _ := record["workshop_id"].(string)
		public := map[string]any{
			"id": record["id"], "workshop_id": workshopID, "workshop_ids": record["workshop_ids"],
			"removed_at": record["removed_at"], "query": record["query"], "size": record["size"],
			"titles": record["titles"], "maps": record["maps"], "status": record["status"],
		}
		if public["status"] == nil {
			public["status"] = "removed"
		}
		if includeLibrary && record["library"] != nil {
			public["library"] = record["library"]
		}
		for _, key := range []string{"error", "remove_error", "verification_error", "matched_by"} {
			if value, ok := record[key]; ok && value != "" && value != nil {
				public[key] = value
			}
		}
		result = append(result, public)
		if limit > 0 && len(result) >= limit {
			break
		}
	}
	return result, nil
}

func serviceSnapshotID(value any) string {
	raw, _ := json.Marshal(value)
	hash := sha256.Sum256(raw)
	return hex.EncodeToString(hash[:])
}

func serviceDeletedManifestItem(record map[string]any) map[string]any {
	workshopID, _ := record["workshop_id"].(string)
	workshopIDs, _ := record["workshop_ids"].([]any)
	return map[string]any{
		"id": record["id"], "workshop_id": workshopID, "workshop_ids": workshopIDs,
		"removed_at": record["removed_at"], "status": record["status"],
		"has_errors": record["error"] != nil || record["remove_error"] != nil || record["verification_error"] != nil,
	}
}

// servicePublicMapItem is the stable, path-free representation used by both
// anonymous manifest endpoints. Keep internal manager filenames out of the
// snapshot so the same content hash is reproducible across pagination calls.
func servicePublicMapItem(info map[string]any) map[string]any {
	// Match the manager's per-file title without changing the bot's campaign title.
	title, _ := info["workshop_title"].(string)
	if title == "" {
		title, _ = info["title"].(string)
	}
	ids := []string{}
	if raw, ok := info["workshop_ids"].([]string); ok {
		ids = append(ids, raw...)
	}
	return map[string]any{
		"id":           info["id"],
		"title":        title,
		"workshop_id":  info["workshop_id"],
		"workshop_ids": ids,
		"size_bytes":   info["size_bytes"],
	}
}

func servicePublicSnapshot(policy logic.MapSyncPolicy, protection logic.MapSyncProtection) (map[string]any, error) {
	var maps []map[string]any
	var err error
	if policy.Enabled {
		maps, err = allowlistedPublicMaps(policy)
	} else {
		maps, err = servicePublicMaps("")
	}
	if err != nil {
		return nil, err
	}
	publicDeleted := []map[string]any{}
	var deletedInputs []map[string]any
	if !policy.Enabled {
		deleted, err := readServiceDeletedRecords("", 10001, true)
		if err != nil {
			return nil, err
		}
		if len(deleted) > 10000 {
			return nil, errors.New("deletion history exceeds supported snapshot size")
		}
		deletedInputs = deleted
		for _, item := range deleted {
			publicDeleted = append(publicDeleted, serviceDeletedManifestItem(item))
		}
	}
	publicMaps := make([]map[string]any, 0, len(maps))
	for _, item := range maps {
		row := servicePublicMapItem(item)
		// Keep the historical campaign title (including numeric resource titles)
		// in the signed legacy manifest. Per-file names belong to library v1.
		row["title"] = item["title"]
		publicMaps = append(publicMaps, row)
	}
	content := map[string]any{"maps": publicMaps, "deleted": publicDeleted, "allowlist_enabled": policy.Enabled}
	if len(protection.Rules) > 0 {
		content["protection_rules"] = protection.Rules
	}
	if policy.Enabled {
		content["allowlist_revision"] = policy.Revision
	}
	return map[string]any{
		"snapshot_id":            serviceSnapshotID(content),
		"generated_at":           serviceNow(),
		"complete":               true,
		"maps":                   publicMaps,
		"library_inputs":         maps,
		"deleted":                publicDeleted,
		"deleted_library_inputs": deletedInputs,
		"allowlist_enabled":      policy.Enabled,
		"protection_rules":       protection.Rules,
	}, nil
}

func ServiceHealth(c *gin.Context) { c.JSON(http.StatusOK, gin.H{"ok": true}) }

// Only grouped, read-only searches can expand a part into its campaigns.
// Keep the matched rows too: a part can contain a separate playable campaign.
func serviceGroupedMatches(items []map[string]any, groups map[string]logic.CampaignGroup, query string) []map[string]any {
	query = strings.TrimSpace(query)
	if query == "" {
		return items
	}
	matches := make(map[string]bool)
	for _, item := range items {
		if serviceMapMatches(item, query) || item["id"] == query {
			matches[fmt.Sprint(item["_manager_filename"])] = true
		}
	}
	result := make([]map[string]any, 0, len(matches))
	for _, item := range items {
		name := fmt.Sprint(item["_manager_filename"])
		if matches[name] {
			result = append(result, item)
			continue
		}
		for _, part := range groups[name].Parts {
			if matches[part.Name] {
				result = append(result, item)
				break
			}
		}
	}
	return result
}

func ServiceListMaps(c *gin.Context) {
	grouped := c.Query("groups") == "1"
	query := c.Query("q")
	if grouped {
		query = ""
	}
	items, err := servicePublicMaps(query)
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"detail": err.Error()})
		return
	}
	if grouped {
		groups, groupErr := logic.ReadCampaignGroups(c.Request.Context())
		items = serviceGroupedMatches(items, groups, c.Query("q"))
		queue, queueErr := getMapQueueSnapshot()
		queued := map[string]bool{}
		if queueErr == nil && queue.Enabled {
			for _, entry := range queue.Pending {
				queued[strings.ToLower(entry.Map)] = true
			}
			if queue.Active != nil {
				queued[strings.ToLower(queue.Active.Map)] = true
			}
		}
		for _, item := range items {
			name := fmt.Sprint(item["_manager_filename"])
			item["group_available"] = groupErr == nil
			if g, ok := groups[name]; ok {
				ids, _ := item["workshop_ids"].([]string)
				if blocked, e := logic.ServiceDeleteWhitelistContains(ids); e != nil || blocked != "" {
					g.Keep = "删除保护或保护状态未知"
				}
				if g.Keep == "" && (queueErr != nil || (queue.Enabled && !queue.Supported)) {
					g.Keep = "队列状态未知"
				}
				if g.Keep == "" && len(queued) != 0 {
					for _, campaign := range logic.GetMapSummaries([]string{name})[name].CampaignKeys {
						for _, chapter := range campaign.Chapters {
							if queued[chapter] {
								g.Keep = "正在队列中"
							}
						}
					}
				}
				for i, p := range g.Parts {
					if p.Keep != "" {
						continue
					}
					info := serviceMapInfo(p.Name)
					ids, _ := info["workshop_ids"].([]string)
					if blocked, e := logic.ServiceDeleteWhitelistContains(ids); e != nil || blocked != "" {
						g.Parts[i].Keep = "删除保护或保护状态未知"
					}
				}
				item["group"] = g
			}
		}
	}
	addServiceMapProgress(items)
	for _, item := range items {
		delete(item, "_manager_filename")
	}
	c.JSON(http.StatusOK, items)
}

func ServiceGetMap(c *gin.Context) {
	query := strings.TrimSpace(c.Param("query"))
	items, err := servicePublicMaps(query)
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"detail": err.Error()})
		return
	}
	if len(items) != 1 {
		status := http.StatusNotFound
		if len(items) > 1 {
			status = http.StatusConflict
		}
		c.JSON(status, gin.H{"detail": gin.H{"matches": items}})
		return
	}
	item := items[0]
	addServiceMapProgress(items)
	filename := fmt.Sprint(item["_manager_filename"])
	if filename == "" || filename == "<nil>" {
		filename = fmt.Sprint(item["id"]) + ".vpk"
	}
	if info, err := logic.GetMapMissionDetail(filename); err == nil {
		item["campaigns"] = info
	}
	delete(item, "_manager_filename")
	c.JSON(http.StatusOK, item)
}

func addServiceMapProgress(items []map[string]any) {
	names := make([]string, 0, len(items))
	for _, item := range items {
		names = append(names, fmt.Sprint(item["_manager_filename"]))
	}
	summaries := logic.GetMapSummaries(names)
	progressErr := logic.PopulateMapProgress(summaries)
	logic.PopulateMapDownloadTimes(summaries)
	for _, item := range items {
		summary := summaries[fmt.Sprint(item["_manager_filename"])]
		progress := summary.PlayProgress
		if progress == nil {
			progress = []logic.MapPlayProgress{}
		}
		item["play_progress"] = progress
		item["play_progress_available"] = progressErr == nil
		if summary.DownloadedAt != "" {
			item["downloaded_at"] = summary.DownloadedAt
		}
	}
}

func ServiceDeletedMaps(c *gin.Context) {
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "100"))
	if limit < 1 {
		limit = 100
	}
	if limit > 1000 {
		limit = 1000
	}
	items, err := serviceDeletedRecords(c.Query("q"), limit)
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"detail": err.Error()})
		return
	}
	c.JSON(http.StatusOK, items)
}

func publicMapSnapshotForRequest(c *gin.Context) (map[string]any, bool) {
	c.Header("Cache-Control", "no-store")
	policy := logic.GetMapSyncPolicy()
	protection := logic.GetMapSyncProtection()
	if len(protection.Rules) > 0 && c.Query("sync_protection") != mapSyncProtectionVersion {
		c.JSON(http.StatusUpgradeRequired, gin.H{"detail": "此服务器已启用同步保护，请更新 LytVPK 后重试"})
		return nil, false
	}
	if policy.Enabled && c.Query("sync_mode") != mapSyncAllowlistVersion {
		c.JSON(http.StatusUpgradeRequired, gin.H{"detail": "此服务器已启用同步白名单，请更新 LytVPK 后重试"})
		return nil, false
	}
	snapshot, err := servicePublicSnapshot(policy, protection)
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"detail": "map manifest is temporarily unavailable"})
		return nil, false
	}
	return snapshot, true
}

func ServicePublicMaps(c *gin.Context) {
	snapshot, ok := publicMapSnapshotForRequest(c)
	if !ok {
		return
	}
	withLibrary := c.Query("library") == "v1"
	withDisplay := c.Query("display_library") == "v1"
	if withLibrary || withDisplay {
		items := snapshot["maps"].([]map[string]any)
		library := mapLibraryRows(snapshot["library_inputs"].([]map[string]any), false)
		if withLibrary {
			// Preserve the sync grouping before applying local display relationships.
			for i, item := range items {
				item["library"] = library[i].Library
			}
		}
		if withDisplay {
			logic.GroupLocalMapLibrary(library)
			for i, item := range items {
				display := library[i].Library
				display.SHA256 = ""
				item["display_library"] = display
			}
		}
	}
	c.JSON(http.StatusOK, gin.H{
		"snapshot_id": snapshot["snapshot_id"], "generated_at": snapshot["generated_at"], "complete": true,
		"maps": snapshot["maps"], "allowlist_enabled": snapshot["allowlist_enabled"], "protection_rules": snapshot["protection_rules"],
	})
}

func ServicePublicDeletedMaps(c *gin.Context) {
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "1000"))
	offset, _ := strconv.Atoi(c.DefaultQuery("offset", "0"))
	if limit < 1 || limit > 1000 {
		limit = 1000
	}
	if offset < 0 {
		offset = 0
	}
	snapshot, ok := publicMapSnapshotForRequest(c)
	if !ok {
		return
	}
	deleted, _ := snapshot["deleted"].([]map[string]any)
	if offset > len(deleted) {
		offset = len(deleted)
	}
	end := offset + limit
	if end > len(deleted) {
		end = len(deleted)
	}
	items := deleted[offset:end]
	if c.Query("library") == "v1" && len(deleted) > 0 {
		inputs := snapshot["deleted_library_inputs"].([]map[string]any)
		addHistoricalLibrary(inputs)
		// Join by row, not map ID: the same file may have been reinstalled.
		for i, row := range inputs[offset:end] {
			if lib := storedDeletedLibrary(row["library"]); lib != nil {
				items[i]["library"] = lib
			}
		}
	}
	next := any(nil)
	if end < len(deleted) {
		next = end
	}
	c.JSON(http.StatusOK, gin.H{"snapshot_id": snapshot["snapshot_id"], "generated_at": snapshot["generated_at"], "complete": true, "items": items, "total": len(deleted), "next_offset": next, "allowlist_enabled": snapshot["allowlist_enabled"]})
}

func ServiceDownloadHistory(c *gin.Context) {
	rows, err := logic.ServiceRegistryRows(c.Query("q"), c.Query("status"), 1000)
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"detail": err.Error()})
		return
	}
	c.JSON(http.StatusOK, rows)
}

func ServiceTasks(c *gin.Context) {
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "50"))
	rows, err := serviceListTasks(limit)
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"detail": err.Error()})
		return
	}
	c.JSON(http.StatusOK, rows)
}

func ServiceTaskDetail(c *gin.Context) {
	task, found, err := serviceGetTask(c.Param("taskID"))
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"detail": err.Error()})
		return
	}
	if !found {
		c.JSON(http.StatusNotFound, gin.H{"detail": "task not found"})
		return
	}
	c.JSON(http.StatusOK, task)
}

var serviceDownloadSubmitMu sync.Mutex

func serviceAddDownloadTask(url, filename, referer string, meta *logic.WorkshopMeta) *downloadTask {
	task := newDownloadTaskWithMetadataForOwner(url, filename, referer, meta, "", "", Downloader.semaphore)
	Downloader.mu.Lock()
	Downloader.tasks = append(Downloader.tasks, task)
	Downloader.mu.Unlock()
	return task
}

func serviceDownloadWorker(taskID string, items []string) {
	_ = serviceUpdateTask(taskID, "running", 1, "started", nil)
	type downloadGroup struct {
		input      string
		workshopID string
		handles    []*downloadTask
		err        error
	}
	groups := make([]downloadGroup, 0, len(items))
	enqueued := make(map[string]*downloadTask)
	for _, original := range items {
		group := downloadGroup{input: original}
		parsed, err := logic.ParseDownloadLink(original)
		if err != nil {
			group.err = err
			groups = append(groups, group)
			continue
		}
		group.workshopID = parsed.SourceID
		for _, item := range parsed.Items {
			if !item.Supported || strings.TrimSpace(item.FileURL) == "" {
				continue
			}
			meta := &logic.WorkshopMeta{WorkshopID: item.ID, Title: item.Title, Author: item.Author, Description: item.Description, PreviewURL: item.PreviewURL, FileURL: item.FileURL, TimeUpdated: item.TimeUpdated}
			if group.workshopID == "" {
				group.workshopID = item.ID
			}
			key := logic.WorkshopVPKFilename(item.ID)
			if key == "" {
				key = item.FileURL
			}
			handle := enqueued[key]
			if handle == nil {
				handle = serviceAddDownloadTask(item.FileURL, item.Filename, item.Referer, meta)
				enqueued[key] = handle
			}
			group.handles = append(group.handles, handle)
		}
		groups = append(groups, group)
	}

	results := make([]map[string]any, 0, len(items))
	failed := make([]string, 0)
	for index, group := range groups {
		result := map[string]any{"input": group.input, "ok": false, "status": "failed"}
		installedIDs := make([]string, 0)
		if group.err != nil {
			result["error"] = group.err.Error()
		} else if len(group.handles) == 0 {
			result["error"] = "no supported downloadable VPK returned"
		}
		for _, handle := range group.handles {
			<-handle.done
			if handle.GetStatus() != DOWNLOAD_STATUS_COMPLETED {
				result["error"] = handle.GetMessage()
				continue
			}
			_, files, _ := handle.displayFields()
			for _, file := range files {
				installedIDs = append(installedIDs, strings.TrimSuffix(file, filepath.Ext(file)))
			}
		}
		if result["error"] != nil {
			failed = append(failed, group.workshopID)
		} else {
			result["ok"] = true
			result["status"] = "completed"
			result["workshop_id"] = group.workshopID
			result["installed"] = installedIDs
			_ = logic.RecordServiceInstall(group.workshopID, installedIDs, group.input)
		}
		results = append(results, result)
		_ = serviceUpdateTask(taskID, "running", float64(index+1)*90/float64(len(items)), fmt.Sprintf("processed %d/%d", index+1, len(items)), gin.H{"downloads": results})
	}
	result := map[string]any{"downloads": results, "partial": len(failed) > 0, "failed_workshop_ids": failed}
	status := "completed"
	if len(failed) == len(items) {
		status = "failed"
	}
	_ = serviceUpdateTask(taskID, status, 100, status, result)
}

func ServiceCreateDownload(c *gin.Context) {
	var payload struct {
		Items []string `json:"items"`
	}
	if err := c.ShouldBindJSON(&payload); err != nil || len(payload.Items) == 0 || len(payload.Items) > 50 {
		c.JSON(http.StatusBadRequest, gin.H{"detail": "items must contain 1-50 entries"})
		return
	}
	cleaned := make([]string, 0, len(payload.Items))
	seen := make(map[string]struct{})
	for _, item := range payload.Items {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		if _, ok := seen[item]; ok {
			continue
		}
		seen[item] = struct{}{}
		cleaned = append(cleaned, item)
	}
	if len(cleaned) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"detail": "items must be non-empty"})
		return
	}
	serviceDownloadSubmitMu.Lock()
	defer serviceDownloadSubmitMu.Unlock()
	input := gin.H{"items": cleaned}
	if db.ServiceDB != nil {
		var active model.ServiceTask
		raw, _ := json.Marshal(input)
		if err := db.ServiceDB.Where("type = ? AND input_json = ? AND status IN ?", "workshop_download", string(raw), []string{"pending", "running"}).Order("created_at ASC").First(&active).Error; err == nil {
			c.JSON(http.StatusOK, serviceTaskOutput(active))
			return
		}
	}
	row, err := serviceCreateTask("workshop_download", input)
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"detail": err.Error()})
		return
	}
	go serviceDownloadWorker(row.ID, cleaned)
	c.JSON(http.StatusOK, serviceTaskOutput(row))
}

type serviceDeleteTarget struct {
	filename   string
	id         string
	workshopID string
	metaErr    error
}

func (target serviceDeleteTarget) matches(query string) bool {
	if query == "" {
		return false
	}
	if strings.EqualFold(filepath.Ext(query), ".vpk") {
		return strings.EqualFold(query, target.filename)
	}
	if allServiceDigits(query) {
		return query == target.workshopID
	}
	return strings.EqualFold(query, target.id)
}

func serviceDeleteTargets() ([]serviceDeleteTarget, error) {
	// Keep distinct Linux filenames so case-insensitive collisions are rejected.
	names, err := readServiceMapNames(false)
	if err != nil {
		return nil, err
	}
	targets := make([]serviceDeleteTarget, 0, len(names))
	for _, name := range names {
		target := serviceDeleteTarget{filename: name, id: strings.TrimSuffix(name, filepath.Ext(name))}
		// The registry can associate a resource with its parent. Only the
		// file's own metadata establishes a primary Workshop identifier.
		meta, err := logic.LoadMapWorkshopMeta(name)
		target.metaErr = err
		if meta != nil {
			target.workshopID = meta.WorkshopID
		}
		targets = append(targets, target)
	}
	return targets, nil
}

func ServiceDeleteMaps(c *gin.Context) {
	var payload struct {
		Queries []string `json:"queries"`
		Refresh *bool    `json:"refresh"`
	}
	if err := c.ShouldBindJSON(&payload); err != nil || len(payload.Queries) == 0 || len(payload.Queries) > 50 {
		c.JSON(http.StatusBadRequest, gin.H{"detail": "queries must contain 1-50 entries"})
		return
	}
	for i, query := range payload.Queries {
		payload.Queries[i] = strings.TrimSpace(query)
		if payload.Queries[i] == "" {
			c.JSON(http.StatusBadRequest, gin.H{"detail": "删除条件不能为空"})
			return
		}
	}
	refresh := true
	if payload.Refresh != nil {
		refresh = *payload.Refresh
	}
	items, err := serviceDeleteTargets()
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"detail": err.Error()})
		return
	}
	deleted := make([]map[string]any, 0, len(payload.Queries))
	type approvedRemoval struct {
		row map[string]any
		id  string
		ids []string
	}
	approved := make(map[string]approvedRemoval)
	var names []string
	for _, query := range payload.Queries {
		matches := make([]serviceDeleteTarget, 0, 1)
		numeric := allServiceDigits(query)
		unknownIdentity := false
		conflictingID := false
		for _, info := range items {
			// A damaged sidecar can hide a second Workshop match, but cannot
			// make an unrelated exact filename ambiguous.
			if numeric && info.metaErr != nil {
				unknownIdentity = true
			}
			if numeric && info.id == query && info.workshopID != query {
				conflictingID = true
			}
			if info.matches(query) {
				matches = append(matches, info)
			}
		}
		if unknownIdentity || len(matches) == 1 && matches[0].metaErr != nil {
			deleted = append(deleted, map[string]any{"query": query, "removed": false, "error": "无法核对工坊身份，请检查地图元数据或使用完整文件名"})
			continue
		}
		if len(matches) == 0 {
			deleted = append(deleted, map[string]any{"query": query, "removed": false, "error": "not found: " + query})
			continue
		}
		if len(matches) > 1 || conflictingID {
			deleted = append(deleted, map[string]any{"query": query, "removed": false, "error": "ambiguous query: " + query})
			continue
		}
		info := matches[0]
		ids, err := logic.ServiceWorkshopIDsForMap(info.id, "installed")
		if err != nil {
			deleted = append(deleted, map[string]any{"query": query, "removed": false, "error": "无法核对地图关联保护"})
			continue
		}
		if info.workshopID != "" {
			ids = append([]string{info.workshopID}, slices.DeleteFunc(ids, func(id string) bool { return id == info.workshopID })...)
		}
		if blocked, whitelistErr := logic.ServiceDeleteWhitelistContains(ids); whitelistErr != nil {
			deleted = append(deleted, map[string]any{"query": query, "removed": false, "error": whitelistErr.Error()})
			continue
		} else if blocked != "" {
			deleted = append(deleted, map[string]any{"query": query, "removed": false, "protected": true, "error": "delete blocked by map whitelist"})
			continue
		}
		row := map[string]any{"query": query, "removed": false}
		deleted = append(deleted, row)
		if _, duplicate := approved[info.filename]; duplicate {
			row["error"] = "删除地图失败: " + logic.ErrMapLifecycleNotFound.Error()
			continue
		}
		names = append(names, info.filename)
		approved[info.filename] = approvedRemoval{row, info.id, ids}
	}
	// One lifecycle batch captures the group before any approved file moves.
	if len(names) > 0 {
		result, batchErr := logic.DeleteMaps(names)
		for _, name := range names {
			item := approved[name]
			switch {
			case slices.Contains(result.Deleted, name):
				_ = logic.MarkServiceMapDeleted(item.id)
				item.row["removed"], item.row["id"] = true, item.id
				item.row["workshop_id"], item.row["workshop_ids"] = firstString(item.ids), item.ids
			case slices.Contains(result.SkippedLocked, name):
				item.row["error"] = fmt.Sprintf("%s: %s", name, errMapLocked)
			case batchErr != nil:
				item.row["error"] = batchErr.Error()
			default:
				item.row["error"] = fmt.Sprintf("地图 %s 未删除", name)
			}
		}
		for _, failure := range result.Failed {
			approved[failure.Name].row["error"] = "删除地图失败: " + failure.Error
		}
	}
	refreshResult := any(nil)
	if refresh {
		refreshResult = serviceRefreshMaplists()
	}
	ok := len(deleted) > 0
	for _, item := range deleted {
		if removed, _ := item["removed"].(bool); !removed {
			ok = false
		}
	}
	c.JSON(http.StatusOK, gin.H{"ok": ok, "deleted": deleted, "remaining_linked": []any{}, "refresh": refreshResult, "hot_reload": "skipped_by_design"})
}

func serviceRefreshMaplists() map[string]any {
	state := filepath.Join(consts.GamePath, ".vpk-maplist.state")
	_ = os.Remove(state)
	script := filepath.Join(consts.GamePath, "tools", "update-vpk-maplists.sh")
	if _, err := os.Stat(script); err != nil {
		return map[string]any{"ok": false, "exit_code": 127, "output": err.Error()}
	}
	command := exec.Command("sh", script)
	command.Dir = consts.GamePath
	out, err := command.CombinedOutput()
	result := map[string]any{"ok": err == nil, "exit_code": 0, "output": strings.TrimSpace(string(out))}
	if err != nil {
		result["exit_code"] = 1
	}
	return result
}

func ServiceRefreshMaps(c *gin.Context) { c.JSON(http.StatusOK, serviceRefreshMaplists()) }

func ServiceServerHotReload(c *gin.Context) {
	if _, err := logic.ExecuteMapHotReloadCommand(); err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"detail": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true, "method": "manager"})
}

func ServiceServerHotReloadStatus(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{"using_default": logic.IsMapHotReloadCommandDefault()})
}

func serviceJSONBody(c *gin.Context) (map[string]any, error) {
	var body map[string]any
	if err := c.ShouldBindJSON(&body); err != nil {
		return nil, err
	}
	return body, nil
}

func serviceStringField(body map[string]any, key string) string {
	return strings.TrimSpace(fmt.Sprint(body[key]))
}

func ServiceChangeMap(c *gin.Context) {
	body, err := serviceJSONBody(c)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"detail": err.Error()})
		return
	}
	mapName := serviceStringField(body, "map")
	if mapName == "" || strings.ContainsAny(mapName, "/\\\r\n\x00") {
		c.JSON(http.StatusBadRequest, gin.H{"detail": "invalid map"})
		return
	}
	results := make([]map[string]any, 0, 2)
	if mode := serviceStringField(body, "mode"); mode != "" {
		if err := serviceExecuteRCON("sm_setmode " + mode); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"detail": err.Error()})
			return
		}
		results = append(results, map[string]any{"command": "sm_setmode " + mode, "ok": true})
	}
	if err := serviceExecuteRCON("changelevel " + mapName); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"detail": err.Error()})
		return
	}
	results = append(results, map[string]any{"command": "changelevel " + mapName, "ok": true})
	c.JSON(http.StatusOK, gin.H{"ok": true, "results": results})
}

func ServiceChangeMode(c *gin.Context) {
	body, err := serviceJSONBody(c)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"detail": err.Error()})
		return
	}
	mode := serviceStringField(body, "mode")
	if mode != "coop" && mode != "realism" {
		c.JSON(http.StatusBadRequest, gin.H{"detail": "mode must be coop or realism"})
		return
	}
	if err := serviceExecuteRCON("sm_setmode " + mode); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"detail": err.Error()})
		return
	}
	results := []map[string]any{{"command": "sm_setmode " + mode, "ok": true}}
	if mapName := serviceStringField(body, "map"); mapName != "" {
		if err := serviceExecuteRCON("changelevel " + mapName); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"detail": err.Error()})
			return
		}
		results = append(results, map[string]any{"command": "changelevel " + mapName, "ok": true})
	}
	c.JSON(http.StatusOK, gin.H{"ok": true, "results": results})
}

func ServiceChangeDifficulty(c *gin.Context) {
	body, err := serviceJSONBody(c)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"detail": err.Error()})
		return
	}
	difficulty := strings.ToLower(serviceStringField(body, "difficulty"))
	values := map[string]string{"easy": "Easy", "normal": "Normal", "hard": "Hard", "impossible": "Impossible"}
	name, ok := values[difficulty]
	if !ok {
		c.JSON(http.StatusBadRequest, gin.H{"detail": "difficulty must be easy, normal, hard, or impossible"})
		return
	}
	if err := serviceExecuteRCON("z_difficulty " + name); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"detail": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true, "difficulty": difficulty})
}

func serviceExecuteRCON(command string) error {
	if strings.TrimSpace(command) == "" || strings.ContainsAny(command, "\x00\r\n") {
		return errors.New("invalid rcon command")
	}
	conn, err := getRconConnection()
	if err != nil {
		return err
	}
	defer conn.Close()
	_, err = conn.Execute(command)
	return err
}

func ServiceRCON(c *gin.Context) {
	if strings.ToLower(os.Getenv("L4D2_ENABLE_RAW_RCON")) != "true" {
		c.JSON(http.StatusForbidden, gin.H{"detail": "raw RCON is disabled"})
		return
	}
	body, err := serviceJSONBody(c)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"detail": err.Error()})
		return
	}
	command := serviceStringField(body, "command")
	conn, err := getRconConnection()
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"detail": err.Error()})
		return
	}
	defer conn.Close()
	out, err := conn.Execute(command)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"detail": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"exit_code": 0, "output": strings.TrimSpace(out), "method": "manager"})
}

func ServiceWhitelist(c *gin.Context) {
	rows, err := logic.ListServiceDeleteWhitelist()
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"detail": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": rows})
}

func ServiceWhitelistEntry(c *gin.Context) {
	id := strings.TrimSpace(c.Param("workshopID"))
	if !allServiceDigits(id) {
		c.JSON(http.StatusUnprocessableEntity, gin.H{"detail": "workshop_id must be numeric"})
		return
	}
	var row model.MapDeleteWhitelist
	if err := db.ServiceDB.Where("workshop_id = ?", id).First(&row).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"detail": "whitelist entry not found"})
		return
	}
	c.JSON(http.StatusOK, row)
}

func allServiceDigits(value string) bool {
	if value == "" {
		return false
	}
	for _, r := range value {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func ServiceWhitelistCreate(c *gin.Context) {
	var payload struct {
		WorkshopID string `json:"workshop_id"`
	}
	if err := c.ShouldBindJSON(&payload); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"detail": err.Error()})
		return
	}
	id := strings.TrimSpace(payload.WorkshopID)
	if !allServiceDigits(id) {
		c.JSON(http.StatusUnprocessableEntity, gin.H{"detail": "workshop_id must be numeric"})
		return
	}
	now := serviceNow()
	row := model.MapDeleteWhitelist{WorkshopID: id, CreatedAt: now, UpdatedAt: now}
	if err := db.ServiceDB.Create(&row).Error; err != nil {
		c.JSON(http.StatusConflict, gin.H{"detail": "whitelist entry already exists"})
		return
	}
	c.JSON(http.StatusCreated, row)
}

func ServiceWhitelistUpdate(c *gin.Context) {
	oldID := strings.TrimSpace(c.Param("workshopID"))
	var payload struct {
		WorkshopID string `json:"workshop_id"`
	}
	if err := c.ShouldBindJSON(&payload); err != nil || !allServiceDigits(oldID) || !allServiceDigits(strings.TrimSpace(payload.WorkshopID)) {
		c.JSON(http.StatusUnprocessableEntity, gin.H{"detail": "workshop_id must be numeric"})
		return
	}
	var row model.MapDeleteWhitelist
	if err := db.ServiceDB.Where("workshop_id = ?", oldID).First(&row).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"detail": "whitelist entry not found"})
		return
	}
	newID := strings.TrimSpace(payload.WorkshopID)
	if newID != oldID {
		var existing model.MapDeleteWhitelist
		if err := db.ServiceDB.Where("workshop_id = ?", newID).First(&existing).Error; err == nil {
			c.JSON(http.StatusConflict, gin.H{"detail": "whitelist entry already exists"})
			return
		} else if !errors.Is(err, gorm.ErrRecordNotFound) {
			c.JSON(http.StatusInternalServerError, gin.H{"detail": err.Error()})
			return
		}
	}
	row.WorkshopID = newID
	row.UpdatedAt = serviceNow()
	// Updating a primary-key field through GORM Save can insert the new row
	// while leaving the old key behind. Use a transaction and an explicit
	// update so PUT remains a true rename and never duplicates whitelist rows.
	if err := db.ServiceDB.Transaction(func(tx *gorm.DB) error {
		result := tx.Model(&model.MapDeleteWhitelist{}).
			Where("workshop_id = ?", oldID).
			Updates(map[string]any{"workshop_id": row.WorkshopID, "updated_at": row.UpdatedAt})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return gorm.ErrRecordNotFound
		}
		return nil
	}); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"detail": "whitelist entry not found"})
			return
		}
		c.JSON(http.StatusConflict, gin.H{"detail": "whitelist entry already exists"})
		return
	}
	c.JSON(http.StatusOK, row)
}

func ServiceWhitelistDelete(c *gin.Context) {
	id := strings.TrimSpace(c.Param("workshopID"))
	if !allServiceDigits(id) {
		c.JSON(http.StatusUnprocessableEntity, gin.H{"detail": "workshop_id must be numeric"})
		return
	}
	result := db.ServiceDB.Where("workshop_id = ?", id).Delete(&model.MapDeleteWhitelist{})
	if result.Error != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"detail": result.Error.Error()})
		return
	}
	if result.RowsAffected == 0 {
		c.JSON(http.StatusNotFound, gin.H{"detail": "whitelist entry not found"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"workshop_id": id, "deleted": true})
}
