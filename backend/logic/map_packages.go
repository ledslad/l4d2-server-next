package logic

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"l4d2-manager-next/consts"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
)

// The same Workshop detail endpoint used by Share. The download parser's
// children field can omit Required Items for ordinary Workshop entries.
const workshopDependencyEndpoint = "https://zhrradiant.com/wp-json/l4d2-workshop/v1/detail"

var (
	workshopDependencyClient = &http.Client{Timeout: 8 * time.Second}
	workshopDependencySlots  = make(chan struct{}, 8)
	workshopDependencyCache  sync.Map
	mapPartPattern           = regexp.MustCompile(`(?i)\bpart[\s_-]*(\d+)[\s_-]*(?:of|/)[\s_-]*(\d+)\b`)
)

type MapPackageReference struct {
	Name  string `json:"name"`
	Title string `json:"title"`
}

type MapPackageRelations struct {
	HasChapters  bool                  `json:"has_chapters"`
	DependencyOf []MapPackageReference `json:"dependency_of,omitempty"`
	Dependencies []MapPackageReference `json:"dependencies,omitempty"`
}

type cachedWorkshopDependencies struct {
	ids     []string
	expires time.Time
	stale   bool
}

type dependencyRecord struct {
	ID       string    `json:"workshop_id"`
	Required []string  `json:"required"`
	Verified time.Time `json:"verified"`
}

func dependencyPath(id string) string {
	return filepath.Join(consts.ManagerDataPath, "map-dependencies", id+".json")
}

func saveDependencyRecord(r dependencyRecord) error {
	if !isValidWorkshopID(r.ID) {
		return fmt.Errorf("invalid workshop ID")
	}
	path := dependencyPath(r.ID)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	data, err := json.Marshal(r)
	if err != nil {
		return err
	}
	return atomicWriteFile(path, data, 0600)
}

func loadDependencyRecord(id string) (cachedWorkshopDependencies, bool) {
	if !isValidWorkshopID(id) {
		return cachedWorkshopDependencies{}, false
	}
	raw, err := os.ReadFile(dependencyPath(id))
	if err != nil {
		if !os.IsNotExist(err) {
			log.Printf("读取地图依赖 %s: %v", id, err)
		}
		return cachedWorkshopDependencies{}, false
	}
	var r dependencyRecord
	if json.Unmarshal(raw, &r) != nil || r.ID != id || r.Verified.IsZero() || r.Verified.After(time.Now()) || r.Required == nil {
		return cachedWorkshopDependencies{}, false
	}
	for _, v := range r.Required {
		if !isValidWorkshopID(v) || v == id {
			return cachedWorkshopDependencies{}, false
		}
	}
	return cachedWorkshopDependencies{ids: r.Required, expires: r.Verified.Add(6 * time.Hour)}, true
}

func GetMapPackageRelations(ctx context.Context) (map[string]MapPackageRelations, error) {
	allowed, err := readAllowedMapNames()
	if err != nil {
		return nil, err
	}
	summaries := make(map[string]MapSummary)
	for name := range allowed {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if meta, err := LoadMapWorkshopMeta(name); err == nil && meta != nil {
			summary := getMapSummary(name)
			if (summary.Error == "" || summary.NoMissionFiles) && summary.Workshop != nil {
				summaries[name] = summary
			}
		}
	}

	ids := make(map[string]bool, len(summaries))
	for _, summary := range summaries {
		ids[summary.Workshop.WorkshopID] = true
	}
	required := make(map[string][]string)
	if len(ids) > 0 {
		lookupCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		jobs := make(chan string, len(ids))
		for id := range ids {
			jobs <- id
		}
		close(jobs)
		var workers sync.WaitGroup
		var requiredMu sync.Mutex
		for range min(len(ids), cap(workshopDependencySlots)) {
			workers.Go(func() {
				for id := range jobs {
					// Read cached relationships even when this refresh reaches its deadline.
					if ids := lookupWorkshopDependencies(lookupCtx, id); len(ids) > 0 {
						requiredMu.Lock()
						required[id] = ids
						requiredMu.Unlock()
					}
				}
			})
		}
		workers.Wait()
	}
	return classifyMapPackages(summaries, required), nil
}

