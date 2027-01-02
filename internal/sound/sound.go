//go:build linux

// Package sound plays what another machine plays, by a program of this one: there is no library for it in the
// plugin. The sound goes to the program through a pipe, and what it is to do is fixed here.
package sound

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"sync"
	"syscall"
	"time"

	"github.com/yongjohnlee80/autodoc-rdp/remote"
)

const (
	// most is how much sound waits at most, and kept what is left of it when there is more: a slow moment costs a
	// gap, and not a delay that stays.
	most = 300 * time.Millisecond
	kept = 100 * time.Millisecond
	// longest is how much of one wave is played when it is longer than may wait.
	longest = 500 * time.Millisecond
	// idle is how long a program is kept while nothing is played.
	idle = 30 * time.Second
	// piece is how much is handed over at a time.
	piece = 20 * time.Millisecond
	// pipeSize is the pipe's, in bytes: what is in it can't be dropped any more. 23 ms at 44.1 kHz in stereo.
	pipeSize = 4096
	// soon is how early a program that ends has not played at all: the next one is tried.
	soon = time.Second
)

// A way is a program, and its arguments for a format. Each takes the samples as they are, from its input.
type way func(f remote.Format) []string

// ways are the programs that are tried, in this order: PipeWire's, PulseAudio's and ALSA's.
var ways = []way{
	func(f remote.Format) []string {
		return []string{"pw-cat", "--playback", "--raw", "--rate", strconv.Itoa(f.Rate), "--channels", strconv.Itoa(f.Channels), "--format", "s16", "--latency", "60ms", "-"}
	},
	func(f remote.Format) []string {
		return []string{"paplay", "--raw", "--rate=" + strconv.Itoa(f.Rate), "--channels=" + strconv.Itoa(f.Channels), "--format=s16le", "--latency-msec=60"}
	},
	func(f remote.Format) []string {
		return []string{"aplay", "-q", "-t", "raw", "-f", "S16_LE", "-r", strconv.Itoa(f.Rate), "-c", strconv.Itoa(f.Channels), "--buffer-time=120000", "-"}
	},
}

// ErrNoPlayer is that none of the programs is here, or that none of them plays.
var ErrNoPlayer = errors.New("none of pw-cat, paplay and aplay plays here")

// Player plays what it is given, in its order. Its methods are safe on any goroutine, and none of them waits for
// the sound but Close.
type Player struct {
	failed func(error)
	ways   []way
	idle   time.Duration
	wake   chan struct{}
	over   chan struct{} // closed by Close
	done   chan struct{} // closed once the program has ended after that

	mu     sync.Mutex
	format remote.Format
	waits  []byte // what is still to be handed over
	muted  bool
	begun  bool // the goroutine runs
	closed bool
}

// New is a Player; nothing runs before the first sound. failed is called once, on a goroutine of the Player's, if
// nothing here can play: then all is dropped.
func New(failed func(error)) *Player {
	return &Player{failed: failed, ways: ways, idle: idle, wake: make(chan struct{}, 1), over: make(chan struct{}), done: make(chan struct{})}
}

// Play plays pcm after what it was given before. It never waits: what is late is dropped, the oldest first.
func (p *Player) Play(f remote.Format, pcm []byte) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed || p.muted || f.Frame() <= 0 || f.Rate <= 0 {
		return
	}
	if f != p.format {
		p.format, p.waits = f, nil
	}
	p.waits = append(p.waits, pcm...)
	if len(p.waits) > bytesOf(f, most) { // a wave that is longer than that by itself is no late one
		keep := max(bytesOf(f, kept), min(len(pcm), bytesOf(f, longest)))
		p.waits = append([]byte(nil), p.waits[len(p.waits)-min(keep, len(p.waits)):]...)
	}
	if !p.begun {
		p.begun = true
		go p.run()
	}
	select {
	case p.wake <- struct{}{}:
	default:
	}
}

// Mute drops what waits and what comes, or plays again from now on.
func (p *Player) Mute(on bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.muted = on; on {
		p.waits = nil
	}
}

// Close ends the program, and waits until it has.
func (p *Player) Close() {
	p.mu.Lock()
	first, begun := !p.closed, p.begun
	p.closed, p.waits = true, nil
	p.mu.Unlock()
	if first {
		close(p.over)
	}
	if begun {
		<-p.done
	}
}

