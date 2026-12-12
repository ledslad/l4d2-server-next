package logic

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"l4d2-manager-next/consts"
)

func TestFetchWorkshopDependenciesUsesRequiredItems(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if id := r.URL.Query().Get("id"); id != "3761588869" {
			t.Errorf("unexpected Workshop ID %q", id)
		}
		fmt.Fprint(w, `{"id":"3761588869","title":"Paradise of Doom (Part 1)","children":[{"id":"1111111111"}],"required_items":[{"id":"3761589291"},{"id":"invalid"},{"id":"3761588869"}]}`)
	}))
	defer server.Close()
	ids, err := fetchWorkshopDependencies(context.Background(), server.URL, "3761588869")
	if err != nil || !reflect.DeepEqual(ids, []string{"3761589291"}) {
		t.Fatalf("got %v, %v", ids, err)
	}
}

func TestClassifyMapPackages(t *testing.T) {
	summary := func(id, title, author string, chapters int) MapSummary {
		return MapSummary{ChapterCount: chapters, Workshop: &WorkshopMeta{WorkshopID: id, Title: title, Author: author}}
	}
	summaries := map[string]MapSummary{
		"campaign.vpk":     summary("1000000001", "Campaign", "Author", 4),
		"another.vpk":      summary("1000000002", "Another", "Author", 3),
		"resources.vpk":    summary("1000000003", "Resources", "Author", 0),
		"unlinked.vpk":     summary("1000000004", "Unlinked", "Author", 0),
		"split1.vpk":       summary("1000000011", "Split (Part 1 of 2)", "Same author", 0),
		"split2.vpk":       summary("1000000012", "Split (Part 2 of 2)", "Same author", 3),
		"incomplete1.vpk":  summary("1000000021", "Incomplete (Part 1/3)", "Same author", 2),
		"incomplete2.vpk":  summary("1000000022", "Incomplete (Part 2/3)", "Same author", 0),
		"otherauthor1.vpk": summary("1000000031", "Other (Part 1/2)", "One author", 2),
		"otherauthor2.vpk": summary("1000000032", "Other (Part 2/2)", "Another author", 0),
	}
	result := classifyMapPackages(summaries, map[string][]string{
		"1000000001": {"1000000001", "1000000002", "1000000003", "1000000003", "1000000099"},
		"1000000002": {"1000000001", "1000000003"},
		"1000000003": {"1000000001"},
	})
	want := map[string]MapPackageRelations{
		"campaign.vpk":  {HasChapters: true, Dependencies: []MapPackageReference{{"another.vpk", "Another"}, {"resources.vpk", "Resources"}}, DependencyOf: []MapPackageReference{{"another.vpk", "Another"}}},
		"another.vpk":   {HasChapters: true, Dependencies: []MapPackageReference{{"campaign.vpk", "Campaign"}, {"resources.vpk", "Resources"}}, DependencyOf: []MapPackageReference{{"campaign.vpk", "Campaign"}}},
		"resources.vpk": {DependencyOf: []MapPackageReference{{"another.vpk", "Another"}, {"campaign.vpk", "Campaign"}}},
		"split1.vpk":    {DependencyOf: []MapPackageReference{{"split2.vpk", "Split (Part 2 of 2)"}}},
		"split2.vpk":    {HasChapters: true, Dependencies: []MapPackageReference{{"split1.vpk", "Split (Part 1 of 2)"}}},
	}
	if !reflect.DeepEqual(result, want) {
		t.Fatalf("got %#v, want %#v", result, want)
	}
}

