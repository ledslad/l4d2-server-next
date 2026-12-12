package logic

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	"l4d2-manager-next/consts"
)

func TestMapPlayProgressKeepsOlderCompletionAfterRestartOrSkip(t *testing.T) {
	old := consts.AddonsBasePath
	consts.AddonsBasePath = t.TempDir()
	t.Cleanup(func() { consts.AddonsBasePath = old })
	dir := filepath.Join(consts.AddonsBasePath, "sourcemod", "data", "sqlite")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	fixture, err := sql.Open("sqlite", filepath.Join(dir, "clist_progress.sq3"))
	if err != nil {
		t.Fatal(err)
	}
	for _, query := range []string{
		"CREATE TABLE clist_events (id INTEGER PRIMARY KEY, run INTEGER, first_map TEXT, title TEXT, chapter TEXT, kind TEXT, reason TEXT, at INTEGER)",
		`INSERT INTO clist_events VALUES
   (1,0,'map1','Campaign','map1','entered','',100),
   (2,1,'map1','Campaign','map1','chapter','',120),
   (3,1,'map1','Campaign','map2','entered','',121),
   (4,1,'map1','Campaign','map2','completed','',140),
   (5,0,'map1','Campaign','map1','entered','',200),
   (6,5,'map1','Campaign','map1','interrupted','server_restart',220),
   (7,5,'map1','Campaign','map1','entered','',240),
   (8,5,'map1','Campaign','map1','skipped','admin',250)`,
	} {
		if _, err := fixture.Exec(query); err != nil {
			t.Fatal(err)
		}
	}
	if err := fixture.Close(); err != nil {
		t.Fatal(err)
	}
	for _, history := range []bool{false, true} {
		values, err := LoadMapPlayProgress([]string{"MAP1"}, history)
		if err != nil {
			t.Fatal(err)
		}
		p := values["map1"]
		enriched := MapCampaignsProgress([]MapCampaignKey{{FirstMap: "map1", ChapterCount: 2, Chapters: []string{"map1", "map2"}}}, values)
		if len(enriched) != 1 || enriched[0].BestChapter != 2 {
			t.Fatalf("summary dropped older run: %+v", enriched)
		}
		if p.Status != "skipped" || p.PlayedChapters != 1 || p.CompletedChapters != 0 || p.LastCompletedAt == nil || p.LastCompletedAt.Unix() != 140 {
			t.Fatalf("unexpected progress: %+v", p)
		}
		if history && (len(p.Runs) != 2 || len(p.Runs[1].Events) != 4 || p.Runs[1].Events[1].Reason != "server_restart") {
			t.Fatalf("unexpected history: %+v", p.Runs)
		}
	}
}

func TestBestProgressSurvivesLaterSkip(t *testing.T) {
	rows := []mapPlayRow{
		{FirstMap: "m1", Run: 1, Chapter: "m1", Kind: "entered", At: 100},
		{FirstMap: "m1", Run: 1, Chapter: "m1", Kind: "chapter", At: 101},
		{FirstMap: "m1", Run: 1, Chapter: "m2", Kind: "chapter", At: 102},
		{FirstMap: "m1", Run: 1, Chapter: "m3", Kind: "chapter", At: 103},
		{FirstMap: "m1", Run: 1, Chapter: "m4", Kind: "entered", At: 104},
		{FirstMap: "m1", Run: 1, Chapter: "m4", Kind: "skipped", At: 105},
		{FirstMap: "m1", Run: 7, Chapter: "m1", Kind: "entered", At: 200},
		{FirstMap: "m1", Run: 7, Chapter: "m1", Kind: "skipped", At: 201},
	}
	p := summarizeMapPlay(rows, false)
	applyBestMapProgress(&p, []string{"m1", "m2", "m3", "m4", "m5"})
	if p.BestChapter != 4 || p.BestCompletedChapters != 3 || p.LastCompletedAt != nil || p.Status != "skipped" || p.CompletedChapters != 0 {
		t.Fatalf("best and latest got mixed: %+v", p)
	}
	// Jumping directly to chapter four must not imply the first three were cleared.
	p = summarizeMapPlay([]mapPlayRow{{Run: 1, Chapter: "m4", Kind: "entered"}, {Run: 2, Chapter: "m1", Kind: "chapter"}}, false)
	applyBestMapProgress(&p, []string{"m1", "m2", "m3", "m4", "m5"})
	if p.BestChapter != 4 || p.BestCompletedChapters != 0 || p.LastCompletedAt != nil {
		t.Fatalf("invented completions: %+v", p)
	}
}

func TestBestProgressSummaryAndDetailAgree(t *testing.T) {
	// Both API shapes must retain the best attempt, not just the latest run.
	rows := []mapPlayRow{{Run: 1, Chapter: "m3", Kind: "entered"}, {Run: 1, Chapter: "m3", Kind: "completed", At: 100}, {Run: 3, Chapter: "m1", Kind: "entered", At: 200}, {Run: 3, Chapter: "m1", Kind: "interrupted", Reason: "empty", At: 201}}
	for _, history := range []bool{false, true} {
		p := summarizeMapPlay(rows, history)
		applyBestMapProgress(&p, []string{"m1", "m2", "m3"})
		if p.BestChapter != 3 || p.LastCompletedAt == nil || p.LastCompletedAt.Unix() != 100 || p.Status != "interrupted" || p.Reason != "empty" {
			t.Fatalf("history=%v: %+v", history, p)
		}
	}
}
