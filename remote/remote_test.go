package remote

import (
	"strings"
	"testing"
)

func TestAddress(t *testing.T) {
	for in, want := range map[string]string{
		"workshop": "workshop:3389", " Workshop.Example.NET. ": "workshop.example.net:3389", "workshop:3390": "workshop:3390", "workshop:03389": "workshop:3389",
		"192.0.2.20": "192.0.2.20:3389", "2001:DB8::1": "[2001:db8::1]:3389", "[2001:db8::1]:3390": "[2001:db8::1]:3390", "[2001:db8:0::1]": "[2001:db8::1]:3389",
		"": "", "  ": "", ":3389": "", "a b": "", "ana@workshop": "", "a/b": "", "workshop:0": "", "workshop:70000": "", "workshop:x": "", "a:b:c": "",
	} {
		got, err := Address(in)
		if got != want || (err == nil) != (want != "") {
			t.Errorf("Address(%q) = %q, %v; want %q", in, got, err, want)
		}
		if again, _ := Address(got); want != "" && again != got {
			t.Errorf("Address(%q) = %q: its own form is not kept", got, again)
		}
	}
}

func TestFingerprint(t *testing.T) {
	hex := strings.Repeat("7c1e", 16)
	f, err := ParseFingerprint(" 7C:1E " + strings.Repeat("7c1e", 15))
	if err != nil || string(f) != hex {
		t.Fatalf("%q, %v", f, err)
	}
	if again, err := ParseFingerprint(f.String()); again != f || err != nil || !strings.HasPrefix(f.String(), "7C:1E:7C") {
		t.Errorf("shown as %q, read back as %q, %v", f, again, err)
	}
	for _, bad := range []string{"", "00", hex + "00", strings.Repeat("g", 64)} {
		if got, err := ParseFingerprint(bad); err == nil {
			t.Errorf("ParseFingerprint(%q) = %q", bad, got)
		}
	}
}
