package core

import (
	"bytes"
	"slices"
	"time"
)

// Chat that rides along with mail. A long message holds the channel in runs
// of pieces, each answered at its end, and a line of chat that had to find a
// gap between them waited 20 to 30 seconds and then often met the next run.
// Instead, a line written at either end of the message goes out in the same
// transmission as the next piece, or the next answer, just ahead of it. It
// costs its own time on the air and nothing else: no key-up, no change of
// direction, and nothing it could meet.
//
// Chat that rides is marked as one of a run (NoAck), which tells every station
// from 0.3.22 on that more follows at once. Ahead of an answer it goes only to
// a station that is known to wait for the answer behind it.
//
// While a chat is going on, a long message is also sent in shorter runs, so
// that the next answer, and the next gap for others, is never far off.

const (
	gapOpen = 1600 * time.Millisecond // others start within this after the answer that ends a run

	gapLook  = 14 * time.Second // this long after the last piece heard between two others, they have most likely finished
	ackTells = 8                // in the same byte: names of lines of chat that have come follow it
	ackRides = 1                // in an acknowledgement's seventh byte: takes chat ahead of an answer

	chatLively = 3 * time.Minute         // a line within this long: people are talking
	endWait    = 2500 * time.Millisecond // until the answer that ends a message has been acknowledged
	hereAcks   = 4                       // in a word of greeting: this station reads in acknowledgements which lines have come
	ackWait    = 15 * time.Second        // a line waits this long to be named in one
	gotWait    = 12 * time.Second        // and this long for a second line to name
	chatRun    = 2 * time.Second         // the longest run of pieces while people are chatting: one full-size piece, or a few small ones
	rideMost   = 30 * time.Second        // after this long without a piece or an answer to go with, chat finds its own way
	longPieces = 5                       // a message in this many pieces or more is a long one
	rideFrames = 2                       // ahead of one piece or answer
)

// shortCut says whether a long message for a neighbour goes in pieces of half
// the usual length. It does while people are chatting, so that the next moment
// for a line is never far off.
func (n *Node) shortCut(p *port, to Addr) bool {
	nb := n.nb[to]
	return n.chatting() && nb != nil && nb.Caps&capResend != 0 && n.frameFor(p, to) > n.long() && n.wide6(p, to) == 0
}

// cutFor is the size of frame to cut a long message into for a neighbour.
func (n *Node) cutFor(p *port, to Addr, short bool) int {
	f := n.frameFor(p, to)
	if r, ok := p.m.(Rated); ok && short {
		return min(f, r.Short(n.rung(p, to)))
	}
	return f
}

// noteRides learns from an acknowledgement whether its sender takes chat ahead
// of an answer and reads squeezed mail, and waits longer for our own answer when chat comes first.
func (p *port) noteRides(f *Frame) {
	if f.Type == TAck {
		if nb := p.n.nb[f.Prev]; nb != nil {
			nb.rides = len(f.Payload) >= 7 && f.Payload[6]&ackRides != 0
			flags := byte(0)
			if len(f.Payload) >= 7 {
				flags = f.Payload[6]
			}
			p.n.noteSqueeze(f.Prev, flags)
		}
		return
	}
	if f.Type == TStatus {
		p.n.readTail(f)
		return
	}
	if t := p.waiting; f.Type == TChat && f.NoAck && t != nil && t.f.Next == f.Prev {
		p.waitTm.Stop()
		p.waitTm = p.n.after(100*time.Millisecond+p.air(HeaderSize+4, false)+300*time.Millisecond+p.slack(), func() { p.noAnswer(t, 0) })
	}
}

// takesRides says whether a neighbour waits for the answer behind a line of
// chat. Its acknowledgements say so, and every version that reads packs does.
func (n *Node) takesRides(a Addr) bool {
	nb := n.nb[a]
	return nb != nil && (nb.rides || n.ct.net.known[a])
}

// carries says whether chat may go out just ahead of a frame.
func (p *port) carries(t *txItem) bool {
	n := p.n
	if p.waiting != nil || t.f.Next == Everyone {
		return false
	}
	switch t.f.Type {
	case TData:
		if p.lost > 0 && n.elsewhere(p, t.f.Next) {
			return false // this band may be gone, and chat would only make that take longer to see
		}
		return t.f.Src == n.Cfg.Call && t.f.Next == t.f.Dst && n.burstTo(t.f.Next)
	case TAck, TStatus:
		nb := n.nb[t.f.Next]
		return t.prio == prioAck && nb != nil && n.takesRides(t.f.Next)
	}
	return false
}

// rideBefore sends the next chat that waits for a ride ahead of a frame that is
// about to go, if that frame can carry it. It reports whether it did.
func (p *port) rideBefore(t *txItem) bool {
	most := rideFrames
	if p.n.bothWays(t.f.Next) {
		most = 1 // mail goes both ways, and the other end has waited for this too
	}
	if t.rodes >= most || !p.carries(t) {
		return false
	}
	var r *txItem
	if len(p.rides) > 0 {
		r = p.rides[0]
		p.rides = p.rides[1:]
	} else if i := slices.IndexFunc(p.q, func(q *txItem) bool { return q.f.Type == TChat && q.make == nil }); i >= 0 && p.mailWith(t.f.Next) {
		r = p.q[i] // it was to go by itself, but this is sooner
		p.q = slices.Delete(p.q, i, i+1)
	} else {
		return false
	}
	r.f.NoAck = true
	t.rode = true
	t.rodes++
	p.transmit(r)
	return true
}

