// Package secret asks a command of the user's for a password.
package secret

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"syscall"
	"time"
)

const (
	// wait is how long the command may take: it may ask for a passphrase of its own first, as pass does.
	wait = time.Minute
	// most is the most a command may print; a password is its first line.
	most = 64 << 10
)

// errors of From, in words for the card. None of them holds anything that the command printed.
var (
	errNothing = errors.New("it printed nothing")
	errTooMuch = errors.New("it printed too much")
	errTooLong = errors.New("it took longer than a minute")
)

// From runs command with the shell, and is the first line that it prints. What it prints is in no error and no
// log. When ctx ends, the command and all that it started end.
func From(ctx context.Context, command string) (string, error) {
	return from(ctx, command, wait)
}

func from(parent context.Context, command string, wait time.Duration) (string, error) {
	ctx, cancel := context.WithTimeout(parent, wait)
	defer cancel()
	cmd := exec.CommandContext(ctx, "sh", "-c", command)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = time.Second // something it started may hold its output open
	out := &bounded{}
	defer out.wipe()
	cmd.Stdout = out
	err := cmd.Run()
	switch {
	case parent.Err() != nil:
		return "", parent.Err()
	case ctx.Err() != nil:
		return "", errTooLong
	case out.over:
		return "", errTooMuch
	}
	if exit := (*exec.ExitError)(nil); errors.As(err, &exit) {
		return "", fmt.Errorf("it ended with %s", exit.ProcessState)
	} else if err != nil {
		return "", err
	}
	line, _, _ := bytes.Cut(out.b, []byte("\n"))
	if p := strings.TrimSuffix(string(line), "\r"); p != "" {
		return p, nil
	}
	return "", errNothing
}

// bounded keeps the first bytes that are written to it.
type bounded struct {
	b    []byte
	over bool
}

func (w *bounded) Write(p []byte) (int, error) {
	if len(w.b)+len(p) > most {
		w.over = true
		return 0, errTooMuch
	}
	w.b = append(w.b, p...)
	return len(p), nil
}

func (w *bounded) wipe() { clear(w.b[:cap(w.b)]) }
