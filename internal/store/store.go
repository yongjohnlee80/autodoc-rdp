// Package store keeps the connections and the certificates of the machines the user agreed to, in two files:
// what the user writes (connections.toml) and what the plugin found out (known.toml). There is no password in
// either, and no place for one.
package store

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/BurntSushi/toml"

	"github.com/yongjohnlee80/autodoc-rdp/remote"
)

// Connection is a machine as the user calls it.
type Connection struct {
	Name    string `toml:"name"`
	Address string `toml:"address"`
	User    string `toml:"user"`
	// Command prints the password on its first line, as `pass show …` does; "" has the card ask for it.
	Command string `toml:"password_command,omitempty"`
}

// Target is who signs in, and where.
func (c Connection) Target() remote.Target { return remote.Target{Addr: c.Address, User: c.User} }

// Machine is what is known of the machine at an address, as [remote.Address] writes it.
type Machine struct {
	Address     string             `toml:"address"`
	Fingerprint remote.Fingerprint `toml:"fingerprint"`
	Since       time.Time          `toml:"since"`
	Last        time.Time          `toml:"last_connected,omitzero"`
	// Silent is that the user turned the machine's sound off.
	Silent bool `toml:"sound_off,omitempty"`
}

// Store is the two files. It reads them afresh each time, so that an edit made by hand counts at once. One
// goroutine uses it.
type Store struct{ connections, known string }

// New is the store in the folders given: the user's settings, and the program's state.
func New(config, state string) *Store {
	return &Store{connections: filepath.Join(config, "connections.toml"), known: filepath.Join(state, "known.toml")}
}

// Default is the store in the user's own folders.
func Default() (*Store, error) {
	config, err := os.UserConfigDir()
	if err != nil {
		return nil, err
	}
	state := os.Getenv("XDG_STATE_HOME")
	if !filepath.IsAbs(state) {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, err
		}
		state = filepath.Join(home, ".local", "state")
	}
	return New(filepath.Join(config, "autodoc-rdp"), filepath.Join(state, "autodoc-rdp")), nil
}

type connectionsFile struct {
	Connection []Connection `toml:"connection"`
}

type knownFile struct {
	Machine []Machine `toml:"machine"`
}

// Connections are the connections, in the file's order.
func (s *Store) Connections() ([]Connection, error) {
	var f connectionsFile
	return f.Connection, read(s.connections, &f, &f.Connection)
}

// SetConnections replaces them.
func (s *Store) SetConnections(cs []Connection) error {
	return write(s.connections, "# The connections of AutoDoc's remote desktop. No password belongs here: password_command\n"+
		"# names a command that prints it, such as \"pass show rdp/office\".\n\n", connectionsFile{cs})
}

// Known is what is known of the machine at addr; false for one that the user never agreed to.
func (s *Store) Known(addr string) (Machine, bool, error) {
	ms, err := s.machines()
	if err != nil {
		return Machine{}, false, err
	}
	if i := at(ms, addr); i >= 0 {
		return ms[i], true, nil
	}
	return Machine{}, false, nil
}

// Agree notes that the user agreed to the machine at addr by its certificate sum, in place of any before.
func (s *Store) Agree(addr string, sum remote.Fingerprint, now time.Time) error {
	return s.change(addr, func(m *Machine) { m.Fingerprint, m.Since, m.Last = sum, now, time.Time{} })
}

// Connected notes when the machine at addr was last signed in to.
func (s *Store) Connected(addr string, now time.Time) error {
	return s.change(addr, func(m *Machine) { m.Last = now })
}

// SetSilent notes whether the sound of the machine at addr is turned off.
func (s *Store) SetSilent(addr string, silent bool) error {
	return s.change(addr, func(m *Machine) { m.Silent = silent })
}

// Forget drops what is known of the machine at addr.
func (s *Store) Forget(addr string) error {
	ms, err := s.machines()
	if err != nil {
		return err
	}
	i := at(ms, addr)
	if i < 0 {
		return nil
	}
	return write(s.known, "", knownFile{slices.Delete(ms, i, i+1)})
}

