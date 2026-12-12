package logic

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"l4d2-manager-next/consts"
)

func TestLibraryGroupsExactIDsAndSharedResources(t *testing.T) {
	makeRows := func() []LibraryEntry {
		var rows []LibraryEntry
		for i, id := range []string{"575658578", "575665201", "575670582", "575676711", "947357881", "2274787444", "2621559814", "121086524"} {
			m := LibraryMetadata{Title: "同名 Part 2/5"}
			if i == 0 || i == 5 || i == 7 {
				m.Chapters = 5
			}
			if i == 6 {
				m.Title = "Buried Deep [2/2]"
			}
			rows = append(rows, LibraryEntry{ID: id, WorkshopID: id, Library: m})
		}
		return rows
	}
	req := map[string][]string{"575658578": {"575665201", "575670582", "575676711", "947357881"}, "575665201": {"575658578", "575670582"}, "575670582": {"575665201"}, "2274787444": {"2621559814"}}
	rows := makeRows()
	GroupLibrary(rows, req)
	if len(rows[0].Library.Dependencies) != 4 || rows[6].Library.GroupID != "2274787444" || rows[6].Library.Part != 2 || rows[7].Library.Role != "single" {
		t.Fatal(rows)
	}
	req["121086524"] = []string{"947357881"}
	GroupLibrary(rows, req)
	if rows[4].Library.Role != "shared" || len(rows[4].Library.DependencyOf) != 0 || len(rows[0].Library.Dependencies) != 3 {
		t.Fatal(rows)
	}
	rows = append(rows, rows[6])
	GroupLibrary(rows, req)
	if rows[5].Library.Role != "single" || len(rows[5].Library.Dependencies) != 0 || rows[6].Library.Role != "single" || rows[8].Library.Role != "single" {
		t.Fatal("ambiguous Workshop ID must not own a relationship", rows)
	}
	rows = makeRows()[1:5]
	GroupLibrary(rows, req)
	for _, r := range rows {
		if r.Library.Role != "single" {
			t.Fatal("hidden map leaked", r)
		}
	}
}

func TestLibraryIgnoresOldParentOverrides(t *testing.T) {
	old := consts.ManagerDataPath
	consts.ManagerDataPath = t.TempDir()
	t.Cleanup(func() { consts.ManagerDataPath = old })
	path := filepath.Join(consts.ManagerDataPath, "map-library-parents.json")
	const oldSetting = `{"123457":"single","123458":"123456"}`
	if err := os.WriteFile(path, []byte(oldSetting), 0600); err != nil {
		t.Fatal(err)
	}
	if err := saveDependencyRecord(dependencyRecord{ID: "123456", Required: []string{"123457"}, Verified: time.Now()}); err != nil {
		t.Fatal(err)
	}
	for _, manager := range []bool{true, false} {
		rows := []LibraryEntry{
			{ID: "campaign", WorkshopID: "123456", Library: LibraryMetadata{Chapters: 1}},
			{ID: "resource", WorkshopID: "123457"},
			{ID: "unrelated", WorkshopID: "123458"},
		}
		PopulateLibrary(rows, manager)
		if rows[1].Library.GroupID != "campaign" || rows[2].Library.Role != "single" || len(rows[0].Library.Dependencies) != 1 {
			t.Fatal(rows)
		}
		data, err := json.Marshal(rows[1].Library)
		var fields map[string]any
		if err != nil || json.Unmarshal(data, &fields) != nil {
			t.Fatal("invalid library metadata")
		}
		if _, ok := fields["manual_parent"]; ok {
			t.Fatal("manual override field still exposed")
		}
	}
	if b, err := os.ReadFile(path); err != nil || string(b) != oldSetting {
		t.Fatal("old settings modified")
	}
}

func TestLibraryHashInvalidatesOnChange(t *testing.T) {
	oldData, oldRoot := consts.ManagerDataPath, consts.AddonsBasePath
	t.Cleanup(func() { consts.ManagerDataPath = oldData; consts.AddonsBasePath = oldRoot })
	consts.ManagerDataPath = t.TempDir()
	consts.AddonsBasePath = t.TempDir()
	path := filepath.Join(consts.AddonsBasePath, "a.vpk")
	if err := os.WriteFile(path, []byte("abc"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := indexLibraryFile("a.vpk"); err != nil {
		t.Fatal(err)
	}
	st, _ := os.Stat(path)
	if cachedLibraryHash("a.vpk", st) != "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad" {
		t.Fatal("wrong digest")
	}
	if err := os.WriteFile(path, []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}
	st, _ = os.Stat(path)
	if cachedLibraryHash("a.vpk", st) != "" {
		t.Fatal("stale digest")
	}
}
