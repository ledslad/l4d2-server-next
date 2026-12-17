package vtf

import (
	"encoding/binary"
	"errors"
	"fmt"
)

// ReadCover decodes the top mip of a bounded, single-frame 2D VTF. It never
// follows non-image resource offsets nor allocates buffers from header lengths.
func ReadCover(data []byte) (*Bitmap, error) {
	le := binary.LittleEndian
	if len(data) < 63 || string(data[:4]) != "VTF\x00" || le.Uint32(data[4:]) != 7 {
		return nil, errors.New("invalid VTF header")
	}
	minor := le.Uint32(data[8:])
	header := int(le.Uint32(data[12:]))
	minHeader := 63
	if minor >= 2 {
		minHeader = 65
	}
	if minor >= 3 {
		minHeader = 80
	}
	if minor > 5 || header < minHeader || header > len(data) {
		return nil, errors.New("unsupported VTF header")
	}
	width, height := int(le.Uint16(data[16:])), int(le.Uint16(data[18:]))
	flags := TextureFlags(le.Uint32(data[20:]))
	if width == 0 || height == 0 || width > 4096 || height > 4096 || width*height > 8_388_608 ||
		le.Uint16(data[24:]) != 1 || flags&TextureFlagsEnvMap != 0 || (minor >= 2 && le.Uint16(data[63:]) != 1) {
		return nil, errors.New("unsupported VTF cover dimensions or frame layout")
	}
	format := ImageFormat(le.Uint32(data[52:]))
	stride := func(w int) int { return coverStride(w, format) }
	if stride(width) == 0 {
		return nil, fmt.Errorf("unsupported VTF cover format %s", format)
	}
	mips := int(data[56])
	if mips == 0 || mips > numMipMapLevels(width, height, 1) {
		return nil, errors.New("invalid VTF mip count")
	}
	offset := header
	if minor >= 3 {
		num := int(le.Uint32(data[68:]))
		if num < 1 || num > (header-80)/8 {
			return nil, errors.New("invalid VTF resource directory")
		}
		offset = 0
		for i := 0; i < num; i++ {
			resource := data[80+i*8 : 88+i*8]
			if resource[0] != 0x30 || resource[1] != 0 || resource[2] != 0 {
				continue
			}
			if offset != 0 || resource[3] != 0 {
				return nil, errors.New("invalid VTF image resource")
			}
			offset = int(le.Uint32(resource[4:]))
			if offset < header || offset > len(data) {
				return nil, errors.New("invalid VTF image offset")
			}
		}
		if offset == 0 {
			return nil, errors.New("missing VTF image resource")
		}
	} else if w, h := int(data[61]), int(data[62]); w != 0 || h != 0 {
		if w == 0 || h == 0 || ImageFormat(le.Uint32(data[57:])) != ImageFormatDXT1 {
			return nil, errors.New("unsupported VTF thumbnail header")
		}
		offset += coverStride(w, ImageFormatDXT1) * coverRows(h, ImageFormatDXT1)
	}
	for mip := 1; mip < mips; mip++ {
		offset += stride(max(1, width>>mip)) * coverRows(max(1, height>>mip), format)
	}
	size := stride(width) * coverRows(height, format)
	if offset > len(data) || size > len(data)-offset {
		return nil, errors.New("truncated VTF cover")
	}
	return &Bitmap{Width: width, Height: height, Depth: 1, Stride: stride(width), Format: format, Pix: data[offset : offset+size]}, nil
}

func coverStride(width int, format ImageFormat) int {
	switch format {
	case ImageFormatDXT1, ImageFormatDXT1OneBitAlpha:
		return ((width + 3) / 4) * 8
	case ImageFormatDXT3, ImageFormatDXT5:
		return ((width + 3) / 4) * 16
	case ImageFormatRGB888, ImageFormatBGR888:
		return width * 3
	case ImageFormatRGBA8888, ImageFormatABGR8888, ImageFormatARGB8888, ImageFormatBGRA8888, ImageFormatBGRX8888:
		return width * 4
	default:
		return 0
	}
}

func coverRows(height int, format ImageFormat) int {
	if imageFormatInfos[format].flags&iffIsCompressed != 0 {
		return (height + 3) / 4
	}
	return height
}
