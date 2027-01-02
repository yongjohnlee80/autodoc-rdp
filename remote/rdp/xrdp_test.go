//go:build xrdp

package rdp

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"image"
	"image/draw"
	"image/png"
	"math"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yongjohnlee80/autodoc-rdp/remote"
)

// THE CLIENT AGAINST A REAL XRDP. testdata/xrdp/run.sh starts one in a container and says where it is. Each test
// signs in to a session of its own: xrdp gives a user the session they left, so each ends its own by logging out.

// seen keeps what a session told.
type seen struct {
	mu      sync.Mutex
	news    chan struct{} // something was told
	img     *image.RGBA
	frames  int
	clear   int // pixels that were see-through
	copied  string
	cursors int
	format  remote.Format // of the sound
	heard   []byte
	ended   chan error
}

func (s *seen) events() remote.Events {
	s.news, s.ended = make(chan struct{}, 1), make(chan error, 2)
	told := func(f func()) {
		s.mu.Lock()
		f()
		s.mu.Unlock()
		select {
		case s.news <- struct{}{}:
		default:
		}
	}
	return remote.Events{
		Frame: func(img *image.RGBA, changed []image.Rectangle) {
			told(func() {
				s.frames++
				if s.img == nil || s.img.Bounds() != img.Bounds() {
					s.img = image.NewRGBA(img.Bounds())
				}
				for _, r := range changed { // as a program draws it: what changed, and no more
					for y := r.Min.Y; y < r.Max.Y; y++ {
						for x := r.Min.X; x < r.Max.X; x++ {
							if img.Pix[img.PixOffset(x, y)+3] != 0xff {
								s.clear++
							}
						}
						copy(s.img.Pix[s.img.PixOffset(r.Min.X, y):s.img.PixOffset(r.Max.X, y)], img.Pix[img.PixOffset(r.Min.X, y):])
					}
				}
			})
		},
		Cursor:    func(remote.Cursor) { told(func() { s.cursors++ }) },
		Clipboard: func(text string) { told(func() { s.copied = text }) },
		Sound:     func(f remote.Format, pcm []byte) { told(func() { s.format, s.heard = f, append(s.heard, pcm...) }) },
		Ended:     func(err error) { s.ended <- err },
	}
}

// until waits for ok of what was seen, and fails the test when it doesn't come.
func (s *seen) until(t *testing.T, what string, ok func() bool) {
	t.Helper()
	late := time.After(20 * time.Second)
	for {
		s.mu.Lock()
		now := ok()
		s.mu.Unlock()
		if now {
			return
		}
		select {
		case <-s.news:
		case <-late:
			t.Fatalf("not within 20 s: %s (%d frames)", what, s.frames)
		}
	}
}

// inside runs a command in the container, as the user who is signed in, on their display.
func inside(t *testing.T, script string) string {
	t.Helper()
	out, err := exec.CommandContext(t.Context(), "docker", "exec", "-u", "tester", os.Getenv("RDP_TEST_CONTAINER"), "sh", "-c",
		`export HOME=/home/tester XAUTHORITY=/home/tester/.Xauthority DISPLAY="$(cat /home/tester/display 2>/dev/null)"; cd; `+script).CombinedOutput()
	if err != nil {
		t.Fatalf("%s: %v\n%s", script, err, out)
	}
	return strings.TrimRight(string(out), "\n")
}

