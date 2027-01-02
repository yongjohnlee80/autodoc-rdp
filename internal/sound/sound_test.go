//go:build linux

package sound

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/yongjohnlee80/autodoc-rdp/remote"
)

var stereo = remote.Format{Rate: 44100, Channels: 2}

// shell is a way that runs a script, with what is to be played as its input; $1 is the test's folder.
func shell(dir, script string) way {
	return func(f remote.Format) []string {
		return []string{"/bin/sh", "-c", script, "sh", dir, strconv.Itoa(f.Rate)}
	}
}

func player(t *testing.T, ways ...way) (*Player, chan error) {
	t.Helper()
	failed := make(chan error, 10)
	p := New(func(err error) { failed <- err })
	p.ways = ways
	t.Cleanup(p.Close)
	return p, failed
}

func until(t *testing.T, what string, is func() bool) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); !is(); time.Sleep(2 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("never: " + what)
		}
	}
}

func heard(dir string) []byte { b, _ := os.ReadFile(filepath.Join(dir, "heard")); return b }

// count is n bytes of sound, each sample another.
func count(from, n int) []byte {
	b := make([]byte, 0, n)
	for i := from; len(b) < n; i++ {
		b = append(b, byte(i), byte(i>>8), byte(i>>16), 1)
	}
	return b
}

func TestWhatIsGivenIsPlayedInItsOrder(t *testing.T) {
	dir := t.TempDir()
	p, _ := player(t, shell(dir, `cat > "$1/heard"`))
	var want []byte
	for i := range 20 {
		b := count(i*2048, 8192)
		want = append(want, b...)
		p.Play(stereo, b)
		until(t, "the piece is handed over", func() bool { return len(heard(dir)) == len(want) })
	}
	if !bytes.Equal(heard(dir), want) {
		t.Error("something else was played")
	}
}

// TestWhatIsLateIsDropped: while the program takes nothing, no more waits than is worth playing, and then the newest
// is what is played. Nobody waits for it.
func TestWhatIsLateIsDropped(t *testing.T) {
	dir := t.TempDir()
	p, _ := player(t, shell(dir, `while [ ! -e "$1/go" ]; do sleep 0.01; done; cat > "$1/heard"`))
	const waves = 100 // of 46 ms: more than four seconds
	from := time.Now()
	for i := range waves {
		p.Play(stereo, count(i*2048, 8192))
	}
	if took := time.Since(from); took > time.Second {
		t.Errorf("playing took %v of the caller's time", took)
	}
	last := count((waves-1)*2048, 8192)
	_ = os.WriteFile(filepath.Join(dir, "go"), nil, 0o600)
	until(t, "the last is played", func() bool { return bytes.HasSuffix(heard(dir), last) })
	if got := len(heard(dir)); got > inBytes(most)+inBytes(piece)*2+pipeSize {
		t.Errorf("played %d bytes of what was late, and %d would be %v", got, inBytes(most), most)
	}
}

func inBytes(d time.Duration) int { return bytesOf(stereo, d) }

// TestALongOneIsPlayedWhole: a wave that lasts longer than may wait is no late one. Of one that lasts for seconds
// only the end is played, from a whole sample on.
func TestALongOneIsPlayedWhole(t *testing.T) {
	dir := t.TempDir()
	p, _ := player(t, shell(dir, `cat > "$1/heard"`))
	want := count(0, 64<<10)
	p.Play(stereo, want)
	until(t, "it is played", func() bool { return len(heard(dir)) >= len(want) })
	if !bytes.Equal(heard(dir), want) {
		t.Error("something else was played")
	}

	dir = t.TempDir()
	p, _ = player(t, shell(dir, `cat > "$1/heard"`))
	slow := remote.Format{Rate: 8000, Channels: 1}
	p.Play(slow, want) // four seconds
	until(t, "its end is played", func() bool { return bytes.HasSuffix(heard(dir), want[len(want)-100:]) })
	if got := heard(dir); len(got) != bytesOf(slow, longest) || !bytes.HasSuffix(want, got) {
		t.Errorf("played %d bytes, want the last %d", len(got), bytesOf(slow, longest))
	}
}

func TestMutedNothingIsPlayed(t *testing.T) {
	dir := t.TempDir()
	p, _ := player(t, shell(dir, `cat > "$1/heard"`))
	p.Mute(true)
	p.Play(stereo, count(0, 8192))
	if p.begun {
		t.Error("a program was started for nothing")
	}
	p.Mute(false)
	want := count(5000, 8192)
	p.Play(stereo, want)
	until(t, "it is played again", func() bool { return len(heard(dir)) == len(want) })
	if !bytes.Equal(heard(dir), want) {
		t.Error("what came while it was muted was played")
	}
}

