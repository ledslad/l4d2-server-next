package logic

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"l4d2-manager-next/consts"
)

var mapProgressSummaryMu sync.Mutex

func MapProgressSourcePath() string {
	return filepath.Join(consts.AddonsBasePath, "sourcemod", "data", "sqlite", "clist_progress.sq3")
}

type mapRunAggregate struct {
	Furthest int             `json:"furthest"`
	Entered  map[string]bool `json:"entered"`
	Cleared  map[string]bool `json:"cleared"`
}

// The plugin owns the append-only event database. Manager owns this rebuildable
// SQLite projection: one compact campaign summary and one aggregate per run.
// Only events after the saved cursor are read during ordinary list refreshes.
func LoadMapCampaignProgress(campaigns []MapCampaignKey, history bool) (map[string]MapPlayProgress, error) {
	keys := make([]string, 0, len(campaigns))
	for _, c := range campaigns {
		keys = append(keys, c.FirstMap)
	}
	if history {
		return LoadMapPlayProgress(keys, true)
	}
	output := make(map[string]MapPlayProgress)
	if len(campaigns) == 0 {
		return output, nil
	}
	sourcePath, err := filepath.Abs(MapProgressSourcePath())
	if err != nil {
		return nil, err
	}
	if _, err = os.Stat(sourcePath); errors.Is(err, os.ErrNotExist) {
		return output, nil
	} else if err != nil {
		return nil, err
	}
	sourceURI := filepath.ToSlash(sourcePath)
	if filepath.VolumeName(sourcePath) != "" {
		sourceURI = "/" + sourceURI
	}
	uri := url.URL{Scheme: "file", Path: sourceURI, RawQuery: "mode=ro&_pragma=busy_timeout(250)"}
	source, err := sql.Open("sqlite", uri.String())
	if err != nil {
		return nil, err
	}
	defer source.Close()
	mapProgressSummaryMu.Lock()
	defer mapProgressSummaryMu.Unlock()
	if err = os.MkdirAll(consts.ManagerDataPath, 0755); err != nil {
		return nil, err
	}
	cache, err := sql.Open("sqlite", filepath.Join(consts.ManagerDataPath, "map_play_summary.db"))
	if err != nil {
		return nil, err
	}
	defer cache.Close()
	for _, query := range []string{
		"PRAGMA busy_timeout=2000",
		"CREATE TABLE IF NOT EXISTS campaigns (first_map TEXT PRIMARY KEY, signature TEXT NOT NULL, cursor INTEGER NOT NULL, anchor TEXT NOT NULL, summary TEXT NOT NULL)",
		"CREATE TABLE IF NOT EXISTS runs (first_map TEXT NOT NULL, run INTEGER NOT NULL, aggregate TEXT NOT NULL, PRIMARY KEY(first_map,run))",
	} {
		if _, err = cache.Exec(query); err != nil {
			return nil, err
		}
	}
	for _, campaign := range campaigns {
		if _, done := output[campaign.FirstMap]; done {
			continue
		}
		summary, exists, err := updateMapCampaignSummary(source, cache, sourcePath, campaign)
		if err != nil {
			return nil, err
		}
		if exists {
			output[campaign.FirstMap] = summary
		}
	}
	return output, nil
}

