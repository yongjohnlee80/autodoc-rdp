//go:build linux

package card

import (
	"context"
	"errors"
	"fmt"
	"image"
	"strings"
	"time"

	"github.com/yongjohnlee80/autodoc-rdp/internal/hands"
	"github.com/yongjohnlee80/autodoc-rdp/internal/screen"
	"github.com/yongjohnlee80/autodoc-rdp/internal/secret"
	"github.com/yongjohnlee80/autodoc-rdp/internal/store"
	"github.com/yongjohnlee80/autodoc-rdp/remote"
)

// ONE ATTEMPT, from a connection that was chosen to its end: the certificate, the password, the session, and the
// tries after a line that was lost. It is the only one: another choice ends it.

// attempt owns all that it started. Nothing of it counts once it is not the card's any more (Card.try).
type attempt struct {
	ctx    context.Context // ends the dial, the sign-in, the password's command and the waits between tries
	cancel context.CancelFunc
	conn   store.Connection // as it was chosen: a later edit is another attempt's
	sum    remote.Fingerprint
	pw     string // until the attempt is over
	whose  int    // its pictures' number (screen.Blank)
	s      remote.Session
	hands  *hands.Hands // the session's; nil while there is none
	player player       // the session's too
	hears  bool         // the two have agreed on a sound
	silent bool         // the user turned it off
	ended  error        // a session that was over before the card knew it
	tries  int          // since the line was lost
}

// up is whether it has, or had, a desktop to show.
func (a *attempt) up() bool { return a.hands != nil || a.tries > 0 }

// waits are the pauses before each try after a lost line.
var waits = []time.Duration{time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second, 15 * time.Second}

// work runs do off the loop, and then what it answers on it, unless a is over by then.
func (c *Card) work(a *attempt, do func() (then func())) {
	go func() {
		then := do()
		c.Post(func() {
			if c.try == a {
				then()
			}
		})
	}()
}

// end ends the attempt there is, and waits for nothing.
func (c *Card) end() {
	a := c.try
	if a == nil {
		return
	}
	c.try = nil
	a.cancel()
	a.pw = ""
	c.letGo(a)
	c.screen.Blank()
	c.screen.Set(func(s *screen.State) { *s = screen.State{} })
	c.menu = false
}

// letGo ends a's session.
func (c *Card) letGo(a *attempt) {
	if a.hands != nil {
		a.hands.Leave()
		a.hands.Stop()
		a.hands = nil
	}
	if a.s != nil {
		c.drop(a.s)
		a.s = nil
	}
	if a.player != nil {
		c.hush(a.player)
		a.player, a.hears = nil, false
	}
	c.showSound()
}

// connectChosen connects to the chosen connection, or goes back to its desktop.
func (c *Card) connectChosen() {
	if len(c.conns) == 0 || c.dialog != "" {
		return
	}
	c.say("")
	x := c.conns[c.chosen]
	switch {
	case c.try == nil || !c.try.up():
		c.connect(x)
	case c.try.conn == x:
		c.showDesk()
	default:
		was := c.try.conn.Name
		c.ask("Leave "+was+"?", "One connection is open at a time. The programs on "+was+" go on.",
			"&No, stay", "&Yes, connect to "+x.Name, func(yes bool) {
				if yes {
					c.connect(x)
				} else if c.try != nil {
					c.showDesk()
				}
			})
	}
}

// connect goes as far as the machine's certificate, and no further.
func (c *Card) connect(x store.Connection) {
	c.end()
	a := &attempt{conn: x, whose: c.screen.Blank()}
	a.ctx, a.cancel = context.WithCancel(c.ctx)
	c.try = a
	c.refresh()
	c.wait("Reaching " + x.Address + "…")
	c.work(a, func() func() {
		sum, err := c.engine.Fingerprint(a.ctx, x.Target())
		return func() { c.reached(a, sum, err) }
	})
}

// wait says what takes a moment, with a way out.
func (c *Card) wait(what string) {
	c.set(map[string]any{"App.busyTitle": c.try.conn.Name, "App.busyText": what})
	if c.dialog != "busy" {
		c.open("busy")
	}
}

// fail ends the attempt, and says why above the list; "" for an end that is no failure.
func (c *Card) fail(why string) {
	c.end()
	c.showForm()
	c.say(why)
}

// reached knows the machine by its certificate, or asks, before anything is sent to it.
func (c *Card) reached(a *attempt, sum remote.Fingerprint, err error) {
	switch {
	case errors.Is(err, remote.ErrUnreachable):
		c.fail(fmt.Sprintf("No answer from %s. Is %s switched on?", a.conn.Address, a.conn.Name))
		return
	case err != nil:
		c.fail(sentence(err))
		return
	}
	a.sum = sum
	m, known, err := c.store.Known(a.conn.Address)
	a.silent = m.Silent
	switch {
	case err != nil:
		c.fail(err.Error()) // and not taken for a machine that was never seen
	case !known:
		c.askTrust(a)
	case m.Fingerprint != sum:
		c.askChanged(a, m)
	default:
		c.signInWith(a)
	}
}

