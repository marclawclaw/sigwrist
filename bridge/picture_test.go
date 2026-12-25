package main

import (
	"encoding/base64"
	"image"
	"image/color"
	"math"
	"testing"
)

func TestUpright(t *testing.T) {
	// A phone held upright stores the picture lying down: its top is on the left (6)
	img := image.NewRGBA(image.Rect(0, 0, 3, 2))
	img.Set(0, 1, color.Black)
	got := upright(img, 6)
	if got.Bounds() != image.Rect(0, 0, 2, 3) {
		t.Fatal(got.Bounds())
	}
	if _, _, _, a := got.At(0, 0).RGBA(); a == 0 {
		t.Error("the top left corner is somewhere else")
	}
	exif := append([]byte("\xff\xd8\xff\xe1\x00\x22Exif\x00\x00II*\x00\x08\x00\x00\x00\x01\x00\x12\x01\x03\x00\x01\x00\x00\x00\x06\x00\x00\x00"), make([]byte, 20)...)
	if o := orientation(exif); o != 6 {
		t.Error("orientation", o)
	}
	for n := range exif {
		orientation(exif[:n]) // must not crash
	}
}

func TestForPebble(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 90, 60))
	for i := range 90 * 60 {
		c := color.RGBA{0, 0, 0, 255}
		if i%90 < 45 {
			c = color.RGBA{255, 255, 255, 255}
		}
		img.Set(i%90, i/90, c)
	}
	p := forPebble(img, 30, 30, toneOf(img), true)
	data, _ := base64.StdEncoding.DecodeString(p.Data)
	if p.W != 30 || p.H != 20 || len(data) != 4*20 || data[0] != 0xff || data[3] != 0 {
		t.Errorf("%dx%d, %d bytes, %x", p.W, p.H, len(data), data[:4])
	}
	thin := image.NewRGBA(image.Rect(0, 0, 1, 5000))
	if p = forPebble(thin, 30, 30, toneOf(thin), false); p.W != 1 || p.H != 30 {
		t.Errorf("a thin picture is %dx%d", p.W, p.H)
	}
}

func TestPartForPebble(t *testing.T) {
	img := landscape(400, 300)
	look := toneOf(img)
	whole, part := partForPebble(img, 200, 150, image.Rect(0, 0, 200, 150), look, false), partForPebble(img, 200, 150, image.Rect(150, 10, 190, 50), look, false)
	a, _ := base64.StdEncoding.DecodeString(whole.Data)
	b, _ := base64.StdEncoding.DecodeString(part.Data)
	if part.W != 40 || part.H != 40 || len(b) != 16+20*40 || string(a[:16]) != string(b[:16]) {
		t.Fatalf("%dx%d, %d bytes", part.W, part.H, len(b))
	}
	// The dots differ, but on average it has to be the same spot of the picture
	average := func(data []byte, row, x, y int) (sum int) {
		for i := range 20 * 40 {
			two := data[16+(y+i/20)*row+x/2+i%20]
			for _, c := range []byte{two >> 4, two & 15} {
				sum += int(data[c] >> 2 & 3)
			}
		}
		return
	}
	if d := average(a, 100, 150, 10) - average(b, 20, 0, 0); d < -80 || d > 80 {
		t.Error("another part of the picture:", d)
	}
	if got := reduce(landscape(400, 300), 100).Bounds(); got != image.Rect(0, 0, 100, 75) {
		t.Error(got)
	}
}

// landscape is a picture with soft colours, hard edges and small details: a lake in the mountains at sunset.
func landscape(w, h int) image.Image {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	mix := func(a, b [3]float64, t float64) (c [3]float64) {
		t = min(max(t, 0), 1)
		for i := range c {
			c[i] = a[i] + (b[i]-a[i])*t
		}
		return
	}
	ridge := func(x, height, rough, seed float64) float64 {
		y := 0.0
		for n, size := 1.0, 0.5; n < 40; n, size = n*2, size*0.55 {
			y += size * (1 - math.Abs(math.Sin(x*n*3+seed*n)))
		}
		return height - rough*y
	}
	const shore = 0.68
	// What is there above the water
	scene := func(x, y float64) [3]float64 {
		wide := (x - 0.64) * float64(w) / float64(h)
		c := mix([3]float64{60, 70, 170}, [3]float64{255, 150, 90}, y/0.5)
		sun := math.Hypot(wide, y-0.36)
		c = mix([3]float64{255, 225, 150}, c, sun/0.4)
		if sun < 0.075 {
			c = [3]float64{255, 250, 210}
		}
		if top := ridge(x, 0.6, 0.42, 1.9); y > top {
			c = mix([3]float64{190, 110, 150}, [3]float64{225, 150, 140}, (y-top)/0.3)
			if y < 0.33+0.025*math.Sin(x*70)+0.012*math.Sin(x*170) {
				c = [3]float64{255, 235, 230} // snow
			}
		}
		if top := ridge(x+0.3, 0.64, 0.2, 4.1); y > top {
			c = mix([3]float64{90, 60, 120}, [3]float64{130, 80, 130}, (y-top)/0.2)
		}
		// Firs on both sides
		away := math.Abs(x-0.52) * 2
		for _, size := range []float64{0.05, 0.032} {
			at := math.Mod(x/size, 1) - 0.5
			tall := (0.12 + 0.5*math.Pow(away, 3)) * (0.75 + 0.25*math.Sin(math.Floor(x/size)*7))
			if up := shore - y; up >= 0 && away > 0.25 && math.Abs(at) < 0.5*(1-up/tall)*(0.65+0.35*math.Mod(up*40, 1)) {
				c = [3]float64{20, 45, 50}
			}
		}
		return c
	}
	for y := range h {
		for x := range w {
			fx, fy := float64(x)/float64(w), float64(y)/float64(h)
			c := scene(fx, min(fy, shore))
			if fy > shore {
				deep := (fy - shore) / (1 - shore)
				wave := 0.006 * math.Sin(fy*260+3*math.Sin(fx*11)) * (1 + 3*deep)
				c = mix(scene(fx+wave, shore-(fy-shore)*1.5), [3]float64{20, 40, 100}, 0.25+0.45*deep)
			}
			img.Set(x, y, color.RGBA{uint8(c[0]), uint8(c[1]), uint8(c[2]), 255})
		}
	}
	return img
}
