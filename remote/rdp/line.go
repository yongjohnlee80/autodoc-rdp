package rdp

import (
	"context"
	"errors"
	"net"
	"sync"
	"syscall"
	"time"
)

// A LINE — the network connection under a session. gordp reports a broken line, a server that said goodbye and a
// message it can't read alike, as an error in words. The line tells them apart by what it saw itself.
//
// Reading decides. A server that ends the session says so and closes, and what is written to it at that moment
// fails, before or after its goodbye was read. So a failed write ends nothing: the goodbye, or the break, is read
// next. To take it for a lost line would sign a user in again who has just logged out.

const (
	// signInWait bounds the whole of a sign-in, from the dial on.
	signInWait = 20 * time.Second
	// writeWait bounds one write. Input is written on its caller's goroutine, which a line that takes
	// nothing any more would otherwise hold for as long as the system keeps trying: many minutes.
	writeWait = 5 * time.Second
	// silentWait is how long a line may be silent, with something sent and not acknowledged (giveUp), or with
	// nothing sent at all (keepAlive).
	silentWait = 25 * time.Second
)

// keepAlive has the system notice a line that broke without a word while nobody types, in silentWait.
var keepAlive = net.KeepAliveConfig{Enable: true, Idle: 10 * time.Second, Interval: 5 * time.Second, Count: 3}

type line struct {
	net.Conn
	mu     sync.Mutex
	broken error     // the first failure to read
	unsent error     // the first failure to write
	until  time.Time // the sign-in's end, which no deadline goes past; zero once the session has the line
}

// within is t, or the sign-in's end when that is earlier. No deadline at all, the zero t, stays that.
func (l *line) within(t time.Time) time.Time {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !t.IsZero() && !l.until.IsZero() && l.until.Before(t) {
		return l.until
	}
	return t
}

// SetDeadline is the connection's, within the sign-in: gordp begins its time anew after the dial.
func (l *line) SetDeadline(t time.Time) error { return l.Conn.SetDeadline(l.within(t)) }

// note keeps err as the first failure of its kind.
func (l *line) note(first *error, err error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if *first == nil {
		*first = err
	}
}

// failure is why nothing more can be read, nil as long as that did not fail.
func (l *line) failure() error { l.mu.Lock(); defer l.mu.Unlock(); return l.broken }

// fromWriting is whether err is the line's failure to write, and so says nothing of how the session ended.
func (l *line) fromWriting(err error) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.unsent != nil && errors.Is(err, l.unsent)
}

func (l *line) Read(b []byte) (int, error) {
	n, err := l.Conn.Read(b)
	if err != nil {
		l.note(&l.broken, err)
	}
	return n, err
}

func (l *line) Write(b []byte) (int, error) {
	if err := l.SetWriteDeadline(l.within(time.Now().Add(writeWait))); err != nil {
		l.note(&l.unsent, err)
		return 0, err
	}
	n, err := l.Conn.Write(b)
	if err != nil {
		l.note(&l.unsent, err)
		if late := net.Error(nil); errors.As(err, &late) && late.Timeout() {
			// the other end takes nothing any more, and may say nothing either: the reader hears of it now. What
			// TLS wrote in part can't be made good
			l.note(&l.broken, err)
			_ = l.Conn.Close()
		}
	}
	return n, err
}

// dialer dials the lines of one sign-in, which end when ctx does, for as long as it is bound to it.
type dialer struct {
	ctx  context.Context
	dial *net.Dialer

	mu    sync.Mutex
	last  *line
	loose func() bool // takes last from ctx
}

func newDialer(ctx context.Context) *dialer {
	return &dialer{ctx: ctx, dial: &net.Dialer{Deadline: time.Now().Add(signInWait), KeepAliveConfig: keepAlive,
		Control: func(_, _ string, c syscall.RawConn) (err error) {
			if failed := c.Control(func(fd uintptr) { err = giveUp(fd) }); failed != nil {
				return failed
			}
			return err
		}}}
}

func (d *dialer) Dial(network, addr string) (net.Conn, error) {
	c, err := d.dial.DialContext(d.ctx, network, addr)
	if err != nil {
		return nil, err
	}
	l := &line{Conn: c, until: d.dial.Deadline}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.last = l
	d.loose = context.AfterFunc(d.ctx, func() { _ = c.Close() }) // gordp has no context: closing is how it hears
	return l, nil
}

// keep takes the line out of ctx's hands, for the session: false when ctx has ended it already.
func (d *dialer) keep() (*line, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.last == nil {
		return nil, false
	}
	held := d.loose()
	d.last.mu.Lock()
	defer d.last.mu.Unlock()
	d.last.until = time.Time{}
	return d.last, held
}

// ignoreClosed is err, but for one that says the line was closed already.
func ignoreClosed(err error) error {
	if errors.Is(err, net.ErrClosed) {
		return nil
	}
	return err
}
