package logic

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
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
	if len(ids) > 1 {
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

func lookupWorkshopDependencies(ctx context.Context, id string) []string {
	if entry, ok := workshopDependencyCache.Load(id); ok {
		cached := entry.(cachedWorkshopDependencies)
		if time.Now().Before(cached.expires) {
			return cached.ids
		}
	}
	select {
	case workshopDependencySlots <- struct{}{}:
		defer func() { <-workshopDependencySlots }()
	case <-ctx.Done():
		return nil
	}
	ids, err := fetchWorkshopDependencies(ctx, workshopDependencyEndpoint, id)
	if ctx.Err() != nil {
		return nil
	}
	ttl := 6 * time.Hour
	if err != nil {
		ttl = 2 * time.Minute
		if entry, ok := workshopDependencyCache.Load(id); ok {
			ids = entry.(cachedWorkshopDependencies).ids
		}
	}
	workshopDependencyCache.Store(id, cachedWorkshopDependencies{ids: ids, expires: time.Now().Add(ttl)})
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
	if detail.IsCollection {
		return nil, nil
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
