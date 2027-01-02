package rdp

import (
	"context"
	"errors"
	"fmt"
	"image"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf16"

	"github.com/casvisor/gordp"
	"github.com/casvisor/gordp/bitmap"

	"github.com/yongjohnlee80/autodoc-rdp/remote"
)

// pumpWait is how long the pump waits for the server before it looks for a call to make.
//
// NOTE: gordp's wait can't be ended from outside, so a Resize or a SetClipboard waits for up to this long.
const pumpWait = 40 * time.Millisecond

// session is a connection. One goroutine, the pump, owns the client: it reads, and makes the calls that touch
// what reading touches (calls). Input alone is written from any goroutine: gordp takes a lock for it
// (mcs.Layer's), and a key must not wait for a picture.
type session struct {
	c  *gordp.Client
	to remote.Events
	ln *line

	calls  chan func()
	resize atomic.Pointer[image.Point] // the size asked for and not sent yet: the latest wins
	closed atomic.Bool                 // Close was called
	over   chan struct{}               // closed once the session has ended, before Ended is told

	clip   sync.Mutex // one offer at a time
	offers offers

	input  sync.Mutex // keeps down as the server has it
	keys   map[remote.Key]bool
	button map[remote.Button]bool
	at     image.Point // where the pointer was last

	// the pump's: what gordp said since the last delivery
	changed []image.Rectangle
	told    []func()
	img     *image.RGBA // the picture last told of
}

var _ remote.Session = (*session)(nil)

func newSession(c *gordp.Client, e remote.Events) *session {
	s := &session{c: c, to: e, calls: make(chan func()), over: make(chan struct{}), offers: newOffers(),
		keys: map[remote.Key]bool{}, button: map[remote.Button]bool{}}
	// What these are given is kept until gordp has returned. The program is told outside of it: a panic of the
	// program's is the program's, and isn't taken for one of gordp's (read).
	c.OnBitmap = func(rs []bitmap.Rect) {
		for _, r := range rs {
			s.changed = append(s.changed, image.Rect(r.DestLeft, r.DestTop, r.DestLeft+r.Width, r.DestTop+r.Height))
		}
	}
	c.OnFastPath = func(code byte, data []byte) {
		w, h := c.DesktopSize()
		if err := check(code, data, image.Pt(w, h)); err != nil {
			panic(err) // gordp has no other way to be stopped; read catches it
		}
	}
	if e.Cursor != nil {
		c.OnPointer = func(p *gordp.Pointer) { k := cursor(p); s.told = append(s.told, func() { e.Cursor(k) }) }
	}
	if e.Clipboard != nil {
		c.OnClipboard = func(text string) {
			if len(text) <= remote.MaxClipboard {
				s.told = append(s.told, func() { e.Clipboard(text) })
			}
		}
	}
	c.OnClipboardOffered = s.offers.answered
	if e.Sound != nil {
		heard := sound{
			// a line that broke is found by reading, which also says how it ended
			send: func(message []byte) { _ = c.SendChannel(soundChannel, message) },
			hear: func(f remote.Format, pcm []byte) { s.told = append(s.told, func() { e.Sound(f, pcm) }) },
		}
		c.OnChannel = func(name string, data []byte) {
			if name != soundChannel {
				return
			}
			if err := heard.message(data); err != nil {
				panic(err) // as above: read catches it
			}
		}
	}
	return s
}

func (s *session) start(ln *line) {
	s.ln = ln
	// gordp makes an offer as the clipboard's channel opens, whether there is one or not, and says that it was
	// taken only when there was. Nothing is offered here, so that this answer is counted as well (offers)
	s.offers.made(s.c.ClipboardReady())
	_ = s.c.SetClipboard("")
	for _, k := range modifiers { // one may be down since a line that was lost in the middle of a chord; xrdp lets go itself
		_ = s.c.KeyScancode(k.Code, false, k.Extended)
	}
	go s.pump()
}

