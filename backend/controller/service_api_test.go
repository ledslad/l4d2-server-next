package controller

import (
	"bytes"
	"encoding/json"
	"l4d2-manager-next/consts"
	"l4d2-manager-next/db"
	"l4d2-manager-next/logic"
	"l4d2-manager-next/model"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func TestServiceGroupedSearchFindsOwnersWithoutExpandingDelete(t *testing.T) {
	row := func(id, workshop string) map[string]any {
		return map[string]any{"id": id, "workshop_id": workshop, "_manager_filename": id + ".vpk"}
	}
	items := []map[string]any{row("main", "123456789"), row("123456790", "123456789"), row("other", "123456791"), row("unrelated", "123456792")}
	items[1]["title"] = "Resource Part 1"
	groups := map[string]logic.CampaignGroup{
		"main.vpk":  {Parts: []logic.GroupMember{{Name: "123456790.vpk", Source: "reverse_reference"}}},
		"other.vpk": {Parts: []logic.GroupMember{{Name: "123456790.vpk", Source: "required_items"}}},
	}
	for _, query := range []string{"123456790", "resource part", "123456790.vpk"} {
		got := serviceGroupedMatches(items, groups, query)
		if len(got) != 3 || got[0]["id"] != "main" || got[1]["id"] != "123456790" || got[2]["id"] != "other" {
			t.Fatalf("grouped query %s: %+v", query, got)
		}
	}
	if serviceMapMatches(items[0], "123456790") || serviceMapMatches(items[1], "123456790") {
		t.Fatal("numeric delete lookup must only use the primary Workshop ID")
	}
	if got := serviceGroupedMatches(items, nil, "123456790"); len(got) != 1 || got[0]["id"] != "123456790" {
		t.Fatal("unavailable groups should retain the direct match only", got)
	}
}

func TestPublicManifestPrefersPerFileWorkshopTitle(t *testing.T) {
	_, addons := setupRemoveTestPaths(t)
	const name = "3478461158.vpk"
	if err := os.WriteFile(consts.MapListFilePath, []byte(name+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(addons, name)
	if err := os.WriteFile(path, []byte("resource"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := logic.SaveWorkshopMetaForVPK(path, logic.WorkshopMeta{WorkshopID: "3478461158", Title: " Dawn's Deception PART1\n"}); err != nil {
		t.Fatal(err)
	}
	info := serviceMapInfo(name)
	public := servicePublicMapItem(info)
	if public["title"] != "Dawn's Deception PART1" || public["workshop_id"] != "3478461158" || info["title"] != "3478461158" {
		t.Fatal(public, info)
	}
	info["title"] = "Dawn's Deception"
	info["workshop_title"] = "Dawn's Deception PART2"
	if servicePublicMapItem(info)["title"] != "Dawn's Deception PART2" {
		t.Fatal("missing part suffix")
	}
	delete(info, "workshop_title")
	if servicePublicMapItem(info)["title"] != info["title"] {
		t.Fatal("missing campaign fallback")
	}
}

func TestPublicManifestSnapshotsMatchAcrossEndpoints(t *testing.T) {
	gin.SetMode(gin.TestMode)
	_, addons := setupRemoveTestPaths(t)
	mapName := "manifest-map.vpk"
	if err := os.WriteFile(filepath.Join(addons, mapName), []byte("test map"), 0644); err != nil {
		t.Fatalf("write map: %v", err)
	}
	if err := os.WriteFile(consts.MapListFilePath, []byte(mapName+"\n"), 0644); err != nil {
		t.Fatalf("write map list: %v", err)
	}

	mapsRecorder := httptest.NewRecorder()
	mapsCtx, _ := gin.CreateTestContext(mapsRecorder)
	mapsCtx.Request = httptest.NewRequest(http.MethodGet, "/api/public/maps", nil)
	ServicePublicMaps(mapsCtx)
	if mapsRecorder.Code != http.StatusOK {
		t.Fatalf("maps status = %d, body = %q", mapsRecorder.Code, mapsRecorder.Body.String())
	}
	deletedRecorder := httptest.NewRecorder()
	deletedCtx, _ := gin.CreateTestContext(deletedRecorder)
	deletedCtx.Request = httptest.NewRequest(http.MethodGet, "/api/public/maps/deleted?limit=10", nil)
	ServicePublicDeletedMaps(deletedCtx)
	if deletedRecorder.Code != http.StatusOK {
		t.Fatalf("deleted status = %d, body = %q", deletedRecorder.Code, deletedRecorder.Body.String())
	}

	var mapsResponse struct {
		SnapshotID string           `json:"snapshot_id"`
		Maps       []map[string]any `json:"maps"`
	}
	var deletedResponse struct {
		SnapshotID string `json:"snapshot_id"`
	}
	if err := json.Unmarshal(mapsRecorder.Body.Bytes(), &mapsResponse); err != nil {
		t.Fatalf("decode maps response: %v", err)
	}
	if err := json.Unmarshal(deletedRecorder.Body.Bytes(), &deletedResponse); err != nil {
		t.Fatalf("decode deleted response: %v", err)
	}
	if mapsResponse.SnapshotID == "" || mapsResponse.SnapshotID != deletedResponse.SnapshotID {
		t.Fatalf("snapshot IDs differ: maps=%q deleted=%q", mapsResponse.SnapshotID, deletedResponse.SnapshotID)
	}
	if len(mapsResponse.Maps) != 1 {
		t.Fatalf("maps = %#v", mapsResponse.Maps)
	}
	if _, leaked := mapsResponse.Maps[0]["_manager_filename"]; leaked {
		t.Fatal("public manifest leaked manager filename")
	}
	if _, ok := mapsResponse.Maps[0]["size_bytes"]; !ok {
		t.Fatal("public manifest omitted size_bytes")
	}
}

func TestServiceWhitelistUpdateRenamesWithoutDuplicate(t *testing.T) {
	gin.SetMode(gin.TestMode)
	oldServiceDB := db.ServiceDB
	db.ServiceDB, _ = gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "service.sqlite3")), &gorm.Config{})
	if err := db.ServiceDB.AutoMigrate(&model.MapDeleteWhitelist{}); err != nil {
		t.Fatalf("migrate service db: %v", err)
	}
	if err := db.ServiceDB.Create(&model.MapDeleteWhitelist{WorkshopID: "1234567890", CreatedAt: serviceNow(), UpdatedAt: serviceNow()}).Error; err != nil {
		t.Fatalf("create whitelist row: %v", err)
	}
	t.Cleanup(func() {
		if sqlDB, err := db.ServiceDB.DB(); err == nil {
			_ = sqlDB.Close()
		}
		db.ServiceDB = oldServiceDB
	})

	body, _ := json.Marshal(map[string]string{"workshop_id": "1234567891"})
	req := httptest.NewRequest(http.MethodPut, "/api/maps/delete-whitelist/1234567890", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Params = gin.Params{{Key: "workshopID", Value: "1234567890"}}
	ctx.Request = req
	ServiceWhitelistUpdate(ctx)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %q", recorder.Code, recorder.Body.String())
	}
	var rows []model.MapDeleteWhitelist
	if err := db.ServiceDB.Order("workshop_id").Find(&rows).Error; err != nil {
		t.Fatalf("list whitelist rows: %v", err)
	}
	if len(rows) != 1 || rows[0].WorkshopID != "1234567891" {
		t.Fatalf("rows after rename = %#v", rows)
	}
}

func TestServiceDeleteMapsAcceptsManualVPKFilename(t *testing.T) {
	gin.SetMode(gin.TestMode)
	_, addons := setupRemoveTestPaths(t)
	mapName := "manual-upload.vpk"
	if err := os.WriteFile(filepath.Join(addons, mapName), []byte("test map"), 0644); err != nil {
		t.Fatalf("write map: %v", err)
	}
	if err := os.WriteFile(consts.MapListFilePath, []byte(mapName+"\n"), 0644); err != nil {
		t.Fatalf("write map list: %v", err)
	}

	oldServiceDB := db.ServiceDB
	db.ServiceDB, _ = gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "service.sqlite3")), &gorm.Config{})
	if err := db.ServiceDB.AutoMigrate(&model.MapRegistry{}, &model.MapDeleteWhitelist{}); err != nil {
		t.Fatalf("migrate service db: %v", err)
	}
	t.Cleanup(func() {
		if sqlDB, err := db.ServiceDB.DB(); err == nil {
			_ = sqlDB.Close()
		}
		db.ServiceDB = oldServiceDB
	})

	body, _ := json.Marshal(map[string]any{"queries": []string{mapName}, "refresh": false})
	req := httptest.NewRequest(http.MethodPost, "/api/maps/delete", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = req
	ServiceDeleteMaps(ctx)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %q", recorder.Code, recorder.Body.String())
	}
	var response struct {
		OK      bool `json:"ok"`
		Deleted []struct {
			Removed bool `json:"removed"`
		} `json:"deleted"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if !response.OK || len(response.Deleted) != 1 || !response.Deleted[0].Removed {
		t.Fatalf("unexpected response: %s", recorder.Body.String())
	}
	if _, err := os.Stat(filepath.Join(addons, mapName)); !os.IsNotExist(err) {
		t.Fatalf("manual VPK still exists: %v", err)
	}
}
