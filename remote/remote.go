// Package remote is a client for the desktop of another machine. It says what such a client does; an
// [Engine] does it, for one protocol (package rdp).
//
// It knows nothing of the program that shows the desktop. A program connects in two steps, so that no
// password is sent to a machine the user has not agreed to:
//
//	sum, err := engine.Fingerprint(ctx, target) // as far as the server's certificate, and no further
//	// the program compares sum with the one it knows, and asks the user about a new or a changed one
//	session, err := engine.Connect(ctx, remote.Login{Target: target, Fingerprint: sum, Password: pw, …}, events)
package remote

import (
	"context"
	"errors"
	"fmt"
	"image"
	"net"
	"strconv"
	"strings"
)

// Target is a machine and the user to sign in as. It never holds a password.
type Target struct {
	Addr string // as [Address] writes it
	User string // "ana", or "OFFICE\ana" with a Windows domain
}

// Login is what [Engine.Connect] needs.
type Login struct {
	Target
	// Fingerprint is the certificate of the one server that may get the password. Connect refuses an
	// empty one: a server that nobody has agreed to is never signed in to.
	Fingerprint   Fingerprint
	Password      string
	Width, Height int // the desktop's size, in pixels
}

// Engine speaks one protocol.
type Engine interface {
	// Fingerprint connects as far as the server's certificate and hangs up. It sends neither the user's
	// name nor a password.
	Fingerprint(ctx context.Context, t Target) (Fingerprint, error)
	// Connect signs in. Once it has answered a Session, e.Ended is called exactly once, when that is over;
	// when it answers an error, none of e is called. ctx bounds the signing in, not the session.
	//
	// Its errors are [ErrUnreachable], a [*ChangedError], [ErrRefused], or ctx's own.
	Connect(ctx context.Context, l Login, e Events) (Session, error)
}

// Session is an open connection. Its methods are safe on any goroutine, and after the end: they then
// answer an error and do nothing. On a dead line one may wait a few seconds before it says so.
type Session interface {
	// Key presses or releases a key by its PC/XT scancode, as a US keyboard has it.
	Key(k Key, down bool) error
	// Text types s, whatever the keyboard there. A line break is Enter and a tab is Tab.
	//
	// NOTE: a server may ignore text that no key of its keyboard types. xrdp 0.10.1 does, for Korean.
	Text(s string) error
	// Pointer moves the pointer, and presses, releases or turns what p says.
	Pointer(p Pointer) error
	// Release releases every key and button that is still down. A program calls it as it loses the
	// keyboard: a Ctrl left down there would turn the next letters into commands.
	Release() error
	// Resize asks for a desktop of w by h pixels. The server may choose another size, or stay as it is;
	// Events.Frame says what it did.
	Resize(w, h int) error
	// SetClipboard offers text to the clipboard there, and waits until the server has taken the offer, or
	// ctx ends. It refuses more than [MaxClipboard] bytes.
	SetClipboard(ctx context.Context, text string) error
	// Close hangs up. What runs there goes on. Events.Ended is called with nil, unless the session was over.
	Close() error
}

// Events are what a session tells. All are called on one goroutine of the session's, one at a time; a nil
// one is skipped. They may call the session's methods, except SetClipboard, which would wait for itself.
type Events struct {
	// Frame is a picture that changed in the rectangles changed. Both are the session's again once Frame
	// returns. Another img than the last is a new desktop, changed as a whole, also when it has the same size. No
	// pixel is see-through.
	Frame func(img *image.RGBA, changed []image.Rectangle)
	// Cursor is the pointer's new shape. The picture does not hold the pointer.
	Cursor func(c Cursor)
	// Clipboard is text that was copied there, at most [MaxClipboard] bytes; more is dropped.
	//
	// NOTE: the server decides when this comes. A program asks itself whether its user is looking before it
	// puts the text on their clipboard.
	Clipboard func(text string)
	// Sound is what is played there, in its order: samples of 16 bits, little-endian, which are the program's to
	// keep. The first call has no pcm: the two have agreed on f, and sound can come. It may come again with another
	// f. Without Sound no sound is asked for.
	//
	// NOTE: a server may send more than can be played in the time. What is late is the program's to drop.
	Sound func(f Format, pcm []byte)
	// Ended is the last: nil after Close, else [ErrLost] or [ErrEnded].
	Ended func(err error)
}

// Key is a key by its scancode; Extended is the prefix E0, which the arrows and the right-hand Ctrl have.
type Key struct {
	Code     byte
	Extended bool
}

// Button is a mouse button; the zero Button is none.
type Button int

