package controller

import (
	"errors"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"l4d2-manager-next/consts"
	"l4d2-manager-next/logic"
)

var (
	publicProgressRead = pollReader(loadPublicProgress)
	publicStatusRead   = pollReader(loadPublicServerStatus)
	PublicMapProgress  = pollHandler(publicProgressRead)
	PublicServerStatus = pollHandler(publicStatusRead)
)

// Each endpoint coalesces concurrent polls independently. Never carry a cached
// response across an allowlist change, even if the change occurred mid-query.
func publicPoll(load func(logic.MapSyncPolicy) (gin.H, error)) gin.HandlerFunc {
	return pollHandler(pollReader(load))
}

func pollReader(load func(logic.MapSyncPolicy) (gin.H, error)) func() (int, gin.H) {
	var mu sync.Mutex
	var revision uint64
	var expires time.Time
	var result gin.H
	var code int
	read := func() (int, gin.H) {
		mu.Lock()
		defer mu.Unlock()
		policy := logic.GetMapSyncPolicy()
		if revision != policy.Revision || !time.Now().Before(expires) {
			data, err := load(policy)
			revision = policy.Revision
			if err != nil || logic.GetMapSyncPolicy().Revision != revision {
				code, result = http.StatusServiceUnavailable, gin.H{"detail": "temporarily unavailable"}
				expires = time.Now().Add(2 * time.Second)
			} else {
				data["generated_at"] = serviceNow()
				code, result = http.StatusOK, data
				expires = time.Now().Add(10 * time.Second)
			}
		}
		return code, result
	}
	return read
}

func pollHandler(read func() (int, gin.H)) gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Header("Cache-Control", "no-store")
		status, payload := read()
		c.JSON(status, payload)
	}
}

// No snapshot, deleted records, gallery or hash work on the polling path.
func publicPlayMaps(policy logic.MapSyncPolicy) ([]string, map[string]logic.MapSummary, error) {
	logic.MapLifecycleMutex.RLock()
	defer logic.MapLifecycleMutex.RUnlock()
	names, err := serviceInstalledNames()
	if err != nil {
		return nil, nil, err
	}
	visible := names[:0]
	for _, name := range names {
		if policy.Enabled {
			if policy.Entries[name] == "" {
				continue
			}
			candidate, _, err := mapSyncCandidateFor(name)
			if err != nil && !os.IsNotExist(err) {
				return nil, nil, err
			}
			if candidate.EntryID != policy.Entries[name] {
				continue
			}
		} else {
			info, err := os.Lstat(filepath.Join(consts.AddonsBasePath, name))
			if os.IsNotExist(err) {
				continue
			}
			if err != nil {
				return nil, nil, err
			}
			if !info.Mode().IsRegular() || info.Size() == 0 {
				continue
			}
		}
		visible = append(visible, name)
	}
	return visible, logic.GetMapSummaries(visible), nil
}

func loadPublicProgress(policy logic.MapSyncPolicy) (gin.H, error) {
	names, summaries, err := publicPlayMaps(policy)
	if err != nil {
		return nil, err
	}
	_, err = os.Stat(logic.MapProgressSourcePath())
	if err == nil {
		err = logic.PopulateMapProgress(summaries)
	}
	if err != nil && !os.IsNotExist(err) {
		log.Printf("read public map progress: %v", err)
	}
	maps := make([]gin.H, 0, len(names))
	for _, name := range names {
		summary := summaries[name]
		records := make([]gin.H, 0, len(summary.PlayProgress))
		for _, p := range summary.PlayProgress {
			records = append(records, gin.H{
				"first_map": p.FirstMap, "status": p.Status, "current_chapter": p.CurrentChapter,
				"completed_chapters": p.CompletedChapters, "total_chapters": p.TotalChapters,
				"best_chapter": p.BestChapter, "best_completed_chapters": p.BestCompletedChapters,
				"last_played_at": p.LastPlayedAt, "last_completed_at": p.LastCompletedAt,
			})
		}
		maps = append(maps, gin.H{
			"id": strings.TrimSuffix(name, filepath.Ext(name)), "play_progress": records,
			"play_progress_available": err == nil && summary.Error == "" && len(summary.CampaignKeys) > 0,
		})
	}
	return gin.H{"maps": maps, "play_progress_available": err == nil}, nil
}

func loadPublicServerStatus(policy logic.MapSyncPolicy) (gin.H, error) {
	conn, err := getRconConnection()
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	text, err := conn.Execute("status")
	if err != nil {
		return nil, err
	}
	return publicStatusFromText(text, policy)
}

func publicStatusFromText(text string, policy logic.MapSyncPolicy) (gin.H, error) {
	s := logic.ParseStatusSummary(text)
	fields := strings.Fields(s.Map)
	if s.MaxPlayers <= 0 || len(fields) == 0 {
		return nil, errors.New("incomplete server status")
	}
	code := strings.TrimSuffix(strings.TrimPrefix(strings.ToLower(fields[0]), "maps/"), ".bsp")
	out := gin.H{"online": true, "players": s.PlayerCount, "max_players": s.MaxPlayers,
		"map": "", "map_id": "", "map_title": "", "campaign_first_map": "", "chapter": 0, "chapter_count": 0}
	if chapter, ok := logic.OfficialChapter(code); ok {
		out["map"], out["map_title"], out["campaign_first_map"] = code, chapter.Title, chapter.FirstMap
		out["chapter"], out["chapter_count"] = chapter.Index, chapter.Total
		return out, nil
	}
	names, summaries, err := publicPlayMaps(policy)
	if err != nil {
		log.Printf("read public campaign index: %v", err)
		return out, nil // Server counts are independent of the optional campaign index.
	}
	var match logic.MapCampaignKey
	var id string
	var index int
	for _, name := range names {
		for _, campaign := range summaries[name].CampaignKeys {
			i := slices.Index(campaign.Chapters, code)
			if i < 0 {
				continue
			}
			if id != "" {
				return out, nil // Ambiguous code: never guess a VPK.
			}
			match, id, index = campaign, strings.TrimSuffix(name, filepath.Ext(name)), i+1
		}
	}
	if id != "" {
		out["map"], out["map_id"], out["map_title"] = code, id, match.Title
		out["campaign_first_map"], out["chapter"], out["chapter_count"] = match.FirstMap, index, match.ChapterCount
	}
	return out, nil
}