// bytesOf is how many bytes d lasts, in whole samples.
func bytesOf(f remote.Format, d time.Duration) int {
	return int(int64(f.Rate)*int64(d)/int64(time.Second)) * f.Frame()
}

// next takes what is to be handed over next; none while nothing waits.
func (p *Player) next() (f remote.Format, pcm []byte) {
	p.mu.Lock()
	defer p.mu.Unlock()
	n := min(len(p.waits), bytesOf(p.format, piece))
	pcm, p.waits = p.waits[:n:n], p.waits[n:]
	return p.format, pcm
}

// run hands the sound over, to one program after another if one does not play.
func (p *Player) run() {
	defer close(p.done)
	runtime.LockOSThread() // and never unlocked: a program ends with the thread that started it (start)
	var (
		now *program
		f   remote.Format
		way int
	)
	defer func() { now.end() }()
	// retire ends now, and passes its way over when it has not played
	retire := func() {
		if now.end(); now.ended.Sub(now.since) < soon {
			way++
		}
		now = nil
	}
	quiet := time.NewTimer(p.idle)
	defer quiet.Stop()
	for {
		select {
		case <-p.over:
			return
		default:
		}
		if way == len(p.ways) {
			p.mu.Lock()
			p.closed, p.waits = true, nil
			p.mu.Unlock()
			p.failed(ErrNoPlayer)
			return
		}
		want, pcm := p.next()
		if len(pcm) == 0 {
			var gone <-chan struct{}
			var late <-chan time.Time
			if now != nil {
				quiet.Reset(p.idle)
				gone, late = now.gone, quiet.C
			}
			select {
			case <-p.wake:
			case <-gone: // a short sound fits in the pipe of a program that plays nothing: only its end tells
				retire()
			case <-late:
				now.end()
				now = nil
			case <-p.over:
			}
			continue
		}
		if now != nil && want != f {
			now.end()
			now = nil
		}
		if now == nil {
			var err error
			if now, err = start(p.ways[way](want), p.over); err != nil {
				now, way = nil, way+1
				p.back(want, pcm)
				continue
			}
			f = want
		}
		if _, err := now.to.Write(pcm); err != nil {
			select {
			case <-p.over: // Close ended the write
				return
			default:
				retire()
			}
		}
	}
}

// back puts pcm, which next gave, before what waits, for the next program.
func (p *Player) back(f remote.Format, pcm []byte) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if f == p.format && !p.muted && !p.closed {
		p.waits = append(pcm[:len(pcm):len(pcm)], p.waits...)
	}
}

// program is one that runs.
type program struct {
	cmd   *exec.Cmd
	to    *os.File
	since time.Time
	ended time.Time // once gone is closed
	gone  chan struct{}
}

// start starts args[0], found on the PATH. When over closes, a write to it ends. The program ends with the calling
// thread.
func start(args []string, over <-chan struct{}) (*program, error) {
	from, to, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	defer from.Close()
	if c, err := to.SyscallConn(); err == nil { // a smaller pipe is a shorter delay; the usual one works too
		const setPipeSize = 1031 // F_SETPIPE_SZ
		_ = c.Control(func(fd uintptr) { _, _, _ = syscall.Syscall(syscall.SYS_FCNTL, fd, setPipeSize, pipeSize) })
	}
	cmd := exec.Command(args[0], args[1:]...)
	cmd.Stdin = from                                                   // and nothing of what it says: the plugin's own output is AutoDoc's protocol
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL} // also when the plugin ends without Close
	if err := cmd.Start(); err != nil {
		_ = to.Close()
		return nil, fmt.Errorf("starting %s: %w", args[0], err)
	}
	p := &program{cmd: cmd, to: to, since: time.Now(), gone: make(chan struct{})}
	go func() {
		_ = cmd.Wait()
		p.ended = time.Now()
		close(p.gone)
	}()
	go func() {
		select {
		case <-over:
			_ = to.SetWriteDeadline(time.Now()) // a program that does not read holds nobody up
		case <-p.gone:
		}
	}()
	return p, nil
}

// end ends the program: what it has is not worth a wait.
func (p *program) end() {
	if p == nil {
		return
	}
	_ = p.to.Close()
	_ = p.cmd.Process.Kill()
	<-p.gone
}
