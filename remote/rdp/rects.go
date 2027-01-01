package rdp

import (
	"cmp"
	"image"
	"slices"
)

// joined is rs within bounds as fewer rectangles that cover the same pixels: a server sends a window that
// changed as some hundred tiles of 64 by 64. Tiles that touch in a row become one, then equal rows. It takes
// n log n for n rectangles, and may answer some that overlap.
func joined(rs []image.Rectangle, bounds image.Rectangle) []image.Rectangle {
	in := make([]image.Rectangle, 0, len(rs))
	for _, r := range rs {
		if r = r.Intersect(bounds); !r.Empty() {
			in = append(in, r)
		}
	}
	slices.SortFunc(in, func(a, b image.Rectangle) int {
		return cmp.Or(a.Min.Y-b.Min.Y, a.Max.Y-b.Max.Y, a.Min.X-b.Min.X)
	})
	in = merge(in, func(a, b image.Rectangle) bool {
		return a.Min.Y == b.Min.Y && a.Max.Y == b.Max.Y && b.Min.X <= a.Max.X
	})
	slices.SortFunc(in, func(a, b image.Rectangle) int {
		return cmp.Or(a.Min.X-b.Min.X, a.Max.X-b.Max.X, a.Min.Y-b.Min.Y)
	})
	return merge(in, func(a, b image.Rectangle) bool {
		return a.Min.X == b.Min.X && a.Max.X == b.Max.X && b.Min.Y <= a.Max.Y
	})
}

// merge joins each rectangle to the one before it where touch says that they make one.
func merge(rs []image.Rectangle, touch func(a, b image.Rectangle) bool) []image.Rectangle {
	out := rs[:0]
	for _, r := range rs {
		if n := len(out); n > 0 && touch(out[n-1], r) {
			out[n-1] = out[n-1].Union(r)
			continue
		}
		out = append(out, r)
	}
	return out
}
