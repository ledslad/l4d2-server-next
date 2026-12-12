package logic

import (
	"log"
	"os"
	"path/filepath"
	"strings"

	"l4d2-manager-next/consts"
)

// Deliberately narrower than LibraryMetadata: no URLs, paths or diagnostics.
type DeletedMapLibrary struct {
	GroupID         string `json:"group_id"`
	GroupTitle      string `json:"group_title"`
	GroupWorkshopID string `json:"group_workshop_id"`
	Role            string `json:"role"`
	Part            int    `json:"part"`
	PartTotal       int    `json:"part_total"`
	Title           string `json:"title"`
	GroupSize       int    `json:"group_size"`
}

// This evidence lives on the surviving installation, not in a global index
// keyed by filename or Workshop ID. Import creates a fresh lifecycle record.
type deletedOwnerEvidence struct {
	WorkshopID string            `json:"workshop_id"`
	Library    DeletedMapLibrary `json:"library"`
}

type removalLibraryEntry struct {
	workshopID string
	file       os.FileInfo
	library    DeletedMapLibrary
}

// Called once, before the first file moves, under MapLifecycleMutex. Only
// local cached associations participate; no Steam calls or title matching.
func removalLibraryLocked(j mapLifecycleJournal) map[string]removalLibraryEntry {
	result := make(map[string]removalLibraryEntry)
	root, err := os.OpenRoot(consts.AddonsBasePath)
	if err != nil {
		log.Printf("读取删除前地图分组失败: %v", err)
		return result
	}
	defer root.Close()
	var rows []LibraryEntry
	present := make(map[string]bool)
	byWorkshop := make(map[string]int)
	counts := make(map[string]int)
	for _, name := range mapLifecycleNames(j.BeforeList) {
		st, err := statMapLifecycleFile(root, name)
		if err != nil {
			continue
		}
		id := strings.TrimSuffix(name, filepath.Ext(name))
		s := getMapSummary(name)
		row := LibraryEntry{Name: name, ID: id, Size: st.Size()}
		row.Library.Chapters = s.ChapterCount
		row.Library.Title = s.Title
		if s.Workshop != nil {
			row.WorkshopID = s.Workshop.WorkshopID
			if title := strings.TrimSpace(s.Workshop.Title); title != "" {
				row.Library.Title = title
			}
		}
		if row.Library.Title == "" {
			row.Library.Title = id
		}
		present[id] = true
		byWorkshop[row.WorkshopID] = len(rows)
		counts[row.WorkshopID]++
		rows = append(rows, row)
		result[name] = removalLibraryEntry{file: st, workshopID: row.WorkshopID}
	}
	PopulateLibrary(rows, false)
	for _, row := range rows {
		m := row.Library
		owner := row
		if m.Role == "dependency" {
			// GroupLibrary emits one exact Workshop reference for a unique owner.
			owner = rows[byWorkshop[m.DependencyOf[0].WorkshopID]]
		}
		entry := result[row.Name]
		entry.library = DeletedMapLibrary{
			GroupID: owner.ID, GroupWorkshopID: owner.WorkshopID, GroupTitle: owner.Library.Title,
			GroupSize: 1 + len(owner.Library.Dependencies), Role: m.Role, Part: m.Part, PartTotal: m.PartTotal, Title: m.Title,
		}
		record := j.Before.Maps[row.Name]
		if prior := record.DeletedOwner; prior != nil && m.Role == "single" && m.Chapters == 0 &&
			prior.WorkshopID == row.WorkshopID && counts[row.WorkshopID] == 1 && sameMapLifecycleFile(record, entry.file) {
			if !present[prior.Library.GroupID] && counts[prior.Library.GroupWorkshopID] == 0 {
				entry.library = prior.Library
			}
		}
		result[row.Name] = entry
	}
	return result
}

func attachRemovalLibrary(j *mapLifecycleJournal, snapshot map[string]removalLibraryEntry) {
	r := j.RemovedMap
	entry, ok := snapshot[r.Filename]
	if !ok || entry.workshopID != r.WorkshopID {
		return
	}
	r.Library = &entry.library
	// A previous owner may have been reinstalled without this dependency.
	// Retire the old evidence before recording the current, verified edges.
	for name, record := range j.After.Maps {
		prior := record.DeletedOwner
		if prior != nil && (prior.Library.GroupID == r.ID || prior.Library.GroupWorkshopID == r.WorkshopID) {
			record.DeletedOwner = nil
			j.After.Maps[name] = record
		}
	}
	if entry.library.Role != "main" {
		return
	}
	for name, child := range snapshot {
		if child.library.Role != "dependency" || child.library.GroupID != r.ID || child.library.GroupWorkshopID != r.WorkshopID || !hasMapLifecycleName(j.BeforeList, name) {
			continue
		}
		record, exists := j.After.Maps[name]
		if !exists {
			record = mapLifecycleRecord(child.file)
		} else if !sameMapLifecycleFile(record, child.file) {
			continue
		}
		record.DeletedOwner = &deletedOwnerEvidence{WorkshopID: child.workshopID, Library: child.library}
		j.After.Maps[name] = record
	}
}
