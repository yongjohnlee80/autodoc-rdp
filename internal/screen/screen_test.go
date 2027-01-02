//go:build linux

package screen

import (
	"context"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"

	"github.com/yongjohnlee80/autodoc/plugin"
)

// window is a surface of n buffers, as AutoDoc's window is one: a picture that is presented is answered by show.
type window struct {
	free chan *plugin.SurfaceBuffer
	done chan plugin.SurfaceFrameDone
	got  []shot
	gen  int
}

type shot struct {
	seq   uint64
	b     *plugin.SurfaceBuffer
	dirty image.Rectangle
}

func newWindow(gen, n, w, h int, format string) *window {
	win := &window{free: make(chan *plugin.SurfaceBuffer, 16), done: make(chan plugin.SurfaceFrameDone, 16), gen: gen}
	win.resize(gen, n, w, h, format)
	return win
}

func (w *window) resize(gen, n, wide, high int, format string) {
	for len(w.free) > 0 {
		<-w.free
	}
	for i := range n {
		w.free <- &plugin.SurfaceBuffer{ID: 2 * (i + 1), Gen: gen, W: wide, H: high, Pitch: 4*wide + 16, Format: format, Pix: make([]byte, (4*wide+16)*high)}
	}
}

func (w *window) Buffer(ctx context.Context) (*plugin.SurfaceBuffer, error) {
	select {
	case b := <-w.free:
		return b, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (w *window) Present(b *plugin.SurfaceBuffer, dirty image.Rectangle, _ int64) (uint64, error) {
	seq := uint64(len(w.got) + 1)
	w.got = append(w.got, shot{seq, b, dirty})
	return seq, nil
}

func (w *window) Done() <-chan plugin.SurfaceFrameDone { return w.done }

// show answers the latest picture, and gives its buffer back.
func (w *window) show() {
	s := w.got[len(w.got)-1]
	w.done <- plugin.SurfaceFrameDone{Seq: s.seq, Outcome: "drawn"}
	w.free <- s.b
}

func (s shot) at(x, y int) color.RGBA {
	p := s.b.Pix[y*s.b.Pitch+4*x:]
	if s.b.Format == "bgra8" {
		return color.RGBA{p[2], p[1], p[0], p[3]}
	}
	return color.RGBA{p[0], p[1], p[2], p[3]}
}

var (
	red  = color.RGBA{200, 10, 20, 255}
	blue = color.RGBA{10, 20, 200, 255}
)

func plain(w, h int, c color.RGBA) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	fill(img, img.Rect, c)
	return img
}

func info(gen, w, h int, scale float32) plugin.SurfaceInfo {
	return plugin.SurfaceInfo{Gen: gen, W: float32(w) / scale, H: float32(h) / scale, Scale: scale}
}

// running runs do with a screen that draws to win, in a bubble of fake time.
func running(t *testing.T, win *window, do func(s *Screen, shown *int)) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		win.free, win.done = rebuilt(win.free), make(chan plugin.SurfaceFrameDone, 16)
		shown := 0
		s := New(func() { shown++ })
		ctx, cancel := context.WithCancel(t.Context())
		go s.Run(ctx)
		do(s, &shown)
		cancel()
		synctest.Wait()
	})
}

// rebuilt is c, made where it is called.
func rebuilt(c chan *plugin.SurfaceBuffer) chan *plugin.SurfaceBuffer {
	n := make(chan *plugin.SurfaceBuffer, cap(c))
	for len(c) > 0 {
		n <- <-c
	}
	return n
}

