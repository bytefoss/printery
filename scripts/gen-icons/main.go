// Command gen-icons draws the app icons. Run it from the repository root: go run ./scripts/gen-icons
package main

import (
	"image"
	"image/color"
	"image/png"
	"log"
	"math"
	"os"
	"path/filepath"
)

var (
	dark  = color.RGBA{0x18, 0x18, 0x1b, 0xff} // the app's --primary
	white = color.RGBA{0xff, 0xff, 0xff, 0xff}
)

// inside reports whether a point of the 256 grid is part of the mark drawn in
// web/public/icons/logo.svg: a page whose top-right corner is a wireless signal.
func inside(x, y float64) bool {
	if x < 52 || x > 204 || y < 24 || y > 232 {
		return false
	}
	// the page's corners are rounded, except the top-right one
	cx, cy := min(max(x, 68), 188), min(max(y, 40), 216)
	if !(x > 188 && y < 40) && math.Hypot(x-cx, y-cy) > 16 {
		return false
	}
	r := math.Hypot(x-204, y-24)
	return !(r > 30 && r < 48) && !(r > 78 && r < 98)
}

// render samples the mark 8×8 per pixel and blends the two colours by coverage.
func render(size int, share float64) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, size, size))
	unit := 208 / (float64(size) * share) // grid units per pixel; the mark is 208 tall
	at := func(pixel, sample int) float64 {
		return 128 + (float64(pixel)+(float64(sample)+.5)/8-float64(size)/2)*unit
	}
	for py := range size {
		for px := range size {
			n := 0
			for sy := range 8 {
				for sx := range 8 {
					if inside(at(px, sx), at(py, sy)) {
						n++
					}
				}
			}
			mix := func(a, b uint8) uint8 { return uint8((int(a)*(64-n) + int(b)*n + 32) / 64) }
			img.SetRGBA(px, py, color.RGBA{mix(dark.R, white.R), mix(dark.G, white.G), mix(dark.B, white.B), 0xff})
		}
	}
	return img
}

func main() {
	for _, i := range []struct {
		name  string
		size  int
		share float64 // part of the icon height the mark covers
	}{
		{"icon-192", 192, .66}, {"icon-512", 512, .66}, {"apple-touch-180", 180, .62},
		{"maskable-512", 512, .5}, // Android may crop to a circle
	} {
		img := render(i.size, i.share)
		f, err := os.Create(filepath.Join("web", "public", "icons", i.name+".png"))
		if err != nil {
			log.Fatal(err)
		}
		if err := png.Encode(f, img); err != nil {
			log.Fatal(err)
		}
		if err := f.Close(); err != nil {
			log.Fatal(err)
		}
	}
}
