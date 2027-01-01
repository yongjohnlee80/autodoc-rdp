//go:build linux

package screen

import (
	"image"
	"image/color"
	"image/draw"
	"strconv"
	"strings"

	xdraw "golang.org/x/image/draw"
	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/goregular"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"

	"github.com/yongjohnlee80/autodoc/plugin"
)

// The measures, in dp.
const (
	lineHeight = 26
	itemHeight = 26
	ruleHeight = 9
	margin     = 10
	textSize   = 13
)

// look are the colours of what is drawn besides the picture.
type look struct{ back, text, dim, accent, mark, marked, border color.RGBA }

var defaultLook = look{back: rgb(0x22252e), text: rgb(0xe6e6e6), dim: rgb(0x9aa0ac), accent: rgb(0xe0a84a),
	mark: rgb(0x3d59a1), marked: rgb(0xffffff), border: rgb(0x4a4f5e)}

func rgb(v uint32) color.RGBA { return color.RGBA{uint8(v >> 16), uint8(v >> 8), uint8(v), 0xff} }

// lookOf are AutoDoc's colours by their roles; one that it names otherwise than "#rrggbb" stays the default.
func lookOf(colors map[string]string) look {
	l := defaultLook
	for _, c := range []struct {
		to   *color.RGBA
		role string
	}{{&l.back, "menu.window"}, {&l.text, "menu.windowText"}, {&l.accent, "menu.accent"}, {&l.mark, "menu.highlight"},
		{&l.marked, "menu.highlightedText"}, {&l.border, "app.mid"}} {
		if hex, ok := strings.CutPrefix(colors[c.role], "#"); ok && len(hex) == 6 {
			if v, err := strconv.ParseUint(hex, 16, 32); err == nil {
				*c.to = rgb(uint32(v))
			}
		}
	}
	l.dim = between(l.text, l.back)
	return l
}

// between is a colour two thirds of the way from b to a.
func between(a, b color.RGBA) color.RGBA {
	mix := func(a, b uint8) uint8 { return uint8((2*int(a) + int(b)) / 3) }
	return color.RGBA{mix(a.R, b.R), mix(a.G, b.G), mix(a.B, b.B), 0xff}
}

// layout is where everything is, in the surface's pixels.
type layout struct {
	scale  float32
	face   font.Face
	line   image.Rectangle // above the picture
	button image.Rectangle // the menu's, on it
	area   image.Rectangle // what is left for the picture
	desk   image.Rectangle // the picture in it
	exact  bool            // the picture is as large as the area: pixel by pixel
	menu   image.Rectangle
	items  []image.Rectangle // the menu's entries, a rule's included
	notice image.Rectangle
	stop   image.Rectangle // the notice's button
}

var regular = func() *opentype.Font {
	f, err := opentype.Parse(goregular.TTF)
	if err != nil {
		panic(err) // the font is part of the program
	}
	return f
}()

func faceOf(scale float32) font.Face {
	f, err := opentype.NewFace(regular, &opentype.FaceOptions{Size: float64(textSize * scale), DPI: 72, Hinting: font.HintingFull})
	if err != nil {
		panic(err) // for a size that is no number: ReadSurface refuses those
	}
	return f
}

// menuLabel has no marked letter: at the picture every key is the other machine's.
const menuLabel = "≡ Menu"

// relay works the layout out anew (under mu).
func (s *Screen) relay() {
	if s.info.Scale <= 0 {
		return
	}
	l := layout{scale: s.lay.scale, face: s.lay.face}
	if l.scale != s.info.Scale {
		l.scale, l.face = s.info.Scale, faceOf(s.info.Scale)
	}
	w, h := s.info.Pixels()
	l.line = image.Rect(0, 0, w, min(l.px(lineHeight), h))
	l.button = image.Rect(0, 0, min(l.width(menuLabel)+2*l.px(margin), w), l.line.Max.Y)
	l.area = image.Rect(0, l.line.Max.Y, w, h)
	if s.desk != nil {
		l.desk, l.exact = fit(s.desk.Rect, l.area)
	}
	if s.state.Menu != nil {
		wide, y := 0, l.line.Max.Y+l.px(4)
		for _, it := range s.state.Menu {
			wide = max(wide, l.width(it.Label))
		}
		x, right := l.px(4), l.px(4)+wide+3*l.px(margin)
		l.menu.Min = image.Pt(x, y-l.px(4))
		for _, it := range s.state.Menu {
			high := l.px(itemHeight)
			if it.ID == "" {
				high = l.px(ruleHeight)
			}
			l.items = append(l.items, image.Rect(x, y, right, y+high))
			y += high
		}
		l.menu.Max = image.Pt(right, y+l.px(4))
	}
	if n := s.state.Notice; n != nil {
		wide := min(max(l.width(n.Title), l.width(n.Text), l.width(n.Button))+4*l.px(margin), w)
		high := 5 * l.px(itemHeight)
		at := image.Pt((w-wide)/2, l.area.Min.Y+max((l.area.Dy()-high)/2, 0))
		l.notice = image.Rectangle{Min: at, Max: at.Add(image.Pt(wide, high))}
		bw := l.width(n.Button) + 3*l.px(margin)
		bx, by := at.X+(wide-bw)/2, l.notice.Max.Y-l.px(itemHeight)-l.px(margin)
		l.stop = image.Rect(bx, by, bx+bw, by+l.px(itemHeight))
	}
	s.lay = l
}

