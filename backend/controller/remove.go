package controller

import (
	"fmt"
	"l4d2-manager-next/logic"
	"log"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
)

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

	mutex.Lock()
	defer mutex.Unlock()

	deletedMap := logic.NewDeletedMapRemoval(mapName)
	mapList, err := readMapList()
	if err != nil {
		return "", fmt.Errorf("删除时读取maplist.txt失败: %w", err)
	}
	staged, err := stageMapRemoval(mapName)
	if err != nil {
		return "", fmt.Errorf("删除地图失败: %w", err)
	}
	if err := writeMapList(removeMapNamesFromList(mapList, []string{mapName})); err != nil {
		_ = staged.rollback()
		return "", fmt.Errorf("删除时写入文件失败: %w", err)
	}
	if err := staged.cleanup(); err != nil {
		return "", fmt.Errorf("地图已从列表移除，但清理暂存文件失败: %w", err)
	}
	if err := logic.DeleteMapVPKInspection(mapName); err != nil {
		return "", fmt.Errorf("地图已删除，但清理检测记录失败: %w", err)
	}
	if err := deletedMap.PersistDeletedMapRemoval("removed", "删除成功！"); err != nil {
		// The map has already been removed. Keep the successful deletion result
		// and let the service reconciliation task repair the manifest if needed.
		log.Printf("写入地图删除记录失败（%s）: %v", mapName, err)
	}
	return mapName, nil
}
