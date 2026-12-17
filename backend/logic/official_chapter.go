package logic

import "strings"

type OfficialMapChapter struct {
	Title, FirstMap string
	Index, Total    int
}

// Official campaigns are not installed VPKs and must not match a custom file.
var officialChapters = func() map[string]OfficialMapChapter {
	index := make(map[string]OfficialMapChapter)
	for title, codes := range map[string]string{
		"死亡中心":  "c1m1_hotel c1m2_streets c1m3_mall c1m4_atrium",
		"黑色狂欢节": "c2m1_highway c2m2_fairgrounds c2m3_coaster c2m4_barns c2m5_concert",
		"沼泽激战":  "c3m1_plankcountry c3m2_swamp c3m3_shantytown c3m4_plantation",
		"暴风骤雨":  "c4m1_milltown_a c4m2_sugarmill_a c4m3_sugarmill_b c4m4_milltown_b c4m5_milltown_escape",
		"教区":    "c5m1_waterfront c5m2_park c5m3_cemetery c5m4_quarter c5m5_bridge",
		"消逝":    "c6m1_riverbank c6m2_bedlam c6m3_port",
		"牺牲":    "c7m1_docks c7m2_barge c7m3_port",
		"毫不留情":  "c8m1_apartment c8m2_subway c8m3_sewers c8m4_interior c8m5_rooftop",
		"坠机险途":  "c9m1_alleys c9m2_lots",
		"死亡丧钟":  "c10m1_caves c10m2_drainage c10m3_ranchhouse c10m4_mainstreet c10m5_houseboat",
		"静寂时分":  "c11m1_greenhouse c11m2_offices c11m3_garage c11m4_terminal c11m5_runway",
		"血腥收获":  "c12m1_hilltop c12m2_traintunnel c12m3_bridge c12m4_barn c12m5_cornfield",
		"刺骨寒溪":  "c13m1_alpinecreek c13m2_southpinestream c13m3_memorialbridge c13m4_cutthroatcreek",
		"背水一战":  "c14m1_junkyard c14m2_lighthouse",
	} {
		chapters := strings.Fields(codes)
		for i, code := range chapters {
			index[code] = OfficialMapChapter{title, chapters[0], i + 1, len(chapters)}
		}
	}
	return index
}()

func OfficialChapter(code string) (OfficialMapChapter, bool) {
	chapter, ok := officialChapters[code]
	return chapter, ok
}
