package icons

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	"image/png"

	"github.com/mat/besticon/v3/ico"
	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

const (
	Size    = 64
	maxSide = 1024
	seen    = 0x0800
)

type Tone string

const (
	Plain Tone = ""
	Dark  Tone = "dark"
	Light Tone = "light"
)

type Icon struct {
	PNG  []byte
	Hash string
	Tone Tone
}

var errBlank = errors.New("the icon has no visible pixels")

func Picture(data []byte) (Icon, error) {
	config, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err == nil && format == "ico" {
		config, err = icoPictureConfig(data)
	}
	if err != nil {
		return Icon{}, fmt.Errorf("read the icon: %w", err)
	}
	if config.Width < 1 || config.Height < 1 || config.Width > maxSide || config.Height > maxSide {
		return Icon{}, fmt.Errorf("the icon is %dx%d, outside 1 to %d pixels a side", config.Width, config.Height, maxSide)
	}
	decoded, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return Icon{}, fmt.Errorf("decode the icon: %w", err)
	}
	visible, ok := visibleBounds(decoded)
	if !ok {
		return Icon{}, errBlank
	}
	side := max(visible.Dx(), visible.Dy())
	square := image.NewNRGBA(image.Rect(0, 0, side, side))
	offset := image.Pt((side-visible.Dx())/2, (side-visible.Dy())/2)
	draw.Draw(square, visible.Sub(visible.Min).Add(offset), decoded, visible.Min, draw.Src)
	scaled := image.NewNRGBA(image.Rect(0, 0, Size, Size))
	draw.CatmullRom.Scale(scaled, scaled.Bounds(), square, square.Bounds(), draw.Src, nil)
	var out bytes.Buffer
	if err := png.Encode(&out, scaled); err != nil {
		return Icon{}, fmt.Errorf("encode the icon: %w", err)
	}
	sum := sha256.Sum256(out.Bytes())
	return Icon{PNG: out.Bytes(), Hash: hex.EncodeToString(sum[:6]), Tone: toneOf(scaled)}, nil
}

func icoPictureConfig(data []byte) (image.Config, error) {
	directory, err := ico.ParseIco(bytes.NewReader(data))
	if err != nil {
		return image.Config{}, err
	}
	entry := directory.FindBestIcon()
	if entry == nil || int64(entry.Offset) > int64(len(data)) {
		return image.Config{}, errors.New("the ICO has no picture")
	}
	picture := data[entry.Offset:]
	if config, err := png.DecodeConfig(bytes.NewReader(picture)); err == nil {
		return config, nil
	}
	const bmpHeaderBytes = 40
	if len(picture) < bmpHeaderBytes {
		return image.Config{}, errors.New("the picture in the ICO is cut off")
	}
	return image.Config{
		Width:  int(binary.LittleEndian.Uint32(picture[4:])),
		Height: int(binary.LittleEndian.Uint32(picture[8:]) / 2),
	}, nil
}

func visibleBounds(picture image.Image) (image.Rectangle, bool) {
	bounds := picture.Bounds()
	found := image.Rectangle{}
	hit := false
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			if _, _, _, alpha := picture.At(x, y).RGBA(); alpha < seen {
				continue
			}
			cell := image.Rect(x, y, x+1, y+1)
			if !hit {
				found, hit = cell, true
				continue
			}
			found = found.Union(cell)
		}
	}
	return found, hit
}

func toneOf(picture *image.NRGBA) Tone {
	var cover, light float64
	for offset := 0; offset < len(picture.Pix); offset += 4 {
		alpha := float64(picture.Pix[offset+3]) / 255
		if alpha == 0 {
			continue
		}
		red, green, blue := float64(picture.Pix[offset]), float64(picture.Pix[offset+1]), float64(picture.Pix[offset+2])
		cover += alpha
		light += alpha * (0.2126*red + 0.7152*green + 0.0722*blue) / 255
	}
	if cover == 0 || cover/float64(Size*Size) > 0.85 {
		return Plain
	}
	switch mean := light / cover; {
	case mean < 0.25:
		return Dark
	case mean > 0.8:
		return Light
	default:
		return Plain
	}
}
