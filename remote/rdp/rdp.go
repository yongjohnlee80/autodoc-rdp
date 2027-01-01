// Package rdp is [remote.Engine] for the Remote Desktop Protocol, on github.com/casvisor/gordp: Windows, and
// xrdp on Linux.
//
// It uses TLS and, where the server offers it, NLA. The older security of RDP and the older versions of TLS
// stay off: a server that has nothing better is unreachable.
//
// What gordp can't do is not here either: sound, H.264, and any keyboard layout but the US one. So a chord is
// sent as the key that a US keyboard has its letter on, and text as text.
package rdp

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"

	"github.com/casvisor/gordp"

	"github.com/yongjohnlee80/autodoc-rdp/remote"
)

// Engine is the engine; its zero value is ready.
type Engine struct{}

var _ remote.Engine = Engine{}

// noFingerprint is a pin that no certificate has. gordp compares it after the TLS handshake and before it says
// who signs in, so that a connection with it ends there.
const noFingerprint = "00"

// Fingerprint implements [remote.Engine].
func (Engine) Fingerprint(ctx context.Context, t remote.Target) (remote.Fingerprint, error) {
	addr, err := remote.Address(t.Addr)
	if err != nil {
		return "", err
	}
	d := newDialer(ctx)
	// no user, no password: should the order in gordp ever change, there is nothing to send
	c := gordp.NewClient(addr, "", "", "", gordp.WithDialer(d.Dial), gordp.WithTimeout(signInWait), gordp.WithServerCertFingerprint(noFingerprint))
	defer c.Close()
	defer d.keep()
	err = connect(c)
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if got := c.ServerCertFingerprint(); got != "" {
		return remote.ParseFingerprint(got)
	}
	return "", fmt.Errorf("%w from %s: %w", remote.ErrUnreachable, addr, orNone(err))
}

// Connect implements [remote.Engine].
func (Engine) Connect(ctx context.Context, l remote.Login, e remote.Events) (remote.Session, error) {
	want, err := remote.ParseFingerprint(string(l.Fingerprint))
	if err != nil {
		// NOTE: gordp signs in to any server when it has no pin
		return nil, remote.ErrNoFingerprint
	}
	addr, err := remote.Address(l.Addr)
	if err != nil {
		return nil, err
	}
	domain, user, ok := strings.Cut(l.User, `\`)
	if !ok {
		domain, user = "", l.User
	}
	w, h := desktop(l.Width, l.Height)
	d := newDialer(ctx)
	c := gordp.NewClient(addr, domain, user, l.Password, gordp.WithDialer(d.Dial), gordp.WithTimeout(signInWait),
		gordp.WithServerCertFingerprint(string(want)), gordp.WithDesktopSize(w, h))
	s := newSession(c, e)
	err = connect(c)
	ln, held := d.keep()
	if err != nil {
		_ = c.Close()
		switch got := remote.Fingerprint(c.ServerCertFingerprint()); {
		case ctx.Err() != nil:
			return nil, ctx.Err()
		case got == "":
			return nil, fmt.Errorf("%w from %s: %w", remote.ErrUnreachable, addr, err)
		case got != want:
			return nil, &remote.ChangedError{Want: want, Got: got}
		}
		if late := net.Error(nil); ln != nil && errors.As(ln.failure(), &late) && late.Timeout() {
			return nil, fmt.Errorf("%w from %s any more: %w", remote.ErrUnreachable, addr, err)
		}
		// NOTE: a server that refuses a password may say so or just hang up, and gordp tells neither from
		// another failure of these steps but in words. So a line that is cut here reads as a refusal too
		return nil, fmt.Errorf("%w by %s: %w", remote.ErrRefused, addr, err)
	}
	if !held {
		_ = c.Close()
		return nil, ctx.Err()
	}
	s.start(ln)
	return s, nil
}

// connect is c.Connect; a panic of its decoders is an error.
//
// NOTE: gordp decodes what it receives in a goroutine of its own once it is connected (its startReader), where
// nothing of ours can catch a panic: only the framing is read there, which FuzzReceive tries.
func connect(c *gordp.Client) (err error) {
	defer caught(&err)
	return c.Connect()
}

// errBroken is a panic in gordp: the server sent what it can't read.
var errBroken = errors.New("unreadable data from the server")

func caught(err *error) {
	switch v := recover().(type) {
	case nil:
	case error:
		*err = fmt.Errorf("%w: %w", errBroken, v)
	default:
		*err = fmt.Errorf("%w: %v", errBroken, v)
	}
}

func orNone(err error) error {
	if err == nil {
		return errors.New("it showed no certificate")
	}
	return err
}

// The sizes that a desktop can have: RDP's own for one that is changed while it is open ([MS-RDPEDISP]).
const minSide, maxSide = 200, 8192

// desktop is the size nearest to w by h that a desktop can have; its width is even.
func desktop(w, h int) (uint16, uint16) {
	side := func(n int) uint16 { return uint16(min(max(n, minSide), maxSide)) }
	return side(w) &^ 1, side(h)
}
