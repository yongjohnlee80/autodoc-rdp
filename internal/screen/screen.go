//go:build linux

// Package screen draws the card's pixels: a line with the menu, the picture of the other desktop under it, and
// over that the menu, or what is to be said about a line that was lost.
//
// It draws on a goroutine of its own, as fast as AutoDoc takes the pictures and no faster: what changes meanwhile
// is in the next one.
package screen

import (
	"context"
	"fmt"
	"image"
	"sync"

	"github.com/yongjohnlee80/autodoc/plugin"
)

// Item is an entry of the menu: what it is called, & before its letter. Without an ID it is a rule.
type Item struct{ ID, Label string }

// Notice is what is said over the picture, which is dimmed: a title, a text and one button.
type Notice struct{ Title, Text, Button string }

// State is what is drawn besides the picture.
type State struct {
	Who    string // the user and the address, on the line
	Sound  string // the button for the sound, on the line; "" for none
	Menu   []Item // nil while it is closed
	At     int    // the entry that Enter takes; -1 for none
	Notice *Notice
}

// Surface is where the pixels go: *plugin.Surface.
type Surface interface {
	Buffer(ctx context.Context) (*plugin.SurfaceBuffer, error)
	Present(b *plugin.SurfaceBuffer, dirty image.Rectangle, inputT int64) (uint64, error)
	Done() <-chan plugin.SurfaceFrameDone
}

// Screen is the card's pixels. Its methods are safe on any goroutine.
type Screen struct {
	shown func()
	wake  chan struct{}

	mu    sync.Mutex
	to    Surface
	info  plugin.SurfaceInfo
	on    bool
	told  bool // shown was called since Show
	turn  int  // counts Show and Blank: what was drawn before either is not what is to be seen after it
	state State
	look  look
	desk  *image.RGBA // the desktop there, as last told; nil before its first picture
	whose int         // whose picture it is: Blank's answer
	lay   layout
	stale map[buffer]*regions // what each buffer is behind by
	newer bool                // something changed since the last picture was drawn
}

// buffer names one of the surface's.
type buffer struct{ gen, id int }

// New is a Screen. It calls shown, on a goroutine of its own, when the first picture after a Show is handed over:
// from then on the card can show its pixels without showing an old one.
func New(shown func()) *Screen {
	return &Screen{shown: shown, wake: make(chan struct{}, 1), stale: map[buffer]*regions{}, look: defaultLook}
}

// Surface is a new size of the surface to, or its first.
func (s *Screen) Surface(to Surface, info plugin.SurfaceInfo) {
	s.mu.Lock()
	s.to, s.info = to, info
	clear(s.stale) // the buffers of the size before are gone
	s.relay()
	s.newer = true
	s.mu.Unlock()
	s.poke()
}

// Theme has the line and the menu wear AutoDoc's colours, by their names.
func (s *Screen) Theme(colors map[string]string) {
	s.change(func() { s.look = lookOf(colors) })
}

// Show starts drawing, or stops it.
func (s *Screen) Show(on bool) {
	s.change(func() { s.on, s.told, s.turn = on, false, s.turn+1 })
}

// Set changes what is drawn besides the picture.
func (s *Screen) Set(how func(*State)) {
	s.change(func() { how(&s.state) })
}

// Blank forgets the picture, and is the number by which the next machine's are taken: what was seen of one is
// never shown for another, also when it comes late.
func (s *Screen) Blank() (whose int) {
	s.change(func() {
		s.desk, s.told = nil, false
		s.turn++
		s.whose++
		whose = s.whose
	})
	return whose
}

// change makes a change that may be seen anywhere.
func (s *Screen) change(how func()) {
	s.mu.Lock()
	how()
	s.relay()
	s.all()
	s.mu.Unlock()
	s.poke()
}

func (s *Screen) poke() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// Picture is the desktop there, changed in the rectangles changed; img is the caller's again once it returns. whose
// is Blank's answer: a picture of a machine before is dropped.
func (s *Screen) Picture(whose int, img *image.RGBA, changed []image.Rectangle) {
	s.mu.Lock()
	if whose != s.whose {
		s.mu.Unlock()
		return
	}
	b := img.Bounds()
	if s.desk == nil || s.desk.Bounds() != b {
		s.desk = image.NewRGBA(b)
		changed = []image.Rectangle{b}
		s.relay()
		s.all()
	}
	any := false
	for _, r := range changed {
		if r = r.Intersect(b); r.Empty() {
			continue
		}
		any = true
		copyRect(s.desk, r.Min, img, r)
		if s.lay.exact {
			s.mark(r.Sub(b.Min).Add(s.lay.desk.Min))
		} else {
			s.mark(s.lay.desk)
		}
	}
	s.mu.Unlock()
	if any {
		s.poke()
	}
}

// Ready is whether the first picture since Show was handed over.
func (s *Screen) Ready() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.on && s.told
}

// Size is the desktop's that fits the card, in pixels; false before AutoDoc has told one.
func (s *Screen) Size() (w, h int, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lay.area.Dx(), s.lay.area.Dy(), !s.lay.area.Empty()
}