// mailWith says whether a message is moving straight between this station and
// another, so that a piece or an answer to go with will leave it before long.
func (p *port) mailWith(a Addr) bool {
	n, now := p.n, p.n.L.Now()
	if p.mailStops() {
		return false
	}
	if p.lastMail.IsZero() || now.Sub(p.lastMail) > rideMost {
		return false
	}
	for _, x := range n.xfers {
		if nh, o, ok := n.nextHop(x.target, None); x.target == a && !x.over && !x.began.IsZero() && ok && o == p && nh == a && n.burstTo(a) {
			return true
		}
	}
	nb := n.nb[a]
	if nb == nil || !n.takesRides(a) || nb.Links[p.i] == nil || nb.Links[p.i].away {
		return false // on a radio that has been given up no answer will go out
	}
	return n.mailFrom(a)
}

// rideSoon is mailWith for any station.
func (p *port) rideSoon() bool {
	for _, x := range p.n.xfers {
		if p.mailWith(x.target) {
			return true
		}
	}
	for k := range p.n.rxs {
		if p.mailWith(k.from) {
			return true
		}
	}
	return false
}

// between says whether two other stations are exchanging mail.
func (p *port) between() bool {
	return !p.pairAt.IsZero() && p.mailEnd.IsZero() && p.n.L.Now().Sub(p.pairAt) < gapLook
}

// notePair follows an exchange of mail between two others, and has our own mail
// go on at once when someone's chat has used the room that was left for it.
func (p *port) notePair(f *Frame) {
	n := p.n
	switch {
	case f.Type == TData && f.Next != Everyone && f.Next != n.Cfg.Call,
		f.Next != n.Cfg.Call && (f.Prev == p.navTo && f.Next == p.navFrom || f.Prev == p.navFrom && f.Next == p.navTo),
		f.Type == TChat && f.NoAck && p.between():
		p.pairAt = n.L.Now()
	case f.Type == TChat && !f.NoAck && p.tryTm != nil:
		if t := p.next(); t != nil && t.f.Type == TData && p.mailWith(t.f.Next) {
			gap := n.jitter(100, 300)
			if n.mailFrom(t.f.Next) && bytes.Compare(n.Cfg.Call[:], t.f.Next[:]) > 0 {
				gap += 1800 * time.Millisecond // it has mail for us too, and goes on at the same moment
			}
			p.tryTm.Stop()
			p.tryTm = n.after(gap, p.attempt)
		}
	}
}

// chatWaits gives how long a frame of chat must wait because two others are
// exchanging mail. They cannot tell that it has started, nor it that they
// have, until about a second in. So it starts only where they leave room.
func (p *port) chatWaits(t *txItem) time.Duration {
	now := p.n.L.Now()
	if t.f.Type != TChat || !p.between() || now.Before(p.gap) {
		return 0
	}
	return p.n.jitter(300, 600)
}

// ride puts chat in line for the next piece or answer. If none comes, else is
// called to send it some other way.
func (p *port) ride(t *txItem, other func()) {
	p.rides = append(p.rides, t)
	since := p.n.L.Now()
	var look func()
	look = func() {
		for i, r := range p.rides {
			if r != t {
				continue
			}
			if p.rideSoon() && p.n.L.Now().Sub(since) < 2*rideMost {
				break
			}
			p.rides = append(p.rides[:i:i], p.rides[i+1:]...)
			other()
			return
		}
		for _, r := range p.rides {
			if r == t {
				p.n.after(time.Second, look)
			}
		}
	}
	p.n.after(time.Second, look)
}

// chatSpread is how far apart, in milliseconds, those who have a line waiting
// for a gap start: the more are in the chat, the more may have.
func (n *Node) chatSpread() int { return min(1400, 300*max(1, len(n.chatOthers())-1)) }

// mailInWay is mailMoving for chat, which need not wait out the quiet that
// follows mail when the last thing heard was the answer that ends a message.
func (n *Node) mailInWay(p *port) bool {
	if !p.mailEnd.IsZero() && n.L.Now().Sub(p.mailEnd) > endWait {
		for _, x := range n.xfers {
			if !x.over && !x.began.IsZero() {
				return n.mailMoving(p)
			}
		}
		if len(n.rxs) == 0 {
			return false
		}
	}
	return n.mailMoving(p)
}

// chatting says whether a line of chat has gone out or come in lately.
func (n *Node) chatting() bool {
	return !n.ct.lineAt.IsZero() && n.L.Now().Sub(n.ct.lineAt) < chatLively
}

// mailFrom says whether part of a message from a station has come and the rest
// is still to come.
func (n *Node) mailFrom(a Addr) bool {
	for k, m := range n.rxs {
		if k.from == a && n.L.Now().Sub(m.at) < rideMost {
			return true
		}
	}
	return false
}

