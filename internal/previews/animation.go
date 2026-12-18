package previews

import (
	"bytes"
	"encoding/binary"

	"golang.org/x/image/riff"
)

func animated(format string, data []byte) bool {
	switch format {
	case "gif":
		return multipleGIFImages(data)
	case "webp":
		_, chunks, err := riff.NewReader(bytes.NewReader(data))
		if err != nil {
			return false
		}
		for {
			id, size, _, err := chunks.Next()
			if err != nil {
				return false
			}
			if string(id[:]) == "ANIM" {
				return size == 6
			}
		}
	case "png":
		for offset := 8; offset+12 <= len(data); {
			size := binary.BigEndian.Uint32(data[offset:])
			if size > uint32(len(data)-offset-12) {
				return false
			}
			switch string(data[offset+4 : offset+8]) {
			case "acTL":
				return size == 8
			case "IDAT", "IEND":
				return false
			}
			offset += 12 + int(size)
		}
	}
	return false
}

func multipleGIFImages(data []byte) bool {
	if len(data) < 13 {
		return false
	}
	paletteBytes := func(flags byte) int {
		if flags&0x80 == 0 {
			return 0
		}
		return 3 * (2 << (flags & 7))
	}
	images := 0
	for offset := 13 + paletteBytes(data[10]); offset < len(data); {
		switch data[offset] {
		case 0x21:
			offset += 2
		case 0x2c:
			if offset+10 > len(data) {
				return false
			}
			offset += 10 + paletteBytes(data[offset+9]) + 1
			images++
		default:
			return false
		}
		for {
			if offset >= len(data) {
				return false
			}
			size := int(data[offset])
			offset += 1 + size
			if size == 0 {
				break
			}
		}
		if images == 2 {
			return true
		}
	}
	return false
}
