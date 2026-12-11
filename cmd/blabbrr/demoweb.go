package main

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"strconv"
)

type demoPage struct {
	kind     string
	body     []byte
	location string
}

type demoPages map[string]demoPage

func demoWeb() http.RoundTripper {
	return demoPages{
		"example.com/blabbrr": {kind: "text/html; charset=utf-8", body: []byte(`<!doctype html><html><head>
<title>blabbrr</title>
<meta property="og:title" content="blabbrr, the IRC client that stays connected">
<meta property="og:description" content="Your channels stay open while you are away. Read what you missed on any device, and answer from your phone.">
<meta property="og:site_name" content="Example">
<meta property="og:image" content="https://example.com/blabbrr-card.png">
</head><body></body></html>`)},
		"example.com/blabbrr-card.png": {kind: "image/png", body: demoPicture(1200, 630, color.NRGBA{R: 64, G: 92, B: 200, A: 255}, color.NRGBA{R: 230, G: 120, B: 90, A: 255})},
		"example.org/harbor.png":       {kind: "image/png", body: demoPicture(800, 500, color.NRGBA{R: 20, G: 120, B: 140, A: 255}, color.NRGBA{R: 240, G: 220, B: 160, A: 255})},
		"example.net/notes":            {kind: "text/html", body: []byte(`<html><head><title>Release notes for the week</title></head><body>notes</body></html>`)},
		"short.example.net/blabbrr":    {location: "https://example.com/blabbrr"},
	}
}

func (pages demoPages) RoundTrip(request *http.Request) (*http.Response, error) {
	page, ok := pages[request.URL.Host+request.URL.Path]
	response := &http.Response{Proto: "HTTP/1.1", ProtoMajor: 1, ProtoMinor: 1, Header: make(http.Header), Request: request}
	switch {
	case !ok:
		response.StatusCode = http.StatusNotFound
		page.body = []byte("not found")
	case page.location != "":
		response.StatusCode = http.StatusFound
		response.Header.Set("Location", page.location)
	default:
		response.StatusCode = http.StatusOK
		response.Header.Set("Content-Type", page.kind)
	}
	response.Header.Set("Content-Length", strconv.Itoa(len(page.body)))
	response.ContentLength = int64(len(page.body))
	response.Body = io.NopCloser(bytes.NewReader(page.body))
	return response, nil
}

func demoPicture(width, height int, from, to color.NRGBA) []byte {
	drawn := image.NewNRGBA(image.Rect(0, 0, width, height))
	for x := range width {
		mix := func(a, b uint8) uint8 { return uint8((int(a)*(width-x) + int(b)*x) / width) }
		shade := color.NRGBA{R: mix(from.R, to.R), G: mix(from.G, to.G), B: mix(from.B, to.B), A: 255}
		for y := range height {
			drawn.SetNRGBA(x, y, shade)
		}
	}
	var encoded bytes.Buffer
	_ = png.Encode(&encoded, drawn)
	return encoded.Bytes()
}