// bothWays says whether we and another station each have mail on its way to
// the other.
func (n *Node) bothWays(a Addr) bool {
	for _, x := range n.xfers {
		if x.target == a && !x.over && !x.began.IsZero() {
			return n.mailFrom(a)
		}
	}
	return false
}

// longMail says whether a long message is moving between us and another station.
func (n *Node) longMail(a Addr) bool {
	for _, x := range n.xfers {
		if x.target == a && !x.over && !x.began.IsZero() && len(x.frags) >= longPieces {
			return true
		}
	}
	for k, m := range n.rxs {
		if k.from == a && len(m.parts) >= longPieces {
			return true
		}
	}
	return false
}

// runMost is the longest a run of pieces may be now. With mail going both ways
// every end of a run is a moment at which both may start, so there it stays long.
func (n *Node) runMost(target Addr) time.Duration {
	if n.chatting() && !n.mailFrom(target) {
		return chatRun
	}
	return maxRun
}

// chatBeside says whether someone in a lively chat is at neither end of a
// message: they need a gap to say something.
func (n *Node) chatBeside(target Addr) bool {
	if !n.chatting() {
		return false
	}
	for _, a := range n.chatOthers() {
		if a != target {
			return true
		}
	}
	return false
}

// roomWanted says, at the end of a run, whether to leave others a moment to
// start. While people chat runs are short, and one that is followed by a moment
// every time costs mail much: so that is only for someone who is in the chat.
func (n *Node) roomWanted(x *xfer, target Addr) bool {
	now := n.L.Now()
	beside := n.chatBeside(target) && !n.mailFrom(target)
	if !n.othersNear(target) || n.chatting() && !beside && now.Sub(x.gave) < maxRun {
		return false
	}
	x.gave = now
	return true
}

// leaveRoom keeps every message of ours quiet for a moment, so that others can
// send. One message alone once did, and the next one waiting to go to the same
// station ran into whoever took the moment.
func (n *Node) leaveRoom(target Addr, d time.Duration) {
	n.roomTill = n.L.Now().Add(d)
	for _, x := range n.xfers {
		if x.target == target {
			x.gave = n.L.Now()
		}
	}
}

// turnMost is how long runs that are each answered with a list may follow one
// another before others get a moment.
func (n *Node) turnMost(target Addr) time.Duration {
	if n.chatBeside(target) && !n.mailFrom(target) {
		return chatRun
	}
	return maxTurn
}

// runs says whether frames handed to the modem are still leaving in a run.
func (p *port) runs() bool { return p.n.L.Now().Before(p.runTill) }

// readsAcks says whether a station looks for its lines in acknowledgements.
func (n *Node) readsAcks(a Addr) bool {
	w := n.ct.who[a]
	return w != nil && w.acks
}

// ackersAbout says whether someone in the chat names, in the acknowledgements
// of its mail, the lines that have come: also in a company too large for
// everyone to say so.
func (n *Node) ackersAbout() bool {
	for _, a := range n.chatOthers() {
		if n.readsAcks(a) {
			return true
		}
	}
	return false
}

// chatLeisure says whether there is room for a line to go again. When lines
// come thick and fast, each one sent again costs somebody another.
func (n *Node) chatLeisure() bool {
	k := 0
	for _, l := range n.ct.lines {
		if n.L.Now().Sub(l.wrote) < 30*time.Second {
			k++
		}
	}
	return k <= 3
}

// ackSoon says whether mail is coming whose next acknowledgement can name the
// lines that have come.
func (n *Node) ackSoon(refs []chatRef) bool {
	for _, r := range refs {
		if !n.readsAcks(r.from) || n.L.Now().Sub(n.ct.owed[r].at) > ackWait {
			return false
		}
	}
	for k := range n.rxs {
		for _, p := range n.ports {
			if p.mailWith(k.from) && n.mailFrom(k.from) {
				return true
			}
		}
	}
	return false
}

// ackGot adds to an acknowledgement which lines of chat have come. A frame of
// their own took longer than the acknowledgement itself.
func (n *Node) ackGot(b []byte) []byte {
	got, _, refs := n.chatOwing(chatListed) // as many as leave it a short frame
	if len(refs) == 0 || !n.chatAttended() || slices.ContainsFunc(refs, func(r chatRef) bool { return !n.readsAcks(r.from) }) {
		return b
	}
	b[len(b)-1] |= ackTells
	for _, r := range refs {
		delete(n.ct.owed, r)
	}
	return append(b, got...)
}

// readGot reads it.
func (n *Node) readGot(f *Frame) {
	if f.Type != TAck || len(f.Payload) < 8 || f.Payload[6]&ackTells == 0 {
		return
	}
	r := reader{b: f.Payload[7:]}
	for i := int(r.u8()); i > 0 && !r.bad; i-- {
		if a, k := r.addr(), r.u32(); !r.bad && a == n.Cfg.Call {
			n.chatTaken(f.Prev, k)
		}
	}
}
