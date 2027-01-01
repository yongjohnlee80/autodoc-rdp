// Package hands carries what the user does to a desktop over there: keys, text, pastes and the pointer, in the
// order it was done.
//
// It sends only while the user is there ([Hands.Arrive], [Hands.Leave]). Once they have left, nothing of what they
// did before is sent any more, and whatever is still down over there is released.
package hands

import (
	"context"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/yongjohnlee80/autodoc/plugin"

	"github.com/yongjohnlee80/autodoc-rdp/internal/keys"
	"github.com/yongjohnlee80/autodoc-rdp/remote"
)

const (
	// pasteWait is how long a paste waits for the other machine to take the text. Past it the chord is not sent:
	// pressed without its text, it would paste whatever was copied there before.
	pasteWait = 2 * time.Second
	// maxWaiting is what may wait to be sent: far more than anybody does while a line stalls.
	maxWaiting = 4096
	// textPart is how much text is sent at once: between two parts, leaving takes effect.
	textPart = 64
)

// Hands is one session's.
type Hands struct {
	s      remote.Session
	failed func(error) // a paste that didn't get there, told on a goroutine of Hands' own

	mu      sync.Mutex
	waiting []act
	wake    chan struct{}
	end     context.Context
	stop    context.CancelFunc

	gate  sync.Mutex      // one thing is sent at a time, and never after the stay it belongs to
	here  context.Context // the user's stay; nil while they are elsewhere
	leave context.CancelFunc

	clip  sync.Mutex
	there string // the text on the clipboard over there, when known
	known bool

	// the sending goroutine's
	down map[string][]remote.Key // what was pressed over there for each of AutoDoc's keys, modifiers first
}

// act is one thing to send, in the stay it was done in; a release has none, and is always sent.
type act struct {
	here context.Context
	move bool // a pointer's move, which the next one replaces
	do   func()
}

// New is a session's, with nobody there yet.
func New(s remote.Session, failed func(error)) *Hands {
	h := &Hands{s: s, failed: failed, wake: make(chan struct{}, 1), down: map[string][]remote.Key{}}
	h.end, h.stop = context.WithCancel(context.Background())
	go h.run()
	return h
}

// Stop ends it: nothing is sent any more.
func (h *Hands) Stop() { h.stop() }

func (h *Hands) run() {
	for {
		h.mu.Lock()
		var a act
		if len(h.waiting) > 0 {
			a = h.waiting[0]
			h.waiting = slices.Delete(h.waiting, 0, 1)
		}
		h.mu.Unlock()
		if a.do == nil {
			select {
			case <-h.wake:
				continue
			case <-h.end.Done():
				return
			}
		}
		if h.end.Err() != nil {
			return
		}
		if a.here == nil || a.here.Err() == nil {
			a.do()
		}
	}
}

func (h *Hands) push(a act) {
	h.mu.Lock()
	switch n := len(h.waiting); {
	case a.move && n > 0 && h.waiting[n-1].move && h.waiting[n-1].here == a.here:
		h.waiting[n-1] = a
	case n >= maxWaiting: // the line stalls, and what was typed into it is lost: what is down must not stay so
		h.waiting = append(h.waiting[:0], act{do: h.release})
	default:
		h.waiting = append(h.waiting, a)
	}
	h.mu.Unlock()
	select {
	case h.wake <- struct{}{}:
	default:
	}
}

// Arrive is the user at the desktop, with the keys.
func (h *Hands) Arrive() {
	h.gate.Lock()
	defer h.gate.Unlock()
	if h.here == nil {
		h.here, h.leave = context.WithCancel(h.end)
	}
}

// Leave is the user gone from it.
func (h *Hands) Leave() {
	h.gate.Lock()
	gone := h.here != nil
	if gone {
		h.leave()
		h.here = nil
	}
	h.gate.Unlock()
	if gone {
		h.push(act{do: h.release})
	}
}

// Here is whether the user is there.
func (h *Hands) Here() bool { return h.stay() != nil }

func (h *Hands) stay() context.Context {
	h.gate.Lock()
	defer h.gate.Unlock()
	return h.here
}

// done has do called in its turn, in the stay there is now; with nobody there it is nothing.
func (h *Hands) done(move bool, do func(here context.Context)) {
	if here := h.stay(); here != nil {
		h.push(act{here: here, move: move, do: func() { do(here) }})
	}
}

