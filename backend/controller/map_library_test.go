package controller

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"l4d2-manager-next/consts"
	"l4d2-manager-next/logic"
)

func TestLibraryPreservesLegacySnapshot(t *testing.T) {
	_, addons := setupRemoveTestPaths(t)
	const name = "3478461158.vpk"
	if err := os.WriteFile(consts.MapListFilePath, []byte(name+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(addons, name)
	if err := os.WriteFile(path, []byte("resource"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := logic.SaveWorkshopMetaForVPK(path, logic.WorkshopMeta{WorkshopID: "3478461158", Title: "PART1"}); err != nil {
		t.Fatal(err)
	}
	router := gin.New()
	router.GET("/api/public/maps", ServicePublicMaps)
	router.GET("/api/public/maps/deleted", ServicePublicDeletedMaps)
	router.GET("/api/public/maps/:id/thumbnail", PublicMapPicture)
	get := func(s string) map[string]any {
		t.Helper()
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest("GET", "/api/public/maps"+s, nil))
		var v map[string]any
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &v) != nil {
			t.Fatal(w.Body.String())
		}
		delete(v, "generated_at")
		return v
	}
	legacy := get("")
	ext := get("?library=v1")
	deleted := get("/deleted")
	row := ext["maps"].([]any)[0].(map[string]any)
	m := row["library"].(map[string]any)
	if m["title"] != "PART1" || row["title"] != "3478461158" || deleted["snapshot_id"] != ext["snapshot_id"] {
		t.Fatal(ext)
	}
	delete(row, "library")
	if !reflect.DeepEqual(legacy, ext) || len(row) != 5 {
		t.Fatal("legacy contract changed", legacy, ext)
	}
	for _, tc := range []struct {
		role, body string
		want       int
	}{
		{"guest", `{"name":"3478461158.vpk","workshop_id":"3478461158"}`, 403},
		{"admin", `{"workshop_id":"3478461158"}`, 400},
		{"admin", `{"name":"wrong.vpk","workshop_id":"3478461158"}`, 409},
		{"admin", `{"name":"3478461158.vpk","workshop_id":"987654321"}`, 409},
	} {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest("POST", "/maps/library/refresh", strings.NewReader(tc.body))
		c.Set("role", tc.role)
		RefreshMapLibrary(c)
		if w.Code != tc.want {
			t.Fatalf("refresh %s %s: got %d want %d", tc.role, tc.body, w.Code, tc.want)
		}
	}
}
