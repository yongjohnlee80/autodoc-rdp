//go:build linux

package card

import (
	"context"
	"fmt"
	"image"
	"image/color"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yongjohnlee80/autodoc/core/manifests"
	"github.com/yongjohnlee80/autodoc/plugin"
	"github.com/yongjohnlee80/golib/parse/qml"
	tuidecl "github.com/yongjohnlee80/golib/tui/decl"
	"github.com/yongjohnlee80/golib/tui/decl/decltest"
	"github.com/yongjohnlee80/golib/tui/decl/themes"

	"github.com/yongjohnlee80/autodoc-rdp/internal/store"
	"github.com/yongjohnlee80/autodoc-rdp/remote"
)

// far is an engine whose machines are the test's. What it is given is noted.
type far struct {
	mu       sync.Mutex
	sum      remote.Fingerprint
	password string        // the one that is accepted
	gone     bool          // nothing answers
	hold     chan struct{} // Connect waits for it
	logins   []remote.Login
	sessions []*session
}

func (f *far) with(do func()) { f.mu.Lock(); defer f.mu.Unlock(); do() }

func (f *far) Fingerprint(ctx context.Context, t remote.Target) (remote.Fingerprint, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.gone {
		return "", fmt.Errorf("%w from %s", remote.ErrUnreachable, t.Addr)
	}
	return f.sum, ctx.Err()
}

func (f *far) Connect(ctx context.Context, l remote.Login, e remote.Events) (remote.Session, error) {
	f.mu.Lock()
	hold := f.hold
	f.mu.Unlock()
	if hold != nil {
		<-hold
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.logins = append(f.logins, l)
	switch {
	case f.gone:
		return nil, remote.ErrUnreachable
	case l.Fingerprint != f.sum:
		return nil, &remote.ChangedError{Want: l.Fingerprint, Got: f.sum}
	case l.Password != f.password:
		return nil, remote.ErrRefused
	}
	s := &session{e: e}
	f.sessions = append(f.sessions, s)
	return s, nil
}

type session struct {
	e   remote.Events
	mu  sync.Mutex
	got []string
}

func (s *session) note(format string, a ...any) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.got = append(s.got, fmt.Sprintf(format, a...))
	return nil
}
func (s *session) all() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return strings.Join(s.got, " ")
}
func (s *session) Key(k remote.Key, down bool) error {
	return s.note("%s%02x", map[bool]string{true: "+", false: "-"}[down], k.Code)
}
func (s *session) Text(t string) error { return s.note("text:%s", t) }
func (s *session) Pointer(p remote.Pointer) error {
	return s.note("@%d,%d/%d%v/%d", p.X, p.Y, p.Button, p.Down, p.Wheel)
}
func (s *session) Release() error                                    { return s.note("release") }
func (s *session) Resize(w, h int) error                             { return s.note("size:%dx%d", w, h) }
func (s *session) SetClipboard(_ context.Context, text string) error { return s.note("clip:%s", text) }
func (s *session) Close() error                                      { return s.note("close") }

// picture has the session tell of a picture of one colour.
func (s *session) picture(w, h int, c color.RGBA) {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for i := 0; i < len(img.Pix); i += 4 {
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = c.R, c.G, c.B, 255
	}
	s.e.Frame(img, []image.Rectangle{img.Rect})
}

// autodoc is AutoDoc's side: the form's frames come over the protocol, and what else the card says is noted.
type autodoc struct {
	t     *testing.T
	card  *Card
	far   *far
	store *store.Store
	dir   string
	link  *plugin.Link
	win   *window

	mu      sync.Mutex
	frame   string
	said    []string
	pixel   bool
	players []*speaker
}

func (a *autodoc) note(s string) error {
	a.mu.Lock()
	a.said = append(a.said, s)
	a.mu.Unlock()
	return nil
}
func (a *autodoc) Title(t string) error           { return a.note("title:" + t) }
func (a *autodoc) Close() error                   { return a.note("hide") }
func (a *autodoc) Notify(n plugin.Notice) error   { return a.note("toast:" + n.Message) }
func (a *autodoc) SetPointerShape(s string) error { return a.note("shape:" + s) }
func (a *autodoc) WriteClipboard(s string) error  { return a.note("clip:" + s) }
func (a *autodoc) SurfaceShown(on bool) error {
	a.mu.Lock()
	a.pixel = on
	a.mu.Unlock()
	return a.note(fmt.Sprintf("pixels:%v", on))
}

const sumA, sumB = remote.Fingerprint("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"),
	remote.Fingerprint("bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb")

