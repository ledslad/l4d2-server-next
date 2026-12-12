package controller

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"l4d2-manager-next/consts"
	"l4d2-manager-next/logic"
)

func TestDeletedLibraryBatchEvidence(t *testing.T) {
	prior := consts.ManagerDataPath
	t.Cleanup(func() { consts.ManagerDataPath = prior })
	now := time.Now().Add(-time.Hour).Truncate(time.Second)
	for _, tc := range []struct {
		name                        string
		age                         time.Duration
		otherBatch, duplicate, want bool
	}{
		{"direct", time.Minute, false, false, true}, {"after", -time.Minute, false, false, false},
		{"old", 7 * time.Hour, false, false, false}, {"separate", time.Minute, true, false, false},
		{"duplicate", time.Minute, false, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			consts.ManagerDataPath = t.TempDir()
			dir := filepath.Join(consts.ManagerDataPath, "map-gallery")
			if err := os.Mkdir(dir, 0700); err != nil {
				t.Fatal(err)
			}
			meta := logic.MapGalleryDetail{ID: "123456", Title: "Campaign [1/2]", RequiredItems: []logic.MapGalleryRequiredItem{{ID: "234567"}}}
			raw, err := json.Marshal(map[string]any{"fetched": now.Add(-tc.age), "detail": meta})
			if err != nil {
				t.Fatal(err)
			}
			if err = os.WriteFile(filepath.Join(dir, "123456.json"), raw, 0600); err != nil {
				t.Fatal(err)
			}
			const fmtStamp = "20060102-150405-000000"
			rows := []map[string]any{
				{"id": "main", "workshop_id": "123456", "maps": []any{"stage"}, "status": "removed", "removed_at": now.Format(fmtStamp)},
				{"id": "part", "workshop_id": "234567", "maps": []any{}, "status": "removed", "removed_at": now.Format(fmtStamp)},
			}
			if tc.otherBatch {
				rows[1]["removed_at"] = now.Add(time.Second).Format(fmtStamp)
			}
			if tc.duplicate {
				rows = append(rows, rows[1])
			}
			addHistoricalLibrary(rows)
			got := storedDeletedLibrary(rows[1]["library"])
			if (got != nil) != tc.want || got != nil && (got.GroupID != "main" || got.GroupSize != 2 || got.Role != "dependency") {
				t.Fatal(got)
			}
		})
	}
}
