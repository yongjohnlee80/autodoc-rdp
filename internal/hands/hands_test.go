package hands

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/yongjohnlee80/autodoc/plugin"

	"github.com/yongjohnlee80/autodoc-rdp/internal/keys"
	"github.com/yongjohnlee80/autodoc-rdp/remote"
)

// far is a session that notes what it is sent. offer answers a SetClipboard.
type far struct {
	remote.Session
	mu    sync.Mutex
	got   []string
	offer func(ctx context.Context) error
}

func (f *far) note(s string) {
	f.mu.Lock()
	f.got = append(f.got, s)
	f.mu.Unlock()
}

func (f *far) all() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return strings.Join(f.got, " ")
}

var names = func() map[remote.Key]string {
	m := map[remote.Key]string{}
	for _, n := range []string{"Ctrl", "Alt", "Shift", "Super", "Enter", "Esc", "Delete", "F6", "a", "b", "c", "v", "1", "/"} {
		k, _, _ := keys.Of(n)
		m[k] = n
	}
	return m
}()

func (f *far) Key(k remote.Key, down bool) error {
	f.note(map[bool]string{true: "+", false: "-"}[down] + names[k])
	return nil
}
func (f *far) Text(s string) error { f.note(fmt.Sprintf("%q", s)); return nil }
func (f *far) Release() error      { f.note("release"); return nil }
func (f *far) Pointer(p remote.Pointer) error {
	f.note(fmt.Sprintf("@%d,%d%s", p.X, p.Y, map[bool]string{true: "!", false: ""}[p.Button != remote.NoButton]))
	return nil
}
func (f *far) SetClipboard(ctx context.Context, text string) error {
	f.note("clip:" + text)
	if f.offer != nil {
		return f.offer(ctx)
	}
	return nil
}

func down(k string, flags ...string) plugin.Key { return key(k, "press", flags...) }
func up(k string) plugin.Key                    { return key(k, "release") }
func key(k, kind string, flags ...string) plugin.Key {
	return plugin.Key{Key: k, Kind: kind, Ctrl: slices.Contains(flags, "Ctrl"), Shift: slices.Contains(flags, "Shift"), Alt: slices.Contains(flags, "Alt")}
}

// with runs do with a user who is there, in a bubble of fake time, and compares what was sent in the end.
func with(t *testing.T, f *far, want string, do func(h *Hands, failed *[]error)) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		var failed []error
		h := New(f, func(err error) { failed = append(failed, err) })
		h.Arrive()
		do(h, &failed)
		synctest.Wait()
		if got := f.all(); got != want {
			t.Errorf("sent over there:\n got %s\nwant %s", got, want)
		}
		h.Stop()
	})
}

func TestKeysGoInOrder(t *testing.T) {
	with(t, &far{}, "+Ctrl +c -c -Ctrl +a +a -a", func(h *Hands, _ *[]error) {
		for _, k := range []plugin.Key{down("Ctrl", "Ctrl"), down("c", "Ctrl"), up("c"), up("Ctrl"), down("a"), key("a", "repeat"), up("a"), down("é"), up("é")} {
			h.Key(k)
		}
	})
}

// A terminal tells no modifier alone. What a key needs goes down before it, and comes up with it.
func TestAKeyBringsTheModifiersItNeeds(t *testing.T) {
	with(t, &far{}, "+Ctrl +c -c -Ctrl +Shift +a -a -Shift +Shift +1 -1 -Shift", func(h *Hands, _ *[]error) {
		for _, k := range []plugin.Key{down("c", "Ctrl"), up("c"), down("A"), up("A"), down("!"), up("!")} {
			h.Key(k)
		}
	})
}

// Two keys typed with one Shift: it stays down for the second when the first is let go.
func TestAModifierOfAnotherKeyStaysDown(t *testing.T) {
	with(t, &far{}, "+Shift +a +b -a -b -Shift", func(h *Hands, _ *[]error) {
		for _, k := range []plugin.Key{down("Shift", "Shift"), down("a", "Shift"), down("b", "Shift"), up("a"), up("b"), up("Shift")} {
			h.Key(k)
		}
	})
}

// Once the user has left, what is down is released and nothing else is sent, until they are back.
func TestNothingIsSentAfterLeaving(t *testing.T) {
	with(t, &far{}, "+a release +b -b", func(h *Hands, _ *[]error) {
		h.Key(down("a"))
		synctest.Wait()
		h.Leave()
		h.Key(down("c"))
		h.Text("no")
		h.Pointer(remote.Pointer{X: 1})
		synctest.Wait()
		h.Arrive()
		h.Key(up("a")) // its press belongs to the stay before
		h.Key(down("b"))
		h.Key(up("b"))
	})
}

