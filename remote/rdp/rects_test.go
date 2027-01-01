package rdp

import (
	"image"
	"math/rand/v2"
	"testing"
)

// joined covers what it was given, no more, whatever the rectangles are.
func TestJoinedCoversTheSamePixels(t *testing.T) {
	bounds := image.Rect(0, 0, 40, 30)
	for seed := range uint64(500) {
		r := rand.New(rand.NewPCG(seed, 1))
		var in []image.Rectangle
		for range r.IntN(30) {
			x, y := r.IntN(50)-5, r.IntN(40)-5
			in = append(in, image.Rect(x, y, x+r.IntN(12), y+r.IntN(12)))
		}
		cover := func(rs []image.Rectangle) (px [40 * 30]bool) {
			for _, q := range rs {
				for y := max(q.Min.Y, 0); y < min(q.Max.Y, 30); y++ {
					for x := max(q.Min.X, 0); x < min(q.Max.X, 40); x++ {
						px[y*40+x] = true
					}
				}
			}
			return px
		}
		want := cover(in)
		out := joined(in, bounds)
		if cover(out) != want {
			t.Fatalf("seed %d: %v became %v", seed, in, out)
		}
		for _, q := range out {
			if !q.In(bounds) || q.Empty() {
				t.Fatalf("seed %d: %v is not within the picture", seed, q)
			}
		}
	}
}

func TestJoinedMakesOneOfAWindowsTiles(t *testing.T) {
	var tiles []image.Rectangle
	for y := 0; y < 640; y += 64 {
		for x := 0; x < 1280; x += 64 {
			tiles = append(tiles, image.Rect(x, y, x+64, y+64))
		}
	}
	if got := joined(tiles, image.Rect(0, 0, 1280, 600)); len(got) != 1 || got[0] != image.Rect(0, 0, 1280, 600) {
		t.Errorf("200 tiles became %v", got)
	}
}
