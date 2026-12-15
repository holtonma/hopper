// Package install holds what a phone needs to put the map on its home screen: the web app manifest
// and the icons. The PNGs are drawn here, in the shape of icon.svg, so the repo holds no binary files.
package install

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"sync"
)

// ground is the dark theme's background (map.css).
const ground = "#14161a"

//go:embed icon.svg
var svg []byte

// Icon is one icon file.
type Icon struct {
	Path string // where it is served
	Size int    // in pixels, or 0 for any size
	Type string
	// Apple says only the page's apple-touch-icon names it, not the manifest.
	Apple bool
}

// Icons returns every icon. The manifest and the server's routes both come from it.
func Icons() []Icon {
	return []Icon{
		{Path: "/icon.svg", Type: "image/svg+xml"},
		{Path: "/icon-180.png", Size: 180, Type: "image/png", Apple: true},
		{Path: "/icon-192.png", Size: 192, Type: "image/png"},
		{Path: "/icon-512.png", Size: 512, Type: "image/png"},
	}
}

// Data returns the icon's file.
func (i Icon) Data() ([]byte, error) {
	if i.Size == 0 {
		return svg, nil
	}
	return PNG(i.Size)
}

type manifestIcon struct {
	Src   string `json:"src"`
	Sizes string `json:"sizes"`
	Type  string `json:"type"`
}

// Manifest returns the web app manifest.
func Manifest() ([]byte, error) {
	var icons []manifestIcon
	for _, icon := range Icons() {
		if icon.Apple {
			continue
		}
		sizes := "any"
		if icon.Size > 0 {
			sizes = fmt.Sprintf("%dx%d", icon.Size, icon.Size)
		}
		icons = append(icons, manifestIcon{Src: icon.Path, Sizes: sizes, Type: icon.Type})
	}
	return json.Marshal(struct {
		Name       string         `json:"name"`
		ShortName  string         `json:"short_name"`
		StartURL   string         `json:"start_url"`
		Scope      string         `json:"scope"`
		Display    string         `json:"display"`
		Background string         `json:"background_color"`
		Theme      string         `json:"theme_color"`
		Icons      []manifestIcon `json:"icons"`
	}{"hopper map", "hopper map", "/", "/", "standalone", ground, ground, icons})
}

// drawn has each PNG, made once when it is first asked for.
var drawn = map[int]func() ([]byte, error){
	180: once(180), 192: once(192), 512: once(512),
}

func once(size int) func() ([]byte, error) {
	return sync.OnceValues(func() ([]byte, error) {
		var file bytes.Buffer
		err := png.Encode(&file, draw(size))
		return file.Bytes(), err
	})
}

// PNG returns the icon as a PNG this many pixels wide, for the sizes that Icons has.
func PNG(size int) ([]byte, error) {
	get, ok := drawn[size]
	if !ok {
		return nil, fmt.Errorf("there is no icon of %d pixels; use one of the sizes in Icons", size)
	}
	return get()
}

// shape is one part of the icon: how far a point of the 512 by 512 drawing is outside it.
type shape struct {
	colour  color.NRGBA
	outside func(x, y float64) float64
}

// bar is a rounded rectangle around the centre, w and h from its middle to its edges.
func bar(w, h, radius float64) func(x, y float64) float64 {
	return func(x, y float64) float64 {
		dx, dy := math.Abs(x-256)-w+radius, math.Abs(y-256)-h+radius
		return math.Hypot(max(dx, 0), max(dy, 0)) + min(max(dx, dy), 0) - radius
	}
}

func station(at float64) func(x, y float64) float64 {
	return func(x, y float64) float64 { return math.Hypot(x-256, y-at) - 44 }
}

func draw(size int) image.Image {
	white := color.NRGBA{R: 0xff, G: 0xff, B: 0xff, A: 0xff}
	shapes := []shape{
		{color.NRGBA{R: 0x14, G: 0x16, B: 0x1a, A: 0xff}, bar(256, 256, 96)},
		{color.NRGBA{R: 0x4a, G: 0xc2, B: 0x6b, A: 0xff}, bar(26, 178, 26)},
		{white, station(116)}, {white, station(256)}, {white, station(396)},
	}
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	scale := float64(size) / 512
	for py := range size {
		for px := range size {
			x, y := (float64(px)+0.5)/scale, (float64(py)+0.5)/scale
			var at color.NRGBA
			for i, s := range shapes {
				// How much of the pixel is inside: the edges come out smooth.
				part := min(1, max(0, 0.5-s.outside(x, y)*scale))
				if i == 0 { // the ground, with nothing behind it
					at = s.colour
					at.A = uint8(math.Round(255 * part))
					continue
				}
				at.R, at.G, at.B = mix(at.R, s.colour.R, part), mix(at.G, s.colour.G, part), mix(at.B, s.colour.B, part)
			}
			img.SetNRGBA(px, py, at)
		}
	}
	return img
}

func mix(under, over uint8, part float64) uint8 {
	return uint8(math.Round(float64(under)*(1-part) + float64(over)*part))
}
