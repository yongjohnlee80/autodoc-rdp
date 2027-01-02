//go:build linux

package card

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/yongjohnlee80/autodoc/plugin"

	"github.com/yongjohnlee80/autodoc-rdp/internal/screen"
	"github.com/yongjohnlee80/autodoc-rdp/remote"
)

// speaker is a player that only notes what it is given.
type speaker struct {
	a      *autodoc
	failed func(error)
	got    string
	muted  bool
}

func (p *speaker) Play(_ remote.Format, pcm []byte) {
	p.a.mu.Lock()
	defer p.a.mu.Unlock()
	if !p.muted {
		p.got += string(pcm)
	}
}
func (p *speaker) Mute(on bool) { p.a.mu.Lock(); defer p.a.mu.Unlock(); p.muted = on }
func (p *speaker) Close()       { p.a.mu.Lock(); defer p.a.mu.Unlock(); p.got += "|" }

func (a *autodoc) plays(failed func(error)) player {
	a.mu.Lock()
	defer a.mu.Unlock()
	p := &speaker{a: a, failed: failed}
	a.players = append(a.players, p)
	return p
}

// heard waits until the n-th player, from 1 on, has played just want; a | is its end.
func (a *autodoc) heard(n int, want string) {
	a.t.Helper()
	a.until(fmt.Sprintf("player %d plays %q", n, want), func() bool {
		a.mu.Lock()
		defer a.mu.Unlock()
		return len(a.players) >= n && a.players[n-1].got == want
	})
}

var cd = remote.Format{Rate: 44100, Channels: 2}

// line waits until the line says so of the sound; "" for nothing.
func (a *autodoc) line(want string) {
	a.t.Helper()
	a.until(fmt.Sprintf("the line says %q", want), func() bool {
		said := "?"
		a.card.screen.Set(func(s *screen.State) { said = s.Sound })
		return said == want
	})
}

// onSound is where the line's button for the sound is.
func (a *autodoc) onSound() (x, y float32) {
	a.t.Helper()
	for x := float32(0); x < 800; x += 4 {
		if a.card.screen.Where(plugin.SurfacePointer{X: x, Y: 12}).Kind == screen.Sound {
			return x + 4, 12
		}
	}
	a.t.Fatal("the line has no button for the sound")
	return 0, 0
}

// TestTheSoundIsHeardAndTurnedOff: the button is there once sound can come. A click, the menu and the command each
// turn it; a hidden card goes on playing, and there the command says what it did.
func TestTheSoundIsHeardAndTurnedOff(t *testing.T) {
	a, s := connected(t)
	a.line("")
	a.click(20, 12)
	a.desk("o") // the menu has no such entry
	a.desk("Esc")
	a.send(plugin.MethodCommand, plugin.CommandParams("sound"))
	a.hears("toast:No sound comes from workshop.")

	s.e.Sound(cd, nil)
	a.line("Sound: on")
	s.e.Sound(cd, []byte("one "))
	a.heard(1, "one ")

	a.click(a.onSound())
	a.line("Sound: off")
	s.e.Sound(cd, []byte("two "))
	a.click(20, 12)
	a.desk("o") // Sound on, by its letter
	a.line("Sound: on")
	s.e.Sound(cd, []byte("three "))
	a.heard(1, "one three ")
	if strings.Contains(s.all(), "+18") {
		t.Error("the menu's key went over there")
	}

	a.send(plugin.MethodHide, plugin.EmptyParams())
	s.e.Sound(cd, []byte("four "))
	a.heard(1, "one three four ")
	a.send(plugin.MethodCommand, plugin.CommandParams("sound"))
	a.hears("toast:The sound of workshop is off.")
	s.e.Sound(cd, []byte("five "))
	a.send(plugin.MethodCommand, plugin.CommandParams("sound"))
	a.hears("toast:The sound of workshop is on.")

	a.send(plugin.MethodCommand, plugin.CommandParams("disconnect"))
	a.heard(1, "one three four |")
	a.line("")
}

// TestTheSoundIsAsItWasLeft: for that machine, also after a lost line. Each session's player ends with it.
func TestTheSoundIsAsItWasLeft(t *testing.T) {
	quick(t)
	a, s := connected(t)
	s.e.Sound(cd, nil)
	a.line("Sound: on")
	a.click(a.onSound())
	a.line("Sound: off")
	a.until("it is noted", func() bool { m, _, _ := a.store.Known("192.0.2.20"); return m.Silent })

	s.e.Ended(remote.ErrLost)
	a.heard(1, "|")
	s = a.session(2)
	s.e.Sound(cd, nil)
	a.line("Sound: off")
	s.e.Sound(cd, []byte("unheard"))
	a.send(plugin.MethodCommand, plugin.CommandParams("disconnect"))
	a.heard(2, "|")

	a.keys("c")
	a.sees("Password for ana on workshop")
	a.keys("right", "Enter")
	s = a.session(3)
	s.e.Sound(cd, nil)
	a.line("Sound: off")
	a.click(a.onSound())
	a.line("Sound: on")
	s.e.Sound(cd, []byte("heard"))
	a.heard(3, "heard")
	a.until("it is noted", func() bool { m, _, _ := a.store.Known("192.0.2.20"); return !m.Silent && m.Fingerprint == sumA })
}

// TestNothingHerePlays: the card says so once, and has no button that would do nothing.
func TestNothingHerePlays(t *testing.T) {
	a, s := connected(t)
	s.e.Sound(cd, nil)
	a.line("Sound: on")
	a.mu.Lock()
	failed := a.players[0].failed
	a.mu.Unlock()
	failed(errors.New("no program for it"))
	a.hears("toast:The sound of workshop can’t be played: no program for it.")
	a.line("")
}
