package logic

import (
	"testing"
	"time"
)

func TestCampaignGroupSharedAndStale(t *testing.T) {
	summaries := map[string]MapSummary{}
	var files []MapLifecycleItem
	required := map[string][]string{"910000001": {"910000003"}, "910000002": {"910000003"}}
	for name, id := range map[string]string{"a.vpk": "910000001", "b.vpk": "910000002", "part.vpk": "910000003"} {
		n := 1
		if name == "part.vpk" {
			n = 0
		}
		summaries[name] = MapSummary{ChapterCount: n, Workshop: &WorkshopMeta{WorkshopID: id}}
		files = append(files, MapLifecycleItem{Name: name, Size: 10})
		workshopDependencyCache.Store(id, cachedWorkshopDependencies{ids: required[id], expires: time.Now().Add(time.Hour)})
		t.Cleanup(func() { workshopDependencyCache.Delete(id) })
	}
	rel := classifyMapPackages(summaries, required)
	g := campaignGroups(files, summaries, rel)["a.vpk"]
	if !g.Verified || g.Size != 20 || len(g.Parts) != 1 || g.Parts[0].Keep != "共享资源" {
		t.Fatalf("shared: %+v", g)
	}
	workshopDependencyCache.Store("910000001", cachedWorkshopDependencies{ids: required["910000001"], stale: true, expires: time.Now().Add(time.Minute)})
	groups := campaignGroups(files, summaries, rel)
	if groups["a.vpk"].Verified || !groups["b.vpk"].Verified || groups["a.vpk"].Parts[0].Source != "unverified" {
		t.Fatalf("stale: %+v", groups)
	}
	workshopDependencyCache.Store("910000001", cachedWorkshopDependencies{expires: time.Now().Add(time.Minute)})
	g = campaignGroups(files, summaries, rel)["a.vpk"]
	if g.Verified || g.Parts[0].Source != "title_hint" {
		t.Fatalf("hint: %+v", g)
	}
}