func (c *Card) askTrust(a *attempt) {
	c.ask("Is this "+a.conn.Name+"?", fmt.Sprintf("It is the first connection to %s. This is its certificate’s fingerprint:\n\n%s\n\nNothing was sent to it yet. "+
		"To be sure, compare it with what the machine itself says.", a.conn.Address, inRows(a.sum)), "&No, stop here", "&Yes, trust it", func(yes bool) {
		if c.try != a {
			return
		}
		if !yes {
			c.fail("")
			return
		}
		if err := c.store.Agree(a.conn.Address, a.sum, c.now()); err != nil {
			c.fail(err.Error())
			return
		}
		c.signInWith(a)
	})
}

func (c *Card) askChanged(a *attempt, was store.Machine) {
	c.ask("This is not the "+a.conn.Name+" you knew", fmt.Sprintf("Its certificate has changed, so no password was sent. It was set up again, or something else "+
		"answers at its address.\n\nKnown since %s\n%s\n\nNow\n%s", day(was.Since), inRows(was.Fingerprint), inRows(a.sum)), "&Back to the list", "&Forget the old one…", func(yes bool) {
		if c.try != a {
			return
		}
		if !yes {
			c.fail("")
			return
		}
		c.ask("Trust the new certificate of "+a.conn.Name+"?", "Do this only if you know why it changed, for example because you installed the machine again.",
			"&No, leave it", "&Yes, forget the old one", func(yes bool) {
				if c.try != a {
					return
				}
				if !yes {
					c.fail("")
					return
				}
				if err := c.store.Forget(a.conn.Address); err != nil {
					c.fail(err.Error())
					return
				}
				a.silent = false // what was known of it is forgotten, the sound included
				c.askTrust(a)    // as any machine that is seen for the first time
			})
	})
}

// inRows is a fingerprint in two rows of sixteen.
func inRows(f remote.Fingerprint) string {
	s := f.String()
	if at := len(s) / 2; at < len(s) && s[at] == ':' {
		return s[:at] + "\n" + s[at+1:]
	}
	return s
}

// signInWith gets the password: from the connection's command, or from the user.
func (c *Card) signInWith(a *attempt) {
	if a.conn.Command == "" {
		c.askPassword(a, "")
		return
	}
	c.wait("Asking “" + a.conn.Command + "” for the password…")
	c.work(a, func() func() {
		pw, err := secret.From(a.ctx, a.conn.Command)
		return func() {
			if err != nil {
				c.fail(fmt.Sprintf("“%s” gave no password: %v.", a.conn.Command, err))
				return
			}
			c.signIn(a, pw)
		}
	})
}

func (c *Card) askPassword(a *attempt, refused string) {
	c.set(map[string]any{"App.passwordTitle": "Password for " + a.conn.User + " on " + a.conn.Name, "App.passwordFor": "It goes to " + a.conn.Address + ".", "App.passwordError": refused})
	c.open("password") // its field was cleared as it was shut
}

// password is the user's answer.
func (c *Card) password(text ...string) {
	a := c.try
	c.shut()
	if a == nil {
		return
	}
	if text[0] == "" {
		c.askPassword(a, "Type the password.")
		return
	}
	c.signIn(a, text[0])
}

func (c *Card) signIn(a *attempt, pw string) {
	a.pw = pw
	c.wait("Signing in…")
	c.dial(a, c.signedIn)
}

// dial opens a session for a, with its own machine, certificate and password.
func (c *Card) dial(a *attempt, then func(a *attempt, err error)) {
	w, h, ok := c.screen.Size()
	if !ok {
		w, h = 1280, 800 // until the card has a size
	}
	l := remote.Login{Target: a.conn.Target(), Fingerprint: a.sum, Password: a.pw, Width: w, Height: h}
	a.ended = nil
	if a.player != nil { // of a sign-in that failed
		c.hush(a.player)
	}
	a.player, a.hears = c.newPlayer(a), false
	e := c.events(a)
	go func() {
		s, err := c.engine.Connect(a.ctx, l, e)
		if err == nil && !c.keep(s) {
			return
		}
		if !c.Post(func() {
			if c.try != a {
				if s != nil {
					c.drop(s)
				}
				return
			}
			if a.s = s; s != nil {
				a.hands = hands.New(s, func(err error) { c.Post(func() { c.pasteFailed(a, err) }) })
			}
			then(a, err)
		}) && s != nil {
			c.drop(s)
		}
	}()
}

