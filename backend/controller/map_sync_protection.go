package controller

import (
	"context"
	"errors"
	"fmt"
	"l4d2-manager-next/logic"
	"net/http"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
)

const mapSyncProtectionVersion = "v1"
const maxMapSyncProtectionRules = 5000

func normalizeMapSyncProtectionRule(input string) (string, error) {
	value := strings.TrimSpace(input)
	if allServiceDigits(value) {
		if id, err := strconv.ParseInt(value, 10, 64); err == nil && id >= 100000 {
			return strconv.FormatInt(id, 10), nil
		}
	}
	if !strings.EqualFold(filepath.Ext(value), ".vpk") {
		value += ".vpk"
	}
	if len(value) <= 4 || len(value) > 240 || strings.ContainsAny(value, "<>:\"/\\|?*") ||
		strings.ContainsFunc(value, func(ch rune) bool { return ch < 32 }) {
		return "", errors.New("请输入有效的工坊 ID 或 VPK 文件名")
	}
	base := strings.ToUpper(strings.SplitN(value, ".", 2)[0])
	switch base {
	case "CON", "PRN", "AUX", "NUL":
		return "", errors.New("请输入有效的 VPK 文件名")
	}
	if len(base) == 4 && (strings.HasPrefix(base, "COM") || strings.HasPrefix(base, "LPT")) && base[3] >= '0' && base[3] <= '9' {
		return "", errors.New("请输入有效的 VPK 文件名")
	}
	return value, nil
}

func GetMapSyncProtection(c *gin.Context) {
	if c.GetString("role") != "admin" {
		FailWithError(c, http.StatusForbidden, "需要管理员权限")
		return
	}
	c.JSON(http.StatusOK, gin.H{"protection": logic.GetMapSyncProtection(), "approval": logic.GetMapSyncPolicy()})
}

func PreviewMapSyncProtection(c *gin.Context) {
	if c.GetString("role") != "admin" {
		FailWithError(c, http.StatusForbidden, "需要管理员权限")
		return
	}
	var request struct {
		Input          string `json:"input"`
		LookupWorkshop bool   `json:"lookup_workshop"`
	}
	if err := c.ShouldBindJSON(&request); err != nil {
		FailWithError(c, http.StatusBadRequest, "请输入工坊 ID 或 VPK 文件名")
		return
	}
	rule, err := normalizeMapSyncProtectionRule(request.Input)
	if err != nil {
		FailWithError(c, http.StatusBadRequest, "%s", err)
		return
	}
	candidates, err := mapSyncCandidates()
	if err != nil {
		FailWithError(c, http.StatusServiceUnavailable, "读取已安装的 VPK 失败：%v", err)
		return
	}
	type option struct {
		Value        string                          `json:"value"`
		Matches      []mapSyncCandidate              `json:"matches"`
		Details      *logic.MapSyncProtectionDetails `json:"details,omitempty"`
		WorkshopMiss bool                            `json:"workshop_miss,omitempty"`
	}
	primary := option{Value: rule, Matches: []mapSyncCandidate{}}
	numeric := option{Value: strings.TrimSpace(request.Input) + ".vpk", Matches: []mapSyncCandidate{}}
	for _, candidate := range candidates {
		if strings.EqualFold(candidate.Filename, rule) || candidate.WorkshopID == rule {
			primary.Matches = append(primary.Matches, candidate)
		}
		if allServiceDigits(rule) && strings.EqualFold(candidate.Filename, numeric.Value) {
			numeric.Matches = append(numeric.Matches, candidate)
		}
	}
	if request.LookupWorkshop && allServiceDigits(rule) {
		ctx, cancel := context.WithTimeout(c.Request.Context(), 8*time.Second)
		defer cancel()
		item, err := logic.LookupWorkshopItem(ctx, rule)
		if err != nil || (item.Title == "" && item.Filename == "") {
			primary.WorkshopMiss = true
		} else {
			primary.Details = &logic.MapSyncProtectionDetails{Title: item.Title, Filename: item.Filename}
		}
	}
	options := []option{primary}
	if len(numeric.Matches) > 0 {
		options = append(options, numeric)
	}
	c.JSON(http.StatusOK, options)
}

func SetMapSyncProtection(c *gin.Context) {
	if c.GetString("role") != "admin" {
		FailWithError(c, http.StatusForbidden, "需要管理员权限")
		return
	}
	var request struct {
		Rules    []string                                  `json:"rules"`
		Revision *uint64                                   `json:"revision"`
		Details  map[string]logic.MapSyncProtectionDetails `json:"details"`
	}
	if err := c.ShouldBindJSON(&request); err != nil || request.Rules == nil || request.Revision == nil || len(request.Rules) > maxMapSyncProtectionRules {
		FailWithError(c, http.StatusBadRequest, "请提供有效的保护名单和版本")
		return
	}
	rules := make([]string, 0, len(request.Rules))
	for _, input := range request.Rules {
		rule, err := normalizeMapSyncProtectionRule(input)
		if err != nil {
			FailWithError(c, http.StatusBadRequest, "%s", err)
			return
		}
		if !slices.ContainsFunc(rules, func(existing string) bool { return strings.EqualFold(rule, existing) }) {
			rules = append(rules, rule)
		}
	}
	slices.Sort(rules)
	details := make(map[string]logic.MapSyncProtectionDetails)
	for _, rule := range rules {
		if detail, ok := request.Details[rule]; ok {
			detail.Title = strings.TrimSpace(detail.Title)
			detail.Filename = strings.TrimSpace(detail.Filename)
			if len(detail.Title) > 512 || len(detail.Filename) > 512 {
				FailWithError(c, http.StatusBadRequest, "保护条目的名称或文件名过长")
				return
			}
			details[rule] = detail
		}
	}
	defer LogOp(c, fmt.Sprintf("更新地图同步保护，条目=%d", len(rules)))()
	saved, err := logic.SetMapSyncProtection(logic.MapSyncProtection{Rules: rules, Revision: *request.Revision, Details: details})
	if errors.Is(err, logic.ErrMapSyncPolicyChanged) {
		FailWithError(c, http.StatusConflict, "同步保护名单已被修改，请刷新后重试")
		return
	}
	if err != nil {
		FailWithError(c, http.StatusInternalServerError, "保存同步保护名单失败：%v", err)
		return
	}
	c.JSON(http.StatusOK, saved)
}
