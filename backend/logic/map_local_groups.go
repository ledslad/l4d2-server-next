package logic

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"l4d2-manager-next/consts"
	"l4d2-manager-next/pkg/valve/vdf"
	"l4d2-manager-next/pkg/valve/vpk"
	"l4d2-manager-next/pkg/vpkmission"
)

const (
	maxLocalMapMetadata  = 256 << 10
	maxLocalMapTree      = 16 << 20
	localMapFactsVersion = 2
)

type localMapFacts struct {
	Version    int      `json:"version,omitempty"`
	Cover      string   `json:"cover,omitempty"`
	Maps       []string `json:"maps,omitempty"`
	MissionSet string   `json:"mission_set,omitempty"`
	FirstMap   string   `json:"first_map,omitempty"`
	MusicFor   string   `json:"music_for,omitempty"`
}

func scanLocalMapFacts(opener *vpk.Opener, file *os.File) (localMapFacts, []byte) {
	var header [12]byte
	if _, err := file.ReadAt(header[:], 0); err != nil {
		return localMapFacts{}, nil
	}
	treeSize := binary.LittleEndian.Uint32(header[8:])
	if treeSize > maxLocalMapTree {
		return localMapFacts{}, nil
	}
	const extendedHeaderSize = 16
	archive, err := vpk.ReadDirectory(io.NewSectionReader(file, 0, int64(len(header)+extendedHeaderSize)+int64(treeSize)))
	if err != nil {
		return localMapFacts{}, nil
	}
	var facts localMapFacts
	var missions []string
	var addonInfo *vpk.File
	covers := newLocalMapArt()
	var hasSound, hasMission, invalidMission bool
	for i := range archive.Files {
		entry := &archive.Files[i]
		name := strings.ToLower(strings.ReplaceAll(entry.Name(), `\`, "/"))
		covers.add(name, entry)
		switch {
		case strings.HasPrefix(name, "maps/") && strings.HasSuffix(name, ".bsp"):
			code := strings.TrimSuffix(strings.TrimPrefix(name, "maps/"), ".bsp")
			if code != "" && !strings.ContainsAny(code, "/\\") {
				facts.Maps = append(facts.Maps, code)
			}
		case strings.HasPrefix(name, "missions/") && strings.HasSuffix(name, ".txt"):
			hasMission = true
			if len(missions) >= 64 || entry.Size() <= 0 || entry.Size() > maxLocalMapMetadata {
				invalidMission = true
				continue
			}
			data, err := entry.Bytes(opener)
			if err != nil {
				invalidMission = true
				continue
			}
			missions = append(missions, fmt.Sprintf("%s\x00%x", name, sha256.Sum256(data)))
			if facts.FirstMap == "" {
				if campaign, err := vpkmission.ParseMission(bytes.NewReader(data)); err == nil && len(campaign.Chapters) > 0 && campaign.Chapters[0] != nil {
					facts.FirstMap = normalizeMapChapterCode(campaign.Chapters[0].Code)
				}
			}
		case strings.HasPrefix(name, "sound/"):
			hasSound = true
		case name == "addoninfo.txt":
			addonInfo = entry
		}
	}
	slices.Sort(facts.Maps)
	facts.Maps = slices.Compact(facts.Maps)
	if len(missions) > 0 && !invalidMission {
		slices.Sort(missions)
		facts.MissionSet = fmt.Sprintf("%x", sha256.Sum256([]byte(strings.Join(missions, "\n"))))
	}
	if len(facts.Maps) == 0 && !hasMission && hasSound && addonInfo != nil && addonInfo.Size() > 0 && addonInfo.Size() <= maxLocalMapMetadata {
		if data, err := addonInfo.Bytes(opener); err == nil && utf8.Valid(data) {
			facts.MusicFor = localMapMusicTarget(data)
		}
	}
	return facts, covers.read(opener, len(facts.Maps) > 0 && facts.MissionSet != "")
}

func localMapMusicTarget(data []byte) string {
	tree, err := vdf.ReadTolerant(bytes.NewReader(bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))))
	if err != nil {
		return ""
	}
	if !strings.EqualFold(tree.Key, "addoninfo") {
		return ""
	}
	value := tree.FindKey("addondescription")
	if value == nil {
		return ""
	}
	description := localMapTitle(value.Value)
	for _, prefix := range []string{"custom music for ", "music addon for ", "music for ", "soundtrack for "} {
		if title, ok := strings.CutPrefix(description, prefix); ok {
			title = strings.TrimSuffix(strings.TrimRight(title, ".!。！"), " campaign")
			return strings.TrimSpace(strings.TrimPrefix(title, "the "))
		}
	}
	return ""
}

func localMapTitle(value string) string {
	return strings.ToLower(strings.Join(strings.Fields(value), " "))
}

// GroupLocalMapLibrary applies local VPK evidence to the filtered display rows.
func GroupLocalMapLibrary(rows []LibraryEntry) {
	facts := make(map[int]localMapFacts)
	for i, row := range rows {
		if row.WorkshopID != "" || row.Library.Role != "single" {
			continue
		}
		if st, err := libraryFile(row.Name); err == nil && row.Size == st.Size() {
			if record, ok := cachedLibraryRecord(row.Name, st); ok && record.Local != nil {
				facts[i] = *record.Local
			}
		}
	}
	groupLocalMaps(rows, facts)
	attachLocalMapCovers(rows, facts)
}

func groupLocalMaps(rows []LibraryEntry, facts map[int]localMapFacts) {
	missionGroups := make(map[string][]int)
	for i := range rows {
		if rows[i].Library.Chapters > 0 && facts[i].MissionSet != "" {
			key := facts[i].MissionSet
			missionGroups[key] = append(missionGroups[key], i)
		}
	}
	for _, members := range missionGroups {
		if len(members) < 2 {
			continue
		}
		seenMaps := make(map[string]bool)
		root, unique := -1, true
		for _, i := range members {
			file := facts[i]
			for _, code := range file.Maps {
				unique = unique && !seenMaps[code]
				seenMaps[code] = true
			}
			if len(file.Maps) > 0 && (root < 0 || localMapLead(rows, facts, i, root)) {
				root = i
			}
		}
		if !unique || root < 0 {
			continue
		}
		for _, i := range members {
			if i != root {
				rows[i].Library.Title = rows[i].ID
				linkLocalMap(&rows[root], &rows[i])
			}
		}
	}
	// A soundtrack declaration can only name a unique, visible playable group.
	titles := make(map[string]int)
	for i, row := range rows {
		if row.Library.Role == "dependency" || row.Library.Chapters == 0 {
			continue
		}
		for _, title := range row.Library.Campaigns {
			key := strings.TrimPrefix(localMapTitle(title), "the ")
			if key == "" {
				continue
			}
			if previous, exists := titles[key]; exists && previous != i {
				titles[key] = -1
			} else {
				titles[key] = i
			}
		}
	}
	for i := range rows {
		if key := facts[i].MusicFor; key != "" && rows[i].Library.Role == "single" && rows[i].Library.Chapters == 0 {
			if root, ok := titles[key]; ok && root >= 0 && len(facts[root].Maps) > 0 {
				linkLocalMap(&rows[root], &rows[i])
			}
		}
	}
}

func localMapLead(rows []LibraryEntry, facts map[int]localMapFacts, a, b int) bool {
	aFirst := slices.Contains(facts[a].Maps, facts[a].FirstMap)
	bFirst := slices.Contains(facts[b].Maps, facts[b].FirstMap)
	if aFirst != bFirst {
		return aFirst
	}
	return rows[a].Name < rows[b].Name
}

func linkLocalMap(parent, child *LibraryEntry) {
	parent.Library.Role = "main"
	child.Library.Role = "dependency"
	child.Library.GroupID = parent.ID
	parent.Library.Dependencies = append(parent.Library.Dependencies, LibraryReference{MapID: child.ID, Title: child.Library.Title})
	child.Library.DependencyOf = []LibraryReference{{MapID: parent.ID, Title: parent.Library.Title}}
}

func readLocalMapFacts(name string, st os.FileInfo) (*localMapFacts, error) {
	opener := vpk.Single(filepath.Join(consts.AddonsBasePath, name))
	defer opener.Close()
	file, err := opener.Dir()
	if err != nil {
		return nil, err
	}
	opened, err := file.Stat()
	if err != nil || !os.SameFile(st, opened) || st.Size() != opened.Size() || !st.ModTime().Equal(opened.ModTime()) {
		return nil, ErrMapLifecycleConflict
	}
	facts, cover := scanLocalMapFacts(opener, file)
	facts.Version = localMapFactsVersion
	if len(cover) > 0 {
		facts.Cover = fmt.Sprintf("%x", sha256.Sum256(cover))
		if err := saveLocalMapCover(facts.Cover, cover); err != nil {
			return nil, err
		}
	}
	return &facts, nil
}

// Only visible volumes may supply artwork. Music can inherit it, but it
// must never supply a soundtrack cover as the campaign's own artwork.
func attachLocalMapCovers(rows []LibraryEntry, facts map[int]localMapFacts) {
	covers := make(map[string]int)
	for i, row := range rows {
		if facts[i].Cover == "" || facts[i].MissionSet == "" || row.Library.Role != "dependency" {
			continue
		}
		parent, exists := covers[row.Library.GroupID]
		if !exists || row.Name < rows[parent].Name {
			covers[row.Library.GroupID] = i
		}
	}
	for i, row := range rows {
		if row.Library.Role == "main" && facts[i].Cover != "" {
			covers[row.ID] = i
		}
	}
	for i := range rows {
		row := &rows[i]
		if row.WorkshopID != "" || row.Library.Preview != "" {
			continue
		}
		cover := facts[i].Cover
		if cover == "" && (row.Library.Role == "main" || row.Library.Role == "dependency") {
			if sibling, ok := covers[row.Library.GroupID]; ok {
				cover = facts[sibling].Cover
			}
		}
		if cover != "" {
			row.LocalCover = cover
			row.Library.LocalCover = true
			row.Library.Preview = "/api/public/maps/" + url.PathEscape(row.ID) + "/thumbnail?v=" + cover
			row.Library.Version = cover
		}
	}
}
