package rdp

// offers counts what was offered to the clipboard there. The server answers each offer, in order, and its
// answers don't say to which: one that comes late, for an offer that was given up, must not pass for the answer
// to the next. So an offer is taken once nothing is owed. The pump's alone.
//
// NOTE: gordp tells of an answer only when it is a yes. After a no, later offers are never known to be taken,
// until the next connection: a paste that says it failed, rather than one of an older text.
type offers struct {
	owed  int
	taken chan struct{} // holds one: nothing is owed
}

func newOffers() offers { return offers{taken: make(chan struct{}, 1)} }

// made is that an offer was made. ready is whether the clipboard's channel was open: until it is, gordp keeps
// the last offer only, and makes that one.
func (o *offers) made(ready bool) {
	select { // an earlier offer's, which nobody waited for
	case <-o.taken:
	default:
	}
	if ready {
		o.owed++
	} else {
		o.owed = 1
	}
}

// answered is that the server took one.
func (o *offers) answered() {
	if o.owed > 0 {
		o.owed--
	}
	if o.owed == 0 {
		select {
		case o.taken <- struct{}{}:
		default:
		}
	}
}