// docker runs a docker command and answers what it said.
func docker(t *testing.T, args ...string) string {
	t.Helper()
	out, err := exec.CommandContext(t.Context(), "docker", args...).CombinedOutput()
	if err != nil {
		t.Fatalf("docker %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// target is the container at its own address, which it may change when its network does.
func target(t *testing.T) remote.Target {
	t.Helper()
	at := docker(t, "inspect", "-f", "{{.NetworkSettings.Networks.bridge.IPAddress}}", os.Getenv("RDP_TEST_CONTAINER"))
	return remote.Target{Addr: at, User: "tester"}
}

func signIn(t *testing.T) (remote.Session, *seen) {
	t.Helper()
	to := target(t)
	sum, err := Engine{}.Fingerprint(t.Context(), to)
	if err != nil {
		t.Fatal(err)
	}
	s := &seen{}
	c, err := Engine{}.Connect(t.Context(), remote.Login{Target: to, Fingerprint: sum, Password: "throwaway", Width: 1000, Height: 700}, s.events())
	if err != nil {
		t.Fatal(err)
	}
	s.until(t, "the desktop's colour", func() bool { return s.img != nil && s.img.RGBAAt(5, 690) == at("204060") })
	s.until(t, "the terminal", func() bool { return s.img.RGBAAt(300, 300) == at("000000") })
	// there is no window manager: the keys go to what the pointer is on
	if err := c.Pointer(remote.Pointer{X: 300, Y: 300}); err != nil {
		t.Fatal(err)
	}
	return c, s
}

func at(hex string) (c struct{ R, G, B, A uint8 }) {
	n := func(i int) uint8 {
		return uint8(strings.IndexByte("0123456789abcdef", hex[i])<<4 | strings.IndexByte("0123456789abcdef", hex[i+1]))
	}
	c.R, c.G, c.B, c.A = n(0), n(2), n(4), 255
	return c
}

// logOut ends the session there, and says how the client heard of it.
func logOut(t *testing.T, c remote.Session, s *seen) {
	t.Helper()
	if err := c.Text("\nexit\n"); err != nil {
		t.Fatal(err)
	}
	if err := ended(t, s); !errors.Is(err, remote.ErrEnded) || errors.Is(err, remote.ErrLost) {
		t.Errorf("after logging out: %v", err)
	}
	if err := c.Key(enter, true); err == nil {
		t.Error("a key was taken after the end")
	}
	if s.clear > 0 {
		t.Errorf("%d pixels were see-through", s.clear)
	}
}

func ended(t *testing.T, s *seen) error {
	t.Helper()
	select {
	case err := <-s.ended:
		return err
	case <-time.After(20 * time.Second):
		t.Fatal("not told of the end within 20 s")
		return nil
	}
}

func TestXRDPTypesAndLogsOut(t *testing.T) {
	c, s := signIn(t)
	if err := c.Text("echo 'a \\ | ~ \"q\" 1+1' > typed\n"); err != nil {
		t.Fatal(err)
	}
	inside(t, "for i in $(seq 100); do [ -s typed ] && break; sleep 0.1; done")
	if got := inside(t, "cat typed; rm typed"); got != `a \ | ~ "q" 1+1` {
		t.Errorf("typed there: %q", got)
	}
	// a chord: Ctrl+U drops the line, so that only what follows is run
	ctrl, u := remote.Key{Code: 0x1d}, remote.Key{Code: 0x16}
	if err := errors.Join(c.Text("echo no > chord"), c.Key(ctrl, true), c.Key(u, true), c.Key(u, false), c.Key(ctrl, false), c.Text("echo yes > chord\n")); err != nil {
		t.Fatal(err)
	}
	inside(t, "for i in $(seq 100); do [ -s chord ] && break; sleep 0.1; done")
	if got := inside(t, "cat chord; rm chord"); got != "yes" {
		t.Errorf("after Ctrl+U: %q", got)
	}
	logOut(t, c, s)
}

// A Ctrl that is down when the program loses the keyboard is up again after Release: what is typed then is text.
func TestXRDPReleasesWhatIsDown(t *testing.T) {
	c, s := signIn(t)
	if err := errors.Join(c.Key(remote.Key{Code: 0x1d}, true), c.Pointer(remote.Pointer{X: 310, Y: 310, Button: remote.Left, Down: true}), c.Release(), c.Text("echo text > released\n")); err != nil {
		t.Fatal(err)
	}
	inside(t, "for i in $(seq 100); do [ -s released ] && break; sleep 0.1; done")
	if got := inside(t, "cat released; rm released"); got != "text" {
		t.Errorf("typed after Release: %q", got)
	}
	logOut(t, c, s)
}

func TestXRDPTakesTheSizeAskedFor(t *testing.T) {
	c, s := signIn(t)
	for _, size := range []image.Point{{1280, 720}, {801, 611}, {1000, 700}} {
		// two at once: the latest counts
		if err := errors.Join(c.Resize(640, 480), c.Resize(size.X, size.Y)); err != nil {
			t.Fatal(err)
		}
		want := image.Pt(size.X&^1, size.Y)
		s.until(t, "a desktop of "+want.String(), func() bool {
			return s.img.Bounds().Size() == want && s.img.RGBAAt(want.X-3, want.Y-3) == at("204060")
		})
	}
	logOut(t, c, s)
}

func TestXRDPSharesItsClipboard(t *testing.T) {
	c, s := signIn(t)
	for _, text := range []string{"from here 한글 😀\nsecond line", strings.Repeat("0123456789abcdef", 64<<10)} { // 1 MB
		ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
		if err := c.SetClipboard(ctx, text); err != nil {
			t.Fatalf("offering %d bytes: %v", len(text), err)
		}
		cancel()
		if got := inside(t, "timeout 10 xclip -selection clipboard -o"); got != text {
			t.Errorf("there it is %d bytes, %.40q; want %d, %.40q", len(got), got, len(text), text)
		}
	}
	if err := c.SetClipboard(t.Context(), strings.Repeat("x", remote.MaxClipboard+1)); !errors.Is(err, remote.ErrTooLong) {
		t.Errorf("more than the most: %v", err)
	}
	inside(t, "printf 'from there 한글' | timeout 20 xclip -selection clipboard -i >/dev/null 2>&1")
	s.until(t, "what was copied there", func() bool { return s.copied == "from there 한글" })
	logOut(t, c, s)
}

// What is drawn from the changed rectangles alone is the picture, and nothing of it is see-through.
func TestXRDPSaysWhatChanged(t *testing.T) {
	c, s := signIn(t)
	if err := c.Text("seq 1 400; printf '\\033[2J\\033[H'; echo done > drawn\n"); err != nil {
		t.Fatal(err)
	}
	inside(t, "for i in $(seq 200); do [ -s drawn ] && break; sleep 0.1; done; rm drawn")
	s.until(t, "an empty terminal", func() bool {
		for y := 120; y < 500; y += 7 {
			for x := 60; x < 700; x += 11 {
				if s.img.RGBAAt(x, y) != at("000000") {
					return false
				}
			}
		}
		return true
	})
	logOut(t, c, s)
}

// The screen over there is the measure: a picture of it taken there, and ours, are the same in every pixel.
// (2027-01-02: FreeRDP 3 drew these three the same, too.)
func TestXRDPDrawsWhatIsThere(t *testing.T) {
	c, s := signIn(t)
	for _, name := range []string{"photo", "noise", "letters"} {
		// display exits with 1 when it has drawn on the root window; whether it did is what is compared
		inside(t, "display -window root /pictures/"+name+".png; import -silent -window root -depth 8 there.png")
		f, err := png.Decode(strings.NewReader(inside(t, "cat there.png")))
		if err != nil {
			t.Fatal(err)
		}
		there := image.NewRGBA(f.Bounds())
		draw.Draw(there, there.Bounds(), f, f.Bounds().Min, draw.Src)
		s.until(t, name+" as it is there", func() bool { return bytes.Equal(s.img.Pix, there.Pix) })
	}
	inside(t, "xsetroot -solid '#204060'")
	logOut(t, c, s)
}

func TestXRDPCloseLeavesTheProgramsRunning(t *testing.T) {
	c, s := signIn(t)
	if err := c.Text("sleep 300 &\n"); err != nil {
		t.Fatal(err)
	}
	inside(t, "for i in $(seq 100); do pgrep -x sleep >/dev/null && break; sleep 0.1; done; pgrep -x sleep")
	if err := c.Close(); err != nil {
		t.Error(err)
	}
	if err := ended(t, s); err != nil {
		t.Errorf("after Close: %v", err)
	}
	if err := errors.Join(c.Close()); err != nil {
		t.Errorf("a second Close: %v", err)
	}
	inside(t, "pgrep -x sleep && pkill -x sleep")
	again, s := signIn(t) // the same session
	logOut(t, again, s)
}

// A server that is gone without a word is a lost line, and not an ended session. A chord that the line was lost in
// the middle of is over when the session is back.
func TestXRDPLost(t *testing.T) {
	c, s := signIn(t)
	if err := c.Key(remote.Key{Code: 0x1d}, true); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.CommandContext(t.Context(), "docker", "exec", os.Getenv("RDP_TEST_CONTAINER"), "sh", "-c", "pkill -9 -n -x xrdp").CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	if err := ended(t, s); !errors.Is(err, remote.ErrLost) || errors.Is(err, remote.ErrEnded) {
		t.Errorf("after the server was killed: %v", err)
	}
	again, s := signIn(t)
	if err := again.Text("echo back > lost\n"); err != nil {
		t.Fatal(err)
	}
	if got := inside(t, "for i in $(seq 100); do [ -s lost ] && break; sleep 0.1; done; cat lost; rm -f lost"); got != "back" {
		t.Errorf("typed after the line was lost with Ctrl down: %q", got)
	}
	logOut(t, again, s)
	_ = c.Close()
}

// A line that goes silent is lost in time, also when something was sent after it did: the system then sends no
// probes. The container is taken off its network, so that nothing answers, not even with a refusal.
func TestXRDPSilence(t *testing.T) {
	name := os.Getenv("RDP_TEST_CONTAINER")
	c, s := signIn(t)
	defer c.Close()
	docker(t, "network", "disconnect", "bridge", name)
	from := time.Now()
	if err := c.Text("x"); err != nil {
		t.Errorf("a key just after: %v", err) // it is in the system's hands, as far as anyone knows
	}
	select {
	case err := <-s.ended:
		if !errors.Is(err, remote.ErrLost) {
			t.Errorf("%v", err)
		}
		t.Logf("after %v: %v", time.Since(from).Round(time.Second), err)
	case <-time.After(silentWait + 20*time.Second):
		t.Error("nobody noticed")
	}
	docker(t, "network", "connect", "bridge", name)
	again, s := signIn(t) // the same session, and its end: the next test starts with an empty line
	logOut(t, again, s)
}

// TestXRDPSound plays two seconds there, 440 Hz at the left and 880 at the right: they arrive whole, in their order,
// with each side on its own.
func TestXRDPSound(t *testing.T) {
	c, s := signIn(t)
	const pulse = "XDG_RUNTIME_DIR=/tmp/run-tester "
	inside(t, `for i in $(seq 100); do `+pulse+`pactl info 2>/dev/null | grep -q "Default Sink: xrdp-sink" && exit 0; sleep 0.1; done; exit 1`)
	const rate, seconds = 44100, 2
	tone := make([]byte, 0, 4*rate*seconds)
	for i := range rate * seconds {
		for _, hz := range []float64{440, 880} {
			tone = binary.LittleEndian.AppendUint16(tone, uint16(int16(12000*math.Sin(2*math.Pi*hz*float64(i)/rate))))
		}
	}
	play := exec.CommandContext(t.Context(), "docker", "exec", "-i", "-u", "tester", os.Getenv("RDP_TEST_CONTAINER"), "sh", "-c",
		pulse+"paplay --raw --rate=44100 --channels=2 --format=s16le")
	play.Stdin = bytes.NewReader(tone)
	if out, err := play.CombinedOutput(); err != nil {
		t.Fatalf("playing there: %v\n%s", err, out)
	}
	s.until(t, "two seconds of sound", func() bool { return s.format.Rate == rate && len(s.heard) >= len(tone)*98/100 })
	s.mu.Lock()
	f, got := s.format, s.heard
	s.mu.Unlock()
	if f.Channels != 2 {
		t.Fatalf("agreed on %+v", f)
	}
	for side, hz := range []int{440, 880} {
		loud, turns, last := 0, 0, int16(1)
		for at := 2 * side; at+2 <= len(got); at += f.Frame() {
			v := int16(binary.LittleEndian.Uint16(got[at:]))
			if v > 1000 || v < -1000 {
				loud++
				if (v > 0) != (last > 0) {
					turns++
				}
				last = v
			}
		}
		// each wave crosses twice, and is loud for most of its length
		if want := 2 * hz * seconds; turns < want*98/100 || turns > want*102/100 || loud < rate*seconds*9/10 {
			t.Errorf("side %d: %d turns and %d loud samples in %d bytes, want %d turns", side, turns, loud, len(got), want)
		}
	}
	logOut(t, c, s)
}