// Run draws until ctx ends, or the surface does.
func (s *Screen) Run(ctx context.Context) {
	var (
		b       *plugin.SurfaceBuffer // granted, and not drawn on yet
		pending uint64                // the picture that AutoDoc has not answered yet; 0 for none
		done    <-chan plugin.SurfaceFrameDone
	)
	for {
		select {
		case <-ctx.Done():
			return
		case d := <-done:
			if d.Seq == pending { // one at a time: a window draws no more than it can show
				pending = 0
			}
		case <-s.wake:
		}
		to, due := s.due()
		if to != nil && done == nil {
			done = to.Done()
		}
		if !due || pending != 0 {
			continue
		}
		if b == nil {
			var err error
			if b, err = to.Buffer(ctx); err != nil {
				return
			}
		}
		dirty, turn, ok, stale := s.draw(b)
		if stale { // the size changed while it waited: AutoDoc takes the buffer back as a picture of the old one
			_, _ = to.Present(b, image.Rectangle{}, 0)
			b = nil
			s.poke()
			continue
		}
		if !ok || !s.now(turn) { // hidden, or another machine's turn, meanwhile: the buffer is for the next time
			continue
		}
		seq, err := to.Present(b, dirty, 0)
		b = nil
		if err != nil {
			return
		}
		pending = seq
		s.handedOver(turn)
	}
}

// due is whether there is something to draw, and where.
func (s *Screen) due() (Surface, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.on || s.to == nil || s.lay.area.Empty() {
		return s.to, false
	}
	return s.to, s.newer || !s.told
}

// draw brings b up to date: where it changed, in whose turn, and whether it is to be shown. stale is a buffer of
// another size than the card's.
func (s *Screen) draw(b *plugin.SurfaceBuffer) (dirty image.Rectangle, turn int, ok, stale bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if b.Gen != s.info.Gen || b.Pix == nil {
		return image.Rectangle{}, s.turn, false, true
	}
	if !s.on {
		return image.Rectangle{}, s.turn, false, false
	}
	key := buffer{b.Gen, b.ID}
	r := s.stale[key]
	if r == nil {
		r = &regions{}
		r.add(image.Rect(0, 0, b.W, b.H))
		s.stale[key] = r
	}
	img := &image.RGBA{Pix: b.Pix, Stride: b.Pitch, Rect: image.Rect(0, 0, b.W, b.H)}
	for _, r := range r.rs {
		if r = r.Intersect(img.Rect); r.Empty() {
			continue
		}
		s.paint(img.SubImage(r).(*image.RGBA))
		if b.Format == "bgra8" {
			swap(img, r)
		}
		dirty = dirty.Union(r)
	}
	r.rs, s.newer = r.rs[:0], false
	return dirty, s.turn, true, false
}

// now is whether it is still turn.
func (s *Screen) now(turn int) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.turn == turn
}

// handedOver tells of the first picture since Show, once: one that was drawn in this turn. An older one may have
// been handed over in the same moment. It is not seen: the card still shows its form, and the next one takes its
// place before the card is told of it.
func (s *Screen) handedOver(turn int) {
	s.mu.Lock()
	first := s.on && !s.told && s.turn == turn
	s.told = s.told || first
	s.mu.Unlock()
	if first {
		s.shown()
	}
}

// mark has every buffer draw r again (under mu).
func (s *Screen) mark(r image.Rectangle) {
	s.newer = true
	for _, b := range s.stale {
		b.add(r)
	}
}

func (s *Screen) all() { s.mark(image.Rect(0, 0, 1<<15, 1<<15)) }

// regions are the parts of a buffer that are to be drawn again.
type regions struct{ rs []image.Rectangle }

// manyRegions is how many parts are kept apart before they are taken as one.
const manyRegions = 24

func (g *regions) add(r image.Rectangle) {
	for i, have := range g.rs {
		if r.In(have) {
			return
		}
		if have.In(r) {
			g.rs[i] = r
			return
		}
	}
	if len(g.rs) < manyRegions {
		g.rs = append(g.rs, r)
		return
	}
	for _, have := range g.rs {
		r = r.Union(have)
	}
	g.rs = append(g.rs[:0], r)
}

// copyRect copies r of src to dst at p.
func copyRect(dst *image.RGBA, p image.Point, src *image.RGBA, r image.Rectangle) {
	n := 4 * r.Dx()
	for y := range r.Dy() {
		copy(dst.Pix[dst.PixOffset(p.X, p.Y+y):][:n], src.Pix[src.PixOffset(r.Min.X, r.Min.Y+y):][:n])
	}
}

// swap makes RGBA pixels BGRA ones in r of img.
func swap(img *image.RGBA, r image.Rectangle) {
	for y := r.Min.Y; y < r.Max.Y; y++ {
		row := img.Pix[img.PixOffset(r.Min.X, y):][:4*r.Dx()]
		for i := 0; i+3 < len(row); i += 4 {
			row[i], row[i+2] = row[i+2], row[i]
		}
	}
}

// size is the picture's size, as the line says it.
func size(r image.Rectangle) string { return fmt.Sprintf("%d × %d", r.Dx(), r.Dy()) }
