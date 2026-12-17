package logic

import "testing"

func TestLocalDuplicateNameIsNotVolume(t *testing.T) {
	rows := []LibraryEntry{
		{ID: "music", Library: LibraryMetadata{Title: "Campaign (2)"}},
		{ID: "volume", Library: LibraryMetadata{Title: "Campaign (2/4)"}},
		{ID: "workshop", WorkshopID: "123456789", Library: LibraryMetadata{Title: "Campaign (2)"}},
	}
	GroupLibrary(rows, nil)
	if rows[0].Library.Part != 0 || rows[1].Library.Part != 2 || rows[1].Library.PartTotal != 4 || rows[2].Library.Part != 2 {
		t.Fatal(rows)
	}
}

func TestGroupCoverVisiblePartsAndSoundtrack(t *testing.T) {
	rows := []LibraryEntry{
		{ID: "part3", Library: LibraryMetadata{GroupID: "part2", Role: "dependency"}},
		{ID: "music", Library: LibraryMetadata{GroupID: "part2", Role: "dependency"}},
		{ID: "part1", Library: LibraryMetadata{GroupID: "part2", Role: "dependency"}},
		{ID: "part2", Library: LibraryMetadata{GroupID: "part2", Role: "main"}},
		{ID: "other", Library: LibraryMetadata{GroupID: "other", Role: "single"}},
	}
	facts := map[int]localMapFacts{2: {MissionSet: "set", Cover: "first"}, 3: {MissionSet: "set", Cover: "lead"}}
	for _, want := range []string{"lead", "first", ""} {
		got := append([]LibraryEntry(nil), rows...)
		attachLocalMapCovers(got, facts)
		if got[0].LocalCover != want || got[1].Library.Version != want || got[3].LocalCover != want || got[4].LocalCover != "" {
			t.Fatal(got)
		}
		if want != "" && got[2].LocalCover != "first" {
			t.Fatal("own cover lost")
		}
		if want == "lead" {
			delete(facts, 3)
		} else {
			delete(facts, 2)
		}
	}
}
