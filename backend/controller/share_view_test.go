package controller

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"l4d2-manager-next/consts"
)

func TestShareView(t *testing.T) {
	setupPublicPlay(t)
	old := consts.ManagerDataPath
	consts.ManagerDataPath = t.TempDir()
	t.Cleanup(func() { consts.ManagerDataPath = old })
	r := gin.New()
	g := r.Group("/api/share", ShareVisibility)
	g.GET("/maps", ShareMaps)
	g.GET("/maps/:id/detail", ShareDetail)
	g.GET("/maps/:id/thumbnail", PublicMapPicture)
	get := func(path string, status int) string {
		t.Helper()
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest("GET", "/api/share/maps"+path, nil))
		if w.Code != status {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	set := func(value string) {
		if err := os.WriteFile(filepath.Join(consts.ManagerDataPath, "share-hidden.json"), []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	get("", 503)
	set(`null`)
	get("", 503)
	set(`["*.txt"]`)
	get("", 503)
	set(`["PUBLIC-*.vpk"]`)
	if strings.Contains(get("", 200), "public-pack") {
		t.Fatal("hidden file in catalog")
	}
	get("/public-pack/detail", 404)
	get("/public-pack/thumbnail", 404)
	set(`[]`)
	if raw := get("?library=v1", 200); !strings.Contains(raw, `"name":"public-pack.vpk"`) || strings.Contains(raw, "missing") {
		t.Fatal(raw)
	}
	if raw := get("/public-pack/detail", 200); !strings.Contains(raw, `"code":"two_b"`) {
		t.Fatal(raw)
	}
}
