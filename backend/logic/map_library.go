package logic

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"l4d2-manager-next/consts"
)

type LibraryReference struct {
	MapID      string `json:"map_id,omitempty"`
	WorkshopID string `json:"workshop_id"`
	Title      string `json:"title"`
	SteamURL   string `json:"steam_url"`
}

type LibraryMetadata struct {
	LocalCover    bool               `json:"local_cover,omitempty"`
	GroupID       string             `json:"group_id"`
	Role          string             `json:"role"`
	Part          int                `json:"part,omitempty"`
	PartTotal     int                `json:"part_total,omitempty"`
	Title         string             `json:"title"`
	Author        string             `json:"author_name,omitempty"`
	Campaigns     []string           `json:"campaigns,omitempty"`
	Chapters      int                `json:"chapter_count,omitempty"`
	Preview       string             `json:"preview_url,omitempty"`
	Version       string             `json:"thumbnail_version,omitempty"`
	SHA256        string             `json:"sha256,omitempty"`
	Description   string             `json:"description,omitempty"`
	Tags          []string           `json:"tags,omitempty"`
	Subscriptions int64              `json:"subscriptions,omitempty"`
	Updated       string             `json:"workshop_updated_at,omitempty"`
	Dependencies  []LibraryReference `json:"dependencies,omitempty"`
	DependencyOf  []LibraryReference `json:"dependency_of,omitempty"`
}

type LibraryEntry struct {
	LocalCover string          `json:"-"`
	ID         string          `json:"id"`
	Name       string          `json:"name"`
	WorkshopID string          `json:"workshop_id"`
	Size       int64           `json:"size_bytes"`
	Library    LibraryMetadata `json:"library"`
}

type libraryHash struct {
	Name           string
	Size, Modified int64
	Sum            string
	Local          *localMapFacts `json:"local,omitempty"`
}

func libraryPath(name string) string {
	return filepath.Join(consts.ManagerDataPath, "map-library", fmt.Sprintf("%x.json", sha256.Sum256([]byte(name))))
}

func libraryFile(name string) (os.FileInfo, error) {
	if normalized, err := NormalizeMapVPKName(name); err != nil || normalized != name {
		return nil, ErrMapLifecycleInvalidName
	}
	st, err := os.Lstat(filepath.Join(consts.AddonsBasePath, name))
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() || st.Size() <= 0 {
		return nil, ErrMapLifecycleInvalidName
	}
	return st, nil
}

func cachedLibraryRecord(name string, st os.FileInfo) (libraryHash, bool) {
	data, err := os.ReadFile(libraryPath(name))
	var record libraryHash
	if err != nil || json.Unmarshal(data, &record) != nil || record.Name != name || record.Size != st.Size() || record.Modified != st.ModTime().UnixNano() || len(record.Sum) != 64 {
		return libraryHash{}, false
	}
	return record, true
}

func cachedLibraryHash(name string, st os.FileInfo) string {
	record, _ := cachedLibraryRecord(name, st)
	return record.Sum
}

// Only the single background indexer reads VPK bytes; requests read its verified record.
func indexLibraryFile(name string) error {
	st, err := libraryFile(name)
	if err != nil {
		return err
	}
	record, current := cachedLibraryRecord(name, st)
	if current && record.Local != nil && record.Local.Version == localMapFactsVersion {
		return nil
	}
	if !current {
		sum, err := readLibraryDigest(name, st)
		if err != nil {
			return err
		}
		record = libraryHash{Name: name, Size: st.Size(), Modified: st.ModTime().UnixNano(), Sum: sum}
	}
	record.Local, err = readLocalMapFacts(name, st)
	if err != nil {
		return err
	}
	now, err := libraryFile(name)
	if err != nil || !os.SameFile(st, now) || st.Size() != now.Size() || !st.ModTime().Equal(now.ModTime()) {
		return ErrMapLifecycleConflict
	}
	raw, err := json.Marshal(record)
	if err != nil {
		return err
	}
	path := libraryPath(name)
	if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	return atomicWriteFile(path, raw, 0600)
}

func readLibraryDigest(name string, st os.FileInfo) (string, error) {
	f, err := os.Open(filepath.Join(consts.AddonsBasePath, name))
	if err != nil {
		return "", err
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !os.SameFile(st, opened) {
		return "", ErrMapLifecycleConflict
	}
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return "", err
	}
	if n != st.Size() {
		return "", ErrMapLifecycleConflict
	}
	return fmt.Sprintf("%x", h.Sum(nil)), nil
}

func RunMapLibrary(ctx context.Context) {
	var workers sync.WaitGroup
	workers.Go(func() { runLibraryHashes(ctx) })
	defer workers.Wait()
	runLibraryGallery(ctx)
}