func updateMapCampaignSummary(source, cache *sql.DB, sourcePath string, campaign MapCampaignKey) (MapPlayProgress, bool, error) {
	var p MapPlayProgress
	var latestID int64
	if err := source.QueryRow("SELECT coalesce(max(id),0) FROM clist_events WHERE first_map=?", campaign.FirstMap).Scan(&latestID); err != nil {
		return p, false, err
	}
	if latestID == 0 {
		return p, false, nil
	}
	encoded, err := json.Marshal(campaign.Chapters)
	if err != nil {
		return p, false, err
	}
	signature := sourcePath + "\n" + string(encoded)
	var savedSignature, anchor, summary string
	var cursor int64
	err = cache.QueryRow("SELECT signature,cursor,anchor,summary FROM campaigns WHERE first_map=?", campaign.FirstMap).Scan(&savedSignature, &cursor, &anchor, &summary)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return p, false, err
	}
	reset := errors.Is(err, sql.ErrNoRows) || savedSignature != signature || cursor > latestID
	if !reset && cursor > 0 {
		row, err := readMapEvent(source, cursor)
		if errors.Is(err, sql.ErrNoRows) {
			reset = true
		} else if err != nil {
			return p, false, err
		} else {
			value, _ := json.Marshal(row)
			reset = string(value) != anchor
		}
	}
	if !reset {
		if err = json.Unmarshal([]byte(summary), &p); err != nil {
			return p, false, fmt.Errorf("decode campaign summary: %w", err)
		}
	}
	if !reset && cursor == latestID {
		return p, true, nil
	}
	tx, err := cache.Begin()
	if err != nil {
		return p, false, err
	}
	defer tx.Rollback()
	if reset {
		p = MapPlayProgress{}
		cursor = 0
		if _, err = tx.Exec("DELETE FROM runs WHERE first_map=?", campaign.FirstMap); err != nil {
			return p, false, err
		}
	}
	rows, err := source.Query("SELECT id,first_map,title,CASE WHEN run=0 THEN id ELSE run END,chapter,kind,reason,at FROM clist_events WHERE first_map=? AND id>? AND id<=? ORDER BY id", campaign.FirstMap, cursor, latestID)
	if err != nil {
		return p, false, err
	}
	defer rows.Close()
	ordinals := map[string]int{}
	for index, code := range campaign.Chapters {
		ordinals[strings.ToLower(code)] = index + 1
	}
	aggregates := map[int64]*mapRunAggregate{}
	for rows.Next() {
		var id int64
		var row mapPlayRow
		if err = rows.Scan(&id, &row.FirstMap, &row.Title, &row.Run, &row.Chapter, &row.Kind, &row.Reason, &row.At); err != nil {
			return p, false, err
		}
		a := aggregates[row.Run]
		if a == nil {
			a = &mapRunAggregate{Entered: map[string]bool{}, Cleared: map[string]bool{}}
			var raw string
			err = tx.QueryRow("SELECT aggregate FROM runs WHERE first_map=? AND run=?", campaign.FirstMap, row.Run).Scan(&raw)
			if err == nil {
				if err = json.Unmarshal([]byte(raw), a); err != nil {
					return p, false, err
				}
			} else if !errors.Is(err, sql.ErrNoRows) {
				return p, false, err
			}
			aggregates[row.Run] = a
		}
		chapter := strings.ToLower(row.Chapter)
		if row.Kind == "entered" {
			a.Entered[chapter] = true
		}
		if row.Kind == "chapter" || row.Kind == "completed" {
			a.Cleared[chapter] = true
		}
		if row.Kind == "entered" || row.Kind == "chapter" || row.Kind == "completed" {
			if index := ordinals[chapter]; index > a.Furthest {
				a.Furthest = index
			}
		}
		knownCleared := 0
		for code := range a.Cleared {
			if ordinals[code] > 0 {
				knownCleared++
			}
		}
		if a.Furthest > p.BestChapter || (a.Furthest == p.BestChapter && knownCleared > p.BestCompletedChapters) {
			p.BestChapter = a.Furthest
			p.BestCompletedChapters = knownCleared
		}
		p.FirstMap = row.FirstMap
		p.Title = row.Title
		p.Status = mapPlayStatus(row.Kind)
		p.CurrentChapter = row.Chapter
		p.Reason = row.Reason
		p.PlayedChapters = len(a.Entered)
		p.CompletedChapters = len(a.Cleared)
		p.TotalChapters = campaign.ChapterCount
		p.LastPlayedAt = time.Unix(row.At, 0).UTC()
		if row.Kind == "completed" {
			stamp := time.Unix(row.At, 0).UTC()
			p.LastCompletedAt = &stamp
		}
		value, err := json.Marshal(row)
		if err != nil {
			return p, false, err
		}
		anchor = string(value)
		cursor = id
	}
	if err = rows.Err(); err != nil {
		return p, false, err
	}
	for run, a := range aggregates {
		raw, err := json.Marshal(a)
		if err != nil {
			return p, false, err
		}
		if _, err = tx.Exec("INSERT OR REPLACE INTO runs(first_map,run,aggregate) VALUES(?,?,?)", campaign.FirstMap, run, string(raw)); err != nil {
			return p, false, err
		}
	}
	value, err := json.Marshal(p)
	if err != nil {
		return p, false, err
	}
	if _, err = tx.Exec("INSERT OR REPLACE INTO campaigns(first_map,signature,cursor,anchor,summary) VALUES(?,?,?,?,?)", campaign.FirstMap, signature, cursor, anchor, string(value)); err != nil {
		return p, false, err
	}
	if err = tx.Commit(); err != nil {
		return p, false, err
	}
	return p, true, nil
}

func readMapEvent(source *sql.DB, id int64) (mapPlayRow, error) {
	var row mapPlayRow
	err := source.QueryRow("SELECT first_map,title,CASE WHEN run=0 THEN id ELSE run END,chapter,kind,reason,at FROM clist_events WHERE id=?", id).Scan(&row.FirstMap, &row.Title, &row.Run, &row.Chapter, &row.Kind, &row.Reason, &row.At)
	return row, err
}
