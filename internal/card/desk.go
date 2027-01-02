//go:build linux

package card

import (
	"log"
	"strings"
	"time"

	"github.com/yongjohnlee80/autodoc/plugin"

	"github.com/yongjohnlee80/autodoc-rdp/internal/screen"
	"github.com/yongjohnlee80/autodoc-rdp/remote"
)

// THE DESKTOP: when the card shows it, and what the user does there.

// logf writes to the plugin's log, which AutoDoc keeps. No password, no key and no copied text goes there.
func logf(format string, a ...any) { log.Printf(format, a...) }

const (
	// sizeWait is how long the card keeps its size before the desktop there is asked to take it: while the user
	// drags its edge, each size on the way would be another desktop.
	sizeWait = 300 * time.Millisecond
	// wheelStep is how far is scrolled for one step of a wheel there, in dp.
	wheelStep = 50
)

// items is the menu above the picture, as it is now.
func (c *Card) items() []screen.Item {
	m := []screen.Item{{ID: "disconnect", Label: "&Disconnect"}, {}, {ID: "cad", Label: "Send &Ctrl+Alt+Del"}, {ID: "super", Label: "Send &Super"},
		{ID: "f6", Label: "Send &F6"}, {}}
	if a := c.try; a != nil && a.hears {
		turn := "Sound &off"
		if a.silent {
			turn = "Sound &on"
		}
		m = append(m, screen.Item{ID: "sound", Label: turn}, screen.Item{})
	}
	return append(m, screen.Item{ID: "hide", Label: "&Hide the card"})
}

// showDesk shows the picture, as soon as there is one of this machine.
func (c *Card) showDesk() {
	a := c.try
	c.shut()
	c.desk = true
	c.screen.Set(func(s *screen.State) { s.Who = a.conn.User + "@" + a.conn.Address })
	c.screen.Show(true)
	c.refresh()
	c.sync()
}

// pictureReady is the first picture handed to AutoDoc: the card can change over without showing an old one.
func (c *Card) pictureReady() {
	if c.desk && c.screen.Ready() { // and not one that was handed over before the picture was taken away
		_ = c.host.SurfaceShown(true)
	}
}

// showForm shows the list, over a session that goes on or without one.
func (c *Card) showForm() {
	c.shut()
	c.desk = false
	c.closeMenu()
	c.screen.Show(false)
	c.refresh()
	c.sync()
	_ = c.host.SurfaceShown(false)
}

// toList is the command "Connect to…".
func (c *Card) toList() {
	if c.desk {
		c.showForm()
	}
	if c.dialog == "" {
		c.say("")
		c.reload()
	}
}

// sync has the keys go over there exactly while the user is there: the card has the keyboard, is in view, and shows
// the picture of a session.
func (c *Card) sync() {
	if c.try == nil || c.try.hands == nil {
		return
	}
	if c.focused && !c.hidden && c.desk {
		c.try.hands.Arrive()
	} else {
		clear(c.held) // Leave releases them
		c.try.hands.Leave()
	}
}

// What AutoDoc tells, each in its turn on the loop.

// Focus implements plugin.Focuser.
func (c *Card) Focus(focused bool) {
	c.Card.Focus(focused)
	c.Post(func() {
		c.focused = focused
		if !focused {
			c.closeMenu()
		}
		c.sync()
	})
}

// Hide implements plugin.Hider: the connection goes on.
func (c *Card) Hide() { c.Post(func() { c.hidden = true; c.closeMenu(); c.sync() }) }

// Show implements plugin.Hider.
func (c *Card) Show() { c.Post(func() { c.hidden = false; c.sync() }) }

// Theme implements plugin.Handler.
func (c *Card) Theme(t plugin.Theme) {
	c.Card.Theme(t)
	c.screen.Theme(t.Colors)
}

// Open implements plugin.Handler.
func (c *Card) Open(p *plugin.Peer, o plugin.Open) {
	c.screen.Theme(o.Theme.Colors)
	c.Card.Open(p, o)
}

// Command implements plugin.Commander.
func (c *Card) Command(id string) {
	switch id {
	case "connect":
		c.Post(c.toList)
	case "disconnect":
		c.Post(c.disconnect)
	case "sound":
		c.Post(c.turnSound)
	}
}

// Surface implements plugin.SurfaceHandler.
func (c *Card) Surface(to *plugin.Surface, info plugin.SurfaceInfo) { c.surface(to, info) }

