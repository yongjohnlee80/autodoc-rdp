//go:build linux

package card

import (
	"github.com/yongjohnlee80/autodoc-rdp/internal/screen"
	"github.com/yongjohnlee80/autodoc-rdp/remote"
)

// THE SOUND of the machine there, which goes on while the card is hidden, as the connection does. Each session has a
// player of its own, which ends with it.

// player plays a session's sound: *sound.Player.
type player interface {
	Play(f remote.Format, pcm []byte)
	Mute(on bool)
	Close()
}

// newPlayer is a player for a's next session.
func (c *Card) newPlayer(a *attempt) player {
	var p player
	p = c.plays(func(err error) {
		c.Post(func() {
			if c.try == a && a.player == p {
				a.hears = false
				c.showSound()
				c.tell("The sound of %s can’t be played: %v.", a.conn.Name, err)
			}
		})
	})
	p.Mute(a.silent)
	return p
}

// agreed is that the sound of a's session, which p plays, can come.
func (c *Card) agreed(a *attempt, p player) {
	if a.player == p {
		a.hears = true
		c.showSound()
	}
}

// showSound has the line say whether the sound is on; nothing, while there is none.
func (c *Card) showSound() {
	said := ""
	if a := c.try; a != nil && a.hears {
		if said = "Sound: on"; a.silent {
			said = "Sound: off"
		}
	}
	c.screen.Set(func(s *screen.State) { s.Sound = said })
}

// turnSound turns the sound off, or on again, for this machine from now on.
func (c *Card) turnSound() {
	a := c.try
	switch {
	case a == nil || a.hands == nil:
		return
	case !a.hears:
		c.tell("No sound comes from %s.", a.conn.Name)
		return
	}
	a.silent = !a.silent
	a.player.Mute(a.silent)
	c.showSound()
	if err := c.store.SetSilent(a.conn.Address, a.silent); err != nil {
		logf("noting the sound: %v", err)
	}
	if c.hidden { // the line isn't in view
		how := "on"
		if a.silent {
			how = "off"
		}
		c.tell("The sound of %s is %s.", a.conn.Name, how)
	}
}

// hush ends p, off the loop.
func (c *Card) hush(p player) { c.quiets.Go(p.Close) }
