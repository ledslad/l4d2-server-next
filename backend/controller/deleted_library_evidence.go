package controller

import (
	"time"

	"l4d2-manager-next/logic"
)

// Attach display data to the opted-in response only; never rewrite history.
func addHistoricalLibrary(records []map[string]any) {
	batches := map[string][]int{}
	for i, r := range records {
		stamp, _ := r["removed_at"].(string)
		if stamp != "" && r["library"] == nil && r["status"] == "removed" && r["error"] == nil && r["remove_error"] == nil && r["verification_error"] == nil {
			batches[stamp] = append(batches[stamp], i)
		}
	}
	for stamp, indices := range batches {
		if len(indices) < 2 {
			continue
		}
		removed, err := time.ParseInLocation("20060102-150405-000000", stamp, time.Local)
		if err != nil {
			continue
		}
		var rows []logic.LibraryEntry
		rowIndex := make(map[string]int, len(indices))
		for _, i := range indices {
			r := records[i]
			id, _ := r["id"].(string)
			workshop, _ := r["workshop_id"].(string)
			chapters, ok := r["maps"].([]any)
			if !ok || id == "" || workshop == "" {
				continue
			}
			rowIndex[id] = i
			rows = append(rows, logic.LibraryEntry{ID: id, WorkshopID: workshop, Library: logic.LibraryMetadata{Chapters: len(chapters)}})
		}
		groups := logic.HistoricalLibraryGroup(rows, removed)
		for id, group := range groups {
			records[rowIndex[id]]["library"] = group
		}
	}
}
