package install

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"image/color"
	"image/png"
	"reflect"
	"testing"
)

func TestManifest(t *testing.T) {
	data, err := Manifest()
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	icon := func(src, sizes, kind string) any {
		return map[string]any{"src": src, "sizes": sizes, "type": kind}
	}
	want := map[string]any{
		"name": "hopper map", "short_name": "hopper map", "start_url": "/", "scope": "/", "display": "standalone",
		"background_color": "#14161a", "theme_color": "#14161a",
		"icons": []any{
			icon("/icon.svg", "any", "image/svg+xml"), icon("/icon-192.png", "192x192", "image/png"), icon("/icon-512.png", "512x512", "image/png"),
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("the manifest is %s", data)
	}
}

func TestIcons(t *testing.T) {
	for _, icon := range Icons() {
		data, err := icon.Data()
		if err != nil {
			t.Fatal(err)
		}
		if icon.Size == 0 {
			if err := xml.Unmarshal(data, new(struct{})); err != nil {
				t.Errorf("%s: %v", icon.Path, err)
			}
			continue
		}
		img, err := png.Decode(bytes.NewReader(data))
		if err != nil {
			t.Fatalf("%s: %v", icon.Path, err)
		}
		if b := img.Bounds(); b.Dx() != icon.Size || b.Dy() != icon.Size {
			t.Errorf("%s is %v", icon.Path, b)
		}
		// A clear corner, the ground, the track between two stations, and a station.
		for _, at := range []struct {
			x, y int
			want color.NRGBA
		}{
			{0, 0, color.NRGBA{R: 0x14, G: 0x16, B: 0x1a}},
			{100, 256, color.NRGBA{R: 0x14, G: 0x16, B: 0x1a, A: 0xff}},
			{256, 186, color.NRGBA{R: 0x4a, G: 0xc2, B: 0x6b, A: 0xff}},
			{256, 256, color.NRGBA{R: 0xff, G: 0xff, B: 0xff, A: 0xff}},
		} {
			if got := color.NRGBAModel.Convert(img.At(at.x*icon.Size/512, at.y*icon.Size/512)); got != at.want {
				t.Errorf("%s at %d,%d is %v, want %v", icon.Path, at.x, at.y, got, at.want)
			}
		}
	}
	if _, err := PNG(7); err == nil {
		t.Error("an icon of 7 pixels should be an error")
	}
}