func (l *layout) px(dp float32) int { return int(dp*l.scale + .5) }

func (l *layout) width(s string) int {
	label, _ := marked(s)
	return font.MeasureString(l.face, label).Ceil()
}

// marked parts a label from the letter that & marks in it: its place in bytes, or -1.
func marked(s string) (label string, at int) {
	i := strings.IndexByte(s, '&')
	if i < 0 || i+1 >= len(s) {
		return s, -1
	}
	return s[:i] + s[i+1:], i
}

// fit is where a picture of size desk goes in area. One that differs by no more than a desktop's even width is
// drawn as it is; any other is scaled, until the desktop has taken the card's size.
func fit(desk, area image.Rectangle) (to image.Rectangle, exact bool) {
	dw, dh, aw, ah := desk.Dx(), desk.Dy(), area.Dx(), area.Dy()
	if dw <= 0 || dh <= 0 || aw <= 0 || ah <= 0 {
		return image.Rectangle{}, false
	}
	if dw <= aw && aw-dw < 2 && dh == ah {
		return image.Rectangle{Min: area.Min, Max: area.Min.Add(desk.Size())}, true
	}
	w, h := aw, dh*aw/dw
	if h > ah {
		w, h = dw*ah/dh, ah
	}
	w, h = max(w, 1), max(h, 1)
	at := area.Min.Add(image.Pt((aw-w)/2, (ah-h)/2))
	return image.Rectangle{Min: at, Max: at.Add(image.Pt(w, h))}, false
}

// paint draws everything there is in the part of the surface that dst is (under mu).
func (s *Screen) paint(dst *image.RGBA) {
	l, c := &s.lay, s.look
	fill(dst, l.area, color.RGBA{A: 0xff})
	if s.desk != nil {
		if r := l.desk.Intersect(dst.Rect); l.exact && !r.Empty() {
			copyRect(dst, r.Min, s.desk, r.Sub(l.desk.Min).Add(s.desk.Rect.Min))
		} else if !r.Empty() {
			xdraw.ApproxBiLinear.Scale(dst, l.desk, s.desk, s.desk.Rect, draw.Src, nil)
		}
	}
	if dst.Rect.Overlaps(l.line) {
		fill(dst, l.line, c.back)
		text := c.text
		if s.state.Menu != nil {
			fill(dst, l.button, c.mark)
			text = c.marked
		}
		x := l.label(dst, l.button.Min.X+l.px(margin), l.line, menuLabel, text, text)
		x = l.label(dst, x+2*l.px(margin), l.line, s.state.Who, c.dim, c.dim)
		if s.desk != nil {
			said := size(s.desk.Rect)
			if at := l.line.Max.X - l.width(said) - l.px(margin); at > x+l.px(margin) {
				l.label(dst, at, l.line, said, c.dim, c.dim)
			}
		}
	}
	if n := s.state.Notice; n != nil {
		draw.Draw(dst, l.area, image.NewUniform(color.RGBA{A: 0x99}), image.Point{}, draw.Over)
		box(dst, l.notice, c)
		row := func(i int) image.Rectangle {
			y := l.notice.Min.Y + l.px(margin) + i*l.px(itemHeight)
			return image.Rect(l.notice.Min.X, y, l.notice.Max.X, y+l.px(itemHeight))
		}
		for i, text := range []string{n.Title, n.Text} {
			l.label(dst, l.notice.Min.X+(l.notice.Dx()-l.width(text))/2, row(i), text, c.text, c.text)
		}
		fill(dst, l.stop, c.mark)
		l.label(dst, l.stop.Min.X+(l.stop.Dx()-l.width(n.Button))/2, l.stop, n.Button, c.marked, c.marked)
	}
	if s.state.Menu != nil && dst.Rect.Overlaps(l.menu) {
		box(dst, l.menu, c)
		for i, it := range s.state.Menu {
			r := l.items[i]
			if it.ID == "" {
				y := (r.Min.Y + r.Max.Y) / 2
				fill(dst, image.Rect(r.Min.X+l.px(margin), y, r.Max.X-l.px(margin), y+1), c.border)
				continue
			}
			text, letter := c.text, c.accent
			if i == s.state.At { // a theme's accent may be hard to tell from its highlight: the line under it stays
				fill(dst, r, c.mark)
				text, letter = c.marked, c.marked
			}
			l.label(dst, r.Min.X+l.px(margin), r, it.Label, text, letter)
		}
	}
}

