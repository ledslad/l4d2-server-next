package controller

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/gin-gonic/gin"
	"l4d2-manager-next/consts"
	"l4d2-manager-next/logic"
)

func setupPublicPlay(t *testing.T) string {
	t.Helper()
	root, addons := setupRemoveTestPaths(t)
	old := consts.ManagerConfigPath
	consts.ManagerConfigPath = filepath.Join(root, "manager_config.json")
	logic.LoadManagerConfig()
	t.Cleanup(func() { consts.ManagerConfigPath = old; logic.LoadManagerConfig() })
	data := mapImportVPK(t, map[string][]byte{
		"missions/one.txt": []byte(`"mission" { "DisplayTitle" "First" "modes" { "coop" { "1" { "Map" "one_a" } } } }`),
		"missions/two.txt": []byte(`"mission" { "DisplayTitle" "Second" "modes" { "coop" { "1" { "Map" "two_a" } "2" { "Map" "two_b" } } } }`),
	})
	if err := os.WriteFile(filepath.Join(addons, "public-pack.vpk"), data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(consts.MapListFilePath, []byte("public-pack.vpk\nmissing.vpk\n"), 0600); err != nil {
		t.Fatal(err)
	}
	return addons
}

func TestPublicPlayHistory(t *testing.T) {
	setupPublicPlay(t)
	router := gin.New()
	router.GET("/api/public/maps/:id/detail", PublicMapDetail)
	router.GET("/api/public/maps/deleted", ServicePublicDeletedMaps)
	get := func(handler gin.HandlerFunc) string {
		t.Helper()
		w := httptest.NewRecorder()
		ctx, _ := gin.CreateTestContext(w)
		ctx.Request = httptest.NewRequest("GET", "/api/public/maps/progress", nil)
		handler(ctx)
		if w.Code != 200 || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatal(w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	if raw := get(publicPoll(loadPublicProgress)); !strings.Contains(raw, `"play_progress_available":false`) || strings.Contains(raw, "missing") {
		t.Fatal(raw)
	}
	path := logic.MapProgressSourcePath()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TABLE clist_events (id INTEGER PRIMARY KEY, run INTEGER, first_map TEXT, title TEXT, chapter TEXT, kind TEXT, reason TEXT, at INTEGER)`); err != nil {
		t.Fatal(err)
	}
	if raw := get(publicPoll(loadPublicProgress)); !strings.Contains(raw, `"play_progress":[]`) || strings.Contains(raw, `"play_progress_available":false`) {
		t.Fatal(raw)
	}
	if _, err := db.Exec(`INSERT INTO clist_events VALUES (1,1,'two_a','private title','two_a','entered','',100),(2,1,'two_a','private title','two_b','completed','private reason',101),(3,2,'hidden_a','secret','hidden_a','entered','',102)`); err != nil {
		t.Fatal(err)
	}
	handler := publicPoll(loadPublicProgress)
	router.GET("/api/public/maps/progress", handler)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest("GET", "/api/public/maps/progress", nil))
	raw := w.Body.String()
	var result struct {
		Maps []struct {
			ID       string
			Progress []logic.MapPlayProgress `json:"play_progress"`
		}
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &result) != nil || len(result.Maps) != 1 || result.Maps[0].ID != "public-pack" || len(result.Maps[0].Progress) != 1 {
		t.Fatal(raw)
	}
	p := result.Maps[0].Progress[0]
	if p.FirstMap != "two_a" || p.BestChapter != 2 || p.TotalChapters != 2 || p.LastCompletedAt == nil || p.Status != "completed" {
		t.Fatal(raw)
	}
	for _, secret := range []string{"private", "hidden_a", ".vpk", "runs", "_manager", "secret"} {
		if strings.Contains(raw, secret) {
			t.Fatal(raw)
		}
	}
	if _, err := logic.SetMapSyncPolicy(logic.MapSyncPolicy{Enabled: true, Entries: map[string]string{}, Revision: logic.GetMapSyncPolicy().Revision}); err != nil {
		t.Fatal(err)
	}
	if raw := get(handler); !strings.Contains(raw, `"maps":[]`) {
		t.Fatalf("cached policy leak: %s", raw)
	}
}

func TestPublicPlayStatus(t *testing.T) {
	addons := setupPublicPlay(t)
	const text = "hostname: private-host\nmap     : TWO_B at: 0 x, 0 y, 0 z\nplayers : 2 humans, 3 bots (8 max)\n# 3 \"private-player\" STEAM_1:0:123 00:01 42 0 active 30000 192.0.2.1:27015\n"
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	t.Setenv("L4D2_RCON_URL", listener.Addr().String())
	t.Setenv("L4D2_RCON_PASSWORD", "test-password")
	done := make(chan error, 1)
	go func() { done <- serveTestRCONCommand(listener, "status", text) }()
	router := gin.New()
	router.GET("/api/public/server/status", publicPoll(loadPublicServerStatus))
	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest("GET", "/api/public/server/status?cmd=ignored", nil))
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	raw := w.Body.String()
	var status map[string]any
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &status) != nil || status["map_id"] != "public-pack" || status["chapter"] != float64(2) || status["map_title"] != "Second" || status["campaign_first_map"] != "two_a" || status["players"] != float64(2) || status["max_players"] != float64(8) {
		t.Fatal(raw)
	}
	for _, secret := range []string{"private", "STEAM_", "192.0.2.1", "Users", "password", "0 x"} {
		if strings.Contains(raw, secret) {
			t.Fatal(raw)
		}
	}
	policy := logic.MapSyncPolicy{Enabled: true, Entries: map[string]string{}}
	if hidden, err := publicStatusFromText(text, policy); err != nil || hidden["map"] != "" || hidden["map_id"] != "" {
		t.Fatal(hidden, err)
	}
	candidate, _, err := mapSyncCandidateFor("public-pack.vpk")
	if err != nil {
		t.Fatal(err)
	}
	policy.Entries["public-pack.vpk"] = candidate.EntryID
	if visible, err := publicStatusFromText(text, policy); err != nil || visible["map_id"] != "public-pack" {
		t.Fatal(visible, err)
	}
	data, err := os.ReadFile(filepath.Join(addons, "public-pack.vpk"))
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(addons, "other.vpk"), data, 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(consts.MapListFilePath, []byte("other.vpk\npublic-pack.vpk\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if ambiguous, err := publicStatusFromText(text, logic.MapSyncPolicy{}); err != nil || ambiguous["map_id"] != "" {
		t.Fatal(ambiguous, err)
	}
	empty, err := publicStatusFromText("map     : c2m3_coaster\nplayers : 0 humans, 4 bots (8 max)", policy)
	if err != nil || empty["online"] != true || empty["players"] != 0 || empty["chapter"] != 3 || empty["chapter_count"] != 5 || empty["map_id"] != "" {
		t.Fatal(empty, err)
	}
	if _, err = publicStatusFromText("incomplete", policy); err == nil {
		t.Fatal("malformed response accepted")
	}
}

func TestPublicPlayConcurrentFailure(t *testing.T) {
	var calls atomic.Int32
	handler := publicPoll(func(logic.MapSyncPolicy) (gin.H, error) {
		calls.Add(1)
		return nil, errors.New("private details")
	})
	var wg sync.WaitGroup
	for range 16 {
		wg.Go(func() {
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			handler(c)
			if w.Code != 503 || strings.Contains(w.Body.String(), "private") {
				t.Error(w.Code, w.Body.String())
			}
		})
	}
	wg.Wait()
	if calls.Load() != 1 {
		t.Fatal(calls.Load())
	}
}
