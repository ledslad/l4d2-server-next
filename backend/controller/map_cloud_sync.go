package controller

import (
	"context"
	"net/http"
	"time"

	"l4d2-manager-next/logic"

	"github.com/gin-gonic/gin"
)

type mapCloudSyncConfigRequest struct {
	Enabled  bool   `json:"enabled"`
	URL      string `json:"url"`
	Path     string `json:"path"`
	Username string `json:"username"`
	Password string `json:"password"`
}

func requireMapCloudSyncAdmin(c *gin.Context) bool {
	if c.GetString("role") == "admin" {
		return true
	}
	FailWithError(c, http.StatusForbidden, "需要管理员权限")
	return false
}

func GetMapCloudSyncConfig(c *gin.Context) {
	if !requireMapCloudSyncAdmin(c) {
		return
	}
	config, err := logic.GetMapCloudSyncConfig()
	if err != nil {
		FailWithError(c, http.StatusInternalServerError, "%v", err)
		return
	}
	c.JSON(http.StatusOK, config)
}

func SetMapCloudSyncConfig(c *gin.Context) {
	if !requireMapCloudSyncAdmin(c) {
		return
	}
	var request mapCloudSyncConfigRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		FailWithError(c, http.StatusBadRequest, "参数错误: %v", err)
		return
	}
	defer LogOp(c, "更新地图云同步配置")()
	config, err := logic.SetMapCloudSyncConfig(logic.MapCloudSyncConfig{Enabled: request.Enabled, URL: request.URL, Path: request.Path, Username: request.Username, Password: request.Password})
	if err != nil {
		FailWithError(c, http.StatusBadRequest, "%v", err)
		return
	}
	c.JSON(http.StatusOK, config)
}

func cloudSyncContext() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), 2*time.Minute)
}

func TestMapCloudSyncConnection(c *gin.Context) {
	if !requireMapCloudSyncAdmin(c) {
		return
	}
	ctx, cancel := cloudSyncContext()
	defer cancel()
	if err := logic.TestMapCloudSyncConnection(ctx); err != nil {
		FailWithError(c, http.StatusBadGateway, "%v", err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

func PreviewMapCloudSync(c *gin.Context) {
	if !requireMapCloudSyncAdmin(c) {
		return
	}
	ctx, cancel := cloudSyncContext()
	defer cancel()
	preview, err := logic.PreviewMapCloudSync(ctx)
	if err != nil {
		FailWithError(c, http.StatusBadGateway, "%v", err)
		return
	}
	c.JSON(http.StatusOK, preview)
}

func RunMapCloudSync(c *gin.Context) {
	if !requireMapCloudSyncAdmin(c) {
		return
	}
	var request struct {
		ConfigKey string `json:"config_key"`
	}
	if err := c.ShouldBindJSON(&request); err != nil {
		FailWithError(c, http.StatusBadRequest, "参数错误: %v", err)
		return
	}
	if err := logic.ConfirmAndRequestMapCloudSync(c.Request.Context(), request.ConfigKey); err != nil {
		FailWithError(c, http.StatusConflict, "%v", err)
		return
	}
	defer LogOp(c, "确认并启动地图云同步")()
	c.JSON(http.StatusAccepted, gin.H{"accepted": true})
}

func GetMapCloudSyncStatus(c *gin.Context) {
	if !requireMapCloudSyncAdmin(c) {
		return
	}
	status, err := logic.MapCloudSyncStatusSnapshot()
	if err != nil {
		FailWithError(c, http.StatusInternalServerError, "%v", err)
		return
	}
	c.JSON(http.StatusOK, status)
}