// label writes s in row from x on, its marked letter in accent, and is where it ends.
func (l *layout) label(dst *image.RGBA, x int, row image.Rectangle, s string, text, accent color.RGBA) int {
	label, at := marked(s)
	m := l.face.Metrics()
	y := row.Min.Y + (row.Dy()+m.Ascent.Ceil()-m.Descent.Ceil())/2
	d := font.Drawer{Dst: dst, Src: image.NewUniform(text), Face: l.face, Dot: fixed.P(x, y)}
	if at < 0 {
		d.DrawString(label)
		return d.Dot.X.Ceil()
	}
	d.DrawString(label[:at])
	from := d.Dot.X.Floor()
	d.Src = image.NewUniform(accent)
	d.DrawString(label[at : at+1])
	fill(dst, image.Rect(from, y+max(l.px(2), 1), d.Dot.X.Ceil(), y+max(l.px(2), 1)+max(l.px(1), 1)), accent)
	d.Src = image.NewUniform(text)
	d.DrawString(label[at+1:])
	return d.Dot.X.Ceil()
}

func fill(dst *image.RGBA, r image.Rectangle, c color.RGBA) {
	draw.Draw(dst, r, image.NewUniform(c), image.Point{}, draw.Src)
}

func box(dst *image.RGBA, r image.Rectangle, c look) {
	fill(dst, r, c.border)
	fill(dst, r.Inset(1), c.back)
}

// Kind is what is under the pointer.
type Kind int

// What may be under the pointer.
const (
	Nothing Kind = iota
	Desk         // the other machine's desktop
	Menu         // the line's button
	Entry        // an entry of the menu
	Stop         // the notice's button
)

// Place is what is at a point of the surface.
type Place struct {
	Kind  Kind
	Entry int // the menu's
}

// Where is what is under p.
func (s *Screen) Where(p plugin.SurfacePointer) Place {
	s.mu.Lock()
	defer s.mu.Unlock()
	at, l := s.pixel(p), &s.lay
	switch {
	case at.In(l.button):
		return Place{Kind: Menu}
	case s.state.Menu != nil && at.In(l.menu):
		for i, r := range l.items {
			if at.In(r) && s.state.Menu[i].ID != "" {
				return Place{Kind: Entry, Entry: i}
			}
		}
		return Place{}
	case s.state.Notice != nil && at.In(l.stop):
		return Place{Kind: Stop}
	case s.state.Notice == nil && at.In(l.desk):
		return Place{Kind: Desk}
	}
	return Place{}
}

// OnDesk is the point of the desktop there that p is at, or the nearest to it; false while there is no desktop.
func (s *Screen) OnDesk(p plugin.SurfacePointer) (image.Point, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	l := &s.lay
	if s.desk == nil || l.desk.Empty() {
		return image.Point{}, false
	}
	at, size := s.pixel(p).Sub(l.desk.Min), s.desk.Rect.Size()
	if !l.exact {
		at = image.Pt(at.X*size.X/l.desk.Dx(), at.Y*size.Y/l.desk.Dy())
	}
	return image.Pt(min(max(at.X, 0), size.X-1), min(max(at.Y, 0), size.Y-1)), true
}

// pixel is p, which is in dp, in the surface's pixels (under mu).
func (s *Screen) pixel(p plugin.SurfacePointer) image.Point {
	return image.Pt(floor(p.X*s.info.Scale), floor(p.Y*s.info.Scale))
}

func floor(f float32) int {
	n := int(f)
	if f < 0 && float32(n) != f {
		n--
	}
	return n
}
