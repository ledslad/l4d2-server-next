package controller

import (
	"l4d2-manager-next/logic"
	"log"
	"net/http"

	"github.com/gin-gonic/gin"
)

func GetMapSummaries(c *gin.Context) {
	var req struct {
		Maps []string `json:"maps"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		FailWithError(c, http.StatusBadRequest, "参数错误")
		return
	}

	summaries := logic.GetMapSummaries(req.Maps)
	if err := logic.PopulateMapProgress(summaries); err != nil {
		log.Printf("read map play progress: %v", err)
	}
	logic.PopulateMapDownloadTimes(summaries)
	c.JSON(http.StatusOK, gin.H{"items": summaries})
}
