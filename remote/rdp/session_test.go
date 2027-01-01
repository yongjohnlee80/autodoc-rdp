package rdp

import (
	"errors"
	"image"
	"net"
	"os"
	"testing"
	"time"

	"github.com/casvisor/gordp"

	"github.com/yongjohnlee80/autodoc-rdp/remote"
)

// A desktop of a new size is told as a whole, though the server has painted one tile of it, and the rest is black.
func TestANewDesktopIsNotSeeThrough(t *testing.T) {
	c := gordp.NewClient("", "", "", "", gordp.WithDesktopSize(300, 200))
	if _, err := c.PumpUpdates(0); err != nil { // makes the picture, all of it transparent
		t.Fatal(err)
	}
	var told []image.Rectangle
	clear := 0
	s := newSession(c, remote.Events{Frame: func(img *image.RGBA, changed []image.Rectangle) {
		told = append(told, changed...)
		for i := 3; i < len(img.Pix); i += 4 {
			if img.Pix[i] != 0xff {
				clear++
			}
		}
	}})
	tile := image.Rect(64, 64, 128, 128)
	s.changed = []image.Rectangle{tile}
	s.deliver()
	if len(told) != 1 || told[0] != image.Rect(0, 0, 300, 200) || clear > 0 {
		t.Errorf("told of %v, with %d pixels see-through", told, clear)
	}
	told, s.changed = nil, []image.Rectangle{tile}
	if s.deliver(); len(told) != 1 || told[0] != tile {
		t.Errorf("after that, told of %v", told)
	}
}

// gordp gives the sign-in its whole time again once the dial is done. The line holds it to what is left.
func TestNoDeadlineGoesPastTheSignIn(t *testing.T) {
	here, there := net.Pipe()
	defer there.Close()
	l := &line{Conn: here, until: time.Now().Add(50 * time.Millisecond)}
	defer l.Close()
	if err := l.SetDeadline(time.Now().Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	from := time.Now()
	if _, err := l.Read(make([]byte, 1)); !errors.Is(err, os.ErrDeadlineExceeded) || time.Since(from) > 10*time.Second {
		t.Errorf("after %v: %v", time.Since(from), err)
	}
	if !errors.Is(l.failure(), os.ErrDeadlineExceeded) {
		t.Errorf("the line says %v", l.failure())
	}
}