// The picture is drawn as large as the area under the line, a tile that changes is drawn alone, and each buffer
// catches up on what it missed. Nothing is drawn twice for one change.
func TestWhatChangesIsDrawnInEachBuffer(t *testing.T) {
	for _, format := range []string{"rgba8", "bgra8"} {
		win := newWindow(1, 2, 300, 226, format)
		running(t, win, func(s *Screen, _ *int) {
			s.Surface(win, info(1, 300, 226, 1))
			if w, h, ok := s.Size(); w != 300 || h != 200 || !ok {
				t.Fatalf("the desktop is asked for at %d × %d, %v", w, h, ok)
			}
			desk := plain(300, 200, red)
			s.Picture(0, desk, []image.Rectangle{desk.Rect})
			s.Show(true)
			synctest.Wait()
			if len(win.got) != 1 || win.got[0].at(5, 100) != red || win.got[0].at(299, 225) != red || win.got[0].at(150, 2) == red {
				t.Fatalf("%s: %d pictures, %v under the line", format, len(win.got), win.got[0].at(5, 100))
			}
			tile := image.Rect(10, 20, 30, 40)
			fill(desk, tile, blue)
			s.Picture(0, desk, []image.Rectangle{tile})
			synctest.Wait()
			if len(win.got) != 1 {
				t.Fatal("a second picture was drawn before the first was shown")
			}
			win.show()
			synctest.Wait()
			// the other buffer is new, and is drawn whole
			if len(win.got) != 2 || win.got[1].at(10, 46) != blue || win.got[1].at(9, 46) != red {
				t.Fatalf("%s: the second picture: %d, %v", format, len(win.got), win.got[1].at(10, 46))
			}
			win.show()
			synctest.Wait()
			if len(win.got) != 2 {
				t.Fatalf("%d pictures for two changes", len(win.got))
			}
			other := image.Rect(100, 100, 110, 110)
			fill(desk, other, blue)
			s.Picture(0, desk, []image.Rectangle{other})
			synctest.Wait()
			last := win.got[2]
			if want := tile.Union(other).Add(image.Pt(0, 26)); last.dirty != want || last.at(10, 46) != blue || last.at(100, 126) != blue {
				t.Errorf("%s: the first buffer again: changed in %v, want %v", format, last.dirty, want)
			}
			if last.at(0, 226-1).A != 0xff {
				t.Error("a pixel is see-through")
			}
		})
	}
}

// The first picture since Show is told once, after it was handed over, so that the card can show its pixels: then
// it never shows the machine before. Hidden, nothing is drawn, and a buffer granted meanwhile is used later.
func TestShowTellsOfTheFirstPicture(t *testing.T) {
	win := newWindow(1, 2, 300, 226, "rgba8")
	running(t, win, func(s *Screen, shown *int) {
		s.Surface(win, info(1, 300, 226, 1))
		old := plain(300, 200, red)
		s.Picture(0, old, []image.Rectangle{old.Rect})
		synctest.Wait()
		if len(win.got) != 0 || *shown != 0 {
			t.Fatalf("hidden, %d pictures were drawn", len(win.got))
		}
		now := s.Blank()
		s.Picture(now-1, old, []image.Rectangle{old.Rect}) // a late one of the machine before
		s.Show(true)
		synctest.Wait()
		if len(win.got) != 1 || *shown != 1 || win.got[0].at(5, 100) != (color.RGBA{A: 255}) {
			t.Fatalf("%d pictures, told %d times, the machine before in it: %v", len(win.got), *shown, win.got[0].at(5, 100))
		}
		s.Picture(now, old, []image.Rectangle{old.Rect})
		win.show()
		synctest.Wait()
		s.Show(false)
		win.show()
		s.Picture(now, old, []image.Rectangle{old.Rect})
		synctest.Wait()
		if len(win.got) != 2 || *shown != 1 {
			t.Fatalf("%d pictures, told %d times", len(win.got), *shown)
		}
		s.Show(true)
		synctest.Wait()
		if len(win.got) != 3 || *shown != 2 {
			t.Errorf("shown again: %d pictures, told %d times", len(win.got), *shown)
		}
	})
}

// What was drawn before the picture was taken away is not told of as the next one.
func TestAPictureOfAnEarlierTurnIsNotToldOf(t *testing.T) {
	win := newWindow(1, 1, 300, 226, "rgba8")
	shown := 0
	s := New(func() { shown++ })
	s.Surface(win, info(1, 300, 226, 1))
	s.Show(true)
	b := <-win.free
	for i, between := range []func(){func() { s.Show(false); s.Show(true) }, func() { s.Blank() }, func() {}} {
		_, turn, ok, _ := s.draw(b)
		between()
		if last := i == 2; !ok || s.now(turn) != last {
			t.Errorf("%d: drawn %v, still its turn %v", i, ok, s.now(turn))
		}
		s.handedOver(turn)
		if last := i == 2; s.Ready() != last || (shown == 1) != last {
			t.Errorf("%d: ready %v, told %d times", i, s.Ready(), shown)
		}
	}
	if s.Blank(); s.Ready() {
		t.Error("ready after the picture was forgotten")
	}
}

