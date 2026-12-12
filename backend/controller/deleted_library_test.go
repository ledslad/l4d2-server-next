package controller

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"l4d2-manager-next/consts"
	"l4d2-manager-next/logic"
)

func TestDeletedLibraryPublicOptIn(t *testing.T) {
	_, addons := setupRemoveTestPaths(t)
	dir := filepath.Join(addons, "deleted-vpk-meta")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	write := func(file string, stamp int64, extra string) {
		t.Helper()
		path := filepath.Join(dir, file+".json")
		data := `{"id":"part","workshop_id":"123456790","workshop_ids":["123456790"],"removed_at":"` + file + `","titles":["Alpha Part 2/2"],"status":"removed"` + extra + `}`
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		at := time.Unix(stamp, 0)
		if err := os.Chtimes(path, at, at); err != nil {
			t.Fatal(err)
		}
	}
	write("older", 100, "")
	write("newer", 200, "")
	r := gin.New()
	r.GET("/maps", ServicePublicMaps)
	r.GET("/deleted", ServicePublicDeletedMaps)
	r.GET("/private", ServiceDeletedMaps)
	get := func(path string) map[string]any {
		t.Helper()
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		var response map[string]any
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &response) != nil {
			t.Fatal(w.Body.String())
		}
		delete(response, "generated_at")
		return response
	}
	legacy := get("/deleted")
	write("newer", 200, `,"library":{"group_id":"campaign","group_workshop_id":"123456789","group_title":"Alpha","group_size":2,"role":"dependency","part":2,"part_total":2,"title":"Alpha Part 2/2","internal_path":"secret"}`)
	for _, path := range []string{"/deleted", "/deleted?library=v2"} {
		if got := get(path); !reflect.DeepEqual(got, legacy) {
			t.Fatalf("changed %s: %v != %v", path, got, legacy)
		}
	}
	ext := get("/deleted?library=v1")
	items := ext["items"].([]any)
	first := items[0].(map[string]any)
	lib, ok := first["library"].(map[string]any)
	if !ok || len(lib) != 8 || lib["internal_path"] != nil || lib["group_id"] != "campaign" || lib["group_size"] != float64(2) {
		t.Fatal(first)
	}
	delete(first, "library")
	if !reflect.DeepEqual(legacy, ext) || ext["snapshot_id"] != get("/maps")["snapshot_id"] {
		t.Fatal(legacy, ext)
	}
	second := get("/deleted?library=v1&limit=1&offset=1")
	if second["snapshot_id"] != legacy["snapshot_id"] || !reflect.DeepEqual(second["items"], items[1:]) {
		t.Fatal(second)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest("GET", "/private?library=v1", nil))
	var private []map[string]any
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &private) != nil || len(private) != 2 || private[0]["library"] != nil {
		t.Fatal(w.Body.String())
	}
	hidden, err := servicePublicSnapshot(logic.MapSyncPolicy{Enabled: true}, logic.MapSyncProtection{})
	if err != nil || len(hidden["deleted"].([]map[string]any)) != 0 || len(hidden["deleted_library_inputs"].([]map[string]any)) != 0 {
		t.Fatal(hidden, err)
	}
}

func TestServiceDeleteLibraryBatch(t *testing.T) {
	addons := setupServiceDelete(t)
	for name, id := range map[string]string{"story.vpk": "123456789", "extra.vpk": "123456790"} {
		contents := map[string][]byte{"materials/test.vmt": []byte("test")}
		if name == "story.vpk" {
			contents = map[string][]byte{"missions/story.txt": []byte(`"mission" { "DisplayTitle" "Story" "modes" { "coop" { "1" { "Map" "story_m1" } } } }`)}
		}
		p := filepath.Join(addons, name)
		if err := os.WriteFile(p, mapImportVPK(t, contents), 0600); err != nil {
			t.Fatal(err)
		}
		if err := logic.SaveWorkshopMetaForVPK(p, logic.WorkshopMeta{WorkshopID: id}); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(consts.MapListFilePath, []byte("story.vpk\nextra.vpk\n"), 0600); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(consts.ManagerDataPath, "map-dependencies")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	data := `{"workshop_id":"123456789","required":["123456790"],"verified":"` + time.Now().Add(-time.Minute).UTC().Format(time.RFC3339) + `"}`
	if err := os.WriteFile(filepath.Join(dir, "123456789.json"), []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	rows := deleteServiceQueries(t, 200, "123456790", "missing", "extra.vpk", "story.vpk")
	if rows[0]["removed"] != true || rows[1]["removed"] != false || rows[2]["removed"] != false || rows[3]["removed"] != true {
		t.Fatal(rows)
	}
	records, err := readServiceDeletedRecords("", 10, true)
	if err != nil || len(records) != 2 {
		t.Fatal(records, err)
	}
	for _, record := range records {
		lib := storedDeletedLibrary(record["library"])
		if lib == nil || lib.GroupID != "story" || lib.GroupSize != 2 {
			t.Fatalf("lost pre-delete group: %v", record)
		}
	}
}
