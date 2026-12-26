package previews

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/jpeg"
	"os"
	"testing"
)

func exifWith(order binary.AppendByteOrder, turn uint16) []byte {
	exif := []byte("II*\x00")
	if order == binary.BigEndian {
		exif = []byte("MM\x00*")
	}
	exif = order.AppendUint32(exif, 8)
	exif = order.AppendUint16(exif, 1)
	exif = order.AppendUint16(exif, 0x0112)
	exif = order.AppendUint16(exif, 3)
	exif = order.AppendUint32(exif, 1)
	exif = order.AppendUint16(exif, turn)
	return append(exif, 0, 0, 0, 0, 0, 0)
}

func jpegWith(t *testing.T, exif []byte) []byte {
	t.Helper()
	var picture bytes.Buffer
	if err := jpeg.Encode(&picture, image.NewGray(image.Rect(0, 0, 40, 20)), nil); err != nil {
		t.Fatal(err)
	}
	segment := append([]byte("Exif\x00\x00"), exif...)
	data := []byte{0xff, 0xd8, 0xff, 0xe1}
	data = binary.BigEndian.AppendUint16(data, uint16(len(segment)+2))
	data = append(data, segment...)
	return append(data, picture.Bytes()[2:]...)
}

func webpWith(t *testing.T, exif []byte) []byte {
	t.Helper()
	picture, err := os.ReadFile("testdata/still.webp")
	if err != nil {
		t.Fatal(err)
	}
	picture = append(picture, "EXIF"...)
	picture = binary.LittleEndian.AppendUint32(picture, uint32(len(exif)))
	picture = append(picture, exif...)
	binary.LittleEndian.PutUint32(picture[4:], uint32(len(picture)-8))
	return picture
}

func TestAPhotoFromAPhoneKeepsItsStoredSizeAndSaysItIsSideways(t *testing.T) {
	p, _ := newFakeWeb(t, nil)
	for turn := range uint16(10) {
		for _, order := range []binary.AppendByteOrder{binary.LittleEndian, binary.BigEndian} {
			picture, _, err := p.keep("https://example.org/photo.jpg", jpegWith(t, exifWith(order, turn)), nil)
			if err != nil {
				t.Fatal(err)
			}
			if picture.Width != 40 || picture.Height != 20 {
				t.Errorf("orientation %d in %v: %dx%d, want 40x20", turn, order, picture.Width, picture.Height)
			}
			if want := turn >= 5 && turn <= 8; picture.Sideways != want {
				t.Errorf("orientation %d in %v: sideways is %t, want %t", turn, order, picture.Sideways, want)
			}
		}
	}
	padded := bytes.Replace(jpegWith(t, exifWith(binary.BigEndian, 6)), []byte{0xff, 0xe1}, []byte{0xff, 0xff, 0xff, 0xe1}, 1)
	if !sideways("jpeg", padded) {
		t.Error("a JPEG photo with padding before its Exif data is not sideways")
	}
}

func TestAWebPKeepsTheSizeThatBrowsersShow(t *testing.T) {
	p, _ := newFakeWeb(t, nil)
	picture, _, err := p.keep("https://example.org/photo.webp", webpWith(t, exifWith(binary.LittleEndian, 6)), nil)
	if err != nil {
		t.Fatal(err)
	}
	if picture.Width != 180 || picture.Height != 88 || picture.Sideways {
		t.Errorf("got %dx%d, sideways %t, want 180x88 as stored", picture.Width, picture.Height, picture.Sideways)
	}
}

func TestBrokenExifLeavesAPictureAsItIs(t *testing.T) {
	whole := exifWith(binary.BigEndian, 6)
	for size := range len(whole) - 6 {
		if turn := orientation(whole[:size]); turn != 0 {
			t.Errorf("the first %d bytes gave orientation %d", size, turn)
		}
	}
	far := bytes.Clone(whole)
	binary.BigEndian.PutUint32(far[4:], 0xffffffff)
	if turn := orientation(far); turn != 0 {
		t.Errorf("a directory outside the data gave orientation %d", turn)
	}
	photo := jpegWith(t, whole)
	for size := range len(photo) {
		sideways("jpeg", photo[:size])
	}
}