var workshop = store.Connection{Name: "workshop", Address: "192.0.2.20", User: "ana"}

// opened is the card in an AutoDoc of 100 by 30 cells, with conns in its list.
func opened(t *testing.T, conns ...store.Connection) *autodoc {
	t.Helper()
	dir := t.TempDir()
	a := &autodoc{t: t, far: &far{sum: sumA, password: "right"}, dir: dir, store: store.New(filepath.Join(dir, "config"), filepath.Join(dir, "state"))}
	if err := a.store.SetConnections(conns); err != nil {
		t.Fatal(err)
	}
	a.card = New(a.far, a.store)
	a.card.host = a
	a.card.plays = a.plays // never this machine's
	toPlugin, fromHost, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	fromPlugin, toHost, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	served := make(chan error, 1)
	go func() { served <- plugin.ServeConn(ctx, plugin.FileConn(toPlugin, toHost), a.card) }()
	a.link, err = plugin.NewLink(ctx, plugin.FileConn(fromPlugin, fromHost), func(method string, params []any) {
		if method != plugin.MethodFrame {
			return
		}
		rows, _, err := plugin.ReadFrame(params)
		if err != nil {
			t.Error(err)
			return
		}
		var b strings.Builder
		for _, r := range rows {
			for _, run := range r {
				b.WriteString(run.Text)
			}
			b.WriteString("\n")
		}
		a.mu.Lock()
		a.frame = strings.TrimRight(b.String(), " \n")
		a.mu.Unlock()
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = a.link.Notify(context.Background(), plugin.MethodClose, plugin.EmptyParams())
		select {
		case err := <-served:
			if err != nil {
				t.Errorf("served: %v", err)
			}
		case <-time.After(10 * time.Second):
			t.Error("the card did not close")
		}
		cancel()
		_ = a.link.Close()
	})
	a.send(plugin.MethodOpen, plugin.OpenParams(plugin.Open{Protocol: 13, Width: 100, Height: 30, Theme: plugin.Theme{Name: "dark"}}))
	a.sees("New…")
	a.win = newWindow()
	a.card.surface(a.win, plugin.SurfaceInfo{Gen: 1, W: 800, H: 626, Scale: 1})
	a.send(plugin.MethodFocus, plugin.FocusParams(true))
	return a
}

func (a *autodoc) send(method string, params []any) {
	a.t.Helper()
	if err := a.link.Notify(context.Background(), method, params); err != nil {
		a.t.Fatal(err)
	}
}

// keys types into the form: a name of a key, or characters.
func (a *autodoc) keys(ks ...string) {
	a.t.Helper()
	for _, k := range ks {
		if _, named := plugin.KeyCode(k); named {
			a.send(plugin.MethodKey, plugin.KeyParams(plugin.Key{Key: k}))
			continue
		}
		for _, r := range k {
			a.send(plugin.MethodKey, plugin.KeyParams(plugin.Key{Key: string(r), Text: string(r)}))
		}
	}
}

// desk presses keys at the picture, and lets them go.
func (a *autodoc) desk(ks ...string) {
	a.t.Helper()
	for _, k := range ks {
		for _, kind := range []string{"press", "release"} {
			a.send(plugin.MethodKey, plugin.KeyParams(plugin.Key{Key: k, Kind: kind}))
		}
	}
}

func (a *autodoc) click(x, y float32) {
	a.t.Helper()
	for _, kind := range []string{"press", "release"} {
		a.send(plugin.MethodSurfacePointer, plugin.SurfacePointerParams(plugin.SurfacePointer{Kind: kind, Button: "left", X: x, Y: y, Count: 1}))
	}
}

func (a *autodoc) until(what string, cond func() bool) {
	a.t.Helper()
	for deadline := time.Now().Add(10 * time.Second); !cond(); time.Sleep(2 * time.Millisecond) {
		if time.Now().After(deadline) {
			a.mu.Lock()
			defer a.mu.Unlock()
			a.t.Fatalf("never: %s\nsaid: %q\n%s", what, a.said, a.frame)
		}
	}
}

func (a *autodoc) screen() string { a.mu.Lock(); defer a.mu.Unlock(); return a.frame }

func (a *autodoc) sees(texts ...string) {
	a.t.Helper()
	for _, text := range texts {
		a.until("the form shows "+text, func() bool { return strings.Contains(a.screen(), text) })
	}
}

// gone waits until the form shows text no more: a question that was answered, before the next one.
func (a *autodoc) gone(text string) {
	a.t.Helper()
	a.until("the form shows no "+text, func() bool { return !strings.Contains(a.screen(), text) })
}