func (s *session) pump() {
	var err error
	for err == nil {
		select {
		case call := <-s.calls:
			call()
		default:
		}
		// the channel for it opens a moment after the sign-in, and some servers have none: it is kept until then
		if size := s.resize.Swap(nil); size != nil && s.c.Resize(uint16(size.X), uint16(size.Y)) != nil {
			s.resize.CompareAndSwap(nil, size)
		}
		if err = s.read(); s.ln.fromWriting(err) {
			err = nil // how it ended is still to be read, and is there at once
		}
		s.deliver()
	}
	_ = s.c.Close()
	close(s.over)
	if s.to.Ended != nil {
		s.to.Ended(s.reason(err))
	}
}

// read has gordp read what the server sent, until it pauses.
func (s *session) read() (err error) {
	defer caught(&err)
	_, err = s.c.PumpFrame(pumpWait)
	return err
}

func (s *session) deliver() {
	told := s.told
	s.told = nil
	for _, tell := range told {
		tell()
	}
	if len(s.changed) == 0 {
		return
	}
	img := s.c.Framebuffer()
	rects := joined(s.changed, img.Bounds())
	s.changed = s.changed[:0]
	if img != s.img { // gordp makes another for each new desktop, also for one of the same size
		s.img, rects = img, []image.Rectangle{img.Bounds()}
		for i := 3; i < len(img.Pix); i += 4 { // what the server has not painted yet is black, not see-through
			img.Pix[i] = 0xff
		}
	}
	if s.to.Frame != nil && len(rects) > 0 {
		s.to.Frame(img, rects)
	}
}

// reason is why the session is over, with err what gordp said.
func (s *session) reason(err error) error {
	switch broken := s.ln.failure(); {
	case s.closed.Load():
		return nil
	case broken != nil:
		return fmt.Errorf("%w: %w", remote.ErrLost, broken)
	}
	return fmt.Errorf("%w: %w", remote.ErrEnded, err)
}

func (s *session) Close() error {
	s.closed.Store(true)
	// the line, and not the client: the pump may be in it. Its read ends, and the pump closes the client
	return ignoreClosed(s.ln.Conn.Close())
}

// errOver is a call of a session that is over.
var errOver = errors.New("the session is over")

// on has the pump make a call.
func (s *session) on(ctx context.Context, call func() error) error {
	done := make(chan error, 1)
	select {
	case s.calls <- func() { done <- call() }:
	case <-s.over:
		return errOver
	case <-ctx.Done():
		return ctx.Err()
	}
	select {
	case err := <-done:
		return err
	case <-s.over:
		return errOver
	}
}

func (s *session) Resize(w, h int) error {
	dw, dh := desktop(w, h)
	s.resize.Store(&image.Point{X: int(dw), Y: int(dh)})
	return s.ended()
}