func runLibraryHashes(ctx context.Context) {
	tick := time.NewTicker(45 * time.Second)
	defer tick.Stop()
	for {
		names, err := readAllowedMapNames()
		if err != nil {
			log.Printf("读取地图摘要索引: %v", err)
		}
		for name := range names {
			if ctx.Err() != nil {
				return
			}
			if err := indexLibraryFile(name); err != nil && !os.IsNotExist(err) {
				log.Printf("地图摘要 %q: %v", name, err)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

func runLibraryGallery(ctx context.Context) {
	tick := time.NewTicker(45 * time.Second)
	defer tick.Stop()
	for {
		names, err := readAllowedMapNames()
		if err != nil {
			log.Printf("读取地图索引: %v", err)
		} else {
			var ids []string
			for name := range names {
				if ctx.Err() != nil {
					return
				}
				if _, err := libraryFile(name); err != nil {
					continue
				}
				if meta, err := LoadMapWorkshopMeta(name); err == nil && meta != nil {
					ids = append(ids, meta.WorkshopID)
				}
			}
			slices.Sort(ids)
			ids = slices.Compact(ids)
			for _, id := range ids {
				if ctx.Err() != nil {
					break
				}
				if err := RefreshMapGallery(ctx, id, false); err != nil {
					log.Printf("工坊元数据 %s: %v", id, err)
				}
			}
			cover := -1
			for _, id := range ids {
				if ctx.Err() != nil {
					return
				}
				if d, ok := CachedMapGallery(id); ok && d.Preview != "" {
					if err := EnsureMapGallery(ctx, id, &cover); err != nil {
						log.Printf("地图封面 %s: %v", id, err)
					}
				}
			}
			for _, id := range ids {
				if ctx.Err() != nil {
					return
				}
				if err := WarmMapGallery(ctx, id); err != nil {
					log.Printf("地图预览 %s: %v", id, err)
				}
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

var libraryPart = regexp.MustCompile(`(?i)(?:part[ _-]*|\[\s*|\(\s*)([0-9]{1,3})(?:\s*(?:of|/)\s*([0-9]{1,3}))?\s*[\])]?$`)

func (e LibraryEntry) ref() LibraryReference {
	return LibraryReference{WorkshopID: e.WorkshopID, Title: e.Library.Title, SteamURL: "https://steamcommunity.com/sharedfiles/filedetails/?id=" + e.WorkshopID}
}

// Only consider exact IDs present in this already filtered snapshot. Neither a
// shared resource nor an independent playable campaign joins two campaigns.
func GroupLibrary(rows []LibraryEntry, required map[string][]string) {
	byID := map[string]int{}
	for i, r := range rows {
		if !isValidWorkshopID(r.WorkshopID) {
			continue
		}
		if _, duplicate := byID[r.WorkshopID]; duplicate {
			byID[r.WorkshopID] = -1
		} else {
			byID[r.WorkshopID] = i
		}
	}
	edges := make([][]int, len(rows))
	for i, r := range rows {
		if at, ok := byID[r.WorkshopID]; !ok || at != i {
			continue
		}
		for _, id := range required[r.WorkshopID] {
			j, ok := byID[id]
			if !ok || j < 0 || i == j {
				continue
			}
			if rows[j].Library.Chapters > 0 && r.Library.Chapters == 0 {
				edges[j] = append(edges[j], i)
			} else if rows[j].Library.Chapters == 0 {
				edges[i] = append(edges[i], j)
			}
		}
	}
	owners := make([]map[int]bool, len(rows))
	for root, r := range rows {
		if r.Library.Chapters == 0 {
			continue
		}
		queue := []int{root}
		for len(queue) > 0 {
			cur := queue[0]
			queue = queue[1:]
			for _, j := range edges[cur] {
				if owners[j] == nil {
					owners[j] = map[int]bool{}
				}
				if !owners[j][root] {
					owners[j][root] = true
					queue = append(queue, j)
				}
			}
		}
	}
	for i := range rows {
		r := &rows[i]
		m := &r.Library
		m.Role = "single"
		m.GroupID = r.ID
		m.Dependencies, m.DependencyOf = nil, nil
		m.Part, m.PartTotal = 0, 0
		if match := libraryPart.FindStringSubmatch(strings.TrimSpace(m.Title)); match != nil {
			// Local uploads often receive a duplicate-name suffix such as
			// "Campaign (2)" for a soundtrack. It is not a volume number.
			if r.WorkshopID == "" && strings.HasPrefix(match[0], "(") && match[2] == "" {
				continue
			}
			m.Part, _ = strconv.Atoi(match[1])
			m.PartTotal, _ = strconv.Atoi(match[2])
		}
	}
	for child, roots := range owners {
		r := &rows[child]
		if len(roots) > 1 {
			r.Library.Role = "shared"
			continue
		}
		for root := range roots {
			owner := &rows[root]
			owner.Library.Role = "main"
			r.Library.GroupID = owner.ID
			r.Library.Role = "dependency"
			owner.Library.Dependencies = append(owner.Library.Dependencies, r.ref())
			r.Library.DependencyOf = []LibraryReference{owner.ref()}
		}
	}
}

func PopulateLibrary(rows []LibraryEntry, manager bool) {
	req := map[string][]string{}
	for i := range rows {
		r := &rows[i]
		m := &r.Library
		if st, err := libraryFile(r.Name); err == nil && st.Size() == r.Size {
			m.SHA256 = cachedLibraryHash(r.Name, st)
		}
		if !isValidWorkshopID(r.WorkshopID) {
			continue
		}
		d, cached := CachedMapGallery(r.WorkshopID)
		if cached {
			m.Title = d.Title
			m.Author = d.AuthorName
			m.Preview = d.Preview
			if manager {
				m.Tags = d.Tags
				m.Description = d.Description
				m.Subscriptions = d.Subscriptions
			}
			if !d.UpdatedAt.IsZero() {
				m.Updated = d.UpdatedAt.UTC().Format(time.RFC3339)
			}
			if !d.IsCollection {
				for _, ref := range d.RequiredItems {
					req[r.WorkshopID] = append(req[r.WorkshopID], ref.ID)
				}
			}
		}
		if !d.IsCollection && d.RequiredItems == nil {
			if record, ok := loadDependencyRecord(r.WorkshopID); ok {
				req[r.WorkshopID] = record.ids
			}
		}
		if m.Preview != "" {
			m.Version = fmt.Sprintf("%x", sha256.Sum256([]byte(m.Preview+"\n"+m.Updated)))[:16]
		}
	}
	GroupLibrary(rows, req)
}
