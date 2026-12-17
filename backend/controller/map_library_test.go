package controller

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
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

func TestPublicDisplayLibraryIsolatedFromSync(t *testing.T) {
	addons := setupPublicPlay(t)
	data, err := os.ReadFile(filepath.Join(addons, "public-pack.vpk"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(addons, "sibling.vpk"), data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(consts.MapListFilePath, []byte("public-pack.vpk\nsibling.vpk\n"), 0600); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(consts.ManagerDataPath, "map-library")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	sum := fmt.Sprintf("%x", sha256.Sum256(data))
	cover := strings.Repeat("a", 64)
	for _, part := range []struct{ name, code, image string }{
		{"public-pack.vpk", "one_a", ""}, {"sibling.vpk", "two_a", cover},
	} {
		st, err := os.Stat(filepath.Join(addons, part.name))
		if err != nil {
			t.Fatal(err)
		}
		record, err := json.Marshal(gin.H{
			"Name": part.name, "Size": st.Size(), "Modified": st.ModTime().UnixNano(), "Sum": sum,
			"local": gin.H{"mission_set": "common", "first_map": "one_a", "maps": []string{part.code}, "cover": part.image},
		})
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, fmt.Sprintf("%x.json", sha256.Sum256([]byte(part.name))))
		if err := os.WriteFile(path, record, 0600); err != nil {
			t.Fatal(err)
		}
	}
	r := gin.New()
	r.GET("/api/public/maps", ServicePublicMaps)
	get := func(query string) map[string]any {
		t.Helper()
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest("GET", "/api/public/maps?sync_mode=allowlist-v1&sync_protection=v1"+query, nil))
		var out map[string]any
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &out) != nil {
			t.Fatalf("manifest %s: %d %s", query, w.Code, w.Body)
		}
		delete(out, "generated_at")
		return out
	}
	legacy := get("&library=v1")
	both := get("&library=v1&display_library=v1")
	only := get("&display_library=v1")
	if len(both["maps"].([]any)) != 2 || len(only["maps"].([]any)) != 2 {
		t.Fatal(both, only)
	}
	for i, raw := range both["maps"].([]any) {
		row := raw.(map[string]any)
		sync := row["library"].(map[string]any)
		display := row["display_library"].(map[string]any)
		if sync["sha256"] != sum || sync["role"] != "single" || display["sha256"] != nil || display["group_id"] != "public-pack" {
			t.Fatal(row)
		}
		if row["id"] == "public-pack" {
			if display["role"] != "main" || display["local_cover"] != true || display["thumbnail_version"] != cover ||
				display["dependencies"].([]any)[0].(map[string]any)["map_id"] != "sibling" {
				t.Fatal(row)
			}
		} else if display["role"] != "dependency" || display["dependency_of"].([]any)[0].(map[string]any)["map_id"] != "public-pack" {
			t.Fatal(row)
		}
		standalone := only["maps"].([]any)[i].(map[string]any)
		if standalone["library"] != nil || !reflect.DeepEqual(standalone["display_library"], display) {
			t.Fatal(standalone)
		}
		delete(row, "display_library")
	}
	if !reflect.DeepEqual(legacy, both) || only["snapshot_id"] != legacy["snapshot_id"] {
		t.Fatal("display metadata changed sync manifest", legacy, both, only)
	}
	candidate, _, err := mapSyncCandidateFor("public-pack.vpk")
	if err != nil {
		t.Fatal(err)
	}
	policy := logic.GetMapSyncPolicy()
	policy.Enabled = true
	policy.Entries = map[string]string{"public-pack.vpk": candidate.EntryID}
	if _, err := logic.SetMapSyncPolicy(policy); err != nil {
		t.Fatal(err)
	}
	filtered := get("&display_library=v1")["maps"].([]any)
	if len(filtered) != 1 {
		t.Fatal(filtered)
	}
	visible := filtered[0].(map[string]any)["display_library"].(map[string]any)
	if visible["role"] != "single" || visible["dependencies"] != nil || visible["local_cover"] != nil || visible["thumbnail_version"] != nil {
		t.Fatal("hidden sibling leaked through display metadata", visible)
	}
}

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
