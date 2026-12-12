package controller

import (
	"fmt"
	"l4d2-manager-next/logic"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
)

var (
	getMapQueueSnapshot   = logic.GetMapQueueSnapshot
	executeMapQueueAction = logic.ExecuteMapQueueAction
)

type mapQueueAddRequest struct {
	Map      string `json:"map" binding:"required"`
	Position string `json:"position" binding:"required"`
}

type mapQueueMapRequest struct {
	Map string `json:"map" binding:"required"`
}

type mapQueueStartRequest struct {
	Mode string `json:"mode" binding:"required"`
}

func GetMapQueueSnapshot(c *gin.Context) {
	snapshot, err := getMapQueueSnapshot()
	if err != nil {
		respondMapQueueError(c, err)
		return
	}
	c.JSON(http.StatusOK, snapshot)
}

func AddMapQueueItem(c *gin.Context) {
	var request mapQueueAddRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		FailWithError(c, http.StatusBadRequest, "地图代码和加入位置不能为空")
		return
	}
	defer LogOp(c, fmt.Sprintf("地图待办队列添加: %s (%s)", request.Map, request.Position))()

	var kind logic.MapQueueActionKind
	switch request.Position {
	case "front":
		kind = logic.MapQueueActionAddFront
	case "back":
		kind = logic.MapQueueActionAddBack
	default:
		FailWithError(c, http.StatusBadRequest, "加入位置只能是 front 或 back")
		return
	}
	performMapQueueAction(c, kind, request.Map)
}

func RemoveMapQueueItems(c *gin.Context) {
	var request mapQueueMapRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		FailWithError(c, http.StatusBadRequest, "地图代码不能为空")
		return
	}
	defer LogOp(c, "地图待办队列删除全部同名项: "+request.Map)()
	performMapQueueAction(c, logic.MapQueueActionRemove, request.Map)
}

func StartMapQueue(c *gin.Context) {
	var request mapQueueStartRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		FailWithError(c, http.StatusBadRequest, "启动模式不能为空")
		return
	}
	defer LogOp(c, "启动地图待办队列: "+request.Mode)()

	var kind logic.MapQueueActionKind
	switch request.Mode {
	case "now":
		kind = logic.MapQueueActionRun
	case "after_campaign":
		kind = logic.MapQueueActionRunAfter
	default:
		FailWithError(c, http.StatusBadRequest, "启动模式只能是 now 或 after_campaign")
		return
	}
	performMapQueueAction(c, kind, "")
}

func SkipMapQueueItem(c *gin.Context) {
	defer LogOp(c, "跳过地图待办队列当前地图")()
	performMapQueueAction(c, logic.MapQueueActionSkip, "")
}

func PauseMapQueue(c *gin.Context) {
	defer LogOp(c, "暂停地图待办队列")()
	performMapQueueAction(c, logic.MapQueueActionPause, "")
}

func ClearMapQueue(c *gin.Context) {
	defer LogOp(c, "清空并停止地图待办队列")()
	performMapQueueAction(c, logic.MapQueueActionClear, "")
}

func ReplaceMapQueue(c *gin.Context) {
	var request struct {
		Maps []string `json:"maps" binding:"required"`
	}
	if c.GetHeader("X-Map-Queue-Revision") == "" || c.ShouldBindJSON(&request) != nil {
		FailWithError(c, http.StatusBadRequest, "缺少待播放列表或队列版本")
		return
	}
	for _, code := range request.Maps {
		if err := logic.ValidateMapQueueMapToken(code); err != nil {
			respondMapQueueError(c, err)
			return
		}
	}
	defer LogOp(c, fmt.Sprintf("保存战役队列顺序 (%d)", len(request.Maps)))()
	performMapQueueAction(c, logic.MapQueueActionReplace, strings.Join(request.Maps, " "))
}

func performMapQueueAction(c *gin.Context, kind logic.MapQueueActionKind, mapName string) {
	var response logic.MapQueueActionResponse
	var err error
	if header := c.GetHeader("X-Map-Queue-Revision"); header != "" {
		revision, parseErr := strconv.Atoi(header)
		if parseErr != nil {
			FailWithError(c, http.StatusBadRequest, "队列版本无效")
			return
		}
		response, err = logic.ExecuteMapQueueRevision(kind, mapName, &revision)
	} else {
		response, err = executeMapQueueAction(kind, mapName)
	}
	if err != nil {
		respondMapQueueError(c, err)
		return
	}
	c.JSON(http.StatusOK, response)
}

func respondMapQueueError(c *gin.Context, err error) {
	status := http.StatusInternalServerError
	if kind, ok := logic.GetMapQueueErrorKind(err); ok {
		switch kind {
		case logic.MapQueueErrorInvalid:
			status = http.StatusBadRequest
		case logic.MapQueueErrorRCON:
			status = http.StatusServiceUnavailable
		case logic.MapQueueErrorProtocol:
			status = http.StatusBadGateway
		case logic.MapQueueErrorRejected:
			status = http.StatusConflict
		}
	}
	FailWithError(c, status, "%v", err)
}

func PreviewMapQueue(c *gin.Context) {
	var request struct {
		Scope    string `json:"scope"`
		Order    string `json:"order"`
		Revision *int   `json:"revision"`
	}
	if c.ShouldBindJSON(&request) != nil || request.Revision == nil {
		FailWithError(c, http.StatusBadRequest, "缺少生成参数或队列版本")
		return
	}
	preview, err := logic.PreviewMapQueue(request.Scope, request.Order, *request.Revision)
	if err != nil {
		respondMapQueueError(c, err)
		return
	}
	c.JSON(http.StatusOK, preview)
}

func ApplyGeneratedMapQueue(c *gin.Context) {
	var request struct {
		Token int    `json:"token"`
		Mode  string `json:"mode"`
	}
	if c.GetHeader("X-Map-Queue-Revision") == "" || c.ShouldBindJSON(&request) != nil {
		FailWithError(c, http.StatusBadRequest, "缺少生成预览或队列版本")
		return
	}
	defer LogOp(c, "生成地图待办队列: "+request.Mode)()
	performMapQueueAction(c, logic.MapQueueActionGenerated, fmt.Sprintf("%d %s", request.Token, request.Mode))
}
