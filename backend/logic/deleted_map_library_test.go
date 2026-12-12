package logic

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"l4d2-manager-next/consts"
)

func setupDeletionGroup(t *testing.T) {
	t.Helper()
	setupLifecycleTest(t)
	resetMapSummaryCacheForTest()
	t.Cleanup(resetMapSummaryCacheForTest)
	for name, meta := range map[string]WorkshopMeta{
		"main.vpk": {WorkshopID: "123456789", Title: "Alpha Part 1/2"},
		"part.vpk": {WorkshopID: "123456790", Title: "Alpha Part 2/2"},
	} {
		contents := map[string]string{"materials/test.vmt": "test"}
		if name == "main.vpk" {
			contents = map[string]string{"missions/test.txt": `"mission" { "DisplayTitle" "Campaign" "modes" { "coop" { "1" { "Map" "test_m1" } } } }`}
		}
		path := filepath.Join(consts.AddonsBasePath, name)
		writeMapDetailTestVPK(t, path, contents)
		if err := SaveWorkshopMetaForVPK(path, meta); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(consts.MapListFilePath, []byte("part.vpk\nmain.vpk\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := saveDependencyRecord(dependencyRecord{ID: "123456789", Required: []string{"123456790"}, Verified: time.Now().Add(-time.Minute)}); err != nil {
		t.Fatal(err)
	}
}

func deletedLibraries(t *testing.T, name string) []DeletedMapLibrary {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(consts.AddonsBasePath, "deleted-vpk-meta", name+".deleted-*.json"))
	if err != nil {
		t.Fatal(err)
	}
	var result []DeletedMapLibrary
	for _, file := range files {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		var record struct {
			Library *DeletedMapLibrary `json:"library"`
		}
		if err := json.Unmarshal(data, &record); err != nil || record.Library == nil {
			t.Fatalf("missing library: %s %v", data, err)
		}
		result = append(result, *record.Library)
	}
	return result
}

func TestDeletedLibrarySnapshot(t *testing.T) {
	for _, mode := range []string{"part-first", "main-first", "separate", "clear", "expire"} {
		t.Run(mode, func(t *testing.T) {
			setupDeletionGroup(t)
			check := func(r MapDeleteResult, err error) {
				t.Helper()
				if err != nil || len(r.Failed) > 0 || len(r.Deleted) == 0 {
					t.Fatalf("%+v %v", r, err)
				}
			}
			switch mode {
			case "part-first":
				check(DeleteMaps([]string{"part.vpk", "main.vpk"}))
			case "main-first":
				check(DeleteMaps([]string{"main.vpk", "part.vpk"}))
			case "separate":
				check(DeleteMaps([]string{"main.vpk"}))
				resetMapSummaryCacheForTest()
				check(DeleteMaps([]string{"part.vpk"}))
			case "clear":
				check(ClearUnlockedMaps())
			case "expire":
				items, err := ListMapLifecycleItems()
				if err != nil {
					t.Fatal(err)
				}
				for _, item := range items {
					ageLifecycleTestMap(t, item.Name, time.Now().Add(-48*time.Hour))
				}
				check(DeleteExpiredMaps(time.Now(), 1))
			}
			for name, want := range map[string]DeletedMapLibrary{
				"main.vpk": {GroupID: "main", GroupWorkshopID: "123456789", GroupTitle: "Alpha Part 1/2", GroupSize: 2, Role: "main", Part: 1, PartTotal: 2, Title: "Alpha Part 1/2"},
				"part.vpk": {GroupID: "main", GroupWorkshopID: "123456789", GroupTitle: "Alpha Part 1/2", GroupSize: 2, Role: "dependency", Part: 2, PartTotal: 2, Title: "Alpha Part 2/2"},
			} {
				if got := deletedLibraries(t, name); len(got) != 1 || got[0] != want {
					t.Fatalf("%s: got %+v want %+v", name, got, want)
				}
			}
		})
	}
}

func TestDeletedLibraryDoesNotGuess(t *testing.T) {
	for _, mode := range []string{"hidden-main", "title-only", "reinstall", "replaced-owner"} {
		t.Run(mode, func(t *testing.T) {
			setupDeletionGroup(t)
			switch mode {
			case "hidden-main":
				if err := os.WriteFile(consts.MapListFilePath, []byte("part.vpk\n"), 0600); err != nil {
					t.Fatal(err)
				}
			case "title-only":
				if err := os.Remove(dependencyPath("123456789")); err != nil {
					t.Fatal(err)
				}
			case "replaced-owner":
				if r, err := DeleteMaps([]string{"main.vpk"}); err != nil || len(r.Deleted) != 1 {
					t.Fatalf("%v %v", r, err)
				}
				writeLifecycleTestMap(t, "main.vpk", true)
				if r, err := DeleteMaps([]string{"main.vpk"}); err != nil || len(r.Deleted) != 1 {
					t.Fatalf("%v %v", r, err)
				}
			case "reinstall":
				if r, err := DeleteMaps([]string{"main.vpk", "part.vpk"}); err != nil || len(r.Deleted) != 2 {
					t.Fatalf("%v %v", r, err)
				}
				writeLifecycleTestMap(t, "part.vpk", true)
				if err := SaveWorkshopMetaForVPK(filepath.Join(consts.AddonsBasePath, "part.vpk"), WorkshopMeta{WorkshopID: "123456790", Title: "Alpha Part 2/2"}); err != nil {
					t.Fatal(err)
				}
			}
			if r, err := DeleteMaps([]string{"part.vpk"}); err != nil || len(r.Deleted) != 1 {
				t.Fatalf("%v %v", r, err)
			}
			libs := deletedLibraries(t, "part.vpk")
			if mode == "reinstall" && len(libs) != 2 {
				t.Fatal(libs)
			}
			for _, lib := range libs {
				if lib.Role == "single" && lib.GroupID == "part" && lib.GroupSize == 1 {
					return
				}
			}
			t.Fatalf("unexpected grouping: %+v", libs)
		})
	}
}
