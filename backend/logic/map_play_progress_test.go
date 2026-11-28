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
		if p.Status != "skipped" || p.PlayedChapters != 1 || p.CompletedChapters != 0 || p.LastCompletedAt == nil || p.LastCompletedAt.Unix() != 140 {
			t.Fatalf("unexpected progress: %+v", p)
		}
		if history && (len(p.Runs) != 2 || len(p.Runs[1].Events) != 4 || p.Runs[1].Events[1].Reason != "server_restart") {
			t.Fatalf("unexpected history: %+v", p.Runs)
		}
	}
}
