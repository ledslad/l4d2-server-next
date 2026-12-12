package controller

import (
	"l4d2-manager-next/logic"
	"log"
	"net/http"

	"github.com/gin-gonic/gin"
)

func GetMapPackageRelations(c *gin.Context) {
	items, err := logic.GetMapPackageRelations(c.Request.Context())
	if err != nil {
		FailWithError(c, http.StatusInternalServerError, "读取地图包关系失败")
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": items})
}

func GetMapSummaries(c *gin.Context) {
	var req struct {
		Maps []string `json:"maps"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		FailWithError(c, http.StatusBadRequest, "参数错误")
		return
	}

	summaries := logic.GetMapSummaries(req.Maps)
	err := logic.PopulateMapProgress(summaries)
	if err != nil {
		log.Printf("read map play progress: %v", err)
	}
	logic.PopulateMapDownloadTimes(summaries)
	c.JSON(http.StatusOK, gin.H{"items": summaries, "play_progress_available": err == nil})
}
