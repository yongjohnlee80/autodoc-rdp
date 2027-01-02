package rdp

import (
	"encoding/binary"
	"errors"
	"fmt"

	"github.com/yongjohnlee80/autodoc-rdp/remote"
)

// THE SOUND THERE, [MS-RDPEA] over the static channel rdpsnd. The server says what it can send, and is answered
// with the one format that is wanted. It then sends waves, and is told of each that it came: it paces itself by
// that. What is heard of a wave is the program's business: one that it drops was received all the same.

// soundChannel is the channel's name.
const soundChannel = "rdpsnd"

// The messages, by their first byte.
const (
	sndWaveInfo = 0x02 // how a wave begins; the rest is the next message
	sndConfirm  = 0x05
	sndTraining = 0x06
	sndFormats  = 0x07
	sndQuality  = 0x0c
	sndWave     = 0x0d // a whole one
)

const (
	sndHeader  = 4              // the kind, a byte of nothing, and the length of what follows, in 16 bits
	sndVersion = 8              // of the protocol, as Windows 8 has it
	mostSound  = 1<<16 + 1<<5   // the longest message: what 16 bits can say, and room for the headers
	pcm        = 1              // WAVE_FORMAT_PCM
	formatSize = 18             // of an AUDIO_FORMAT without its extra bytes
	alive      = 1              // TSSNDCAPS_ALIVE: something is played here
	soundHead  = sndHeader + 20 // what comes before the list of formats, with the header
)

var le = binary.LittleEndian

// sound is the channel's state. It is the pump's.
type sound struct {
	send func(message []byte)
	// hear is Events.Sound
	hear   func(f remote.Format, pcm []byte)
	format remote.Format
	agreed bool
	begun  []byte // a wave's beginning, whose rest is the next message
}

// errSound is a message that can't be what it says.
var errSound = errors.New("a sound that can't be")

// message takes one message of the server's. One that is unknown is skipped.
func (s *sound) message(d []byte) error {
	if len(d) > mostSound {
		return fmt.Errorf("%w: %d bytes", errSound, len(d))
	}
	if begun := s.begun; begun != nil {
		s.begun = nil
		if len(d) < 4 {
			return fmt.Errorf("%w: a wave of %d bytes", errSound, len(d))
		}
		copy(d, begun[12:16]) // the wave's first four bytes came with its beginning, and here is room for them
		return s.wave(begun, d)
	}
	if len(d) < sndHeader {
		return fmt.Errorf("%w: %d bytes", errSound, len(d))
	}
	short := func(n int) error {
		if len(d) < n {
			return fmt.Errorf("%w: message %#x of %d bytes", errSound, d[0], len(d))
		}
		return nil
	}
	switch d[0] {
	case sndFormats:
		if err := short(soundHead); err != nil {
			return err
		}
		return s.agree(d)
	case sndTraining: // how long the way takes: the same stamp and size go back
		if err := short(8); err != nil {
			return err
		}
		s.send(sndMessage(sndTraining, d[4:8]))
	case sndWaveInfo:
		if err := short(16); err != nil {
			return err
		}
		s.begun = append([]byte(nil), d[:16]...)
	case sndWave:
		if err := short(16); err != nil {
			return err
		}
		return s.wave(d, d[16:])
	}
	return nil
}

// agree answers the server's list with the one format that is wanted. It answers nothing when there is none: no
// sound comes then.
func (s *sound) agree(d []byte) error {
	var best remote.Format
	var raw []byte
	at := soundHead
	for i := range int(le.Uint16(d[18:])) {
		if at+formatSize > len(d) {
			return fmt.Errorf("%w: %d formats, of which %d are there", errSound, le.Uint16(d[18:]), i)
		}
		f := d[at:]
		end := formatSize + int(le.Uint16(f[16:]))
		if end > len(f) {
			return fmt.Errorf("%w: a format of %d bytes", errSound, end)
		}
		if x, ok := playable(f); ok && better(x, best) {
			best, raw = x, f[:formatSize]
		}
		at += end
	}
	if s.agreed = raw != nil; !s.agreed {
		return nil
	}
	s.format = best
	answer := make([]byte, soundHead-sndHeader, soundHead-sndHeader+formatSize)
	le.PutUint32(answer, alive)
	le.PutUint16(answer[14:], 1)
	le.PutUint16(answer[17:], sndVersion)
	answer = append(answer, raw...)
	le.PutUint16(answer[len(answer)-2:], 0) // no extra bytes
	s.send(sndMessage(sndFormats, answer))
	if le.Uint16(d[21:]) >= 6 { // a server that asks for it waits for it
		s.send(sndMessage(sndQuality, []byte{2, 0, 0, 0})) // the best there is
	}
	s.hear(s.format, nil)
	return nil
}

// playable is the format f when a player here takes it: 16 bits, one channel or two.
func playable(f []byte) (remote.Format, bool) {
	x := remote.Format{Channels: int(le.Uint16(f[2:])), Rate: int(le.Uint32(f[4:]))}
	return x, le.Uint16(f) == pcm && le.Uint16(f[14:]) == 16 && (x.Channels == 1 || x.Channels == 2) && x.Rate >= 8000 && x.Rate <= 48000
}

// better is whether a sounds better than b.
func better(a, b remote.Format) bool {
	return a.Channels > b.Channels || a.Channels == b.Channels && a.Rate > b.Rate
}

// wave is a whole one: head says which it is, and data is its sound.
func (s *sound) wave(head, data []byte) error {
	if !s.agreed || le.Uint16(head[6:]) != 0 { // the only one that was asked for
		return fmt.Errorf("%w: a wave in format %d", errSound, le.Uint16(head[6:]))
	}
	s.send(sndMessage(sndConfirm, []byte{head[4], head[5], head[8], 0})) // its time stamp and its number
	if data = data[:len(data)/s.format.Frame()*s.format.Frame()]; len(data) > 0 {
		s.hear(s.format, data)
	}
	return nil
}

func sndMessage(kind byte, body []byte) []byte {
	m := make([]byte, sndHeader, sndHeader+len(body))
	m[0] = kind
	le.PutUint16(m[2:], uint16(len(body)))
	return append(m, body...)
}
