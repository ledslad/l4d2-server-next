package logic

import (
	"bytes"
	"encoding/json"
	"image"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"l4d2-manager-next/consts"
)

func TestLocalMapVolumesAndCover(t *testing.T) {
	addons := setupMapSummaryTestPaths(t)
	old := consts.ManagerDataPath
	consts.ManagerDataPath = t.TempDir()
	t.Cleanup(func() { consts.ManagerDataPath = old })
	var original bytes.Buffer
	if err := png.Encode(&original, image.NewRGBA(image.Rect(0, 0, 32, 16))); err != nil {
		t.Fatal(err)
	}
	mission := []byte(`"mission" { "DisplayTitle" "Vox Aeterna" "modes" { "coop" {
		"1" { "Map" "vox_1" "DisplayName" "One" }
		"2" { "Map" "vox_2" "DisplayName" "Two" }
	} } }`)
	fixtures := []struct {
		id       string
		contents map[string][]byte
		chapters int
	}{
		{"a-volume", map[string][]byte{"missions/vox.txt": mission, "maps/vox_2.bsp": {1}, "addonimage.jpg": []byte("invalid"), "addonimage.png": original.Bytes()}, 2},
		{"b-resource", map[string][]byte{"missions/vox.txt": mission, "sound/effect.wav": {1}}, 2},
		{"z-first", map[string][]byte{"missions/vox.txt": mission, "maps/vox_1.bsp": {1}}, 2},
		{"soundtrack", map[string][]byte{"sound/music.wav": {1}, "addoninfo.txt": []byte(`"AddonInfo" { "addonDescription" "Custom music for Vox Aeterna" }`)}, 0},
	}
	rows := make([]LibraryEntry, 0, len(fixtures))
	for _, fixture := range fixtures {
		name := fixture.id + ".vpk"
		writeMapInspectionTestVPK(t, filepath.Join(addons, name), fixture.contents)
		st, err := libraryFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if fixture.id == "a-volume" {
			// An older digest record remains usable while it gains cover and grouping metadata.
			record := libraryHash{Name: name, Size: st.Size(), Modified: st.ModTime().UnixNano(), Sum: strings.Repeat("a", 64), Local: &localMapFacts{}}
			raw, err := json.Marshal(record)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(filepath.Dir(libraryPath(name)), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(libraryPath(name), raw, 0600); err != nil {
				t.Fatal(err)
			}
		}
		if err := indexLibraryFile(name); err != nil {
			t.Fatal(err)
		}
		record, ok := cachedLibraryRecord(name, st)
		if !ok || record.Local == nil || (fixture.id == "a-volume" && record.Sum != strings.Repeat("a", 64)) {
			t.Fatalf("record %s: %+v", name, record)
		}
		rows = append(rows, LibraryEntry{ID: fixture.id, Name: name, Size: st.Size(), Library: LibraryMetadata{
			Role: "single", GroupID: fixture.id, Chapters: fixture.chapters, Campaigns: []string{"Vox Aeterna"},
		}})
	}
	visible := []LibraryEntry{rows[1], rows[2], rows[3]}
	GroupLocalMapLibrary(visible)
	if visible[1].Library.Role != "main" || visible[1].LocalCover != "" {
		t.Fatalf("cover from a hidden volume: %+v", visible[1])
	}
	GroupLocalMapLibrary(rows)
	lead := rows[2]
	if lead.Library.Role != "main" || len(lead.Library.Dependencies) != 3 || lead.LocalCover == "" || lead.LocalCover != rows[0].LocalCover {
		t.Fatalf("wrong main or inherited cover: %+v", rows)
	}
	for _, i := range []int{0, 1, 3} {
		if rows[i].Library.Role != "dependency" || rows[i].Library.GroupID != lead.ID {
			t.Fatalf("not grouped: %+v", rows[i])
		}
	}
	data, err := ReadCachedLocalMapCover(lead.LocalCover)
	if err != nil {
		t.Fatal(err)
	}
	img, err := jpeg.Decode(bytes.NewReader(data))
	if err != nil || img.Bounds().Size() != image.Pt(32, 16) {
		t.Fatalf("cover dimensions: %v %v", img, err)
	}
	if err := os.WriteFile(filepath.Join(addons, rows[0].Name), []byte("replacement"), 0600); err != nil {
		t.Fatal(err)
	}
	visible = []LibraryEntry{{Name: rows[0].Name, ID: rows[0].ID, Size: int64(len("replacement")), Library: LibraryMetadata{Role: "single"}}}
	GroupLocalMapLibrary(visible)
	if visible[0].LocalCover != "" {
		t.Fatalf("stale cover: %+v", visible[0])
	}
}

func TestLocalMapDoesNotGroupAmbiguousPackages(t *testing.T) {
	for _, tt := range []struct{ description, title string }{
		{"Music addon for the Prodeus Requiem campaign", "prodeus requiem"},
		{"Custom music for Vox Aeterna", "vox aeterna"},
	} {
		target := localMapMusicTarget([]byte(`"AddonInfo" { "addonDescription" "` + tt.description + `" }`))
		if target != tt.title {
			t.Fatalf("target %q, want %q", target, tt.title)
		}
		rows := []LibraryEntry{
			{ID: "map-a", Library: LibraryMetadata{Role: "single", Campaigns: []string{tt.title}, Chapters: 5}},
			{ID: "map-b", Library: LibraryMetadata{Role: "single", Campaigns: []string{tt.title}, Chapters: 5}},
			{ID: "music", Library: LibraryMetadata{Role: "single"}},
		}
		facts := map[int]localMapFacts{
			0: {MissionSet: "identical", Maps: []string{"first"}},
			1: {MissionSet: "identical", Maps: []string{"first"}},
			2: {MusicFor: target},
		}
		groupLocalMaps(rows, facts)
		for _, row := range rows {
			if row.Library.Role != "single" {
				t.Fatalf("ambiguous association: %+v", rows)
			}
		}
		groupLocalMaps(rows[:2], map[int]localMapFacts{0: facts[0], 1: facts[2]})
		if rows[1].Library.Role != "single" {
			t.Fatalf("playable map mistaken for music: %+v", rows)
		}
	}
}
