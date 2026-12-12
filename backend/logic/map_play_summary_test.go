package logic

import (
	"database/sql"
	"l4d2-manager-next/consts"
	"os"
	"path/filepath"
	"testing"
)

func TestMapSummaryProjectionIncrementalAndRebuild(t *testing.T) {
	oldAddons, oldData := consts.AddonsBasePath, consts.ManagerDataPath
	consts.AddonsBasePath = t.TempDir()
	consts.ManagerDataPath = t.TempDir()
	t.Cleanup(func() { consts.AddonsBasePath = oldAddons; consts.ManagerDataPath = oldData })
	dir := filepath.Join(consts.AddonsBasePath, "sourcemod", "data", "sqlite")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(dir, "clist_progress.sq3"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	exec := func(q string) {
		t.Helper()
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	exec("CREATE TABLE clist_events (id INTEGER PRIMARY KEY, run INTEGER, first_map TEXT, title TEXT, chapter TEXT, kind TEXT, reason TEXT, at INTEGER)")
	exec(`INSERT INTO clist_events VALUES (1,0,'m1','Test','m1','entered','',100),(2,1,'m1','Test','m1','chapter','',101),(3,1,'m1','Test','m4','entered','',102),(4,1,'m1','Test','m4','skipped','admin',103)`)
	campaigns := []MapCampaignKey{{FirstMap: "m1", ChapterCount: 5, Chapters: []string{"m1", "m2", "m3", "m4", "m5"}}}
	load := func() MapPlayProgress {
		t.Helper()
		values, err := LoadMapCampaignProgress(campaigns, false)
		if err != nil {
			t.Fatal(err)
		}
		return values["m1"]
	}
	p := load()
	if p.BestChapter != 4 || p.BestCompletedChapters != 1 || p.Status != "skipped" {
		t.Fatalf("first backfill: %+v", p)
	}
	// Repeated refresh reads an unchanged projection.
	p = load()
	if p.BestChapter != 4 {
		t.Fatal(p)
	}
	exec(`INSERT INTO clist_events VALUES (5,0,'m1','Test','m1','entered','',200),(6,5,'m1','Test','m1','skipped','admin',201)`)
	p = load()
	if p.BestChapter != 4 || p.CompletedChapters != 0 || p.LastPlayedAt.Unix() != 201 {
		t.Fatalf("incremental replay: %+v", p)
	}
	exec(`INSERT INTO clist_events VALUES (7,0,'m1','Test','m5','completed','',300)`)
	p = load()
	if p.LastCompletedAt == nil || p.LastCompletedAt.Unix() != 300 || p.BestChapter != 5 {
		t.Fatalf("win: %+v", p)
	}
	// Simulate restoring an older source database: cursor must rebuild.
	exec("DELETE FROM clist_events WHERE id>4")
	p = load()
	if p.LastCompletedAt != nil || p.BestChapter != 4 {
		t.Fatalf("source restore: %+v", p)
	}
	// Metadata changes invalidate ordinal mapping rather than keeping a stale index.
	campaigns[0].Chapters = []string{"m1", "m4", "m2", "m3", "m5"}
	p = load()
	if p.BestChapter != 2 {
		t.Fatalf("catalog change: %+v", p)
	}
}
