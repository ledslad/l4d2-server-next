package controller

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSanitizeFilenamePreservesSourceName(t *testing.T) {
	const source = "Campaign Name! (Final).VPK"
	if got := sanitizeFilename(source); got != source {
		t.Fatalf("sanitizeFilename(%q) = %q, want original name", source, got)
	}
}

func TestSanitizeFilenameReplacesOnlyUnsafeCharacters(t *testing.T) {
	const source = `folder/Map: Redux?.vpk`
	if got := sanitizeFilename(source); got != "Map_ Redux_.vpk" {
		t.Fatalf("sanitizeFilename(%q) = %q", source, got)
	}
}

func TestMapImportNormalizesPackageNamesAndRejectsCollisions(t *testing.T) {
	root, addons := setupArchiveProcessingPaths(t)
	for _, test := range []struct {
		name string
		data []byte
		want string
	}{
		{"城镇逃生 v1.0", archivePayload(), "城镇逃生 v1-0.vpk"},
		{"地狱都市.v3.0.zip", testZIP(t, []archiveEntry{{"nested/地狱都市 v3.0.VPK", archivePayload()}}), "地狱都市 v3-0.VPK"},
		{"浪速都市.rar", testRAR(5, []archiveEntry{{"nested/浪速都市.v2.0.vpk", archivePayload()}}), "浪速都市-v2-0.vpk"},
	} {
		path := writeTestArchive(t, root, test.name, test.data)
		names, err := ProcessFile(path)
		if err != nil || len(names) != 1 || names[0] != test.want {
			t.Fatalf("import %s = %v, %v", test.name, names, err)
		}
		if _, err := os.Stat(filepath.Join(addons, test.want)); err != nil {
			t.Fatal(err)
		}
	}
	duplicate := writeTestArchive(t, root, "duplicate.zip", testZIP(t, []archiveEntry{
		{"maps/虚幻.v2.0.vpk", archivePayload()}, {"maps/虚幻-v2-0.vpk", archivePayload()},
	}))
	if _, err := ProcessFile(duplicate); err == nil || !strings.Contains(err.Error(), "重名") {
		t.Fatalf("expected a collision, got %v", err)
	}
	if _, err := os.Stat(filepath.Join(addons, "虚幻-v2-0.vpk")); !os.IsNotExist(err) {
		t.Fatalf("collision left a partially installed map: %v", err)
	}
	if _, err := ProcessFile(writeTestArchive(t, root, "unknown", []byte("not a VPK"))); err != errUnsupportedMapFile {
		t.Fatalf("unsupported format: %v", err)
	}
	if got := sanitizeMapRenameFilename("共6关-死亡地带v1.0"); got != "共6关-死亡地带v1-0.vpk" {
		t.Fatalf("rename = %q", got)
	}
}