// send calls f unless the stay here is over. Leave waits for it, so that nothing is sent after Leave.
func (h *Hands) send(here context.Context, f func()) bool {
	h.gate.Lock()
	defer h.gate.Unlock()
	if here.Err() != nil {
		return false
	}
	f()
	return true
}

func (h *Hands) release() {
	clear(h.down)
	_ = h.s.Release()
}

// Key is a key pressed, held or let go.
func (h *Hands) Key(k plugin.Key) {
	h.done(false, func(here context.Context) {
		h.send(here, func() {
			if k.Kind == "release" {
				h.up(k.Key)
			} else {
				h.press(k)
			}
		})
	})
}

// press presses k over there. A modifier that k was typed with and that is not down there goes down before it and
// comes up with it: a terminal tells no modifier alone, and one may have been down since before the user came.
func (h *Hands) press(k plugin.Key) {
	key, shifted, ok := keys.Of(k.Key)
	if !ok {
		return
	}
	if was := h.down[k.Key]; was != nil { // held
		_ = h.s.Key(key, true)
		return
	}
	var all []remote.Key
	for _, m := range []struct {
		on   bool
		name string
	}{{k.Ctrl, keys.Ctrl}, {k.Alt, keys.Alt}, {k.Super, keys.Super}, {k.Shift || shifted, keys.Shift}} {
		if mod, _, _ := keys.Of(m.name); m.on && mod != key && !h.isDown(mod) {
			all = append(all, mod)
		}
	}
	all = append(all, key)
	for _, x := range all {
		_ = h.s.Key(x, true)
	}
	h.down[k.Key] = all
}

func (h *Hands) isDown(k remote.Key) bool {
	for _, all := range h.down {
		if slices.Contains(all, k) {
			return true
		}
	}
	return false
}

// up releases what was pressed for the key name. A release without its press is nothing: the press was dropped.
func (h *Hands) up(name string) {
	all := h.down[name]
	delete(h.down, name)
	for _, k := range slices.Backward(all) {
		if !h.isDown(k) {
			_ = h.s.Key(k, false)
		}
	}
}

// Chord presses the keys named, in order, and lets them go: "Ctrl", "Alt", "Delete".
func (h *Hands) Chord(names ...string) {
	h.done(false, func(here context.Context) {
		h.send(here, func() {
			for _, n := range names {
				h.press(plugin.Key{Key: n})
			}
			for _, n := range slices.Backward(names) {
				h.up(n)
			}
		})
	})
}

// Text types text.
func (h *Hands) Text(text string) {
	h.done(false, func(here context.Context) {
		rs := []rune(text)
		for part := range slices.Chunk(rs, textPart) {
			if !h.send(here, func() { _ = h.s.Text(string(part)) }) {
				return
			}
		}
	})
}

// Pointer moves the pointer, and presses, releases or turns what p says.
func (h *Hands) Pointer(p remote.Pointer) {
	h.done(p.Button == remote.NoButton && p.Wheel == 0, func(here context.Context) {
		h.send(here, func() { _ = h.s.Pointer(p) })
	})
}

// Paste puts text on the clipboard there, and presses chord once the other machine has taken it; its release comes
// by Key. What the user does after it waits behind it.
//
// Text that is on that clipboard already is not sent again. So a picture copied over there is not pushed aside by
// the text that was here before.
func (h *Hands) Paste(text string, chord plugin.Key) {
	h.done(false, func(here context.Context) {
		if !h.offered(here, text) {
			return
		}
		h.send(here, func() { h.press(chord) })
	})
}

// offered is whether text is on the clipboard there now; without text, whatever is there is what is pasted.
func (h *Hands) offered(here context.Context, text string) bool {
	if text == "" || h.has(text) {
		return true
	}
	ctx, cancel := context.WithTimeout(here, pasteWait)
	defer cancel()
	err := h.s.SetClipboard(ctx, text)
	h.hold(text, err == nil)
	if err != nil && here.Err() == nil {
		h.failed(err)
	}
	return err == nil
}

// There is text that was copied over there: the clipboard there holds it.
func (h *Hands) There(text string) { h.hold(text, true) }

func (h *Hands) hold(text string, known bool) {
	h.clip.Lock()
	h.there, h.known = lines(text), known
	h.clip.Unlock()
}

func (h *Hands) has(text string) bool {
	h.clip.Lock()
	defer h.clip.Unlock()
	return h.known && h.there == lines(text)
}

// lines is text with its line breaks as AutoDoc gives them.
func lines(text string) string {
	return strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
}