// A change outside the picture changes nothing.
func TestAChangeOutsideThePictureDrawsNothing(t *testing.T) {
	win := newWindow(1, 2, 300, 226, "rgba8")
	running(t, win, func(s *Screen, _ *int) {
		s.Surface(win, info(1, 300, 226, 1))
		s.Show(true)
		img := plain(300, 200, red)
		s.Picture(0, img, []image.Rectangle{img.Rect})
		synctest.Wait()
		for range 2 {
			win.show()
			synctest.Wait()
		}
		n := len(win.got)
		s.Picture(0, img, []image.Rectangle{image.Rect(400, 400, 500, 500), {}})
		synctest.Wait()
		if len(win.got) != n {
			t.Errorf("%d pictures more", len(win.got)-n)
		}
	})
}

// A name is the user's, and its & no mark of a letter.
func TestANameIsWrittenAsItIs(t *testing.T) {
	end := func(who string) (x int) { // where the line's last letter ends
		win := newWindow(1, 1, 300, 226, "rgba8")
		s := New(func() {})
		s.Surface(win, info(1, 300, 226, 1))
		s.Set(func(st *State) { st.Who = who })
		s.Show(true)
		b := <-win.free
		s.draw(b)
		drawn := shot{b: b}
		for at := range 299 {
			for y := range 24 {
				if drawn.at(at, y) != drawn.at(299, y) {
					x = at
				}
			}
		}
		return x
	}
	if with, without := end("R&D@host"), end("RD@host"); with < without+4 {
		t.Errorf("with & the line ends at %d, without at %d", with, without)
	}
	title := func(text string) (wide int) { // how wide a notice's title is, as it is drawn
		win := newWindow(1, 1, 600, 426, "rgba8")
		s := New(func() {})
		s.Surface(win, info(1, 600, 426, 1))
		s.Set(func(st *State) {
			st.Notice = &Notice{Title: text, Text: "a text that is longer than the titles", Button: "Stop"}
		})
		s.Show(true)
		b := <-win.free
		s.draw(b)
		drawn, box := shot{b: b}, s.lay.notice
		first, last := -1, -1
		for x := box.Min.X + 2; x < box.Max.X-2; x++ {
			for y := box.Min.Y + 2; y < box.Min.Y+s.lay.px(margin)+s.lay.px(itemHeight); y++ {
				if drawn.at(x, y) != drawn.at(box.Min.X+2, y) {
					if last = x; first < 0 {
						first = x
					}
				}
			}
		}
		return last - first
	}
	if with, without := title("The line to R&D is lost"), title("The line to RD is lost"); with < without+4 {
		t.Errorf("with & the title is %d wide, without %d", with, without)
	}
}

// The letter that & marks in a label may have more than a byte.
func TestALabelMarksAWholeLetter(t *testing.T) {
	win := newWindow(1, 1, 300, 226, "rgba8")
	s := New(func() {})
	s.Surface(win, info(1, 300, 226, 1))
	dst := image.NewRGBA(image.Rect(0, 0, 300, 24))
	if end, want := s.lay.label(dst, 10, dst.Rect, "Send &é", red, blue), s.lay.write(dst, 10, dst.Rect, "Send é", red); end != want {
		t.Errorf("the label ends at %d, its text at %d", end, want)
	}
}