func (c *Card) surface(to screen.Surface, info plugin.SurfaceInfo) {
	c.screen.Surface(to, info)
	c.draws.Do(func() { go c.screen.Run(c.ctx) })
	c.Post(func() {
		if c.sizing == nil {
			c.sizing = time.AfterFunc(sizeWait, func() { c.Post(c.resize) })
		} else {
			c.sizing.Reset(sizeWait)
		}
	})
}

// resize asks for a desktop of the card's size.
func (c *Card) resize() {
	if w, h, ok := c.screen.Size(); ok && c.try != nil && c.try.s != nil {
		s := c.try.s
		go func() { _ = s.Resize(w, h) }()
	}
}

// Key implements plugin.Handler. A key of the picture's says its kind, and one of the form's does not: one that was
// sent just as the card changed over is for neither.
func (c *Card) Key(k plugin.Key) {
	if k.Kind == "" {
		c.Card.Key(k)
		return
	}
	c.Post(func() { c.deskKey(k) })
}

func (c *Card) deskKey(k plugin.Key) {
	if !c.desk || c.try == nil {
		return
	}
	down := k.Kind != "release"
	switch {
	case c.menu && down:
		c.menuKey(k)
	case c.try.tries > 0:
		if k.Kind == "press" && (k.Key == "s" || k.Key == "Enter") {
			c.stopTrying()
		}
	case c.try.hands != nil:
		c.try.hands.Key(k)
	}
}

// PasteKey implements plugin.KeyPaster.
func (c *Card) PasteKey(text string, chord plugin.Key) {
	c.Post(func() {
		if c.desk && !c.menu && c.try != nil && c.try.hands != nil {
			c.try.hands.Paste(text, chord)
		}
	})
}

// Paste implements plugin.Paster: into the form's field, or typed over there.
func (c *Card) Paste(text string) {
	c.Post(func() {
		if !c.desk {
			if line, _, _ := strings.Cut(text, "\n"); line != "" { // each field is one line
				c.Card.Key(plugin.Key{Key: line, Text: line})
			}
			return
		}
		if c.try != nil && c.try.hands != nil {
			c.try.hands.Text(text)
		}
	})
}

func (c *Card) pasteFailed(a *attempt, err error) {
	if c.try == a {
		logf("a paste: %v", err)
		c.tell("Nothing was pasted: %s did not take the text.", a.conn.Name)
	}
}

// copiedThere is text that was copied over there. It comes when the server says so, and not when the user does: it
// reaches the clipboard here only while the user is there.
func (c *Card) copiedThere(a *attempt, text string) {
	if a.hands == nil {
		return
	}
	a.hands.There(text)
	if !a.hands.Here() {
		return
	}
	if n, err := plugin.EncodedSize(plugin.MethodClipboardWrite, plugin.ClipboardWriteParams(text)); err != nil || n > plugin.MaxMessageBytes {
		c.tell("What you copied on %s is too long to bring here.", a.conn.Name)
		return
	}
	_ = c.host.WriteClipboard(text)
}

// SurfacePointer implements plugin.SurfaceHandler.
func (c *Card) SurfacePointer(p plugin.SurfacePointer) { c.Post(func() { c.pointer(p) }) }

var buttons = map[string]remote.Button{"left": remote.Left, "middle": remote.Middle, "right": remote.Right}

func (c *Card) pointer(p plugin.SurfacePointer) {
	if !c.desk || c.try == nil {
		return
	}
	at := c.screen.Where(p)
	b := buttons[p.Button]
	switch p.Kind {
	case "press":
		switch {
		case c.menu:
			c.closeMenu()
			if at.Kind == screen.Entry && b == remote.Left {
				c.pick(c.entries[at.Entry].ID)
			}
		case at.Kind == screen.Menu && b == remote.Left && c.try.tries == 0:
			c.openMenu()
		case at.Kind == screen.Sound && b == remote.Left:
			c.turnSound()
		case at.Kind == screen.Stop && b == remote.Left:
			c.stopTrying()
		case at.Kind == screen.Desk:
			c.held[b] = true
			c.point(p, remote.Pointer{Button: b, Down: true})
		}
	case "release":
		if c.held[b] { // one that was pressed on the picture, wherever it is let go
			delete(c.held, b)
			c.point(p, remote.Pointer{Button: b})
		}
	case "move":
		switch {
		case c.menu:
			if at.Kind == screen.Entry {
				c.screen.Set(func(s *screen.State) { s.At = at.Entry })
			}
		case at.Kind == screen.Desk || len(c.held) > 0:
			c.point(p, remote.Pointer{})
		}
	case "scroll":
		if at.Kind == screen.Desk && !c.menu {
			c.scroll(p)
		}
	}
}

