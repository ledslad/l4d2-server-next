package controller

import (
	"bytes"
	"encoding/json"
	"l4d2-manager-next/consts"
	"l4d2-manager-next/logic"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

func TestMapSyncAllowlistPublishesOnlyReviewedFilesAndNoDeletionHistory(t *testing.T) {
	gin.SetMode(gin.TestMode)
	root, addons := setupRemoveTestPaths(t)
	oldPath := consts.ManagerConfigPath
	consts.ManagerConfigPath = filepath.Join(root, "manager_config.json")
	logic.LoadManagerConfig()
	t.Cleanup(func() {
		consts.ManagerConfigPath = oldPath
		logic.LoadManagerConfig()
	})
	for _, name := range []string{"reviewed.vpk", "unreviewed.vpk"} {
		if err := os.WriteFile(filepath.Join(addons, name), []byte("contents"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(consts.MapListFilePath, []byte("reviewed.vpk\nunreviewed.vpk\n"), 0644); err != nil {
		t.Fatal(err)
	}
	history := filepath.Join(addons, "deleted-vpk-meta")
	if err := os.Mkdir(history, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(history, "personal.json"), []byte(`{"id":"personal-mod","status":"removed"}`), 0644); err != nil {
		t.Fatal(err)
	}
	candidate, _, err := mapSyncCandidateFor("reviewed.vpk")
	if err != nil {
		t.Fatal(err)
	}
	policy := logic.MapSyncPolicy{Enabled: true, Entries: map[string]string{"reviewed.vpk": candidate.EntryID}}
	body, _ := json.Marshal(policy)
	call := func(handler gin.HandlerFunc, method, url, role string, requestBody []byte) *httptest.ResponseRecorder {
		t.Helper()
		recorder := httptest.NewRecorder()
		ctx, _ := gin.CreateTestContext(recorder)
		ctx.Request = httptest.NewRequest(method, url, bytes.NewReader(requestBody))
		ctx.Set("role", role)
		handler(ctx)
		return recorder
	}
	saveURL := "/maps/sync-allowlist/update"
	if result := call(SetMapSyncPolicy, http.MethodPost, saveURL, "guest", body); result.Code != http.StatusForbidden {
		t.Fatalf("guest save: %d", result.Code)
	}
	if result := call(SetMapSyncPolicy, http.MethodPost, saveURL, "admin", body); result.Code != http.StatusOK {
		t.Fatalf("admin save: %d %s", result.Code, result.Body)
	}
	if result := call(SetMapSyncPolicy, http.MethodPost, saveURL, "admin", body); result.Code != http.StatusConflict {
		t.Fatalf("stale revision save: %d", result.Code)
	}
	logic.LoadManagerConfig()
	if result := call(ServicePublicMaps, http.MethodGet, "/api/public/maps", "", nil); result.Code != http.StatusUpgradeRequired {
		t.Fatalf("legacy client status = %d", result.Code)
	}
	mapsURL := "/api/public/maps?sync_mode=allowlist-v1"
	readManifest := func(handler gin.HandlerFunc, url string) (response struct {
		ID        string           `json:"snapshot_id"`
		Enabled   bool             `json:"allowlist_enabled"`
		Maps      []map[string]any `json:"maps"`
		Deletions []map[string]any `json:"items"`
	}) {
		t.Helper()
		result := call(handler, http.MethodGet, url, "", nil)
		if result.Code != http.StatusOK || json.Unmarshal(result.Body.Bytes(), &response) != nil {
			t.Fatalf("manifest: %d %s", result.Code, result.Body)
		}
		return response
	}
	maps := readManifest(ServicePublicMaps, mapsURL)
	deleted := readManifest(ServicePublicDeletedMaps, "/api/public/maps/deleted?sync_mode=allowlist-v1")
	if !maps.Enabled || !deleted.Enabled || maps.ID != deleted.ID || len(maps.Maps) != 1 || maps.Maps[0]["id"] != "reviewed" || deleted.Deletions == nil || len(deleted.Deletions) != 0 {
		t.Fatalf("unexpected manifests: %+v %+v", maps, deleted)
	}
	// Replacing a server file with the same name and length invalidates review.
	newTime := time.Now().Add(-time.Hour)
	if err := os.Chtimes(filepath.Join(addons, "reviewed.vpk"), newTime, newTime); err != nil {
		t.Fatal(err)
	}
	changed := readManifest(ServicePublicMaps, mapsURL)
	if len(changed.Maps) != 0 || changed.ID == maps.ID {
		t.Fatalf("new version was still approved: %+v", changed)
	}
}
