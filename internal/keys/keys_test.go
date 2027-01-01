package keys

import (
	"testing"

	"github.com/yongjohnlee80/autodoc/plugin"
	"github.com/yongjohnlee80/golib/tui"

	"github.com/yongjohnlee80/autodoc-rdp/remote"
)

// Every ASCII character that is typed has one key, as set 1 of the PC's scancodes has it, and each key is another.
func TestEveryCharacterHasItsKey(t *testing.T) {
	for name, want := range map[string]struct {
		code     byte
		x, shift bool
	}{"a": {0x1e, false, false}, "A": {0x1e, false, true}, "m": {0x32, false, false}, "0": {0x0b, false, false}, ")": {0x0b, false, true},
		"/": {0x35, false, false}, "?": {0x35, false, true}, "`": {0x29, false, false}, "|": {0x2b, false, true}, "]": {0x1b, false, false},
		"Esc": {0x01, false, false}, "Delete": {0x53, true, false}, "Super": {0x5b, true, false}, " ": {0x39, false, false}} {
		if k, shift, ok := Of(name); !ok || k != (remote.Key{Code: want.code, Extended: want.x}) || shift != want.shift {
			t.Errorf("%q is %+v, with Shift %v, %v; want %+v", name, k, shift, ok, want)
		}
	}
	seen := map[remote.Key]string{}
	for r := rune('!'); r <= '~'; r++ {
		k, shift, ok := Of(string(r))
		if !ok {
			t.Errorf("no key types %q", r)
		}
		if was := seen[k]; !shift {
			if was != "" {
				t.Errorf("%q and %q are one key", r, was)
			}
			seen[k] = string(r)
		}
	}
	for _, none := range []string{"", "é", "ab", "Hangul"} {
		if _, _, ok := Of(none); ok {
			t.Errorf("%q has a key", none)
		}
	}
}

// Every key that AutoDoc names is there.
func TestEveryNamedKeyOfAutoDocIsThere(t *testing.T) {
	for c := tui.KeyInsert - 64; c < tui.KeyInsert+256; c++ {
		if n := plugin.KeyName(c); n != "" {
			if _, _, ok := Of(n); !ok {
				t.Errorf("AutoDoc's %q has no key", n)
			}
		}
	}
}