func (a *autodoc) hears(line string) {
	a.t.Helper()
	a.until("the card says "+line, func() bool {
		a.mu.Lock()
		defer a.mu.Unlock()
		return slices.ContainsFunc(a.said, func(s string) bool { return strings.HasPrefix(s, line) })
	})
}

func (a *autodoc) pixels(on bool) {
	a.t.Helper()
	a.until(fmt.Sprintf("pixels shown: %v", on), func() bool { a.mu.Lock(); defer a.mu.Unlock(); return a.pixel == on })
}

// session is the n-th that was opened, from 1 on.
func (a *autodoc) session(n int) (s *session) {
	a.t.Helper()
	a.until(fmt.Sprintf("session %d", n), func() bool {
		a.far.with(func() {
			if len(a.far.sessions) >= n {
				s = a.far.sessions[n-1]
			}
		})
		return s != nil
	})
	return s
}

func (a *autodoc) got(s *session, want string) {
	a.t.Helper()
	a.until("sent over there: "+want, func() bool { return strings.Contains(s.all(), want) })
}

// known has the user agreed to the machine before.
func (a *autodoc) known() *autodoc {
	a.t.Helper()
	if err := a.store.Agree("192.0.2.20", sumA, time.Date(2026, 11, 12, 9, 0, 0, 0, time.Local)); err != nil {
		a.t.Fatal(err)
	}
	return a
}

// connected is the card at workshop's desktop.
func connected(t *testing.T) (*autodoc, *session) {
	t.Helper()
	a := opened(t, workshop).known()
	a.keys("c")
	a.sees("Password for ana on workshop")
	a.keys("right", "Enter")
	a.pixels(true)
	s := a.session(1)
	s.picture(800, 600, color.RGBA{200, 10, 20, 255})
	return a, s
}

// window is AutoDoc's, which shows each picture at once.
type window struct {
	free chan *plugin.SurfaceBuffer
	done chan plugin.SurfaceFrameDone
	mu   sync.Mutex
	seq  uint64
	last color.RGBA // the middle of the latest picture
}

func newWindow() *window {
	w := &window{free: make(chan *plugin.SurfaceBuffer, 3), done: make(chan plugin.SurfaceFrameDone, 64)}
	for i := range 2 {
		w.free <- &plugin.SurfaceBuffer{ID: 2 + 2*i, Gen: 1, W: 800, H: 626, Pitch: 3200, Format: "rgba8", Pix: make([]byte, 3200*626)}
	}
	return w
}