// A new size of the card has the old picture scaled, whole and in its proportions, until the desktop there has it.
// The pointer finds the same point of it meanwhile.
func TestTheOldPictureIsScaledUntilTheNewOneComes(t *testing.T) {
	win := newWindow(1, 2, 300, 226, "rgba8")
	running(t, win, func(s *Screen, _ *int) {
		s.Surface(win, info(1, 300, 226, 1))
		desk := plain(300, 200, red)
		fill(desk, image.Rect(150, 0, 300, 200), blue)
		s.Picture(0, desk, []image.Rectangle{desk.Rect})
		s.Show(true)
		synctest.Wait()
		win.resize(2, 2, 600, 626, "rgba8")
		s.Surface(win, info(2, 600, 626, 1))
		win.done <- plugin.SurfaceFrameDone{Seq: 1, Outcome: "retired"}
		synctest.Wait()
		last := win.got[len(win.got)-1]
		// 600 × 400 in an area of 600 × 600 from 26 on: 100 above it and 100 below
		if last.at(10, 30) != (color.RGBA{A: 255}) || last.at(10, 130) != red || last.at(590, 520) != blue || last.at(10, 620) != (color.RGBA{A: 255}) {
			t.Errorf("scaled: %v above, %v, %v, %v below", last.at(10, 30), last.at(10, 130), last.at(590, 520), last.at(10, 620))
		}
		if at, ok := s.OnDesk(plugin.SurfacePointer{X: 300, Y: 326}); !ok || at != image.Pt(150, 100) {
			t.Errorf("the middle is %v, %v", at, ok)
		}
	})
}

// A buffer that was granted before a new size goes back as it is, and the new size is drawn.
func TestABufferOfTheSizeBeforeIsNotDrawnOn(t *testing.T) {
	win := newWindow(1, 1, 300, 226, "rgba8")
	running(t, win, func(s *Screen, shown *int) {
		s.Surface(win, info(2, 400, 226, 1)) // told before its buffers came
		s.Show(true)
		synctest.Wait()
		if len(win.got) != 1 || *shown != 0 {
			t.Fatalf("%d pictures, told %d times", len(win.got), *shown)
		}
		win.free <- &plugin.SurfaceBuffer{ID: 2, Gen: 2, W: 400, H: 226, Pitch: 1600, Format: "rgba8", Pix: make([]byte, 1600*226)}
		synctest.Wait()
		if len(win.got) != 2 || *shown != 1 {
			t.Errorf("%d pictures, told %d times", len(win.got), *shown)
		}
	})
}

var entries = []Item{{"disconnect", "&Disconnect"}, {}, {"cad", "Send &Ctrl+Alt+Del"}, {"super", "Send &Super"}}

// What is under the pointer: the menu's button, its entries while it is open, the picture, and the one button of a
// notice, over which the picture is out of reach.
func TestWhatIsUnderThePointer(t *testing.T) {
	s := New(nil)
	s.Surface(nil, info(1, 1200, 900, 1.5))
	s.Picture(0, plain(1200, 900-39, red), nil)
	kind := func(x, y float32) Place { return s.Where(plugin.SurfacePointer{X: x, Y: y}) }
	if got := kind(10, 10); got.Kind != Menu {
		t.Errorf("at the menu: %+v", got)
	}
	if got := kind(400, 10); got.Kind != Nothing {
		t.Errorf("on the line: %+v", got)
	}
	if got := kind(20, 60); got.Kind != Desk {
		t.Errorf("on the picture: %+v", got)
	}
	s.Set(func(st *State) { st.Menu, st.At = entries, -1 })
	for i, r := range s.lay.items {
		x, y := float32(r.Min.X+r.Max.X)/3, float32(r.Min.Y+r.Max.Y)/3
		want := Place{Kind: Entry, Entry: i}
		if entries[i].ID == "" {
			want = Place{}
		}
		if got := kind(x, y); got != want {
			t.Errorf("at entry %d: %+v, want %+v", i, got, want)
		}
	}
	if got := kind(700, 500); got.Kind != Desk {
		t.Errorf("beside the menu: %+v", got)
	}
	s.Set(func(st *State) { st.Menu, st.Notice = nil, &Notice{"Lost", "Trying again", "&Stop trying"} })
	stop := s.lay.stop
	if got := kind(float32(stop.Min.X+stop.Max.X)/3, float32(stop.Min.Y+stop.Max.Y)/3); got.Kind != Stop {
		t.Errorf("at the button: %+v", got)
	}
	if got := kind(20, 60); got.Kind != Nothing {
		t.Errorf("beside the notice: %+v", got)
	}
	// off the card, as a drag goes, the nearest point of the desktop counts
	if at, ok := s.OnDesk(plugin.SurfacePointer{X: -10, Y: 5000}); !ok || at != image.Pt(0, 860) {
		t.Errorf("off the card: %v, %v", at, ok)
	}
}

