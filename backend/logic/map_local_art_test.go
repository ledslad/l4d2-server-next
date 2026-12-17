package logic

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/jpeg"
	"image/png"
	"path/filepath"
	"testing"

	"l4d2-manager-next/consts"
)

func TestLocalMapArtFallbacks(t *testing.T) {
	addons := setupMapSummaryTestPaths(t)
	old := consts.ManagerDataPath
	consts.ManagerDataPath = t.TempDir()
	t.Cleanup(func() { consts.ManagerDataPath = old })
	var raster bytes.Buffer
	if err := png.Encode(&raster, image.NewRGBA(image.Rect(0, 0, 12, 8))); err != nil {
		t.Fatal(err)
	}
	texture := make([]byte, 80+16)
	copy(texture, "VTF\x00")
	binary.LittleEndian.PutUint32(texture[4:], 7)
	binary.LittleEndian.PutUint32(texture[8:], 2)
	binary.LittleEndian.PutUint32(texture[12:], 80)
	texture[16], texture[18], texture[24], texture[52], texture[56], texture[63] = 8, 4, 1, 13, 1, 1
	mission := []byte(`"mission" { "DisplayTitle" "Map" "modes" { "coop" { "1" { "Map" "one" "DisplayName" "One" } } } }`)
	for name, cfg := range map[string]struct {
		entries map[string][]byte
		dims    image.Point
	}{
		"raster before root VTF": {map[string][]byte{"addonimage.png": raster.Bytes(), "addonimage.vtf": texture}, image.Pt(12, 8)},
		"alternate raster":       {map[string][]byte{"addoninfo.png": raster.Bytes()}, image.Pt(12, 8)},
		"root VTF":               {map[string][]byte{"addonimage.vtf": texture}, image.Pt(8, 4)},
		"referenced widescreen VTF": {map[string][]byte{
			"materials/vgui/loadingscreen_one_widescreen.vmt": []byte("UnlitGeneric\n{\n$baseTexture \"vgui\\requiem\"\n}\n"),
			"materials/vgui/loadingscreen_one.vmt":            []byte(`UnlitGeneric { "$baseTexture" "vgui/other" }`),
			"materials/vgui/requiem.vtf":                      texture,
		}, image.Pt(8, 4)},
		"skip ambiguous loading screens": {map[string][]byte{"materials/vgui/loadingscreen_one_widescreen.vtf": texture, "materials/vgui/loadingscreen_two.vtf": texture}, image.Point{}},
		"ignore unrelated texture":       {map[string][]byte{"materials/vgui/unrelated.vtf": texture}, image.Point{}},
	} {
		t.Run(name, func(t *testing.T) {
			cfg.entries["maps/one.bsp"] = []byte{1}
			cfg.entries["missions/one.txt"] = mission
			writeMapInspectionTestVPK(t, filepath.Join(addons, "map.vpk"), cfg.entries)
			st, err := libraryFile("map.vpk")
			if err != nil {
				t.Fatal(err)
			}
			facts, err := readLocalMapFacts("map.vpk", st)
			if err != nil {
				t.Fatal(err)
			}
			if cfg.dims == (image.Point{}) {
				if facts.Cover != "" {
					t.Fatalf("unexpected cover: %s", facts.Cover)
				}
				return
			}
			data, err := ReadCachedLocalMapCover(facts.Cover)
			if err != nil {
				t.Fatal(err)
			}
			im, err := jpeg.DecodeConfig(bytes.NewReader(data))
			if err != nil || image.Pt(im.Width, im.Height) != cfg.dims {
				t.Fatalf("dimensions %v %v want %v", im, err, cfg.dims)
			}
		})
	}
}

func TestLocalMaterialTextureRejectsUnsafeOrAmbiguousReferences(t *testing.T) {
	for _, body := range []string{
		`"$basetexture" "../../addons/foo"`,
		`"$basetexture" "https://example.invalid/x"`,
		`"$basetexture" "/etc/passwd"`,
		`"$basetexture" "vgui/foo" "$basetexture" "vgui/bar"`,
		`key { "$basetexture" "vgui/foo" }`,
	} {
		if got := localMaterialTexture([]byte("UnlitGeneric { " + body + " }")); got != "" {
			t.Fatalf("%s -> %s", body, got)
		}
	}
}