// The buttons.
const (
	NoButton Button = iota
	Left
	Middle
	Right
)

// WheelStep is one step of a wheel.
const WheelStep = 120

// Pointer is the pointer at X, Y of the picture, with one of: nothing more, a Button that goes Down or up,
// or a Wheel that turned, in parts of [WheelStep], positive away from the user.
type Pointer struct {
	X, Y   int
	Button Button
	Down   bool
	Wheel  int
}

// Cursor is a shape for the pointer: the system's own (the zero Cursor), none, or an image.
type Cursor struct {
	Hidden bool
	Image  *image.NRGBA // nil for the system's own
	Hot    image.Point  // the point of Image that points
}

// Format is how sound is sampled; each sample has 16 bits.
type Format struct {
	Rate     int // samples in a second, for each channel
	Channels int
}

// Frame is the bytes of one sample of every channel.
func (f Format) Frame() int { return 2 * f.Channels }

// MaxClipboard is the most text that a session sends or takes, in bytes.
const MaxClipboard = 4 << 20

// The errors. A session or an engine wraps them with the cause.
var (
	// ErrUnreachable is that nothing answered as a server of this protocol does, or not in time.
	ErrUnreachable = errors.New("no answer")
	// ErrRefused is that the right machine did not let the user in: a wrong password, most often.
	ErrRefused = errors.New("sign-in refused")
	// ErrLost is that the line broke. What ran there goes on, and connecting again finds it.
	ErrLost = errors.New("the connection is lost")
	// ErrEnded is that the server ended the session, because the user logged out there for one, or that it
	// sent what can't be read.
	ErrEnded = errors.New("the session has ended")
	// ErrNoFingerprint is a Login without one.
	ErrNoFingerprint = errors.New("no fingerprint: the server was not agreed to")
	// ErrTooLong is more text than MaxClipboard.
	ErrTooLong = errors.New("more text than the clipboard takes")
)

// ChangedError is that the server has another certificate than the one agreed to. No name or password was
// sent to it.
type ChangedError struct{ Want, Got Fingerprint }

func (e *ChangedError) Error() string {
	return fmt.Sprintf("the server's certificate is %s, not %s", e.Got, e.Want)
}

// Fingerprint is the SHA-256 of a server's certificate, as 64 lower-case hex digits. It is compared with
// ==, and is one string for one certificate.
type Fingerprint string

// ParseFingerprint reads a fingerprint as a person or a program writes it: with colons or spaces, in
// either case.
func ParseFingerprint(s string) (Fingerprint, error) {
	s = strings.ToLower(strings.NewReplacer(":", "", " ", "", "\t", "").Replace(strings.TrimSpace(s)))
	if len(s) != 64 || strings.Trim(s, "0123456789abcdef") != "" {
		return "", errors.New("a fingerprint is 64 hex digits")
	}
	return Fingerprint(s), nil
}

// String is the fingerprint as it is shown, and as openssl prints it: "7C:1E:88:…".
func (f Fingerprint) String() string {
	var b strings.Builder
	for i := 0; i+2 <= len(f); i += 2 {
		if i > 0 {
			b.WriteByte(':')
		}
		b.WriteString(strings.ToUpper(string(f[i : i+2])))
	}
	return b.String()
}

// DefaultPort is RDP's.
const DefaultPort = "3389"

// Address is the one form of a machine's address, "host:port" with a lower-case host, so that what is known
// of a machine is found again however its address was typed. Without a port it is [DefaultPort]'s.
func Address(s string) (string, error) {
	s = strings.TrimSpace(s)
	host, port := s, DefaultPort
	// a bare IPv6 address has colons and no port: net.SplitHostPort refuses it
	if net.ParseIP(strings.Trim(s, "[]")) == nil {
		if h, p, err := net.SplitHostPort(s); err == nil {
			host, port = h, p
		} else if strings.Contains(s, ":") {
			return "", fmt.Errorf("%q is no address", s)
		}
	}
	host = strings.ToLower(strings.TrimSuffix(strings.Trim(host, "[]"), "."))
	if host == "" || strings.ContainsAny(host, " /\\@\t\r\n") {
		return "", fmt.Errorf("%q is no address", s)
	}
	if n, err := strconv.ParseUint(port, 10, 16); err != nil || n == 0 {
		return "", fmt.Errorf("%q is no port", port)
	} else {
		port = strconv.FormatUint(n, 10)
	}
	if ip := net.ParseIP(host); ip != nil {
		host = ip.String()
	}
	return net.JoinHostPort(host, port), nil
}
