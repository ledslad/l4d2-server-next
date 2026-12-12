package controller

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"l4d2-manager-next/consts"
	"l4d2-manager-next/db"
	"l4d2-manager-next/logic"
	"l4d2-manager-next/model"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func setupServiceDelete(t *testing.T) string {
	t.Helper()
	_, addons := setupRemoveTestPaths(t)
	store, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "service.db")), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	conn, err := store.DB()
	if err != nil {
		t.Fatal(err)
	}
	old := db.ServiceDB
	t.Cleanup(func() { db.ServiceDB = old; conn.Close() })
	db.ServiceDB = store
	if err := store.AutoMigrate(&model.MapRegistry{}, &model.MapDeleteWhitelist{}); err != nil {
		t.Fatal(err)
	}
	return addons
}

func deleteServiceQueries(t *testing.T, status int, queries ...string) []map[string]any {
	t.Helper()
	body, err := json.Marshal(gin.H{"queries": queries, "refresh": false})
	if err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/maps/delete", bytes.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")
	ServiceDeleteMaps(c)
	if w.Code != status {
		t.Fatalf("%v: %d %s", queries, w.Code, w.Body)
	}
	var result struct {
		Deleted []map[string]any `json:"deleted"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if status == http.StatusOK && len(result.Deleted) != len(queries) {
		t.Fatal(w.Body.String())
	}
	return result.Deleted
}

func TestServiceDeleteMapsRequiresExactIdentity(t *testing.T) {
	addons := setupServiceDelete(t)
	const name = "campaign-part2.vpk"
	path := filepath.Join(addons, name)
	if err := os.WriteFile(path, []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(consts.MapListFilePath, []byte(name+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := logic.SaveWorkshopMetaForVPK(path, logic.WorkshopMeta{WorkshopID: "123456790", Title: "Campaign"}); err != nil {
		t.Fatal(err)
	}
	if err := logic.RecordServiceInstall("123456789", []string{"campaign-part2"}, "test"); err != nil {
		t.Fatal(err)
	}
	deleteServiceQueries(t, 400, "  ")
	deleteServiceQueries(t, 400, name, "\t")
	for _, row := range deleteServiceQueries(t, 200, "part2.vpk", "part2", "Campaign", "123456789", "../"+name) {
		if row["removed"] != false || !strings.HasPrefix(row["error"].(string), "not found:") {
			t.Fatal(row)
		}
	}
	if items, err := servicePublicMaps("part2.vpk"); err != nil || len(items) != 1 {
		t.Fatalf("search changed: %v %v", items, err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatal(err)
	}
	if row := deleteServiceQueries(t, 200, " CAMPAIGN-part2 ")[0]; row["removed"] != true {
		t.Fatal(row)
	}
}

func TestServiceDeleteMapsRejectsAmbiguity(t *testing.T) {
	addons := setupServiceDelete(t)
	for _, name := range []string{"one.vpk", "two.vpk"} {
		path := filepath.Join(addons, name)
		if err := os.WriteFile(path, []byte("fixture"), 0600); err != nil {
			t.Fatal(err)
		}
		if err := logic.SaveWorkshopMetaForVPK(path, logic.WorkshopMeta{WorkshopID: "123456789"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(consts.MapListFilePath, []byte("one.vpk\ntwo.vpk\nONE.VPK\n"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, row := range deleteServiceQueries(t, 200, "one.vpk", "123456789") {
		if row["removed"] != false || !strings.HasPrefix(row["error"].(string), "ambiguous query:") {
			t.Fatal(row)
		}
	}
}

func TestServiceDeleteMapsRejectsConflictingNumericID(t *testing.T) {
	addons := setupServiceDelete(t)
	const id = "123456789"
	for _, name := range []string{id + ".vpk", "manual.vpk"} {
		if err := os.WriteFile(filepath.Join(addons, name), []byte("fixture"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(consts.MapListFilePath, []byte(id+".vpk\nmanual.vpk\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := logic.SaveWorkshopMetaForVPK(filepath.Join(addons, "manual.vpk"), logic.WorkshopMeta{WorkshopID: id}); err != nil {
		t.Fatal(err)
	}
	if row := deleteServiceQueries(t, 200, id)[0]; row["removed"] != false || !strings.HasPrefix(row["error"].(string), "ambiguous query:") {
		t.Fatal(row)
	}
	if err := os.WriteFile(filepath.Join(addons, id+".meta"), []byte("{bad"), 0600); err != nil {
		t.Fatal(err)
	}
	rows := deleteServiceQueries(t, 200, id, id+".vpk", "manual.vpk")
	if rows[0]["removed"] != false || rows[1]["removed"] != false || rows[2]["removed"] != true {
		t.Fatal(rows)
	}
}

func TestServiceDeleteMapsWorkshopPartIdentity(t *testing.T) {
	setupDownloadConfigControllerTest(t)
	if err := logic.SetVPKTrimEnable(false); err != nil {
		t.Fatal(err)
	}
	addons := setupServiceDelete(t)
	const main, part = "123456789", "123456790"
	for _, id := range []string{main, part} {
		path := filepath.Join(t.TempDir(), "source.vpk")
		if err := os.WriteFile(path, []byte{0x34, 0x12, 0xaa, 0x55, 1, 0, 0, 0, 1, 0, 0, 0, 0}, 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := processMapFile(path, logic.WorkshopVPKFilename(id), &logic.WorkshopMeta{WorkshopID: id}); err != nil {
			t.Fatal(err)
		}
	}
	if err := logic.RecordServiceInstall(main, []string{main, part}, "test"); err != nil {
		t.Fatal(err)
	}
	if err := db.ServiceDB.Create(&model.MapDeleteWhitelist{WorkshopID: main}).Error; err != nil {
		t.Fatal(err)
	}
	if row := deleteServiceQueries(t, 200, part+".vpk")[0]; row["protected"] != true || row["removed"] != false {
		t.Fatal(row)
	}
	if err := db.ServiceDB.Where("workshop_id = ?", main).Delete(&model.MapDeleteWhitelist{}).Error; err != nil {
		t.Fatal(err)
	}
	if row := deleteServiceQueries(t, 200, part)[0]; row["removed"] != true || row["workshop_id"] != part {
		t.Fatal(row)
	}
	if _, err := os.Stat(filepath.Join(addons, main+".vpk")); err != nil {
		t.Fatal(err)
	}
	rows, err := serviceDeletedRecords("", 10)
	if err != nil || len(rows) != 1 {
		t.Fatalf("deletion records: %v %v", rows, err)
	}
	record := serviceDeletedManifestItem(rows[0])
	if record["id"] != part || record["workshop_id"] != part || record["status"] != "removed" {
		t.Fatal(record)
	}
}