func (s *Store) change(addr string, how func(*Machine)) error {
	ms, err := s.machines()
	if err != nil {
		return err
	}
	i := at(ms, addr)
	if i < 0 {
		ms, i = append(ms, Machine{Address: canonical(addr)}), len(ms)
	}
	how(&ms[i])
	return write(s.known, "", knownFile{ms})
}

func (s *Store) machines() ([]Machine, error) {
	var f knownFile
	return f.Machine, read(s.known, &f, &f.Machine)
}

func at(ms []Machine, addr string) int {
	addr = canonical(addr)
	return slices.IndexFunc(ms, func(m Machine) bool { return canonical(m.Address) == addr })
}

// canonical is addr in its one form, or as it is when it has none: then it is nobody else's.
func canonical(addr string) string {
	if a, err := remote.Address(addr); err == nil {
		return a
	}
	return addr
}

// Valid is why c can't be saved, in words for its form; nil when it can.
func (c *Connection) Valid() error {
	c.Name, c.Address, c.User, c.Command = strings.TrimSpace(c.Name), strings.TrimSpace(c.Address), strings.TrimSpace(c.User), strings.TrimSpace(c.Command)
	switch {
	case c.Address == "":
		return errors.New("It needs an address.")
	case c.User == "":
		return errors.New("It needs a user.")
	}
	if _, err := remote.Address(c.Address); err != nil {
		return fmt.Errorf("That is no address: %q.", c.Address)
	}
	if c.Name == "" {
		c.Name = c.Address
	}
	return nil
}

// read reads the file at path into f, whose part is list; a missing file is an empty one. It refuses a file that
// somebody else may have written: it names a command that is run, and the machines that get a password.
func read[T any](path string, f any, list *[]T) error {
	file, err := open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer file.Close()
	md, err := toml.NewDecoder(file).Decode(f)
	if err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	if left := md.Undecoded(); len(left) > 0 {
		return fmt.Errorf("%s: %q is no setting here", path, left[0].String())
	}
	return nil
}

// open opens the file at path, which nobody else can have written or put there: it and its folder are the user's,
// and only the user can change them. A link's own folder is held to that as well. What is looked at is the file that
// is then read, and not one that took its place.
func open(path string) (*os.File, error) {
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return nil, err
	}
	for _, dir := range slices.Compact([]string{filepath.Dir(path), filepath.Dir(real)}) {
		info, err := os.Stat(dir)
		if err != nil {
			return nil, err
		}
		if err := ours(dir, info, os.Geteuid()); err != nil {
			return nil, err
		}
	}
	file, err := os.Open(real)
	if err != nil {
		return nil, err
	}
	info, err := file.Stat()
	if err == nil {
		err = ours(path, info, os.Geteuid())
	}
	if err != nil {
		file.Close()
		return nil, err
	}
	return file, nil
}

// ours is why what info tells of may have been written by somebody other than the user uid; nil when it can't.
// What root owns is no worse: root may do anything.
func ours(path string, info fs.FileInfo, uid int) error {
	if s, ok := info.Sys().(*syscall.Stat_t); !ok || int(s.Uid) != uid && s.Uid != 0 {
		return fmt.Errorf("%s belongs to another user: make it yours, or remove it", path)
	}
	if mode := info.Mode().Perm(); mode&0o022 != 0 {
		return fmt.Errorf("%s can be changed by others (mode %#o): make it yours alone, with chmod go-w", path, mode)
	}
	return nil
}

// write replaces the file at path with v, whole or not at all, for the user's eyes alone.
func write(path, head string, v any) error {
	b := bytes.NewBufferString(head)
	if err := toml.NewEncoder(b).Encode(v); err != nil {
		return err
	}
	if real, err := filepath.EvalSymlinks(path); err == nil {
		path = real // a link, to the user's own collection of settings say, stays one
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	t, err := os.CreateTemp(dir, ".new-*") // mode 0600
	if err != nil {
		return err
	}
	defer os.Remove(t.Name())
	_, err = t.Write(b.Bytes())
	if err = errors.Join(err, t.Sync(), t.Close()); err != nil {
		return err
	}
	return os.Rename(t.Name(), path)
}