// A newly installed version may have different Required Items. Keep the last
// successful record for display until a refresh succeeds.
func RefreshInstalledDependencies(id string) {
	if !isValidWorkshopID(id) {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	lookupDependencies(ctx, id, true)
}

func lookupWorkshopDependencies(ctx context.Context, id string) []string {
	return lookupDependencies(ctx, id, false)
}

func lookupDependencies(ctx context.Context, id string, refresh bool) []string {
	if _, ok := workshopDependencyCache.Load(id); !ok {
		if prior, found := loadDependencyRecord(id); found {
			workshopDependencyCache.LoadOrStore(id, prior)
		}
	}
	if entry, ok := workshopDependencyCache.Load(id); ok {
		cached := entry.(cachedWorkshopDependencies)
		if !refresh && time.Now().Before(cached.expires) {
			return cached.ids
		}
		if refresh {
			cached.stale = true
			cached.expires = time.Now().Add(15 * time.Second)
			workshopDependencyCache.Store(id, cached)
		}
	}
	select {
	case workshopDependencySlots <- struct{}{}:
		defer func() { <-workshopDependencySlots }()
	case <-ctx.Done():
		if old, ok := workshopDependencyCache.Load(id); ok {
			return old.(cachedWorkshopDependencies).ids
		}
		return nil
	}
	ids, err := fetchWorkshopDependencies(ctx, workshopDependencyEndpoint, id)
	ttl := 6 * time.Hour
	if err != nil {
		ttl = 2 * time.Minute
		if entry, ok := workshopDependencyCache.Load(id); ok {
			ids = entry.(cachedWorkshopDependencies).ids
		}
	} else if writeErr := saveDependencyRecord(dependencyRecord{id, ids, time.Now()}); writeErr != nil {
		log.Printf("保存地图依赖 %s: %v", id, writeErr)
	}
	workshopDependencyCache.Store(id, cachedWorkshopDependencies{ids: ids, expires: time.Now().Add(ttl), stale: err != nil})
	return ids
}

func fetchWorkshopDependencies(ctx context.Context, endpoint, id string) ([]string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint+"?"+url.Values{"id": {id}}.Encode(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := workshopDependencyClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("Workshop detail returned HTTP %d", resp.StatusCode)
	}
	var detail struct {
		ID            string `json:"id"`
		Title         string `json:"title"`
		IsCollection  bool   `json:"is_collection"`
		RequiredItems []struct {
			ID string `json:"id"`
		} `json:"required_items"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&detail); err != nil {
		return nil, err
	}
	if detail.ID != id || strings.TrimSpace(detail.Title) == "" {
		return nil, fmt.Errorf("invalid Workshop detail for %s", id)
	}
	if detail.IsCollection || detail.RequiredItems == nil {
		return nil, fmt.Errorf("missing required_items for %s", id)
	}
	ids := make([]string, 0, len(detail.RequiredItems))
	for _, item := range detail.RequiredItems {
		if isValidWorkshopID(item.ID) && item.ID != id {
			ids = append(ids, item.ID)
		}
	}
	return ids, nil
}

func classifyMapPackages(summaries map[string]MapSummary, required map[string][]string) map[string]MapPackageRelations {
	result := make(map[string]MapPackageRelations)
	byID := make(map[string][]string)
	ref := func(name string) MapPackageReference {
		title := strings.TrimSpace(summaries[name].Workshop.Title)
		if title == "" {
			title = summaries[name].Title
		}
		if title == "" {
			title = name
		}
		return MapPackageReference{Name: name, Title: title}
	}
	link := func(parent, child string) {
		parentRelations, childRelations := result[parent], result[child]
		for _, existing := range childRelations.DependencyOf {
			if existing.Name == parent {
				return
			}
		}
		parentRelations.Dependencies = append(parentRelations.Dependencies, ref(child))
		childRelations.DependencyOf = append(childRelations.DependencyOf, ref(parent))
		result[parent], result[child] = parentRelations, childRelations
	}
	for name, summary := range summaries {
		byID[summary.Workshop.WorkshopID] = append(byID[summary.Workshop.WorkshopID], name)
	}
	for name, summary := range summaries {
		for _, id := range required[summary.Workshop.WorkshopID] {
			if id == summary.Workshop.WorkshopID {
				continue
			}
			for _, child := range byID[id] {
				// When Workshop lists both directions, show the chapter-bearing
				// campaign as the owner of its companion resource pack.
				if summary.ChapterCount == 0 && summaries[child].ChapterCount > 0 &&
					slices.Contains(required[id], summary.Workshop.WorkshopID) {
					continue
				}
				link(name, child)
			}
		}
	}
	for _, parts := range mapMultipartGroups(summaries) {
		var parent string
		for _, name := range parts {
			if summaries[name].ChapterCount > 0 {
				if parent != "" {
					parent = ""
					break
				}
				parent = name
			}
		}
		// A declared relationship takes precedence over a title-based guess.
		if parent == "" || len(result[parent].DependencyOf) > 0 {
			continue
		}
		for _, child := range parts {
			if child != parent && len(result[child].DependencyOf) == 0 {
				link(parent, child)
			}
		}
	}
	for name, relations := range result {
		relations.HasChapters = summaries[name].ChapterCount > 0
		result[name] = relations
		for _, entries := range [][]MapPackageReference{relations.DependencyOf, relations.Dependencies} {
			sort.Slice(entries, func(i, j int) bool { return entries[i].Name < entries[j].Name })
		}
	}
	return result
}

func mapMultipartGroups(summaries map[string]MapSummary) []map[int]string {
	type group struct {
		total   int
		parts   map[int]string
		invalid bool
	}
	groups := make(map[string]*group)
	for name, summary := range summaries {
		author := normalizeMapPartValue(summary.Workshop.Author)
		if author == "" {
			continue
		}
		value := summary.Workshop.Title
		match := mapPartPattern.FindStringSubmatchIndex(value)
		if match == nil {
			value = strings.TrimSuffix(name, filepath.Ext(name))
			match = mapPartPattern.FindStringSubmatchIndex(value)
		}
		if match == nil {
			continue
		}
		part, partErr := strconv.Atoi(value[match[2]:match[3]])
		total, totalErr := strconv.Atoi(value[match[4]:match[5]])
		base := normalizeMapPartValue(value[:match[0]] + value[match[1]:])
		if partErr != nil || totalErr != nil || total < 2 || total > 20 || part < 1 || part > total || base == "" {
			continue
		}
		key := author + "/" + base + "/" + strconv.Itoa(total)
		entry := groups[key]
		if entry == nil {
			entry = &group{total: total, parts: make(map[int]string)}
			groups[key] = entry
		}
		entry.invalid = entry.invalid || entry.parts[part] != ""
		entry.parts[part] = name
	}
	complete := make([]map[int]string, 0, len(groups))
	for _, entry := range groups {
		if !entry.invalid && len(entry.parts) == entry.total {
			complete = append(complete, entry.parts)
		}
	}
	return complete
}

func normalizeMapPartValue(value string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return unicode.ToLower(r)
		}
		return -1
	}, value)
}
