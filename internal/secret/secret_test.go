package secret

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestThePasswordIsTheFirstLine(t *testing.T) {
	for command, want := range map[string]string{
		`printf 'p w\nnotes\n'`:     "p w",
		`printf 'no newline'`:       "no newline",
		`printf 'dos\r\n'`:          "dos",
		`printf '  kept  \nx'`:      "  kept  ",
		`echo "$(echo nested) 'q'"`: "nested 'q'",
	} {
		if got, err := From(t.Context(), command); err != nil || got != want {
			t.Errorf("%s gave %q, %v; want %q", command, got, err, want)
		}
	}
}

// A command that fails says how, and never what it printed.
func TestAFailureHoldsNothingThatWasPrinted(t *testing.T) {
	for command, want := range map[string]string{
		"echo hunter2; exit 3":              "exit status 3",
		"echo hunter2 >&2; false":           "exit status 1",
		"true":                              "printed nothing",
		"printf '\\nhunter2'":               "printed nothing",
		"yes hunter2 | head -c 200000":      "too much",
		"nosuchcommand-hunter2 2>/dev/null": "exit status 127",
	} {
		_, err := From(t.Context(), command)
		if err == nil || !strings.Contains(err.Error(), want) || strings.Contains(err.Error(), "hunter2") {
			t.Errorf("%s: %v; want %q, and nothing it printed", command, err, want)
		}
	}
}

// Cancelling ends the command, and what it started, at once; so does its time running out.
func TestAnEndedCommandLeavesNothingBehind(t *testing.T) {
	mark := filepath.Join(t.TempDir(), "late")
	command := "(sleep 1; touch " + mark + ") & sleep 30"
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	began := time.Now()
	if _, err := From(ctx, command); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("cancelled: %v", err)
	}
	if _, err := from(t.Context(), command, 100*time.Millisecond); !errors.Is(err, errTooLong) {
		t.Errorf("out of time: %v", err)
	}
	if took := time.Since(began); took > 5*time.Second {
		t.Errorf("it took %v", took)
	}
	time.Sleep(1200 * time.Millisecond)
	if _, err := os.Stat(mark); err == nil {
		t.Error("what the command started went on")
	}
}