// TestTheSoundsButton stands on the line beside the size, over nothing else; on a line that is too short the name gives
// way to it, and it gives way to the menu.
func TestTheSoundsButton(t *testing.T) {
	s := New(nil)
	s.Set(func(st *State) { st.Who, st.Sound = "ana@workshop.example.net", "Sound: off" })
	s.Picture(0, plain(1200, 900-39, red), nil)
	for _, w := range []int{1200, 420, 300, 150} {
		s.Surface(nil, info(1, w, 900, 1.5))
		l := s.lay
		at := s.Where(plugin.SurfacePointer{X: float32(l.sound.Min.X+l.sound.Max.X) / 3, Y: 10}).Kind
		if room := w >= 420; room != (at == Sound) || l.sound.Overlaps(l.button) || l.sound.Max.X > l.size {
			t.Errorf("%d wide: the button is at %v, the menu's at %v, the size from %d on; there is %v", w, l.sound, l.button, l.size, at)
		}
	}
	// the name ends where the button begins
	s.Surface(nil, info(1, 420, 900, 1.5))
	with := image.NewRGBA(image.Rect(0, 0, 420, 39))
	s.paint(with)
	s.Set(func(st *State) { st.Who = "" })
	without := image.NewRGBA(with.Rect)
	s.paint(without)
	for y := range 39 {
		for x := s.lay.sound.Min.X; x < 420; x++ {
			if with.RGBAAt(x, y) != without.RGBAAt(x, y) {
				t.Fatalf("the name is written over the button at %d, %d", x, y)
			}
		}
	}
	s.Set(func(st *State) { st.Sound = "" })
	if !s.lay.sound.Empty() {
		t.Error("a button for no sound")
	}
}

// Every part that is drawn alone is as it is in the whole: a tile under the open menu doesn't rub it out.
func TestAPartIsDrawnAsInTheWhole(t *testing.T) {
	for _, st := range []State{
		{Who: "ana@192.0.2.20", Menu: entries, At: 2},
		{Who: "ana@192.0.2.20", Notice: &Notice{"The line to workshop is lost", "Trying again, 2 of 5. The programs there go on.", "&Stop trying"}},
	} {
		s := New(nil)
		s.Surface(nil, info(1, 900, 600, 1.25))
		desk := plain(900, 600-33, red)
		fill(desk, image.Rect(0, 0, 450, 300), blue)
		s.Picture(0, desk, nil)
		s.Set(func(to *State) { *to = st })
		whole, parts := image.NewRGBA(image.Rect(0, 0, 900, 600)), image.NewRGBA(image.Rect(0, 0, 900, 600))
		s.paint(whole)
		for y := 0; y < 600; y += 37 {
			for x := 0; x < 900; x += 41 {
				s.paint(parts.SubImage(image.Rect(x, y, x+41, y+37)).(*image.RGBA))
			}
		}
		for i := range whole.Pix {
			if whole.Pix[i] != parts.Pix[i] {
				t.Fatalf("pixel %d,%d differs", i/4%900, i/4/900)
			}
		}
		if dir := os.Getenv("SCREENS"); dir != "" { // to be looked at
			f, _ := os.Create(filepath.Join(dir, map[bool]string{true: "menu.png", false: "lost.png"}[st.Notice == nil]))
			_ = png.Encode(f, whole)
			_ = f.Close()
		}
	}
}

// The font has every sign that the line, the menu and the notice use.
func TestTheFontHasEverySign(t *testing.T) {
	face := faceOf(1)
	for _, r := range "≡Menu×@.,+:áñöç" {
		if _, ok := face.GlyphAdvance(r); !ok {
			t.Errorf("no %q", r)
		}
	}
}
