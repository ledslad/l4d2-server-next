package controller

import (
	"errors"
	"fmt"
	"l4d2-manager-next/consts"
	"l4d2-manager-next/logic"
	"net/http"
	"os"
	"path/filepath"

	"github.com/gin-gonic/gin"
)

const mapSyncAllowlistVersion = "allowlist-v1"

type mapSyncCandidate struct {
	Filename   string `json:"filename"`
	Title      string `json:"title"`
	WorkshopID string `json:"workshop_id"`
	SizeBytes  int64  `json:"size_bytes"`
	EntryID    string `json:"entry_id"`
}

func mapSyncCandidateFor(filename string) (mapSyncCandidate, map[string]any, error) {
	stat, err := os.Lstat(filepath.Join(consts.AddonsBasePath, filename))
	if err != nil {
		return mapSyncCandidate{}, nil, err
	}
	if !stat.Mode().IsRegular() || stat.Size() <= 0 {
		return mapSyncCandidate{}, nil, nil
	}
	info := serviceMapInfo(filename)
	info["size_bytes"] = stat.Size()
	title, _ := info["title"].(string)
	workshopID, _ := info["workshop_id"].(string)
	candidate := mapSyncCandidate{Filename: filename, Title: title, WorkshopID: workshopID, SizeBytes: stat.Size()}
	// Bind the approval to the file that was reviewed. The title is display metadata.
	candidate.EntryID = serviceSnapshotID([]any{filename, workshopID, stat.Size(), stat.ModTime().UnixNano()})
	return candidate, info, nil
}

func mapSyncCandidates() ([]mapSyncCandidate, error) {
	names, err := serviceInstalledNames()
	if err != nil {
		return nil, err
	}
	result := make([]mapSyncCandidate, 0, len(names))
	for _, name := range names {
		candidate, _, err := mapSyncCandidateFor(name)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		if candidate.EntryID != "" {
			result = append(result, candidate)
		}
	}
	return result, nil
}

func GetMapSyncPolicy(c *gin.Context) {
	if c.GetString("role") != "admin" {
		FailWithError(c, http.StatusForbidden, "需要管理员权限")
		return
	}
	candidates, err := mapSyncCandidates()
	if err != nil {
		FailWithError(c, http.StatusServiceUnavailable, "读取已安装的 VPK 失败：%v", err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"policy": logic.GetMapSyncPolicy(), "candidates": candidates})
}

func SetMapSyncPolicy(c *gin.Context) {
	if c.GetString("role") != "admin" {
		FailWithError(c, http.StatusForbidden, "需要管理员权限")
		return
	}
	var request struct {
		Enabled  *bool             `json:"enabled"`
		Entries  map[string]string `json:"entries"`
		Revision *uint64           `json:"revision"`
	}
	if err := c.ShouldBindJSON(&request); err != nil || request.Enabled == nil || request.Entries == nil || request.Revision == nil {
		FailWithError(c, http.StatusBadRequest, "请提供开关、白名单和版本")
		return
	}
	defer LogOp(c, fmt.Sprintf("更新同步白名单，启用=%t，条目=%d", *request.Enabled, len(request.Entries)))()
	policy := logic.GetMapSyncPolicy()
	if *request.Revision != policy.Revision {
		FailWithError(c, http.StatusConflict, "%s", logic.ErrMapSyncPolicyChanged)
		return
	}
	names, err := serviceInstalledNames()
	if err != nil {
		FailWithError(c, http.StatusServiceUnavailable, "读取已安装的 VPK 失败：%v", err)
		return
	}
	installed := make(map[string]bool, len(names))
	for _, name := range names {
		installed[name] = true
	}
	for filename, entryID := range request.Entries {
		if previous, ok := policy.Entries[filename]; ok && previous == entryID {
			continue
		}
		if !installed[filename] {
			FailWithError(c, http.StatusConflict, "VPK 已离开地图清单，请刷新后重试")
			return
		}
		candidate, _, err := mapSyncCandidateFor(filename)
		if err != nil || candidate.EntryID == "" || candidate.EntryID != entryID {
			FailWithError(c, http.StatusConflict, "VPK 版本已变化，请刷新后重试")
			return
		}
	}
	saved, err := logic.SetMapSyncPolicy(logic.MapSyncPolicy{Enabled: *request.Enabled, Entries: request.Entries, Revision: *request.Revision})
	if errors.Is(err, logic.ErrMapSyncPolicyChanged) {
		FailWithError(c, http.StatusConflict, "%s", logic.ErrMapSyncPolicyChanged)
		return
	}
	if err != nil {
		FailWithError(c, http.StatusInternalServerError, "保存同步白名单失败：%v", err)
		return
	}
	c.JSON(http.StatusOK, saved)
}

func allowlistedPublicMaps(policy logic.MapSyncPolicy) ([]map[string]any, error) {
	result := make([]map[string]any, 0, len(policy.Entries))
	if len(policy.Entries) == 0 {
		return result, nil
	}
	names, err := serviceInstalledNames()
	if err != nil {
		return nil, err
	}
	for _, name := range names {
		entryID, ok := policy.Entries[name]
		if !ok {
			continue
		}
		candidate, info, err := mapSyncCandidateFor(name)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		if candidate.EntryID != "" && candidate.EntryID == entryID {
			result = append(result, info)
		}
	}
	return result, nil
}