// TestTheNextProgramIsTried: one that isn't here, one that ends at once, and one that plays. And with none that
// does, it says so once.
func TestTheNextProgramIsTried(t *testing.T) {
	dir := t.TempDir()
	missing := func(remote.Format) []string { return []string{"no-such-player-here"} }
	p, failed := player(t, missing, shell(dir, `exit 1`), shell(dir, `cat > "$1/heard"`))
	for i := 0; len(heard(dir)) == 0; i++ {
		if i > 2000 {
			t.Fatal("the third never played")
		}
		p.Play(stereo, count(i*2048, 8192))
		time.Sleep(2 * time.Millisecond)
	}
	select {
	case err := <-failed:
		t.Errorf("it says %v, and plays", err)
	default:
	}

	p, failed = player(t, missing, shell(dir, `exit 1`))
	var err error
	for i := 0; err == nil; i++ {
		if i > 2000 {
			t.Fatal("it never says that nothing plays")
		}
		p.Play(stereo, count(i*2048, 8192))
		select {
		case err = <-failed:
		case <-time.After(2 * time.Millisecond):
		}
	}
	if !errors.Is(err, ErrNoPlayer) {
		t.Errorf("it says %v", err)
	}
	p.Play(stereo, count(0, 8192))
	p.Close()
	if len(failed) != 0 {
		t.Error("it says so again")
	}
}

// TestAShortSoundThatNobodyPlays: it fits in the pipe of a program that ends without having read it, so that nothing
// fails as it is handed over. The next program is tried all the same, also for a sound that comes much later; and with
// none left that is said without another sound.
func TestAShortSoundThatNobodyPlays(t *testing.T) {
	dir := t.TempDir()
	broken := shell(dir, `echo x >> "$1/tried"; exit 1`)
	tried := func() int { b, _ := os.ReadFile(filepath.Join(dir, "tried")); return len(b) / 2 }
	p, failed := player(t, broken, shell(dir, `cat > "$1/heard"`))
	p.Play(stereo, count(0, 400))
	until(t, "the first is tried", func() bool { return tried() == 1 })
	time.Sleep(soon + 100*time.Millisecond)
	want := count(1000, 400)
	p.Play(stereo, want)
	until(t, "the second plays", func() bool { return bytes.Equal(heard(dir), want) })
	if tried() != 1 || len(failed) != 0 {
		t.Errorf("the first was tried %d times, and %d failures told", tried(), len(failed))
	}

	p, failed = player(t, broken)
	p.Play(stereo, count(0, 400))
	select {
	case err := <-failed:
		if !errors.Is(err, ErrNoPlayer) {
			t.Error(err)
		}
	case <-time.After(10 * time.Second):
		t.Error("it never says that nothing plays")
	}
}

func TestAnotherFormatIsAnotherProgram(t *testing.T) {
	dir := t.TempDir()
	p, _ := player(t, shell(dir, `cat > "$1/$2"`))
	at := func(rate string) int { b, _ := os.ReadFile(filepath.Join(dir, rate)); return len(b) }
	p.Play(stereo, count(0, 8192))
	until(t, "the first", func() bool { return at("44100") == 8192 })
	p.Play(remote.Format{Rate: 22050, Channels: 1}, count(0, 4096))
	until(t, "the second", func() bool { return at("22050") == 4096 })
}

// running is whether the program whose number is in the file pid runs.
func running(dir string) bool {
	b, err := os.ReadFile(filepath.Join(dir, "pid"))
	n, _ := strconv.Atoi(strings.TrimSpace(string(b)))
	return err == nil && n > 0 && syscall.Kill(n, 0) == nil
}

// TestNoProgramIsLeft: not after Close, one that takes nothing and one that ignores its end included; nor while
// nothing was played for a while.
func TestNoProgramIsLeft(t *testing.T) {
	for what, script := range map[string]string{
		"one that plays":         `echo $$ > "$1/pid"; exec cat > /dev/null`,
		"one that takes nothing": `trap "" TERM HUP; echo $$ > "$1/pid"; while :; do sleep 0.05; done`,
	} {
		dir := t.TempDir()
		p, _ := player(t, shell(dir, script))
		for range 20 {
			p.Play(stereo, count(0, 8192))
		}
		until(t, what+" runs", func() bool { return running(dir) })
		from := time.Now()
		p.Close()
		p.Close()
		if took := time.Since(from); took > 2*time.Second || running(dir) {
			t.Errorf("%s: closing took %v, and it runs: %v", what, took, running(dir))
		}
	}

	dir := t.TempDir()
	p, _ := player(t, shell(dir, `echo $$ > "$1/pid"; exec cat > /dev/null`))
	p.idle = 50 * time.Millisecond
	p.Play(stereo, count(0, 8192))
	until(t, "it runs", func() bool { return running(dir) })
	until(t, "it ends while nothing is played", func() bool { return !running(dir) })
	p.Play(stereo, count(0, 8192))
	until(t, "it runs again", func() bool { return running(dir) })
}

// TestAProgramEndsWithThePlugin: one that is killed, and so never closes its player.
func TestAProgramEndsWithThePlugin(t *testing.T) {
	if dir := os.Getenv("SOUND_TEST_PLUGIN"); dir != "" { // the plugin that is killed
		p := New(func(error) {})
		p.ways = []way{shell(dir, `trap "" TERM HUP PIPE; echo $$ > "$1/pid"; while :; do sleep 0.05; done`)}
		for {
			p.Play(stereo, count(0, 8192))
			time.Sleep(time.Millisecond)
		}
	}
	dir := t.TempDir()
	cmd := exec.Command(os.Args[0], "-test.run=^"+t.Name()+"$")
	cmd.Env = append(os.Environ(), "SOUND_TEST_PLUGIN="+dir)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	until(t, "it runs", func() bool { return running(dir) })
	_ = cmd.Process.Kill()
	_ = cmd.Wait()
	until(t, "it ends too", func() bool { return !running(dir) })
}
