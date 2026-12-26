package previews

import (
	"bytes"
	"encoding/binary"
)

// sideways reports whether the picture asks to be turned a quarter before it
// is shown, as photos from phones often do. Chromium and Firefox turn a JPEG but
// not a WebP.
func sideways(format string, data []byte) bool {
	if format != "jpeg" {
		return false
	}
	turn := orientation(jpegExif(data))
	return turn >= 5 && turn <= 8
}

func jpegExif(data []byte) []byte {
	for offset := 2; offset+4 <= len(data) && data[offset] == 0xff; {
		// A marker may be padded with more 0xff bytes.
		if data[offset+1] == 0xff {
			offset++
			continue
		}
		marker, size := data[offset+1], int(binary.BigEndian.Uint16(data[offset+2:]))
		// The picture itself starts here, and no header follows it.
		if marker == 0xda || size < 2 || offset+2+size > len(data) {
			return nil
		}
		segment := data[offset+4 : offset+2+size]
		if exif, found := bytes.CutPrefix(segment, []byte("Exif\x00\x00")); marker == 0xe1 && found {
			return exif
		}
		offset += 2 + size
	}
	return nil
}

// orientation reads tag 0x0112 from the first directory of the Exif data, or
// returns 0.
func orientation(exif []byte) uint16 {
	if len(exif) < 8 {
		return 0
	}
	var order binary.ByteOrder
	switch string(exif[:4]) {
	case "II*\x00":
		order = binary.LittleEndian
	case "MM\x00*":
		order = binary.BigEndian
	default:
		return 0
	}
	start := uint64(order.Uint32(exif[4:]))
	if start+2 > uint64(len(exif)) {
		return 0
	}
	entries := exif[start+2:]
	for range order.Uint16(exif[start:]) {
		if len(entries) < 12 {
			return 0
		}
		// The value is one 16-bit number.
		if order.Uint16(entries) == 0x0112 && order.Uint16(entries[2:]) == 3 && order.Uint32(entries[4:]) == 1 {
			return order.Uint16(entries[8:])
		}
		entries = entries[12:]
	}
	return 0
}
