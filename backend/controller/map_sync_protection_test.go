package controller

import (
	"encoding/json"
	"l4d2-manager-next/consts"
	"l4d2-manager-next/logic"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestMapSyncProtectionRequiresCapableClientsAndUpdatesSnapshot(t *testing.T) {
	gin.SetMode(gin.TestMode)
	root, addons := setupRemoveTestPaths(t)
	oldConfig := consts.ManagerConfigPath
	consts.ManagerConfigPath = filepath.Join(root, "manager_config.json")
	logic.LoadManagerConfig()
	t.Cleanup(func() {
		consts.ManagerConfigPath = oldConfig
		logic.LoadManagerConfig()
	})

	call := func(handler gin.HandlerFunc, method, path, role, body string) *httptest.ResponseRecorder {
		t.Helper()
		response := httptest.NewRecorder()
		ctx, _ := gin.CreateTestContext(response)
		ctx.Request = httptest.NewRequest(method, path, strings.NewReader(body))
		ctx.Set("role", role)
		handler(ctx)
		return response
	}
	const numericName = "1234567890.vpk"
	if err := os.WriteFile(filepath.Join(addons, numericName), []byte("contents"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(consts.MapListFilePath, []byte(numericName+"\n"), 0644); err != nil {
		t.Fatal(err)
	}
	const previewPath = "/maps/sync-protection/preview"
	type previewOption struct {
		Value   string             `json:"value"`
		Matches []mapSyncCandidate `json:"matches"`
	}
	preview := func(input string) []previewOption {
		t.Helper()
		response := call(PreviewMapSyncProtection, http.MethodPost, previewPath, "admin", input)
		var options []previewOption
		if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &options) != nil {
			t.Fatalf("preview: %d %s", response.Code, response.Body)
		}
		return options
	}
	if options := preview(`{"input":"1234567890"}`); len(options) != 2 || options[0].Value != "1234567890" ||
		options[1].Value != numericName || len(options[1].Matches) != 1 || options[1].Matches[0].Filename != numericName {
		t.Fatalf("numeric preview: %+v", options)
	}
	if options := preview(`{"input":"private"}`); len(options) != 1 || options[0].Value != "private.vpk" || len(options[0].Matches) != 0 {
		t.Fatalf("client-only file preview: %+v", options)
	}

	const mapsPath = "/api/public/maps"
	const pagePath = mapsPath + "?sync_mode=allowlist-v1&sync_protection=v1"
	type snapshot struct {
		ID    string   `json:"snapshot_id"`
		Rules []string `json:"protection_rules"`
	}
	parse := func(result *httptest.ResponseRecorder) snapshot {
		t.Helper()
		var manifest snapshot
		if result.Code != http.StatusOK || json.Unmarshal(result.Body.Bytes(), &manifest) != nil || manifest.ID == "" {
			t.Fatalf("manifest: %d %s", result.Code, result.Body)
		}
		return manifest
	}
	before := parse(call(ServicePublicMaps, http.MethodGet, mapsPath, "", ""))

	const update = "/maps/sync-protection/update"
	const request = `{"rules":["private","private.vpk","001234567890","1234567890.vpk"],"revision":0,"details":{"1234567890":{"title":"Reviewed campaign","filename":"campaign.vpk"}}}`
	if response := call(SetMapSyncProtection, http.MethodPost, update, "guest", request); response.Code != http.StatusForbidden {
		t.Fatalf("guest update: %d", response.Code)
	}
	if response := call(SetMapSyncProtection, http.MethodPost, update, "admin", request); response.Code != http.StatusOK {
		t.Fatalf("admin update: %d %s", response.Code, response.Body)
	}
	if response := call(SetMapSyncProtection, http.MethodPost, update, "admin", request); response.Code != http.StatusConflict {
		t.Fatalf("old revision: %d", response.Code)
	}

	logic.LoadManagerConfig()
	if got := logic.GetMapSyncProtection().Details["1234567890"]; got.Title != "Reviewed campaign" || got.Filename != "campaign.vpk" {
		t.Fatalf("saved display details: %+v", got)
	}
	if response := call(ServicePublicMaps, http.MethodGet, mapsPath+"?sync_mode=allowlist-v1", "", ""); response.Code != http.StatusUpgradeRequired {
		t.Fatalf("old LytVPK was allowed to sync: %d", response.Code)
	}
	if response := call(ServicePublicDeletedMaps, http.MethodGet, mapsPath+"/deleted", "", ""); response.Code != http.StatusUpgradeRequired {
		t.Fatalf("old deletion API request: %d", response.Code)
	}
	after := parse(call(ServicePublicMaps, http.MethodGet, pagePath, "", ""))
	deleted := parse(call(ServicePublicDeletedMaps, http.MethodGet, mapsPath+"/deleted?sync_protection=v1", "", ""))
	expected := []string{"1234567890", "1234567890.vpk", "private.vpk"}
	if after.ID == before.ID || deleted.ID != after.ID || !reflect.DeepEqual(after.Rules, expected) {
		t.Fatalf("protection snapshot: %+v; wanted rules %v and shared ID %s", after, expected, deleted.ID)
	}
	const editDetails = `{"rules":["1234567890","1234567890.vpk","private.vpk"],"revision":1,"details":{"1234567890":{"title":"Updated title"}}}`
	if response := call(SetMapSyncProtection, http.MethodPost, update, "admin", editDetails); response.Code != http.StatusOK {
		t.Fatalf("update display details: %d %s", response.Code, response.Body)
	}
	if updated := parse(call(ServicePublicMaps, http.MethodGet, pagePath, "", "")); updated.ID != after.ID {
		t.Fatal("display metadata changed the public synchronization snapshot")
	}
	if approval := logic.GetMapSyncPolicy(); approval.Enabled || len(approval.Entries) != 0 {
		t.Fatalf("protection updated legacy download approval: %+v", approval)
	}
}
