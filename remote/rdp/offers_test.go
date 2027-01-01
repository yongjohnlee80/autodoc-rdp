package rdp

import "testing"

func TestALateAnswerIsNotTheNextOffers(t *testing.T) {
	taken := func(o offers) bool {
		select {
		case <-o.taken:
			return true
		default:
			return false
		}
	}
	o := newOffers()
	o.made(false) // the one with nothing in it, and the first paste before its answer
	o.made(true)
	if o.answered(); taken(o) {
		t.Error("the empty offer's answer passed for the first paste's")
	}
	if o.answered(); !taken(o) {
		t.Error("the first paste is not taken")
	}
	o.made(false) // the one with nothing in it, of every session's start: kept, as the channel isn't open
	o.made(false) // and replaced: one offer goes out
	o.answered()
	if !taken(o) {
		t.Fatal("the offer that went out is not taken")
	}
	o.made(true) // given up by its caller
	o.made(true)
	if o.answered(); taken(o) {
		t.Error("the first one's answer passed for the second's")
	}
	if o.answered(); !taken(o) {
		t.Error("the second one is not taken")
	}
	o.made(true)
	o.answered() // nobody waited for it
	if o.made(true); taken(o) {
		t.Error("an answer from before passed for the last one's")
	}
}
