package rdp

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/yongjohnlee80/autodoc-rdp/remote"
)

// told notes what a sound answers and lets hear.
type told struct {
	sound
	sent  [][]byte
	heard []string
}

func newTold() *told {
	t := &told{}
	t.send = func(m []byte) { t.sent = append(t.sent, m) }
	t.hear = func(f remote.Format, pcm []byte) {
		t.heard = append(t.heard, fmt.Sprintf("%d/%d:%s", f.Rate, f.Channels, pcm))
	}
	return t
}

// offer is a server's list. Each format is tag, channels, rate, bits and how many extra bytes it has.
func offer(version uint16, formats ...[5]int) []byte {
	b := make([]byte, 20)
	le.PutUint16(b[14:], uint16(len(formats)))
	le.PutUint16(b[17:], version)
	for _, f := range formats {
		x := make([]byte, formatSize+f[4])
		le.PutUint16(x, uint16(f[0]))
		le.PutUint16(x[2:], uint16(f[1]))
		le.PutUint32(x[4:], uint32(f[2]))
		le.PutUint16(x[12:], uint16(f[1]*f[3]/8))
		le.PutUint16(x[14:], uint16(f[3]))
		le.PutUint16(x[16:], uint16(f[4]))
		b = append(b, x...)
	}
	return sndMessage(sndFormats, b)
}

var cdFormat = [5]int{pcm, 2, 44100, 16, 0}

// begin is a wave's beginning, and whole a wave in one message. Both are in the format no, with the number 9.
func begin(no byte, first string) []byte {
	return sndMessage(sndWaveInfo, append([]byte{0x34, 0x12, no, 0, 9, 0, 0, 0}, first...))
}
func whole(no byte, data string) []byte {
	return sndMessage(sndWave, append([]byte{0x34, 0x12, no, 0, 9, 0, 0, 0, 1, 2, 3, 4}, data...))
}

// TestTheBestFormatIsAskedFor: of those that a player here takes, and no other, wherever it stands in the list.
func TestTheBestFormatIsAskedFor(t *testing.T) {
	s := newTold()
	if err := s.message(offer(5, [5]int{0x69, 2, 44100, 4, 2}, [5]int{pcm, 1, 48000, 16, 0}, [5]int{pcm, 2, 22050, 16, 0}, cdFormat,
		[5]int{pcm, 2, 44100, 8, 0}, [5]int{pcm, 6, 48000, 16, 0}, [5]int{pcm, 2, 192000, 16, 0})); err != nil {
		t.Fatal(err)
	}
	if want := []string{"44100/2:"}; !slices.Equal(s.heard, want) {
		t.Errorf("agreed on %q, want %q", s.heard, want)
	}
	if len(s.sent) != 1 || s.sent[0][0] != sndFormats || len(s.sent[0]) != soundHead+formatSize || le.Uint16(s.sent[0][18:]) != 1 || le.Uint32(s.sent[0][28:]) != 44100 {
		t.Errorf("answered %x", s.sent)
	}

	// a newer server is told of the quality too; an old one would not know the message
	s = newTold()
	_ = s.message(offer(6, cdFormat))
	if len(s.sent) != 2 || s.sent[1][0] != sndQuality {
		t.Errorf("answered %x", s.sent)
	}
	// and one with nothing to play gets no answer, and sends nothing
	s = newTold()
	if err := s.message(offer(5, [5]int{0x69, 2, 44100, 4, 0})); err != nil || len(s.sent)+len(s.heard) != 0 {
		t.Errorf("%v: answered %x, and told %q", err, s.sent, s.heard)
	}
}

// TestAWaveIsHeardAndConfirmed: one in two messages, whose first four bytes came with its beginning, and a whole one.
// Half a sample at the end is no sound.
func TestAWaveIsHeardAndConfirmed(t *testing.T) {
	s := newTold()
	for _, m := range [][]byte{offer(8, cdFormat), sndMessage(sndTraining, []byte{1, 2, 3, 4, 5, 6}), begin(0, "abcd"), []byte("\x00\x00\x00\x00efghij"),
		sndMessage(0x03, []byte("a loudness")), whole(0, "ABCDEFGH")} {
		if err := s.message(m); err != nil {
			t.Fatal(err)
		}
	}
	if want := []string{"44100/2:", "44100/2:abcdefgh", "44100/2:ABCDEFGH"}; !slices.Equal(s.heard, want) {
		t.Errorf("heard %q, want %q", s.heard, want)
	}
	confirm := "05000400" + "34120900"
	if got := fmt.Sprintf("%x", s.sent[2:]); got != "[0600040001020304 "+confirm+" "+confirm+"]" {
		t.Errorf("answered %s", got)
	}
}

// TestASoundThatCantBe ends the session, and isn't taken for a line that was lost.
func TestASoundThatCantBe(t *testing.T) {
	many := offer(5, cdFormat)
	le.PutUint16(many[18:], 9)
	extra := offer(5, cdFormat)
	le.PutUint16(extra[len(extra)-2:], 500)
	agreed := offer(5, cdFormat)
	for what, ms := range map[string][][]byte{
		"no header":                     {{7, 0}},
		"a list that is cut short":      {many},
		"a format that is cut short":    {extra},
		"a list without its head":       {{7, 0, 2, 0, 1, 1}},
		"a wave before the list":        {whole(0, "abcd")},
		"a wave in another format":      {agreed, whole(1, "abcd")},
		"a beginning in another format": {agreed, begin(1, "abcd"), []byte("0000")},
		"a beginning that is cut short": {agreed, sndMessage(sndWaveInfo, []byte{1, 2, 3, 4})},
		"a wave without its first four": {agreed, begin(0, "abcd"), []byte("000")},
		"a training that is cut short":  {sndMessage(sndTraining, []byte{1})},
		"a wave that is too long":       {agreed, begin(0, "abcd"), make([]byte, mostSound+1)},
	} {
		s := newTold()
		var err error
		for i, m := range ms {
			if err = s.message(m); err != nil && i < len(ms)-1 {
				t.Errorf("%s: %v, too early", what, err)
			}
		}
		if !errors.Is(err, errSound) {
			t.Errorf("%s: %v", what, err)
		}
		for _, h := range s.heard {
			if !strings.HasSuffix(h, ":") {
				t.Errorf("%s: heard %q", what, h)
			}
		}
	}
}

// FuzzSound: whatever a server sends, what is heard is whole samples of a format that was asked for, and no more than
// was sent.
func FuzzSound(f *testing.F) {
	f.Add(offer(8, cdFormat), begin(0, "abcd"), []byte("0000efgh"))
	f.Add(offer(5, [5]int{pcm, 1, 8000, 16, 3}), whole(0, "abcdef"), []byte{})
	f.Fuzz(func(t *testing.T, a, b, c []byte) {
		got, sent := 0, len(a)+len(b)+len(c)
		s := sound{send: func([]byte) {}}
		s.hear = func(f remote.Format, pcm []byte) {
			if got += len(pcm); f.Frame() < 2 || f.Frame() > 4 || f.Rate < 8000 || f.Rate > 48000 || len(pcm)%f.Frame() != 0 {
				t.Errorf("heard %d bytes in %+v", len(pcm), f)
			}
		}
		for _, m := range [][]byte{a, b, c} {
			if s.message(m) != nil {
				break
			}
		}
		if got > sent {
			t.Errorf("heard %d bytes of %d", got, sent)
		}
	})
}
