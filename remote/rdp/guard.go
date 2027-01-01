package rdp

import (
	"encoding/binary"
	"fmt"
	"image"

	"github.com/casvisor/gordp/pdu"
)

// A GUARD BEFORE THE DECODERS. A picture's message names its size, and gordp makes room for that much before it
// looks at what came: 34 bytes can ask for gigabytes. gordp shows each message before it decodes it (OnFastPath),
// so that is where a size that no desktop has is refused. The bitmap's layout is [MS-RDPBCGR] 2.2.9.1.1.3.1.2.2's,
// the pointers' 2.2.9.1.1.4.4's and after.
//
// NOTE: two ways round it are left, both for a server that the user agreed to. An update on the slow path is not
// shown, and one that is sent in parts is shown once it is whole, whatever its length. A program that shows
// desktops should bound its own memory (RLIMIT_DATA on Linux).

// mostPictures is how many times the desktop's own pixels one message may draw. Servers send a part of it, or
// it once.
const mostPictures = 4

// check is why data, a message of kind code, is not decoded; nil when it may be. desktop is the desktop's size.
func check(code byte, data []byte, desktop image.Point) error {
	u16 := func(at int) int {
		if at+2 > len(data) {
			return 0
		}
		return int(binary.LittleEndian.Uint16(data[at:]))
	}
	pointer := func(at int) error {
		if w, h := u16(at+6), u16(at+8); w > maxCursor || h > maxCursor {
			return fmt.Errorf("a pointer of %d by %d pixels", w, h)
		}
		return nil
	}
	switch code {
	case pdu.FastPathUpdateBitmap:
		left := mostPictures * desktop.X * desktop.Y
		at := 4 // after the kind and the count
		for range u16(2) {
			w, h, flags, length := u16(at+8), u16(at+10), u16(at+14), u16(at+16)
			at += 18
			const compressed, headless = 0x0001, 0x0400
			if flags&compressed != 0 && flags&headless == 0 {
				length = u16(at + 2) // the compressed header's own, without itself
				at += 8
			}
			if left -= w * h; w > maxSide || h > maxSide || left < 0 {
				return fmt.Errorf("a picture of %d by %d pixels for a desktop of %d by %d", w, h, desktop.X, desktop.Y)
			}
			if at += length; at > len(data) {
				return nil // cut short: gordp says so, having made room for no more than the above
			}
		}
	case pdu.FastPathUpdateColor:
		return pointer(0)
	case pdu.FastPathUpdatePointer, pdu.FastPathUpdateLargePointer:
		return pointer(2) // after the depth
	}
	return nil
}
