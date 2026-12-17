package logic

import (
	"bufio"
	"bytes"
	"path"
	"strings"

	"l4d2-manager-next/pkg/valve/vdf"
	"l4d2-manager-next/pkg/valve/vpk"
	"l4d2-manager-next/pkg/valve/vtf"
)

var localMapRasterNames = [...]string{"addonimage.jpg", "addonimage.jpeg", "addonimage.png", "addoninfo.jpg", "addoninfo.jpeg", "addoninfo.png"}

const localLoadingPrefix = "materials/vgui/loadingscreen_"

type localMapArt struct {
	entries map[string]*vpk.File
	screen  string
	mixed   bool
}

func newLocalMapArt() localMapArt { return localMapArt{entries: make(map[string]*vpk.File)} }

func (a *localMapArt) add(name string, entry *vpk.File) {
	switch {
	case strings.HasPrefix(name, "materials/") && strings.HasSuffix(name, ".vtf"):
	case strings.HasPrefix(name, localLoadingPrefix) && strings.HasSuffix(name, ".vmt"):
	case !strings.Contains(name, "/") && (strings.HasPrefix(name, "addonimage.") || strings.HasPrefix(name, "addoninfo.")):
	default:
		return
	}
	if _, present := a.entries[name]; present {
		// Case-folded duplicates are ambiguous.
		a.entries[name] = nil
	} else {
		a.entries[name] = entry
	}
	if stem, ok := strings.CutPrefix(name, localLoadingPrefix); ok && !strings.Contains(stem, "/") {
		stem = strings.TrimSuffix(strings.TrimSuffix(stem, path.Ext(stem)), "_widescreen")
		if stem != "" {
			a.mixed = a.mixed || (a.screen != "" && a.screen != stem)
			a.screen = stem
		}
	}
}

func localArtBytes(entry *vpk.File, opener *vpk.Opener, limit int) []byte {
	if entry == nil || entry.Size() <= 0 || entry.Size() > limit {
		return nil
	}
	data, err := entry.Bytes(opener)
	if err != nil {
		return nil
	}
	return data
}

func (a localMapArt) read(opener *vpk.Opener, playable bool) []byte {
	for _, name := range localMapRasterNames {
		if data := localArtBytes(a.entries[name], opener, maxGalleryImageBytes); data != nil {
			if image, err := galleryThumbnail(data); err == nil {
				return image
			}
		}
	}
	convert := func(name string) []byte {
		if data := localArtBytes(a.entries[name], opener, maxGalleryImageBytes); data != nil {
			if image, err := vtf.ReadCover(data); err == nil {
				if jpeg, err := encodeGalleryThumbnail(image); err == nil {
					return jpeg
				}
			}
		}
		return nil
	}
	if jpeg := convert("addonimage.vtf"); jpeg != nil {
		return jpeg
	}
	if !playable || a.mixed || a.screen == "" {
		return nil
	}
	for _, variant := range [...]string{"_widescreen", ""} {
		stem := localLoadingPrefix + a.screen + variant
		// Resolve the declared texture inside this VPK only. Do not follow VMT
		// includes, arbitrary game assets, other VPKs, or disk paths.
		if material := localArtBytes(a.entries[stem+".vmt"], opener, 16<<10); material != nil {
			if jpeg := convert(localMaterialTexture(material)); jpeg != nil {
				return jpeg
			}
		} else if jpeg := convert(stem + ".vtf"); jpeg != nil {
			return jpeg
		}
	}
	return nil
}

func localMaterialTexture(material []byte) string {
	// Use raw VDF tokens: a VMT path like vgui\requiem is not a Go-style
	// escaped string (\r must remain a directory separator).
	r := bufio.NewReader(bytes.NewReader(bytes.TrimPrefix(material, []byte("\xef\xbb\xbf"))))
	next := func() (string, vdf.Token, error) {
		for {
			s, tok, err := vdf.ReadToken(r)
			if err != nil || tok != vdf.TokenSpace && tok != vdf.TokenComment {
				return s, tok, err
			}
		}
	}
	if _, tok, err := next(); err != nil || tok != vdf.TokenString && tok != vdf.TokenQuoted {
		return ""
	}
	if _, tok, err := next(); err != nil || tok != vdf.TokenOpenBrace {
		return ""
	}
	depth := 1
	var texture string
	for depth > 0 {
		word, tok, err := next()
		if err != nil {
			return ""
		}
		switch tok {
		case vdf.TokenOpenBrace:
			depth++
		case vdf.TokenCloseBrace:
			depth--
		case vdf.TokenString, vdf.TokenQuoted:
			if depth != 1 || !strings.EqualFold(strings.Trim(word, `"`), "$basetexture") {
				continue
			}
			value, kind, err := next()
			if err != nil || kind != vdf.TokenString && kind != vdf.TokenQuoted || texture != "" {
				return ""
			}
			texture = strings.ToLower(strings.Trim(value, `"`))
			texture = strings.ReplaceAll(strings.ReplaceAll(texture, `\\`, `\`), `\`, "/")
		}
	}
	if texture == "" || path.IsAbs(texture) || path.Clean(texture) != texture || texture == ".." ||
		strings.HasPrefix(texture, "../") || strings.ContainsAny(texture, ":\x00\r\n\t") {
		return ""
	}
	return "materials/" + strings.TrimSuffix(texture, ".vtf") + ".vtf"
}