func TestAPasteKeepsItsPlace(t *testing.T) {
	f := &far{offer: func(context.Context) error { time.Sleep(time.Second); return nil }}
	with(t, f, "+Ctrl clip:text +v -v -Ctrl +a -a", func(h *Hands, _ *[]error) {
		h.Key(down("Ctrl", "Ctrl"))
		h.Paste("text", down("v", "Ctrl"))
		for _, k := range []plugin.Key{up("v"), up("Ctrl"), down("a"), up("a")} {
			h.Key(k)
		}
		time.Sleep(3 * time.Second)
	})
}

// A paste that the other machine takes no notice of is dropped with its chord, and said. The keys behind it go.
func TestALatePasteIsDropped(t *testing.T) {
	f := &far{offer: func(ctx context.Context) error { <-ctx.Done(); return ctx.Err() }}
	with(t, f, "clip:text +a -a", func(h *Hands, failed *[]error) {
		h.Paste("text", down("v"))
		h.Key(up("v"))
		h.Key(down("a"))
		h.Key(up("a"))
		time.Sleep(pasteWait + time.Millisecond)
		synctest.Wait()
		if len(*failed) != 1 || !errors.Is((*failed)[0], context.DeadlineExceeded) {
			t.Errorf("told of %v; want the time that ran out, once", *failed)
		}
	})
}

// A paste that waits as the user leaves sends nothing, whenever the answer comes, and nobody is told of a failure.
func TestAPasteIsGivenUpOnLeaving(t *testing.T) {
	f := &far{}
	with(t, f, "clip:text release clip:new +v", func(h *Hands, failed *[]error) {
		answer := make(chan struct{})
		f.offer = func(ctx context.Context) error {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-answer:
				return nil
			}
		}
		h.Paste("text", down("v"))
		h.Key(down("a"))
		synctest.Wait()
		h.Leave()
		synctest.Wait()
		h.Arrive()
		h.Paste("new", down("v"))
		synctest.Wait()
		close(answer)
		synctest.Wait()
		if len(*failed) != 0 {
			t.Errorf("told of %v", *failed)
		}
	})
}

// Text that is on the clipboard there is not offered again, whether it came from here or from there: what was
// copied there since, a picture say, is then what the chord pastes. Without text here the chord goes alone too.
func TestTextThatIsThereIsNotSentAgain(t *testing.T) {
	with(t, &far{}, "clip:one +v -v +v -v +v -v clip:one +v -v +v", func(h *Hands, _ *[]error) {
		paste := func(s string) { h.Paste(s, down("v")); h.Key(up("v")); synctest.Wait() }
		paste("one")
		paste("one")
		h.There("two\r\nlines")
		paste("two\nlines")
		paste("one")
		h.Paste("", down("v"))
	})
}

func TestAChordIsPressedAndLetGo(t *testing.T) {
	with(t, &far{}, "+Ctrl +Alt +Delete -Delete -Alt -Ctrl", func(h *Hands, _ *[]error) { h.Chord("Ctrl", "Alt", "Delete") })
}

// Moves that wait behind a slow line become the last of them; a press keeps its place.
func TestWaitingMovesBecomeOne(t *testing.T) {
	f := &far{}
	with(t, f, "clip:x +v @3,0 @3,0! @5,0", func(h *Hands, _ *[]error) {
		hold := make(chan struct{})
		f.offer = func(context.Context) error { <-hold; return nil }
		h.Paste("x", down("v"))
		for x := range 4 {
			h.Pointer(remote.Pointer{X: x})
		}
		h.Pointer(remote.Pointer{X: 3, Button: remote.Left, Down: true})
		h.Pointer(remote.Pointer{X: 4})
		h.Pointer(remote.Pointer{X: 5})
		synctest.Wait()
		close(hold)
	})
}

// A line that stalls for very long loses what was typed into it, and leaves nothing down.
func TestAStalledLineLeavesNothingDown(t *testing.T) {
	f := &far{}
	with(t, f, "+a clip:x +v release", func(h *Hands, _ *[]error) {
		hold := make(chan struct{})
		f.offer = func(context.Context) error { <-hold; return nil }
		h.Key(down("a"))
		h.Paste("x", down("v"))
		synctest.Wait()
		for range maxWaiting {
			h.Key(down("b"))
		}
		h.Key(up("b"))
		close(hold)
	})
}

// Long text goes in parts, so that leaving takes effect between two of them.
func TestTextGoesInParts(t *testing.T) {
	with(t, &far{}, fmt.Sprintf("%q %q", strings.Repeat("x", textPart), "xy"), func(h *Hands, _ *[]error) {
		h.Text(strings.Repeat("x", textPart) + "xy")
	})
}
