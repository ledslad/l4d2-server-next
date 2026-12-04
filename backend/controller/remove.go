package controller

import (
	"errors"
	"fmt"
	"l4d2-manager-next/logic"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
)

var errMapLocked = errors.New("地图已锁定，请先解锁")

func Remove(c *gin.Context) {
	removeMap(c, c.PostForm("map"), false)
}

// DeleteMap provides a JSON API for automation clients. The map value is the
// VPK filename, for example {"map":"campaign.vpk"}; it is never a path.
// Keep POST /remove above for compatibility with the existing frontend and
// service clients.
func DeleteMap(c *gin.Context) {
	var req struct {
		Map      string `json:"map"`
		Filename string `json:"filename"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		FailWithError(c, http.StatusBadRequest, "请求格式无效，需要 JSON 对象，例如 {\"map\":\"campaign.vpk\"}")
		return
	}
	mapName := strings.TrimSpace(req.Map)
	if mapName == "" {
		mapName = strings.TrimSpace(req.Filename)
	}
	removeMap(c, mapName, true)
}

func removeMap(c *gin.Context, requestedName string, jsonResponse bool) {
	defer LogOp(c, "删除地图文件: "+strings.TrimSpace(requestedName))()
	mapName, err := removeMapFile(requestedName)
	if err != nil {
		if !jsonResponse && errors.Is(err, errMapLocked) {
			writeMapDeleteResult(c, logic.MapDeleteResult{SkippedLocked: []string{strings.TrimSpace(requestedName)}})
			return
		}
		status := http.StatusInternalServerError
		message := err.Error()
		if strings.Contains(message, "地图名称无效") || strings.Contains(message, "invalid map filename") {
			status = http.StatusBadRequest
			message = "地图名称无效"
		}
		FailWithError(c, status, "%s", message)
		return
	}
	if jsonResponse {
		c.JSON(http.StatusOK, gin.H{
			"name":    mapName,
			"deleted": true,
			"message": "删除成功！",
		})
		return
	}
	c.String(http.StatusOK, "删除成功！")
}

// removeMapFile performs the filesystem transaction shared by the legacy
// form endpoint and the service-compatible JSON API. The input is always a
// basename; NormalizeMapVPKName prevents path traversal and non-VPK files.
func removeMapFile(requestedName string) (string, error) {
	mapName, err := logic.NormalizeMapVPKName(requestedName)
	if err != nil {
		return "", fmt.Errorf("地图名称无效: %w", err)
	}

	result, err := logic.DeleteMaps([]string{mapName})
	if err != nil {
		return "", err
	}
	if len(result.SkippedLocked) > 0 {
		return "", fmt.Errorf("%s: %w", mapName, errMapLocked)
	}
	if len(result.Failed) > 0 {
		return "", fmt.Errorf("删除地图失败: %s", result.Failed[0].Error)
	}
	if len(result.Deleted) == 0 {
		return "", fmt.Errorf("地图 %s 未删除", mapName)
	}
	return mapName, nil
}
