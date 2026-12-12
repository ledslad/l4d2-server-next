package logic

import (
	"context"
	"slices"
	"sort"
	"time"
)

type GroupMember struct {
	Name   string `json:"name"`
	Title  string `json:"title"`
	Size   int64  `json:"size_bytes"`
	Source string `json:"source"`
	Keep   string `json:"keep_reason,omitempty"`
}

type CampaignGroup struct {
	Keep     string        `json:"keep_reason,omitempty"`
	Parts    []GroupMember `json:"parts"`
	Size     int64         `json:"total_bytes"`
	Verified bool          `json:"verified"`
	Missing  []string      `json:"missing_required_ids,omitempty"`
}

func ReadCampaignGroups(ctx context.Context) (map[string]CampaignGroup, error) {
	relations, err := GetMapPackageRelations(ctx)
	if err != nil {
		return nil, err
	}
	files, err := ListMapLifecycleItems()
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(files))
	for _, f := range files {
		names = append(names, f.Name)
	}
	return campaignGroups(files, GetMapSummaries(names), relations), nil
}

func campaignGroups(files []MapLifecycleItem, summaries map[string]MapSummary, relations map[string]MapPackageRelations) map[string]CampaignGroup {
	byName := map[string]MapLifecycleItem{}
	ids := map[string]string{}
	installed := map[string]int{}
	records := map[string]cachedWorkshopDependencies{}
	complete := true
	now := time.Now()
	unverified := map[string]bool{}
	for _, f := range files {
		byName[f.Name] = f
		s := summaries[f.Name]
		if f.Missing || f.Error != "" || (s.Error != "" && !s.NoMissionFiles) {
			complete = false
			unverified[f.Name] = true
		}
		if s.Workshop == nil {
			continue
		}
		id := s.Workshop.WorkshopID
		ids[f.Name] = id
		installed[id]++
		if rec, ok := workshopDependencyCache.Load(id); ok {
			records[f.Name] = rec.(cachedWorkshopDependencies)
		}
		if rec := records[f.Name]; rec.stale || !rec.expires.After(now) || installed[id] > 1 {
			complete = false
			unverified[f.Name] = true
		}
	}
	out := map[string]CampaignGroup{}
	for root, s := range summaries {
		if s.ChapterCount == 0 {
			continue
		}
		g := CampaignGroup{Size: byName[root].Size, Verified: true, Parts: []GroupMember{}}
		if byName[root].Locked {
			g.Keep = "主图已锁定"
		} else if len(relations[root].DependencyOf) > 0 {
			g.Keep = "主图也被其他地图引用"
		}
		seen := map[string]bool{root: true}
		pending := []string{root}
		for len(pending) > 0 {
			parent := pending[0]
			pending = pending[1:]
			if unverified[parent] || ids[parent] == "" || installed[ids[parent]] != 1 {
				g.Verified = false
			}
			for _, id := range records[parent].ids {
				if installed[id] == 0 && !slices.Contains(g.Missing, id) {
					g.Missing = append(g.Missing, id)
					g.Verified = false
				}
			}
			for _, ref := range relations[parent].Dependencies {
				if seen[ref.Name] {
					continue
				}
				seen[ref.Name] = true
				f, found := byName[ref.Name]
				if !found {
					g.Verified = false
					continue
				}
				part := GroupMember{Name: ref.Name, Title: ref.Title, Size: f.Size, Source: "required_items"}
				if !slices.Contains(records[parent].ids, ids[ref.Name]) {
					part.Source = "title_hint"
					g.Verified = false
				} else if unverified[parent] {
					part.Source = "unverified"
				}
				switch {
				case f.Locked:
					part.Keep = "已锁定"
				case summaries[ref.Name].ChapterCount > 0:
					part.Keep = "包含独立战役"
				case len(relations[ref.Name].DependencyOf) > 1:
					part.Keep = "共享资源"
				case part.Source == "title_hint":
					part.Keep = "仅标题推断"
				case parent != root:
					part.Keep = "间接依赖，需核对"
				case !complete:
					part.Keep = "依赖未核实"
				}
				g.Size += f.Size
				g.Parts = append(g.Parts, part)
				if part.Source != "title_hint" {
					pending = append(pending, ref.Name)
				}
			}
		}
		// Some resource packs declare the chapter-bearing VPK as their own
		// requirement. Show the reverse link without changing dependency direction.
		for _, ref := range relations[root].DependencyOf {
			f, found := byName[ref.Name]
			if !found || seen[ref.Name] || summaries[ref.Name].ChapterCount > 0 {
				continue
			}
			seen[ref.Name] = true
			g.Verified = false
			g.Parts = append(g.Parts, GroupMember{Name: ref.Name, Title: ref.Title, Size: f.Size,
				Source: "reverse_reference", Keep: "反向引用，需核对"})
			g.Size += f.Size
		}
		sort.Strings(g.Missing)
		out[root] = g
	}
	return out
}
