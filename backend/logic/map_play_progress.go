package logic

import (
	"database/sql"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "github.com/glebarez/go-sqlite"
	"l4d2-manager-next/consts"
)

type MapPlayEvent struct {
	Chapter string    `json:"chapter"`
	Kind    string    `json:"kind"`
	Reason  string    `json:"reason,omitempty"`
	At      time.Time `json:"at"`
}

type MapPlayRun struct {
	ID     int64          `json:"id"`
	Status string         `json:"status"`
	Events []MapPlayEvent `json:"events"`
}

type MapPlayProgress struct {
	BestChapter           int `json:"best_chapter"`
	BestCompletedChapters int `json:"best_completed_chapters"`
	records               []mapPlayRow
	FirstMap              string       `json:"first_map"`
	Title                 string       `json:"title"`
	Status                string       `json:"status"`
	CurrentChapter        string       `json:"current_chapter"`
	PlayedChapters        int          `json:"played_chapters"`
	CompletedChapters     int          `json:"completed_chapters"`
	TotalChapters         int          `json:"total_chapters"`
	LastPlayedAt          time.Time    `json:"last_played_at"`
	LastCompletedAt       *time.Time   `json:"last_completed_at"`
	Reason                string       `json:"reason,omitempty"`
	Runs                  []MapPlayRun `json:"runs,omitempty"`
}

type mapPlayRow struct {
	FirstMap string
	Title    string
	Run      int64
	Chapter  string
	Kind     string
	Reason   string
	At       int64
}

func LoadMapPlayProgress(firstMaps []string, history bool) (map[string]MapPlayProgress, error) {
	output := make(map[string]MapPlayProgress)
	if len(firstMaps) == 0 {
		return output, nil
	}
	path, err := filepath.Abs(filepath.Join(consts.AddonsBasePath, "sourcemod", "data", "sqlite", "clist_progress.sq3"))
	if err != nil {
		return nil, err
	}
	if _, err = os.Stat(path); errors.Is(err, os.ErrNotExist) {
		return output, nil
	} else if err != nil {
		return nil, err
	}
	path = filepath.ToSlash(path)
	if filepath.VolumeName(path) != "" {
		path = "/" + path
	}
	uri := url.URL{Scheme: "file", Path: path, RawQuery: "mode=ro&_pragma=busy_timeout(250)"}
	database, err := sql.Open("sqlite", uri.String())
	if err != nil {
		return nil, err
	}
	defer database.Close()
	keys := make([]any, len(firstMaps))
	placeholders := make([]string, len(firstMaps))
	for i, key := range firstMaps {
		keys[i] = strings.ToLower(key)
		placeholders[i] = "?"
	}
	filter := "first_map IN (" + strings.Join(placeholders, ",") + ")"
	query := "SELECT first_map,title,CASE WHEN run=0 THEN id ELSE run END,chapter,kind,reason,at FROM clist_events WHERE " + filter

	rows, err := database.Query(query+" ORDER BY id", keys...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	records := make(map[string][]mapPlayRow)
	for rows.Next() {
		var row mapPlayRow
		if err = rows.Scan(&row.FirstMap, &row.Title, &row.Run, &row.Chapter, &row.Kind, &row.Reason, &row.At); err != nil {
			return nil, err
		}
		records[row.FirstMap] = append(records[row.FirstMap], row)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	for firstMap, events := range records {
		output[firstMap] = summarizeMapPlay(events, history)
	}
	return output, nil
}

func summarizeMapPlay(rows []mapPlayRow, history bool) MapPlayProgress {
	latest := rows[len(rows)-1]
	progress := MapPlayProgress{records: rows, FirstMap: latest.FirstMap, Title: latest.Title, Status: "playing", CurrentChapter: latest.Chapter, Reason: latest.Reason, LastPlayedAt: time.Unix(latest.At, 0).UTC()}
	entered := map[string]bool{}
	cleared := map[string]bool{}
	runs := make(map[int64]int)
	for _, row := range rows {
		at := time.Unix(row.At, 0).UTC()
		if row.Kind == "completed" {
			stamp := at
			progress.LastCompletedAt = &stamp
		}
		status := mapPlayStatus(row.Kind)
		if row.Run == latest.Run {
			if row.Kind == "entered" {
				entered[row.Chapter] = true
			}
			if row.Kind == "chapter" || row.Kind == "completed" {
				cleared[row.Chapter] = true
			}
			progress.Status = status
		}
		if history {
			index, exists := runs[row.Run]
			if !exists {
				index = len(progress.Runs)
				runs[row.Run] = index
				progress.Runs = append(progress.Runs, MapPlayRun{ID: row.Run})
			}
			progress.Runs[index].Status = status
			progress.Runs[index].Events = append(progress.Runs[index].Events, MapPlayEvent{Chapter: row.Chapter, Kind: row.Kind, Reason: row.Reason, At: at})
		}
	}
	progress.PlayedChapters = len(entered)
	progress.CompletedChapters = len(cleared)
	return progress
}

func mapPlayStatus(kind string) string {
	switch kind {
	case "completed", "interrupted", "skipped":
		return kind
	}
	return "playing"
}

func MapCampaignsProgress(campaigns []MapCampaignKey, values map[string]MapPlayProgress) []MapPlayProgress {
	progress := make([]MapPlayProgress, 0, len(campaigns))
	for _, campaign := range campaigns {
		item, exists := values[campaign.FirstMap]
		if !exists {
			continue
		}
		item.TotalChapters = campaign.ChapterCount
		if len(item.records) > 0 {
			applyBestMapProgress(&item, campaign.Chapters)
		}
		progress = append(progress, item)
	}
	return progress
}

func PopulateMapProgress(summaries map[string]MapSummary) error {
	var campaigns []MapCampaignKey
	for _, summary := range summaries {
		campaigns = append(campaigns, summary.CampaignKeys...)
	}
	values, err := LoadMapCampaignProgress(campaigns, false)
	if err != nil {
		return err
	}
	for name, summary := range summaries {
		summary.PlayProgress = MapCampaignsProgress(summary.CampaignKeys, values)
		summaries[name] = summary
	}
	return nil
}

// Compare individual runs; completions from separate attempts never form a win.
func applyBestMapProgress(progress *MapPlayProgress, chapters []string) {
	ordinal := make(map[string]int, len(chapters))
	for i, code := range chapters {
		ordinal[strings.ToLower(code)] = i + 1
	}
	type attempt struct {
		furthest  int
		completed map[string]bool
	}
	attempts := map[int64]*attempt{}
	for _, row := range progress.records {
		a := attempts[row.Run]
		if a == nil {
			a = &attempt{completed: map[string]bool{}}
			attempts[row.Run] = a
		}
		if row.Kind == "entered" || row.Kind == "chapter" || row.Kind == "completed" {
			index := ordinal[strings.ToLower(row.Chapter)]
			if index > a.furthest {
				a.furthest = index
			}
			if index > 0 && (row.Kind == "chapter" || row.Kind == "completed") {
				a.completed[strings.ToLower(row.Chapter)] = true
			}
		}
	}
	for _, a := range attempts {
		if a.furthest > progress.BestChapter || (a.furthest == progress.BestChapter && len(a.completed) > progress.BestCompletedChapters) {
			progress.BestChapter = a.furthest
			progress.BestCompletedChapters = len(a.completed)
		}
	}
}