func TestGetMapPackageRelationsIncludesVPKWithoutMissionFiles(t *testing.T) {
	addons := setupMapSummaryTestPaths(t)
	resetMapSummaryCacheForTest()
	t.Cleanup(resetMapSummaryCacheForTest)
	parentPath := filepath.Join(addons, "campaign.vpk")
	childPath := filepath.Join(addons, "resources.vpk")
	writeMapDetailTestVPK(t, parentPath, map[string]string{
		"missions/campaign.txt": `"mission" { "DisplayTitle" "Campaign" "modes" { "coop" { "1" { "Map" "test_m1" } } } }`,
	})
	writeMapDetailTestVPK(t, childPath, map[string]string{"materials/example.vmt": "example"})
	if err := os.WriteFile(consts.MapListFilePath, []byte("campaign.vpk\nresources.vpk\nmissing.vpk\n"), 0644); err != nil {
		t.Fatal(err)
	}
	for path, id := range map[string]string{parentPath: "1000000051", childPath: "1000000052", filepath.Join(addons, "missing.vpk"): "1000000053"} {
		if err := SaveWorkshopMetaForVPK(path, WorkshopMeta{WorkshopID: id}); err != nil {
			t.Fatal(err)
		}
	}
	workshopDependencyCache.Store("1000000051", cachedWorkshopDependencies{
		ids: []string{"1000000052", "1000000053"}, expires: time.Now().Add(time.Hour),
	})
	workshopDependencyCache.Store("1000000052", cachedWorkshopDependencies{expires: time.Now().Add(time.Hour)})
	t.Cleanup(func() {
		workshopDependencyCache.Delete("1000000051")
		workshopDependencyCache.Delete("1000000052")
	})
	items, err := GetMapPackageRelations(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if got := items["campaign.vpk"].Dependencies; !reflect.DeepEqual(got, []MapPackageReference{{"resources.vpk", "resources.vpk"}}) {
		t.Fatalf("campaign dependencies = %#v", got)
	}
	if got := items["resources.vpk"].DependencyOf; !reflect.DeepEqual(got, []MapPackageReference{{"campaign.vpk", "Campaign"}}) {
		t.Fatalf("resources dependency owners = %#v", got)
	}
}

func TestGetMapPackageRelationsUsesDawnsDeceptionWorkshopDirection(t *testing.T) {
	setupLifecycleTest(t)
	addons := consts.AddonsBasePath
	resetMapSummaryCacheForTest()
	t.Cleanup(resetMapSummaryCacheForTest)
	const part1 = "3478461158"
	const part2 = "3478934394"
	const title1 = "虚伪黎明(Dawn's Deception)PART1"
	const title2 = "虚伪黎明(Dawn's Deception)PART2"
	part1Path := filepath.Join(addons, part1+".vpk")
	part2Path := filepath.Join(addons, part2+".vpk")
	writeMapDetailTestVPK(t, part1Path, map[string]string{"maps/dawnsdeception01.bsp": "BSP"})
	writeMapDetailTestVPK(t, part2Path, map[string]string{
		"missions/dawnsdeception.txt": `"mission" { "DisplayTitle" "Dawn's Deception" "modes" { "coop" { "1" { "Map" "dawnsdeception01" } } } }`,
	})
	if err := os.WriteFile(consts.MapListFilePath, []byte(part1+".vpk\n"+part2+".vpk\n"), 0644); err != nil {
		t.Fatal(err)
	}
	for path, meta := range map[string]WorkshopMeta{
		part1Path: {WorkshopID: part1, Title: title1},
		part2Path: {WorkshopID: part2, Title: title2},
	} {
		if err := SaveWorkshopMetaForVPK(path, meta); err != nil {
			t.Fatal(err)
		}
	}
	workshopDependencyCache.Store(part1, cachedWorkshopDependencies{ids: []string{part2}, expires: time.Now().Add(time.Hour)})
	workshopDependencyCache.Store(part2, cachedWorkshopDependencies{expires: time.Now().Add(time.Hour)})
	t.Cleanup(func() {
		workshopDependencyCache.Delete(part1)
		workshopDependencyCache.Delete(part2)
	})
	got, err := GetMapPackageRelations(context.Background())
	want := map[string]MapPackageRelations{
		part1 + ".vpk": {Dependencies: []MapPackageReference{{part2 + ".vpk", title2}}},
		part2 + ".vpk": {HasChapters: true, DependencyOf: []MapPackageReference{{part1 + ".vpk", title1}}},
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v, %v, want %#v", got, err, want)
	}
	groups, err := ReadCampaignGroups(context.Background())
	g := groups[part2+".vpk"]
	if err != nil || g.Verified || len(g.Parts) != 1 || g.Parts[0].Name != part1+".vpk" || g.Parts[0].Source != "reverse_reference" || g.Parts[0].Keep == "" {
		t.Fatalf("reverse reference: %+v, %v", g, err)
	}
}
