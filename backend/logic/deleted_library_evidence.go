package logic

import "time"

// Older removal records carry chapter codes, but no group. Use only a direct
// link from a playable item in the same batch, cached before that deletion.
// A later Workshop refresh cannot establish an earlier relationship.
func HistoricalLibraryGroup(rows []LibraryEntry, removed time.Time) map[string]*DeletedMapLibrary {
	if len(rows) < 2 {
		return nil
	}
	required := map[string][]string{}
	seen := map[string]bool{}
	byID := map[string]int{}
	for i := range rows {
		r := &rows[i]
		if _, duplicate := byID[r.ID]; duplicate || seen[r.WorkshopID] {
			return nil
		}
		seen[r.WorkshopID] = true
		byID[r.ID] = i
		cached, ok := galleryCached(r.WorkshopID)
		if !ok || cached.Detail.IsCollection || cached.Fetched.After(removed) || removed.Sub(cached.Fetched) > galleryTTL {
			continue
		}
		r.Library.Title = cached.Detail.Title
		if r.Library.Chapters > 0 {
			for _, dep := range cached.Detail.RequiredItems {
				required[r.WorkshopID] = append(required[r.WorkshopID], dep.ID)
			}
		}
	}
	GroupLibrary(rows, required)
	result := map[string]*DeletedMapLibrary{}
	for _, r := range rows {
		m := r.Library
		if m.Role != "main" && m.Role != "dependency" {
			continue
		}
		owner := rows[byID[m.GroupID]]
		result[r.ID] = &DeletedMapLibrary{GroupID: owner.ID, GroupWorkshopID: owner.WorkshopID, GroupTitle: owner.Library.Title,
			GroupSize: 1 + len(owner.Library.Dependencies), Role: m.Role, Part: m.Part, PartTotal: m.PartTotal, Title: m.Title}
	}
	return result
}
