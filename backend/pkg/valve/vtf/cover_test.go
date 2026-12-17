package vtf

import (
	"encoding/binary"
	"image/color"
	"testing"
)

func coverFixture(minor, format uint32) []byte {
	header := 80
	if minor >= 3 {
		header += 8
	}
	b := make([]byte, header)
	copy(b, "VTF\x00")
	le := binary.LittleEndian
	le.PutUint32(b[4:], 7)
	le.PutUint32(b[8:], minor)
	le.PutUint32(b[12:], uint32(header))
	le.PutUint16(b[16:], 4)
	le.PutUint16(b[18:], 4)
	le.PutUint16(b[24:], 1)
	le.PutUint32(b[52:], format)
	b[56] = 2
	le.PutUint16(b[63:], 1)
	if minor >= 3 {
		le.PutUint32(b[68:], 1)
		b[80] = 0x30
		le.PutUint32(b[84:], uint32(header+4))
		b = append(b, 1, 2, 3, 4) // padding before the high-resolution resource
	} else {
		le.PutUint32(b[57:], uint32(ImageFormatDXT1))
		b[61], b[62] = 4, 4
		b = append(b, make([]byte, 8)...)
	}
	return b
}

func TestReadCoverDXT1MipAndBlockOrientation(t *testing.T) {
	for _, version := range []uint32{2, 4} {
		b := coverFixture(version, uint32(ImageFormatDXT1))
		b = append(b, make([]byte, 8)...)
		// Largest mip: red first column in row 0, red last column in row 3.
		b = append(b, 0x00, 0xf8, 0x1f, 0x00, 0x54, 0x55, 0x55, 0x15)
		b = append(b, 0xff, 0xff) // trailing data is not part of the largest mip
		im, err := ReadCover(b)
		if err != nil {
			t.Fatalf("7.%d: %v", version, err)
		}
		red, blue := color.RGBA{R: 255, A: 255}, color.RGBA{B: 255, A: 255}
		for _, tt := range []struct {
			x, y int
			want color.RGBA
		}{{0, 0, red}, {3, 0, blue}, {0, 3, blue}, {3, 3, red}} {
			if got := im.At(tt.x, tt.y); got != tt.want {
				t.Fatalf("7.%d: (%d,%d) = %v want %v", version, tt.x, tt.y, got, tt.want)
			}
		}
	}
}

func TestReadCoverDXT3AndDXT5(t *testing.T) {
	for _, format := range []ImageFormat{ImageFormatDXT3, ImageFormatDXT5} {
		data := coverFixture(4, uint32(format))
		data = append(data, make([]byte, 16)...)
		alpha := []byte{0x2f, 0, 0, 0, 0, 0, 0, 0}
		if format == ImageFormatDXT5 {
			alpha = []byte{255, 0, 8, 0, 0, 0, 0, 0}
		}
		data = append(data, alpha...)
		data = append(data, 0x1f, 0, 0, 0xf8, 0x0f, 0, 0, 0)
		im, err := ReadCover(data)
		if err != nil {
			t.Fatal(err)
		}
		p0, p1 := im.At(0, 0).(color.NRGBA), im.At(1, 0).(color.NRGBA)
		if p0.R == 0 || p0.B == 0 || p0.A != 255 || p1.A >= p0.A {
			t.Fatalf("%s: %v %v", format, p0, p1)
		}
	}
}

func TestReadCoverRejectsInvalidLayout(t *testing.T) {
	good := append(coverFixture(4, uint32(ImageFormatDXT1)), make([]byte, 16)...)
	for name, edit := range map[string]func([]byte){
		"large resource count":    func(b []byte) { binary.LittleEndian.PutUint32(b[68:], 0xffffffff) },
		"invalid resource offset": func(b []byte) { binary.LittleEndian.PutUint32(b[84:], 0xffffffff) },
		"high mip count":          func(b []byte) { b[56] = 255 },
		"unsupported format":      func(b []byte) { b[52] = 255 },
		"animated":                func(b []byte) { b[24] = 2 },
		"cubemap":                 func(b []byte) { b[21] = 0x40 },
	} {
		b := append([]byte(nil), good...)
		edit(b)
		if _, err := ReadCover(b); err == nil {
			t.Errorf("accepted %s", name)
		}
	}
	if _, err := ReadCover(good[:len(good)-1]); err == nil {
		t.Error("accepted truncated mip")
	}
}
