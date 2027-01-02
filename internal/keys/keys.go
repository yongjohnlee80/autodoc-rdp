// Package keys finds the key that a US keyboard has for what AutoDoc calls a key.
package keys

import (
	"unicode/utf8"

	"github.com/yongjohnlee80/autodoc-rdp/remote"
)

// The modifiers, by the names AutoDoc gives them.
const (
	Ctrl  = "Ctrl"
	Alt   = "Alt"
	Shift = "Shift"
	Super = "Super"
)

// named are the keys that type nothing, and Space; x are those with the prefix E0.
var (
	named = map[string]byte{
		"Esc": 0x01, "Backspace": 0x0e, "Tab": 0x0f, "Enter": 0x1c, Ctrl: 0x1d, Shift: 0x2a, Alt: 0x38, " ": 0x39,
		"F1": 0x3b, "F2": 0x3c, "F3": 0x3d, "F4": 0x3e, "F5": 0x3f, "F6": 0x40, "F7": 0x41, "F8": 0x42, "F9": 0x43, "F10": 0x44,
		"F11": 0x57, "F12": 0x58,
	}
	x = map[string]byte{
		"Home": 0x47, "Up": 0x48, "PageUp": 0x49, "Left": 0x4b, "Right": 0x4d, "End": 0x4f, "Down": 0x50, "PageDown": 0x51,
		"Insert": 0x52, "Delete": 0x53, Super: 0x5b,
	}
)

// rows are the keys that type, by what they type without and with Shift, from the scancode first on.
var rows = []struct {
	first          byte
	plain, shifted string
}{
	{0x02, "1234567890-=", "!@#$%^&*()_+"},
	{0x10, "qwertyuiop[]", "QWERTYUIOP{}"},
	{0x1e, "asdfghjkl;'`", "ASDFGHJKL:\"~"},
	{0x2b, `\zxcvbnm,./`, `|ZXCVBNM<>?`},
}

var typed = func() map[rune]stroke {
	m := map[rune]stroke{}
	for _, r := range rows {
		for i := range len(r.plain) {
			k := remote.Key{Code: r.first + byte(i)}
			m[rune(r.plain[i])] = stroke{k, false}
			m[rune(r.shifted[i])] = stroke{k, true}
		}
	}
	return m
}()

type stroke struct {
	key     remote.Key
	shifted bool
}

// Of is the key that name is, and whether it takes Shift to type that; false for one a US keyboard has not.
func Of(name string) (k remote.Key, shifted, ok bool) {
	if c, ok := named[name]; ok {
		return remote.Key{Code: c}, false, true
	}
	if c, ok := x[name]; ok {
		return remote.Key{Code: c, Extended: true}, false, true
	}
	r, n := utf8.DecodeRuneInString(name)
	if n == 0 || n != len(name) {
		return remote.Key{}, false, false
	}
	s, ok := typed[r]
	return s.key, s.shifted, ok
}
