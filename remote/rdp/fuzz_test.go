package rdp

import (
	"bytes"
	"image"
	"io"
	"testing"

	"github.com/casvisor/gordp/bitmap"
	"github.com/casvisor/gordp/mcs"
	"github.com/casvisor/gordp/pdu"
	"github.com/casvisor/gordp/tpkt"
	"github.com/casvisor/gordp/x224"
)

// WHAT A HOSTILE SERVER CAN SEND. Once a session is open, gordp reads its framing in a goroutine of its own,
// where a panic ends the whole program: FuzzReceive looks for one there. What is in the frames is decoded where
// read catches a panic; FuzzBitmap looks for those all the same, and for what never ends.

type readOnly struct{ io.Reader }

func (readOnly) Write(b []byte) (int, error) { return len(b), nil }

func FuzzReceive(f *testing.F) {
	f.Add([]byte{3, 0, 0, 14, 2, 0xf0, 0x80, 0x68, 0, 1, 3, 0xeb, 0x70, 0}) // a Send Data Indication with nothing in it
	f.Add([]byte{3, 0, 0, 9, 2, 0xf0, 0x80, 0x21, 0x80})                    // the server says goodbye
	f.Add([]byte{0, 5, 1, 2, 3, 0, 0x80, 6, 1, 2, 3})                       // two fast-path frames, short and long
	f.Fuzz(func(t *testing.T, sent []byte) {
		l := mcs.New(x224.New(tpkt.New(readOnly{bytes.NewReader(sent)})))
		for range len(sent) + 1 {
			if _, _, err := l.Receive(); err != nil {
				return
			}
		}
		t.Error("it read more frames than there are bytes")
	})
}

// FuzzPicture decodes what check lets through, for a desktop of 640 by 480: in bounded memory, and never with a
// picture that has fewer pixels than it says.
func FuzzPicture(f *testing.F) {
	f.Add([]byte{1, 0, 1, 0, 0, 0, 0, 0, 1, 0, 0, 0, 2, 0, 1, 0, 32, 0, 0, 0, 8, 0, 1, 2, 3, 4, 5, 6, 7, 8}) // 2 by 1, as it is
	f.Add([]byte{1, 0, 1, 0, 0, 0, 0, 0, 3, 0, 3, 0, 4, 0, 4, 0, 32, 0, 1, 4, 3, 0, 0x10, 0, 0})             // 4 by 4, planar
	f.Add([]byte("000000000000000Z\x10\x0017\x03\x00\x10\x000"))                                             // 25 bytes that say 12336 by 23088
	desktop := image.Pt(640, 480)
	f.Fuzz(func(t *testing.T, sent []byte) {
		if check(pdu.FastPathUpdateBitmap, sent, desktop) != nil {
			return
		}
		rects, err := bitmap.ParseBitmapUpdate(sent)
		if err != nil {
			return
		}
		pixels := 0
		for _, r := range rects {
			pixels += r.Width * r.Height
			if len(r.RGBA) != 4*r.Width*r.Height {
				t.Errorf("%d by %d pixels in %d bytes", r.Width, r.Height, len(r.RGBA))
			}
		}
		if pixels > mostPictures*desktop.X*desktop.Y {
			t.Errorf("%d pixels were let through", pixels)
		}
	})
}

func TestCheck(t *testing.T) {
	rect := func(w, h, flags, length int, body ...byte) []byte {
		b := []byte{1, 0, 1, 0}
		for _, v := range []int{0, 0, 0, 0, w, h, 32, flags, length} {
			b = append(b, byte(v), byte(v>>8))
		}
		return append(b, body...)
	}
	two := rect(640, 480, 0x401, 1, 0)
	two[2] = 5 // five of them, of which one is there: what is missing is for gordp to say
	many := append([]byte{1, 0, 5, 0}, bytes.Repeat(rect(640, 480, 0x401, 1, 0)[4:], 5)...)
	headed := append([]byte{1, 0, 2, 0}, append(rect(64, 64, 1, 99, 0, 0, 1, 0, 0, 0, 0, 0, 9)[4:], rect(9000, 1, 0, 0)[4:]...)...)
	for name, c := range map[string]struct {
		code byte
		data []byte
		ok   bool
	}{
		"a tile":                              {pdu.FastPathUpdateBitmap, rect(64, 64, 0x401, 1, 0), true},
		"the whole desktop":                   {pdu.FastPathUpdateBitmap, rect(640, 480, 0x401, 1, 0), true},
		"cut short":                           {pdu.FastPathUpdateBitmap, two, true},
		"nothing":                             {pdu.FastPathUpdateBitmap, nil, true},
		"more than a desktop can be":          {pdu.FastPathUpdateBitmap, rect(9000, 1, 0x401, 1, 0), false},
		"far more than this desktop":          {pdu.FastPathUpdateBitmap, rect(8000, 8000, 0x401, 1, 0), false},
		"the desktop, five times":             {pdu.FastPathUpdateBitmap, many, false},
		"a large one after one with a header": {pdu.FastPathUpdateBitmap, headed, false},
		"a pointer":                           {pdu.FastPathUpdatePointer, []byte{32, 0, 0, 0, 1, 0, 1, 0, 32, 0, 32, 0}, true},
		"a huge pointer":                      {pdu.FastPathUpdatePointer, []byte{32, 0, 0, 0, 1, 0, 1, 0, 0, 2, 32, 0}, false},
		"a huge pointer of the old kind":      {pdu.FastPathUpdateColor, []byte{0, 0, 1, 0, 1, 0, 32, 0, 0, 255}, false},
		"a kind it does not know":             {pdu.FastPathUpdatePointerNull, rect(9000, 9000, 0, 0), true},
	} {
		if err := check(c.code, c.data, image.Pt(640, 480)); (err == nil) != c.ok {
			t.Errorf("%s: %v", name, err)
		}
	}
}