// events are what a session of a's tells.
func (c *Card) events(a *attempt) remote.Events {
	on := func(do func()) {
		c.Post(func() {
			if c.try == a {
				do()
			}
		})
	}
	player := a.player // this session's: a later one has another
	return remote.Events{
		Frame:  func(img *image.RGBA, changed []image.Rectangle) { c.screen.Picture(a.whose, img, changed) },
		Cursor: func(k remote.Cursor) { on(func() { _ = c.host.SetPointerShape(shape(k)) }) },
		Clipboard: func(text string) {
			on(func() { c.copiedThere(a, text) })
		},
		Sound: func(f remote.Format, pcm []byte) {
			if pcm == nil {
				on(func() { c.agreed(a, player) })
				return
			}
			player.Play(f, pcm)
		},
		Ended: func(err error) {
			if err != nil {
				on(func() { c.over(a, err) })
			}
		},
	}
}

// signedIn is the answer to the first sign-in of an attempt.
func (c *Card) signedIn(a *attempt, err error) {
	if c.refused(a, err) {
		return
	}
	if err := c.store.Connected(a.conn.Address, c.now()); err != nil {
		logf("noting the connection: %v", err)
	}
	c.shut()
	c.showDesk()
	if !c.told {
		c.told = true
		c.tell("The keyboard is in %s. F6 brings it back.", a.conn.Name)
	}
	if a.ended != nil { // it was over at once
		c.over(a, a.ended)
	}
}

// refused deals with a sign-in that failed; false for one that did not.
func (c *Card) refused(a *attempt, err error) bool {
	var changed *remote.ChangedError
	switch {
	case err == nil:
		return false
	case errors.As(err, &changed):
		c.showForm()
		a.sum = changed.Got
		m, _, _ := c.store.Known(a.conn.Address)
		if m.Fingerprint == "" {
			m.Fingerprint = changed.Want
		}
		c.askChanged(a, m)
	case errors.Is(err, remote.ErrRefused) && a.conn.Command == "":
		c.showForm()
		c.askPassword(a, a.conn.Name+" did not accept the password.")
	case errors.Is(err, remote.ErrRefused):
		c.fail(fmt.Sprintf("%s did not accept the password that “%s” printed.", a.conn.Name, a.conn.Command))
	case errors.Is(err, remote.ErrUnreachable):
		c.fail(fmt.Sprintf("No answer from %s. Is %s switched on?", a.conn.Address, a.conn.Name))
	default:
		c.fail(sentence(err))
	}
	return true
}

// over is a session that ended by itself. A lost line is tried again; any other end is one.
func (c *Card) over(a *attempt, err error) {
	if a.s == nil { // told before the sign-in's own answer: signedIn looks at it
		a.ended = err
		return
	}
	if !errors.Is(err, remote.ErrLost) {
		name := a.conn.Name
		c.fail("")
		c.tell("The session on %s has ended.", name)
		return
	}
	c.letGo(a)
	a.tries = 1
	c.again(a)
}

// again tries once more, after a pause.
func (c *Card) again(a *attempt) {
	c.sync()
	c.screen.Set(func(s *screen.State) {
		s.Menu, s.Notice = nil, &screen.Notice{Title: "The line to " + a.conn.Name + " is lost",
			Text: fmt.Sprintf("Trying again, %d of %d. The programs there go on.", a.tries, len(waits)), Button: "&Stop trying"}
	})
	c.menu = false
	pause := time.NewTimer(waits[a.tries-1])
	c.work(a, func() func() {
		defer pause.Stop()
		select {
		case <-pause.C:
		case <-a.ctx.Done():
		}
		return func() {
			c.dial(a, func(a *attempt, err error) {
				switch {
				case errors.Is(err, remote.ErrUnreachable) && a.tries < len(waits):
					a.tries++
					c.again(a)
				case errors.Is(err, remote.ErrUnreachable):
					c.stopTrying()
				case !c.refused(a, err):
					a.tries = 0
					c.screen.Set(func(s *screen.State) { s.Notice = nil })
					c.sync()
					c.tell("The line to %s is back. Everything there is as you left it.", a.conn.Name)
					if a.ended != nil {
						c.over(a, a.ended)
					}
				}
			})
		}
	})
}

// stopTrying gives a lost line up.
func (c *Card) stopTrying() {
	if a := c.try; a != nil {
		c.fail(fmt.Sprintf("The line to %s was lost. Its programs go on.", a.conn.Name))
	}
}

// disconnect ends the session at the user's word.
func (c *Card) disconnect() {
	a := c.try
	if a == nil {
		return
	}
	was := a.up()
	c.fail("")
	if was {
		c.tell("Disconnected from %s. Its programs go on.", a.conn.Name)
	}
}

// sentence is err as the card says it.
func sentence(err error) string {
	s := err.Error()
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:] + "."
}
