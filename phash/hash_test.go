package phash

import (
	"image"
	"image/color"
	"math"
	"slices"
	"testing"
)

// pattern generates an asymmetric grayscale image with features at several
// spatial frequencies, optionally scaled and translated by whole pixels.
func pattern(origin image.Point, scale int) *image.Gray {
	img := image.NewGray(image.Rectangle{Min: origin, Max: origin.Add(image.Pt(32*scale, 32*scale))})
	for y := range 32 * scale {
		for x := range 32 * scale {
			a, b := x/scale, y/scale
			img.SetGray(origin.X+x, origin.Y+y, color.Gray{Y: uint8((a*31+b*b*13+a*b*7)%223 + 16)})
		}
	}
	return img
}

func TestDHashBitOrder(t *testing.T) {
	img := image.NewGray(image.Rect(12, -4, 21, 4))
	for y := range 8 {
		for x := range 9 {
			if x > y {
				img.SetGray(x+12, y-4, color.Gray{Y: 255})
			}
		}
	}
	if h := DHash(img); h != 0x8040201008040201 {
		t.Fatalf("dHash = %016x", h)
	}
}

func TestPHashAgainstDirectDCT(t *testing.T) {
	img := pattern(image.Point{}, 1)
	// Reference 2D summation, independent of the separable implementation.
	var coeff [64]float64
	for i := range coeff {
		u, v := i%8, i/8
		for y := range 32 {
			for x := range 32 {
				value := float64(img.GrayAt(x, y).Y)
				coeff[i] += value * math.Cos((float64(x)+0.5)*float64(u)*math.Pi/32) * math.Cos((float64(y)+0.5)*float64(v)*math.Pi/32)
			}
		}
	}
	ranked := coeff
	slices.Sort(ranked[:])
	var want uint64
	for i, c := range coeff {
		if c > (ranked[31]+ranked[32])/2 {
			want |= 1 << (63 - i)
		}
	}
	if h := PHash(img); h != want {
		t.Fatalf("pHash = %016x, want %016x", h, want)
	}
}

func TestScaleAndTranslation(t *testing.T) {
	ref := pattern(image.Point{}, 1)
	for _, scale := range []int{1, 2, 3, 4, 16, 32} {
		img := pattern(image.Pt(-260, 11), scale)
		if d := Distance(PHash(img), PHash(ref)); d != 0 {
			t.Errorf("pHash distance at %dx = %d", scale, d)
		}
		// Large dHash reductions use subsampling, so allow small variation.
		if d := Distance(DHash(img), DHash(ref)); d > 6 {
			t.Errorf("dHash distance at %dx = %d", scale, d)
		}
	}
}

func TestSmallTransparentAndEmpty(t *testing.T) {
	transparent := image.NewNRGBA(image.Rect(-1, 5, 1, 7))
	transparent.SetNRGBA(-1, 5, color.NRGBA{R: 255, G: 255, B: 255})
	for _, img := range []image.Image{nil, image.NewGray(image.Rectangle{}), transparent, image.NewGray(image.Rect(0, 0, 1, 1))} {
		if h := DHash(img); h != 0 {
			t.Errorf("empty/black dHash = %016x", h)
		}
		if h := PHash(img); h != 0 {
			t.Errorf("empty/black pHash = %016x", h)
		}
	}
	white := image.NewGray(image.Rect(-4, 1, -3, 2))
	white.Pix[0] = 255
	if DHash(white) != 0 || PHash(white) != 1<<63 {
		t.Error("uniform white should have only a DC component")
	}
	transparent.SetNRGBA(0, 5, color.NRGBA{R: 255, A: 128})
	flat := image.NewRGBA(transparent.Bounds())
	flat.SetRGBA(0, 5, color.RGBA{R: 128, A: 255})
	if DHash(transparent) != DHash(flat) || PHash(transparent) != PHash(flat) {
		t.Error("alpha compositing mismatch")
	}
}

func BenchmarkHashRGBA(b *testing.B) {
	img := image.NewRGBA(image.Rect(0, 0, 2048, 2048))
	b.ReportAllocs()
	for b.Loop() {
		DHash(img)
		PHash(img)
	}
}

func TestDistance(t *testing.T) {
	if Distance(0, ^uint64(0)) != 64 || Distance(42, 42) != 0 || Distance(0b1010, 0b1001) != 2 {
		t.Error("incorrect Hamming distance")
	}
}

type countedImage struct {
	image.Image
	calls int
}

func (c *countedImage) At(x, y int) color.Color {
	c.calls++
	if !image.Pt(x, y).In(c.Bounds()) {
		panic("out of bounds")
	}
	return color.Black
}
func (c *countedImage) Bounds() image.Rectangle { return image.Rect(-31, -23, 100000, 100000) }

func TestLargeImageBoundedWork(t *testing.T) {
	img := &countedImage{}
	PHash(img)
	DHash(img)
	if img.calls == 0 || img.calls > (32*32+9*8)*16*16 {
		t.Fatalf("number of pixel reads = %d", img.calls)
	}
}
