package store

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yongjohnlee80/autodoc-rdp/remote"
)

func fresh(t *testing.T) (*Store, string) {
	t.Helper()
	dir := t.TempDir()
	return New(filepath.Join(dir, "config"), filepath.Join(dir, "state")), dir
}

const (
	sumA = remote.Fingerprint("aa11")
	sumB = remote.Fingerprint("bb22")
)

func TestConnectionsAreKeptInOrder(t *testing.T) {
	s, dir := fresh(t)
	if got, err := s.Connections(); err != nil || len(got) != 0 {
		t.Fatalf("before the first: %v, %v", got, err)
	}
	want := []Connection{{Name: "workshop", Address: "192.0.2.20", User: "ana"}, {Name: "office \"pc\"", Address: "office.example.net:3390", User: `OFFICE\ana`, Command: "pass show rdp/office"}}
	if err := s.SetConnections(want); err != nil {
		t.Fatal(err)
	}
	if got, err := s.Connections(); err != nil || !slices.Equal(got, want) {
		t.Errorf("read back %+v, %v", got, err)
	}
	for _, p := range []string{"config/connections.toml"} {
		if info, err := os.Stat(filepath.Join(dir, p)); err != nil || info.Mode().Perm() != 0o600 {
			t.Errorf("%s: %v, %v; want it for the user alone", p, info.Mode(), err)
		}
	}
	if left, _ := filepath.Glob(filepath.Join(dir, "config", ".new-*")); len(left) != 0 {
		t.Errorf("left behind: %v", left)
	}
}

// A machine is known by its address however that is written, and by nothing else.
func TestAMachineIsKnownByItsAddress(t *testing.T) {
	s, _ := fresh(t)
	at := time.Date(2027, 1, 2, 10, 0, 0, 0, time.UTC)
	if err := s.Agree("Workshop.example.net", sumA, at); err != nil {
		t.Fatal(err)
	}
	if err := s.Connected("workshop.example.net:3389", at.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	m, ok, err := s.Known(" workshop.example.net. ")
	if err != nil || !ok || m.Fingerprint != sumA || !m.Since.Equal(at) || !m.Last.Equal(at.Add(time.Hour)) {
		t.Errorf("known: %+v, %v, %v", m, ok, err)
	}
	if _, ok, _ := s.Known("workshop.example.net:3390"); ok {
		t.Error("another port is known too")
	}
	if err := s.Agree("workshop.example.net", sumB, at.Add(2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if m, _, _ := s.Known("workshop.example.net"); m.Fingerprint != sumB || !m.Last.IsZero() {
		t.Errorf("after another certificate was agreed to: %+v", m)
	}
	if err := s.Forget("workshop.example.net"); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := s.Known("workshop.example.net"); ok {
		t.Error("a forgotten machine is known")
	}
	if err := s.Forget("nowhere.example.net"); err != nil {
		t.Error(err)
	}
}

// A file that others may write names commands to run, and machines that get a password: it is refused. So is one
// with a setting that is none, a password above all.
func TestAFileThatIsNotTheUsersAloneIsRefused(t *testing.T) {
	s, dir := fresh(t)
	path := filepath.Join(dir, "config", "connections.toml")
	_ = os.MkdirAll(filepath.Dir(path), 0o700)
	put := func(text string, mode os.FileMode) {
		t.Helper()
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(path, mode); err != nil {
			t.Fatal(err)
		}
	}
	good := "[[connection]]\nname = \"a\"\naddress = \"b\"\nuser = \"c\"\n"
	for _, mode := range []os.FileMode{0o622, 0o660, 0o606} {
		if put(good, mode); mode.Perm()&0o022 != 0 {
			if _, err := s.Connections(); err == nil || !strings.Contains(err.Error(), "changed by others") {
				t.Errorf("mode %o: %v", mode, err)
			}
		}
	}
	put(good, 0o644)
	if got, err := s.Connections(); err != nil || len(got) != 1 {
		t.Errorf("one that others may only read: %v, %v", got, err)
	}
	put(good+"password = \"x\"\n", 0o600)
	if _, err := s.Connections(); err == nil || !strings.Contains(err.Error(), "password") {
		t.Errorf("with a password in it: %v", err)
	}
}

// A file that is a link, into the user's own collection of settings say, stays one.
func TestALinkStaysALink(t *testing.T) {
	s, dir := fresh(t)
	real, link := filepath.Join(dir, "mine.toml"), filepath.Join(dir, "config", "connections.toml")
	_ = os.MkdirAll(filepath.Dir(link), 0o700)
	_ = os.WriteFile(real, nil, 0o600)
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	if err := s.SetConnections([]Connection{{Name: "a", Address: "b", User: "c"}}); err != nil {
		t.Fatal(err)
	}
	if got, err := os.Readlink(link); err != nil || got != real {
		t.Errorf("the link is %q, %v", got, err)
	}
	if got, _ := s.Connections(); len(got) != 1 {
		t.Errorf("read back %v", got)
	}
}

func TestWhatAConnectionNeeds(t *testing.T) {
	for _, c := range []struct {
		c    Connection
		want string
	}{
		{Connection{User: "ana"}, "address"}, {Connection{Address: "b"}, "user"}, {Connection{Address: "a b", User: "ana"}, "no address"},
		{Connection{Address: " B ", User: " ana "}, ""},
	} {
		err := c.c.Valid()
		if c.want == "" && (err != nil || c.c.Name != "B" || c.c.User != "ana") || c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)) {
			t.Errorf("%+v: %v; want %q", c.c, err, c.want)
		}
	}
}
