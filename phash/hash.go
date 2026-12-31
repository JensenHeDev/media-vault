// Package phash computes 64-bit perceptual hashes of decoded images.
// Both hashes use premultiplied luminance (transparency over black), and
// return zero for a nil image or empty bounds.
package phash

import (
	"image"
	"math"
	"math/bits"
	"slices"
)

// Distance is the Hamming distance between two hashes of the same kind.
func Distance(a, b uint64) int { return bits.OnesCount64(a ^ b) }

// DHash compares adjacent columns of a 9x8 grayscale image. A brighter
// right pixel sets a bit, starting with the most significant bit.
func DHash(img image.Image) uint64 {
	var gray [9 * 8]float64
	resize(img, 9, 8, gray[:])
	var h uint64
	for y := range 8 {
		for x := range 8 {
			i := 9*y + x
			h <<= 1
			if gray[i+1] > gray[i] {
				h |= 1
			}
		}
	}
	return h
}

// Retain just the first eight DCT-II basis vectors for each axis.
var basis = func() [8][32]float64 {
	var b [8][32]float64
	for k := range b {
		for x := range b[k] {
			b[k][x] = math.Cos(math.Pi * float64((2*x+1)*k) / 64)
		}
	}
	return b
}()

// PHash compares the top-left 8x8 DCT coefficients (including DC) of
// a 32x32 grayscale image to their median, in row-major, high-bit-first order.
func PHash(img image.Image) uint64 {
	var gray [32 * 32]float64
	resize(img, 32, 32, gray[:])
	// The transform is separable. Do not compute unused high frequencies.
	var tmp [32][8]float64
	for y := range 32 {
		for u := range 8 {
			for x := range 32 {
				tmp[y][u] += gray[32*y+x] * basis[u][x]
			}
		}
	}
	var low [64]float64
	for v := range 8 {
		for u := range 8 {
			for y := range 32 {
				low[8*v+u] += tmp[y][u] * basis[v][y]
			}
		}
	}
	sorted := low
	slices.Sort(sorted[:])
	median := (sorted[31] + sorted[32]) / 2
	var h uint64
	for _, v := range low {
		h <<= 1
		// Suppress rounding noise for flat regions and symmetric images.
		if v > median+1e-8 {
			h |= 1
		}
	}
	return h
}

// Each destination interval overlaps at most 17 source pixels during exact
// area averaging. For greater shrink ratios use 16 equally spaced samples
// per interval, keeping work bounded even for very large decoded images.
type contribution struct {
	pos, weight int
}
type interval struct {
	items [17]contribution
	n     int
}

func axis(size int, dst []interval) int {
	count := len(dst)
	if size > 16*count {
		for i := range dst {
			for j := range 16 {
				// Get the center of subinterval j, using a quotient and
				// remainder to avoid multiplying a large source dimension.
				n, d := 32*i+2*j+1, 32*count
				p := n*(size/d) + n*(size%d)/d
				dst[i].items[j] = contribution{p, 1}
			}
			dst[i].n = 16
		}
		return 16
	}
	// Measure coverage in units of 1/count of a source pixel. The sum of
	// weights is exactly size in every bin, including for small images.
	for i := range dst {
		lo, hi := i*size, (i+1)*size
		for p := lo / count; p*count < hi; p++ {
			weight := min(hi, (p+1)*count) - max(lo, p*count)
			dst[i].items[dst[i].n] = contribution{p, weight}
			dst[i].n++
		}
	}
	return size
}

func resize(img image.Image, w, h int, gray []float64) {
	if img == nil {
		return
	}
	b := img.Bounds()
	if b.Empty() || b.Dx() <= 0 || b.Dy() <= 0 {
		return
	}
	// RGBA64At avoids allocating an interface value for each sample of
	// common PNG and JPEG image types. Keep At for custom image.Image types.
	direct, _ := img.(image.RGBA64Image)
	var xs, ys [32]interval
	wx := axis(b.Dx(), xs[:w])
	wy := axis(b.Dy(), ys[:h])
	scale := float64(wx*wy) * (1000 * 257)
	for y := range h {
		for x := range w {
			var sum uint64
			for _, ry := range ys[y].items[:ys[y].n] {
				for _, rx := range xs[x].items[:xs[x].n] {
					px, py := b.Min.X+rx.pos, b.Min.Y+ry.pos
					var r, g, bv uint32
					if direct != nil {
						c := direct.RGBA64At(px, py)
						r, g, bv = uint32(c.R), uint32(c.G), uint32(c.B)
					} else {
						r, g, bv, _ = img.At(px, py).RGBA()
					}
					luma := 299*r + 587*g + 114*bv
					sum += uint64(luma) * uint64(rx.weight*ry.weight)
				}
			}
			gray[y*w+x] = float64(sum) / scale
		}
	}
}