// point does q over there, where p is.
func (c *Card) point(p plugin.SurfacePointer, q remote.Pointer) {
	if at, ok := c.screen.OnDesk(p); ok && c.try.hands != nil {
		q.X, q.Y = at.X, at.Y
		c.try.hands.Pointer(q)
	}
}

// scroll turns the wheel over there by whole steps: xrdp takes any turn for a step.
func (c *Card) scroll(p plugin.SurfacePointer) {
	c.wheel -= p.DY / wheelStep
	for ; c.wheel >= 1; c.wheel-- {
		c.point(p, remote.Pointer{Wheel: remote.WheelStep})
	}
	for ; c.wheel <= -1; c.wheel++ {
		c.point(p, remote.Pointer{Wheel: -remote.WheelStep})
	}
}

func (c *Card) openMenu() {
	c.menu, c.entries = true, c.items()
	c.screen.Set(func(s *screen.State) { s.Menu, s.At = c.entries, -1 })
}

func (c *Card) closeMenu() {
	if c.menu {
		c.menu = false
		c.screen.Set(func(s *screen.State) { s.Menu = nil })
	}
}

// menuKey is a key while the menu is open: it is the menu's, and not the other machine's.
func (c *Card) menuKey(k plugin.Key) {
	at, menu := -1, c.entries
	c.screen.Set(func(s *screen.State) {
		step := map[string]int{"Down": 1, "Up": -1}[k.Key]
		for range menu {
			if step == 0 {
				break
			}
			if s.At < 0 && step < 0 {
				s.At = 0
			}
			if s.At = (s.At + step + len(menu)) % len(menu); menu[s.At].ID != "" {
				break
			}
		}
		at = s.At
	})
	switch k.Key {
	case "Esc":
		c.closeMenu()
		return
	case "Enter":
		if at >= 0 {
			c.closeMenu()
			c.pick(menu[at].ID)
		}
		return
	}
	for _, it := range menu {
		if _, letter, ok := strings.Cut(it.Label, "&"); ok && strings.HasPrefix(strings.ToLower(letter), strings.ToLower(k.Key)) && len(k.Key) == 1 {
			c.closeMenu()
			c.pick(it.ID)
			return
		}
	}
}

func (c *Card) pick(id string) {
	h := c.try.hands
	switch {
	case id == "disconnect":
		c.disconnect()
	case id == "hide":
		_ = c.host.Close()
	case id == "sound":
		c.turnSound()
	case h == nil:
	case id == "cad":
		h.Chord("Ctrl", "Alt", "Delete")
	case id == "super":
		h.Chord("Super")
	case id == "f6":
		h.Chord("F6")
	}
}

// shape is the pointer's shape here for the one there. AutoDoc shows only shapes that it has a name for, so the
// image is read for what it is most likely: a thin one that points with its middle marks text, or an edge.
func shape(k remote.Cursor) string {
	if k.Image == nil || k.Hidden {
		return "default"
	}
	b := k.Image.Bounds()
	seen := b
	seen.Min, seen.Max = b.Max, b.Min
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			if k.Image.NRGBAAt(x, y).A > 0x40 {
				seen.Min.X, seen.Min.Y = min(seen.Min.X, x), min(seen.Min.Y, y)
				seen.Max.X, seen.Max.Y = max(seen.Max.X, x+1), max(seen.Max.Y, y+1)
			}
		}
	}
	w, h := seen.Dx(), seen.Dy()
	if w <= 0 || h <= 0 {
		return "default"
	}
	hot := k.Hot.Add(b.Min).Sub(seen.Min)
	middle := func(at, n int) bool { return at*4 >= n && at*4 <= 3*n }
	switch {
	case !middle(hot.X, w) || !middle(hot.Y, h):
		return "default"
	case 2*w <= h && h >= 10:
		return "text"
	case 2*h <= w && w >= 10:
		return "resize-ew"
	}
	return "default"
}

var (
	_ plugin.Handler        = (*Card)(nil)
	_ plugin.Focuser        = (*Card)(nil)
	_ plugin.Hider          = (*Card)(nil)
	_ plugin.Commander      = (*Card)(nil)
	_ plugin.SurfaceHandler = (*Card)(nil)
	_ plugin.KeyPaster      = (*Card)(nil)
	_ plugin.Paster         = (*Card)(nil)
	_ Host                  = (*plugin.Peer)(nil)
)