func (w *window) Buffer(ctx context.Context) (*plugin.SurfaceBuffer, error) {
	select {
	case b := <-w.free:
		return b, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (w *window) Present(b *plugin.SurfaceBuffer, _ image.Rectangle, _ int64) (uint64, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	p := b.Pix[500*b.Pitch+4*700:]
	w.seq, w.last = w.seq+1, color.RGBA{p[0], p[1], p[2], p[3]}
	w.free <- b
	w.done <- plugin.SurfaceFrameDone{Seq: w.seq, Outcome: "drawn"}
	return w.seq, nil
}

func (w *window) Done() <-chan plugin.SurfaceFrameDone { return w.done }

// The form builds whatever it shows, and AutoDoc takes the manifest.
func TestTheFormAndTheManifestAreSound(t *testing.T) {
	decltest.Check(t, append(New(nil, nil).options(), themeForCheck()...)...)
	src, err := os.ReadFile("../../plugin.toml")
	if err != nil {
		t.Fatal(err)
	}
	m, err := manifests.ParsePlugin(src)
	if err != nil {
		t.Fatalf("AutoDoc refuses plugin.toml: %v", err)
	}
	if !m.Surface.AllKeys() || !m.Card() || !m.Surface.Required {
		t.Errorf("the manifest: %+v", m.Surface)
	}
}

// From nothing to a desktop: a connection is made, its machine is agreed to, and then, not before, the password is
// asked for and sent. It is kept nowhere.
func TestTheFirstConnection(t *testing.T) {
	a := opened(t)
	a.sees("No connections yet.")
	a.keys("n")
	a.sees("New connection")
	a.keys("garden", "Tab", "192.0.2.60", "Tab", "ana", "Enter")
	a.sees("garden", "192.0.2.60", "not seen yet", "asked for each time")
	a.keys("c")
	a.sees("Is this garden?", "AA:AA:AA", "Nothing was sent")
	a.far.with(func() {
		if len(a.far.logins) != 0 {
			t.Errorf("signed in before the machine was agreed to: %v", len(a.far.logins))
		}
	})
	a.keys("y")
	a.sees("Password for ana on garden", "It goes to 192.0.2.60.")
	a.keys("right")
	a.sees("•••••")
	a.keys("Enter")
	a.pixels(true)
	a.hears("toast:The keyboard is in garden. F6 brings it back.")
	a.hears("title:Remote desktop · garden")
	a.far.with(func() {
		l := a.far.logins[0]
		if l.Fingerprint != sumA || l.User != "ana" || l.Width != 800 || l.Height != 600 {
			t.Errorf("signed in with %v, %s, %d × %d", l.Fingerprint, l.User, l.Width, l.Height)
		}
	})
	_ = filepath.Walk(a.dir, func(p string, info os.FileInfo, err error) error {
		if b, _ := os.ReadFile(p); strings.Contains(string(b), "right") {
			t.Errorf("the password is in %s", p)
		}
		return err
	})
	if strings.Contains(a.screen(), "right") {
		t.Error("the password is on the screen")
	}
}

// No is the first answer, and Enter's: nobody trusts a machine by pressing Enter twice.
func TestEnterAgreesToNothing(t *testing.T) {
	a := opened(t, workshop)
	a.keys("Enter") // on the list: connect
	a.sees("Is this workshop?")
	a.keys("Enter")
	a.gone("Is this workshop?")
	if _, known, _ := a.store.Known("192.0.2.20"); known {
		t.Error("Enter agreed to the machine")
	}
	a.sees("not seen yet")
}

// Another certificate at a known address gets no name and no password. Forgetting the old one takes two answers,
// and then the machine is asked about as one that was never seen.
func TestAnotherMachineGetsNothing(t *testing.T) {
	a := opened(t, workshop).known()
	a.far.with(func() { a.far.sum = sumB })
	a.keys("c")
	a.sees("This is not the workshop you knew", "AA:AA:AA", "BB:BB:BB", "12 November 2026")
	a.keys("Enter") // back to the list
	a.gone("This is not the workshop")
	a.keys("c")
	a.sees("This is not the workshop")
	a.keys("f")
	a.sees("Trust the new certificate")
	a.keys("y")
	a.sees("Is this workshop?", "BB:BB:BB")
	a.keys("y")
	a.sees("Password for")
	if m, _, _ := a.store.Known("192.0.2.20"); m.Fingerprint != sumB {
		t.Errorf("known by %v", m.Fingerprint)
	}
	a.far.with(func() {
		if len(a.far.logins) != 0 {
			t.Error("something was sent before the last answer")
		}
	})
}

func TestAWrongPasswordIsAskedAgain(t *testing.T) {
	a := opened(t, workshop).known()
	a.keys("c")
	a.sees("Password for")
	a.keys("Enter")
	a.sees("Type the password.")
	a.keys("wrong", "Enter")
	a.sees("workshop did not accept the password.")
	a.keys("right", "Enter")
	a.pixels(true)
}

func TestThePasswordComesFromTheCommand(t *testing.T) {
	a := opened(t, store.Connection{Name: "office", Address: "192.0.2.20", User: "ana", Command: "echo right"}).known()
	a.sees("from “echo right”")
	a.keys("c")
	a.pixels(true)
	a.session(1)
}

func TestACommandThatFailsSaysSo(t *testing.T) {
	a := opened(t, store.Connection{Name: "office", Address: "192.0.2.20", User: "ana", Command: "exit 4"}).known()
	a.keys("c")
	a.sees("“exit 4” gave no password", "exit status 4")
}

func TestAMachineThatIsOff(t *testing.T) {
	a := opened(t, workshop)
	a.far.with(func() { a.far.gone = true })
	a.keys("c")
	a.sees("No answer from 192.0.2.20. Is workshop switched on?")
}

// Cancelled while it signs in, a session that comes all the same is closed, and its desktop is never shown.
func TestALateSessionIsClosed(t *testing.T) {
	a := opened(t, workshop).known()
	hold := make(chan struct{})
	a.far.with(func() { a.far.hold = hold })
	a.keys("c")
	a.sees("Password for")
	a.keys("right", "Enter")
	a.sees("Signing in…")
	a.keys("c")
	a.gone("Signing in")
	close(hold)
	s := a.session(1)
	a.got(s, "close")
	s.picture(800, 600, color.RGBA{1, 2, 3, 255})
	a.pixels(false)
}

// At the desktop the keys go there, Esc too; F6, which AutoDoc keeps, takes them back: what is down is released.
// The list doesn't get them.
func TestTheKeysAreTheOtherMachines(t *testing.T) {
	a, s := connected(t)
	a.desk("a", "Esc", "c")
	a.got(s, "+1e -1e +01 -01 +2e -2e")
	a.send(plugin.MethodKey, plugin.KeyParams(plugin.Key{Key: "b", Kind: "press"}))
	a.got(s, "+30")
	a.send(plugin.MethodFocus, plugin.FocusParams(false))
	a.got(s, "+30 release")
	a.desk("x")
	a.send(plugin.MethodFocus, plugin.FocusParams(true))
	a.desk("y")
	a.got(s, "release +15 -15")
}

// As the card closes, or AutoDoc quits, what is down over there is released before the line ends: what runs there
// goes on, and would have it held down.
func TestTheCardsCloseReleasesWhatIsDown(t *testing.T) {
	a, s := connected(t)
	a.send(plugin.MethodKey, plugin.KeyParams(plugin.Key{Key: "b", Kind: "press"}))
	a.got(s, "+30")
	a.send(plugin.MethodClose, plugin.EmptyParams())
	a.until("the line closed", func() bool { return strings.Contains(s.all(), "close") })
	if before, _, _ := strings.Cut(s.all(), "close"); !strings.Contains(before, "+30 release") {
		t.Errorf("before the line closed was sent %q", before)
	}
}

func TestThePointerIsTheOtherMachines(t *testing.T) {
	a, s := connected(t)
	a.click(100, 126)
	a.got(s, "@100,100/1true/0 @100,100/1false/0")
	at := func(kind string, x, y, dy float32) {
		a.send(plugin.MethodSurfacePointer, plugin.SurfacePointerParams(plugin.SurfacePointer{Kind: kind, X: x, Y: y, DY: dy}))
	}
	at("scroll", 10, 36, 30)
	at("scroll", 10, 36, 30) // 60 dp down: one step
	a.got(s, "@10,10/0false/-120")
	at("move", 300, 10, 0) // on the line above the picture
	at("move", 301, 326, 0)
	a.got(s, "@301,300/0false/0")
	if strings.Contains(s.all(), "@300") {
		t.Error("the line above the picture is the other machine's")
	}
}

// The menu takes the keys while it is open, by letters, by arrows and by the pointer.
func TestTheMenu(t *testing.T) {
	a, s := connected(t)
	a.click(10, 10)
	a.desk("c")
	a.got(s, "+1d +38 +53 -53 -38 -1d")
	a.click(10, 10)
	a.desk("Down", "Down", "Down", "Enter") // Disconnect, Ctrl+Alt+Del, Super
	a.got(s, "+5b -5b")
	a.click(10, 10)
	a.desk("Esc", "a")
	a.got(s, "+1e -1e")
	if strings.Contains(s.all(), "+01") {
		t.Error("the menu's Esc went to the other machine")
	}
	a.click(10, 10)
	a.desk("d")
	a.got(s, "close")
	a.pixels(false)
	a.hears("toast:Disconnected from workshop. Its programs go on.")
}

// A paste brings its text before its chord. Text that is copied there comes here only while the user is there.
func TestTheClipboard(t *testing.T) {
	a, s := connected(t)
	a.send(plugin.MethodPaste, plugin.PasteKeyParams("from here", plugin.Key{Key: "v", Ctrl: true, Kind: "press"}))
	a.send(plugin.MethodKey, plugin.KeyParams(plugin.Key{Key: "v", Kind: "release"}))
	a.got(s, "clip:from here +1d +2f -2f -1d")
	s.e.Clipboard("from there")
	a.hears("clip:from there")
	a.send(plugin.MethodFocus, plugin.FocusParams(false))
	a.got(s, "release")
	s.e.Clipboard("rm -rf /")
	a.send(plugin.MethodFocus, plugin.FocusParams(true))
	a.desk("a")
	a.got(s, "+1e")
	a.mu.Lock()
	defer a.mu.Unlock()
	if slices.Contains(a.said, "clip:rm -rf /") {
		t.Error("text came to the clipboard here while the user was elsewhere")
	}
}

// Text pasted into the form goes into its field, one line of it.
func TestAPasteIntoTheForm(t *testing.T) {
	a := opened(t, workshop).known()
	a.keys("c")
	a.sees("Password for")
	a.send(plugin.MethodPaste, plugin.PasteParams("right\nnot this"))
	a.sees("•••••")
	a.keys("Enter")
	a.pixels(true)
}

// The list over an open desktop: it stays connected, and its entry leads back. Another machine is asked about first.
func TestTheListOverADesktop(t *testing.T) {
	a, s := connected(t)
	if err := a.store.SetConnections([]store.Connection{workshop, {Name: "garden", Address: "192.0.2.60", User: "ana"}}); err != nil {
		t.Fatal(err)
	}
	a.send(plugin.MethodCommand, []any{map[string]any{"id": "connect"}})
	a.pixels(false)
	a.sees("● workshop", "garden")
	a.got(s, "release")
	a.keys("Down", "c")
	a.sees("Leave workshop?")
	a.keys("n")
	a.pixels(true)
	a.gone("Leave workshop?")
	a.desk("a")
	a.got(s, "+1e -1e")
	a.send(plugin.MethodCommand, []any{map[string]any{"id": "connect"}})
	a.pixels(false)
	a.keys("c")
	a.sees("Leave workshop?")
	a.keys("y")
	a.got(s, "close")
	a.sees("Is this garden?")
}

// on runs do on the card's loop, and waits for it.
func (a *autodoc) on(do func(c *Card)) {
	a.t.Helper()
	done := make(chan struct{})
	a.card.Post(func() { do(a.card); close(done) })
	<-done
}

// leaveForm presses the form's Cancel, past its four fields and Save. Esc is AutoDoc's: it hides the card.
func (a *autodoc) leaveForm() {
	a.t.Helper()
	a.keys("Tab", "Tab", "Tab", "Tab", "Tab", "Enter")
}

// The form for a connection is left without an answer, and the list goes on.
func TestTheFormIsLeft(t *testing.T) {
	a := opened(t, workshop)
	a.keys("n")
	a.sees("New connection")
	a.leaveForm()
	a.gone("New connection")
	a.keys("c")
	a.sees("Is this workshop?")
}

// An answer is that dialog's which was open as the user gave it. One that comes after the dialog was shut, or after
// another question took its place, answers nothing.
func TestAnAnswerIsItsOwnDialogs(t *testing.T) {
	a := opened(t, workshop)
	var first, second int
	late := func(c *Card) { _ = c.in("question", func(...string) { c.answered(true) })(nil) } // given, and waiting for its turn
	a.on(func(c *Card) {
		c.ask("First?", "", "&No", "&Yes", func(bool) { first++ })
		late(c)
		c.ask("Second?", "", "&No", "&Yes", func(bool) { second++ })
	})
	a.sees("Second?")
	if first != 0 || second != 0 {
		t.Fatalf("the first question's answer went to the first %d times, to the second %d", first, second)
	}
	a.on(func(c *Card) { late(c); late(c) }) // Enter in a field, and the button
	a.gone("Second?")
	a.on(func(c *Card) { late(c) })
	a.on(func(c *Card) {
		if first != 0 || second != 1 || c.answer != nil {
			t.Errorf("answered: the first %d times, the second %d; kept: %v", first, second, c.answer != nil)
		}
	})
}

// A cancel ends the attempt that it was given for, though another dialog of it is open by its turn, and no later
// attempt.
func TestACancelIsItsOwnAttempts(t *testing.T) {
	a := opened(t, workshop)
	hold := make(chan struct{})
	defer close(hold)
	a.on(func(c *Card) {
		c.connect(workshop)
		old := c.try
		_ = c.onCancel(nil)
		c.connect(workshop)
		if c.try == old {
			t.Error("the same attempt")
		}
	})
	a.sees("Is this workshop?")
	a.on(func(c *Card) { _ = c.onCancel(nil); c.ask("Something else?", "", "&No", "&Yes", nil) })
	a.gone("Something else?")
	a.on(func(c *Card) {
		if c.try != nil || c.dialog != "" {
			t.Errorf("after the cancel: an attempt %v, the dialog %q", c.try != nil, c.dialog)
		}
	})
}

// A password is taken once, though Enter in its field and the button may both give it, and what was typed and not
// sent is not kept.
func TestAPasswordIsTakenOnceAndNotKept(t *testing.T) {
	a := opened(t, workshop).known()
	typed := func() (text string) {
		a.on(func(c *Card) {
			field, _ := c.prog.Find("secret")
			text = field.(interface{ Value() string }).Value()
		})
		return text
	}
	a.keys("c")
	a.sees("Password for")
	a.keys("half")
	a.until("typed", func() bool { return typed() == "half" })
	a.keys("Tab", "Tab", "Enter") // Cancel
	a.gone("Password for")
	if got := typed(); got != "" {
		t.Errorf("after the cancel the field still has %d letters", len(got))
	}
	a.keys("c")
	a.sees("Password for")
	a.on(func(c *Card) {
		for range 2 {
			_ = c.in("password", c.password)([]qml.SpecValue{{Kind: qml.SpecValueString, Raw: "right"}})
		}
	})
	a.pixels(true)
	a.far.with(func() {
		if len(a.far.logins) != 1 {
			t.Errorf("signed in %d times", len(a.far.logins))
		}
	})
}

// A connection is saved once, though Enter in a field and the button may both say so.
func TestAConnectionIsSavedOnce(t *testing.T) {
	a := opened(t)
	a.keys("n")
	a.sees("New connection")
	a.on(func(c *Card) {
		for range 2 {
			_ = c.in("form", c.save)([]qml.SpecValue{{Raw: "garden"}, {Raw: "192.0.2.60"}, {Raw: "ana"}, {}})
		}
	})
	a.on(func(c *Card) {
		if len(c.conns) != 1 || c.dialog != "" {
			t.Errorf("saved %v; the dialog %q is open", c.conns, c.dialog)
		}
	})
	a.sees("garden")
}

// The list that is saved to is the file's as it is now, and may be shorter than the one that was shown.
func TestAnEditOfAListThatGotShorter(t *testing.T) {
	garden := store.Connection{Name: "garden", Address: "192.0.2.60", User: "ana"}
	a := opened(t, workshop, garden)
	a.keys("Down", "e")
	a.sees("Edit garden")
	if err := a.store.SetConnections([]store.Connection{workshop}); err != nil {
		t.Fatal(err)
	}
	a.keys("Enter")
	a.sees("The list was changed elsewhere")
	a.leaveForm()
	a.gone("The list was changed elsewhere")
	a.keys("e")
	a.sees("Edit workshop")
}

// A picture that was handed over before it was taken away doesn't bring the card's pixels back.
func TestAPictureThatWasTakenAwayIsNotShown(t *testing.T) {
	a, _ := connected(t)
	a.on(func(c *Card) {
		_ = c.host.SurfaceShown(false)
		c.screen.Blank()
		c.screen.Show(false)
		c.pictureReady()
	})
	a.pixels(false)
}

// A line that is lost is tried again with the same certificate and password, and what was there is there again. The
// picture stays meanwhile.
func TestALostLineComesBack(t *testing.T) {
	quick(t)
	a, s := connected(t)
	a.far.with(func() { a.far.gone = true })
	s.e.Ended(fmt.Errorf("%w: reset", remote.ErrLost))
	a.until("two tries", func() (n bool) { a.far.with(func() { n = len(a.far.logins) >= 3 }); return n })
	a.far.with(func() { a.far.gone = false })
	again := a.session(2)
	a.hears("toast:The line to workshop is back.")
	a.desk("a")
	a.got(again, "+1e -1e")
	a.far.with(func() {
		for _, l := range a.far.logins {
			if l.Password != "right" || l.Fingerprint != sumA {
				t.Errorf("tried with %q, %v", l.Password, l.Fingerprint)
			}
		}
	})
	a.got(s, "close")
}

func TestALostLineIsGivenUp(t *testing.T) {
	quick(t)
	a, s := connected(t)
	a.far.with(func() { a.far.gone = true })
	s.e.Ended(remote.ErrLost)
	a.sees("The line to workshop was lost. Its programs go on.")
	a.pixels(false)
	a.far.with(func() {
		if n := len(a.far.logins) - 1; n != len(waits) {
			t.Errorf("%d tries; want %d", n, len(waits))
		}
	})
}

func TestTryingCanBeStopped(t *testing.T) {
	a, s := connected(t) // with the real pauses
	s.e.Ended(remote.ErrLost)
	a.until("the notice", func() bool {
		var n bool
		done := make(chan bool)
		a.card.Post(func() { done <- a.card.try != nil && a.card.try.tries > 0 })
		n = <-done
		return n
	})
	a.desk("s")
	a.sees("The line to workshop was lost.")
}

// Another machine at the address after a lost line gets nothing either.
func TestAnotherMachineAfterALostLine(t *testing.T) {
	quick(t)
	a, s := connected(t)
	a.far.with(func() { a.far.sum = sumB })
	s.e.Ended(remote.ErrLost)
	a.sees("This is not the workshop you knew")
	a.pixels(false)
}

func TestLoggingOutThereEndsIt(t *testing.T) {
	a, s := connected(t)
	s.e.Ended(fmt.Errorf("%w: logoff", remote.ErrEnded))
	a.pixels(false)
	a.hears("toast:The session on workshop has ended.")
	a.sees("● workshop"[len("● "):])
	a.far.with(func() {
		if len(a.far.logins) != 1 {
			t.Error("it was tried again")
		}
	})
}

// A new size of the card is asked for there once it has stayed.
func TestTheDesktopTakesTheCardsSize(t *testing.T) {
	a, s := connected(t)
	for i, w := range []float32{700, 650, 640} {
		a.card.surface(a.win, plugin.SurfaceInfo{Gen: 2 + i, W: w, H: 506, Scale: 1})
	}
	a.got(s, "size:640x480")
	if strings.Contains(s.all(), "size:700") || strings.Contains(s.all(), "size:650") {
		t.Errorf("sizes on the way were asked for: %s", s.all())
	}
}

// A form that can't be saved opens again with what was typed, and says why.
func TestAFormThatCantBeSaved(t *testing.T) {
	a := opened(t, workshop)
	a.keys("n")
	a.sees("New connection")
	a.keys("workshop", "Tab", "192.0.2.9", "Enter")
	a.sees("It needs a user.", "192.0.2.9")
	a.keys("Tab", "Tab", "ana", "Enter")
	a.sees("There is a connection called workshop already.")
}

func TestEditingAndRemoving(t *testing.T) {
	a := opened(t, workshop).known()
	a.keys("e")
	a.sees("Edit workshop", "192.0.2.20")
	a.keys("Tab", "Tab", "b", "Enter")
	a.until("the new user", func() bool { cs, _ := a.store.Connections(); return len(cs) == 1 && cs[0].User == "anab" })
	a.sees("anab")
	a.keys("r")
	a.sees("Remove workshop?")
	a.keys("Enter") // No
	a.gone("Remove workshop?")
	a.keys("r")
	a.sees("Remove workshop?")
	a.keys("y")
	a.sees("No connections yet.")
	if _, known, _ := a.store.Known("192.0.2.20"); known {
		t.Error("its machine is still known")
	}
}

// A list that can't be read says so, and is not taken for an empty one.
func TestAListThatCantBeRead(t *testing.T) {
	a := opened(t, workshop)
	if err := os.Chmod(filepath.Join(a.dir, "config", "connections.toml"), 0o666); err != nil {
		t.Fatal(err)
	}
	a.keys("n")
	a.sees("New connection")
	a.keys("x", "Tab", "192.0.2.9", "Tab", "ana", "Enter")
	a.sees("changed by others")
}

// The card closes its connection as it ends, and says nothing over there after.
func TestClosingHangsUp(t *testing.T) {
	a, s := connected(t)
	a.send(plugin.MethodClose, plugin.EmptyParams())
	a.got(s, "close")
}

func TestThePointersShape(t *testing.T) {
	img := func(w, h int, r image.Rectangle) *image.NRGBA {
		m := image.NewNRGBA(image.Rect(0, 0, w, h))
		for y := r.Min.Y; y < r.Max.Y; y++ {
			for x := r.Min.X; x < r.Max.X; x++ {
				m.Set(x, y, color.White)
			}
		}
		return m
	}
	for _, c := range []struct {
		c    remote.Cursor
		want string
	}{
		{remote.Cursor{}, "default"}, {remote.Cursor{Hidden: true}, "default"},
		{remote.Cursor{Image: img(32, 32, image.Rect(12, 8, 19, 24)), Hot: image.Pt(15, 16)}, "text"},
		{remote.Cursor{Image: img(32, 32, image.Rect(4, 10, 28, 20)), Hot: image.Pt(16, 15)}, "resize-ew"},
		{remote.Cursor{Image: img(32, 32, image.Rect(0, 0, 8, 20)), Hot: image.Pt(0, 0)}, "default"},
		{remote.Cursor{Image: img(32, 32, image.Rectangle{})}, "default"},
	} {
		if got := shape(c.c); got != c.want {
			t.Errorf("%+v is %q; want %q", c.c.Hot, got, c.want)
		}
	}
}

// themeForCheck is AutoDoc's theme, as plugin/decl declares it to the form.
func themeForCheck() []tuidecl.ProgramOption {
	values, _ := themes.Values("dark")
	sources := map[string]any{}
	for k, v := range values {
		sources["Theme."+k] = v
	}
	return []tuidecl.ProgramOption{tuidecl.Singleton("autodoc.plugin", "1.0", "Theme"), tuidecl.Sources(sources)}
}

// quick makes the pauses between tries short, for the test.
func quick(t *testing.T) {
	was := waits
	waits = []time.Duration{time.Millisecond, 5 * time.Millisecond, 5 * time.Millisecond, 5 * time.Millisecond, 50 * time.Millisecond}
	t.Cleanup(func() { waits = was })
}
