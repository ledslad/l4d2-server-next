package controller

import (
	"errors"
	"l4d2-manager-next/logic"
	"l4d2-manager-next/pkg/vpkmission"
	"log"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
)

func GetMapMissionDetail(c *gin.Context) {
	mapName := strings.TrimSpace(c.PostForm("map"))
	if mapName == "" {
		FailWithError(c, http.StatusBadRequest, "地图名称不能为空")
		return
	}

	campaigns, err := logic.GetMapMissionDetail(mapName)
	workshop := loadMapWorkshopMeta(mapName)
	if err != nil {
		if !errors.Is(err, vpkmission.ErrNoMissionFiles) || workshop == nil {
			FailWithError(c, http.StatusBadRequest, "解析地图详情失败: %v", err)
			return
		}
		campaigns = []*logic.Campaign{}
	}

	keys := logic.MapCampaignKeys(campaigns)
	codes := make([]string, 0, len(keys))
	for _, campaign := range keys {
		codes = append(codes, campaign.FirstMap)
	}
	progress, err := logic.LoadMapPlayProgress(codes, true)
	if err != nil {
		log.Printf("read map play history: %v", err)
	}
	c.JSON(http.StatusOK, gin.H{
		"name":                    mapName,
		"campaigns":               campaigns,
		"workshop":                workshop,
		"play_progress":           logic.MapCampaignsProgress(keys, progress),
		"play_progress_available": err == nil,
	})
}

func loadMapWorkshopMeta(mapName string) *logic.WorkshopMeta {
	meta, err := logic.LoadMapWorkshopMeta(mapName)
	if err != nil {
		return nil
	}
	return meta
}