func (s *session) SetClipboard(ctx context.Context, text string) error {
	if len(text) > remote.MaxClipboard {
		return remote.ErrTooLong
	}
	s.clip.Lock()
	defer s.clip.Unlock()
	if err := s.on(ctx, func() error {
		s.offers.made(s.c.ClipboardReady())
		return s.c.SetClipboard(text)
	}); err != nil {
		return err
	}
	select {
	case <-s.offers.taken:
		return nil
	case <-s.over:
		return errOver
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *session) ended() error {
	select {
	case <-s.over:
		return errOver
	default:
		return nil
	}
}

func (s *session) Key(k remote.Key, down bool) error {
	s.input.Lock()
	defer s.input.Unlock()
	return s.key(k, down)
}

func (s *session) key(k remote.Key, down bool) error {
	if err := s.ended(); err != nil {
		return err
	}
	if down {
		s.keys[k] = true
	} else {
		delete(s.keys, k)
	}
	return s.c.KeyScancode(k.Code, down, k.Extended)
}

// modifiers are the keys that change what others do: both Ctrl, Alt, Shift and Super.
var modifiers = []remote.Key{{Code: 0x1d}, {Code: 0x1d, Extended: true}, {Code: 0x38}, {Code: 0x38, Extended: true},
	{Code: 0x2a}, {Code: 0x36}, {Code: 0x5b, Extended: true}, {Code: 0x5c, Extended: true}}

// The keys that text can hold.
var (
	enter = remote.Key{Code: 0x1c}
	tab   = remote.Key{Code: 0x0f}
)

func (s *session) Text(text string) error {
	s.input.Lock()
	defer s.input.Unlock()
	var last rune
	for _, r := range text {
		was := last
		last = r
		switch {
		case r == '\n' && was == '\r': // one line break
			continue
		case r == '\n' || r == '\r':
			if err := errors.Join(s.key(enter, true), s.key(enter, false)); err != nil {
				return err
			}
			continue
		case r == '\t':
			if err := errors.Join(s.key(tab, true), s.key(tab, false)); err != nil {
				return err
			}
			continue
		}
		if err := s.ended(); err != nil {
			return err
		}
		units := []rune{r}
		if hi, lo := utf16.EncodeRune(r); r > 0xffff { // gordp sends 16 bits of a rune: a pair, as Windows has it
			units = []rune{hi, lo}
		}
		for _, u := range units {
			if err := s.c.KeyUnicode(u); err != nil {
				return err
			}
		}
	}
	return nil
}

var buttons = map[remote.Button]gordp.MouseButton{remote.Left: gordp.ButtonLeft, remote.Middle: gordp.ButtonMiddle, remote.Right: gordp.ButtonRight}

func (s *session) Pointer(p remote.Pointer) error {
	s.input.Lock()
	defer s.input.Unlock()
	return s.pointer(p)
}

func (s *session) pointer(p remote.Pointer) error {
	if err := s.ended(); err != nil {
		return err
	}
	side := func(n int) uint16 { return uint16(min(max(n, 0), maxSide-1)) }
	x, y := side(p.X), side(p.Y)
	s.at = image.Pt(int(x), int(y))
	if b, ok := buttons[p.Button]; ok {
		if p.Down {
			s.button[p.Button] = true
		} else {
			delete(s.button, p.Button)
		}
		return s.c.MouseButton(b, p.Down, x, y)
	}
	if p.Wheel == 0 {
		return s.c.MouseMove(x, y)
	}
	for left := p.Wheel; left != 0; { // an event holds 9 bits, with the sign
		part := min(max(left, -wheelMost), wheelMost)
		if err := s.c.MouseWheel(x, y, int16(part)); err != nil {
			return err
		}
		left -= part
	}
	return nil
}

// wheelMost is the most that one event turns the wheel: two whole steps, so that no step is split.
const wheelMost = 2 * remote.WheelStep

func (s *session) Release() error {
	s.input.Lock()
	defer s.input.Unlock()
	var errs []error
	for k := range s.keys {
		errs = append(errs, s.key(k, false))
	}
	for b := range s.button {
		errs = append(errs, s.pointer(remote.Pointer{X: s.at.X, Y: s.at.Y, Button: b}))
	}
	return errors.Join(errs...)
}

// maxCursor is the largest side of a cursor: RDP's large ones are 384 pixels.
const maxCursor = 384

func cursor(p *gordp.Pointer) remote.Cursor {
	if p.Hidden {
		return remote.Cursor{Hidden: true}
	}
	if p.Default || p.Width <= 0 || p.Height <= 0 || p.Width > maxCursor || p.Height > maxCursor || len(p.RGBA) < 4*p.Width*p.Height {
		return remote.Cursor{}
	}
	img := image.NewNRGBA(image.Rect(0, 0, p.Width, p.Height))
	copy(img.Pix, p.RGBA)
	return remote.Cursor{Image: img, Hot: image.Pt(min(max(p.HotX, 0), p.Width-1), min(max(p.HotY, 0), p.Height-1))}
}
