package core

import (
	"bytes"
	"cmp"
	"encoding/binary"
	"hash/crc32"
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

	gapSlot       = 1600 * time.Millisecond // in a busy chat those who wait for a gap start this far apart
	gapLate       = 300 * time.Millisecond  // one who is later than this lets it pass
	groupAfterFor = 40 * time.Second        // so long after a message for several each who chats keeps to its own moment
	gapMore       = 600 * time.Millisecond  // and the gap is this much longer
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
	if f.brief {
		p.n.readsBrief(f.Prev, true)
	}
	if f.Type == TAck {
		p.n.noteGroups(f)
		p.n.readsBrief(f.Prev, len(f.Payload) >= 7 && f.Payload[6]&ackBrief != 0)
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
	if p.waiting != nil {
		return false
	}
	if t.f.Type == TGroup && t.f.Src == n.Cfg.Call && t.f.Next == Everyone {
		return true // a piece for several stations: all of them wait for the rest of the run
	}
	if t.f.Next == Everyone {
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
	p.bundle(r)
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
	if a == Everyone {
		return n.groupOn(p)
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
	if p.mailWith(Everyone) || p.groupSoon() {
		return true
	}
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

// A message for several stations ends each run with their answers, and every
// answer says how long a line of chat its station has waiting. All of them hear
// that, so after the answers those who have one say it in the same order, one
// after another, and no two of them start together. Whoever was not asked
// starts after that, if the sender says that it leaves a moment.

// groupPause follows such a message from somebody else, as notePair does mail
// for one station.
func (p *port) groupPause() {
	n := p.n
	p.pause.Stop()
	in := max(0, p.talkAt.Sub(n.L.Now()))
	gone := groupGone
	if in > 0 && !p.talkRoom {
		gone = groupNext
	}
	p.pairAt = n.L.Now().Add(in + gone - gapLook) // that long it may go on
	if !p.talkRoom {
		p.setNav(n.L.Now().Add(in + gone)) // nor is it a moment for anything else: its sender goes on
		return
	}
	p.pause = n.after(in, func() {
		p.openGap()
		t := p.next()
		if t == nil || p.tryTm == nil || p.waiting != nil || t.f.Type != TChat || t.prio == prioAck {
			return
		}
		p.tryTm.Stop()
		p.nav = n.L.Now()
		most := 100 + n.chatSpread()
		if n.chatRushed() {
			most = 110 // each has its own moment
		}
		p.tryTm = n.after(n.jitter(100, most), p.attempt)
	})
}

// groupSoon says whether this station will most likely be asked for an answer
// to a message for several stations before long.
func (p *port) groupSoon() bool { return !p.mailStops() && p.n.L.Now().Before(p.groupTill) }

// groupTalk reads in an answer to somebody that its station has a line.
func (p *port) groupTalk(f *Frame) {
	if f.Type != TGroup || len(f.Payload) <= groupTell || f.Payload[0] != groupAnswer || !p.n.L.Now().Before(p.talkAt) || p.talkAt.Sub(p.n.L.Now()) > 2*time.Minute {
		return
	}
	if d := time.Duration(f.Payload[groupTell]) * 100 * time.Millisecond; d > 0 {
		p.talkAt = p.talkAt.Add(d)
		p.setNav(p.talkAt)
		if f.Next != p.n.Cfg.Call {
			p.groupPause()
		}
	}
}

// talk takes a turn after the answers for the chat that waits here, if any
// does. It gives how long that turn is, in tenths of a second.
func (p *port) talk() byte {
	n := p.n
	n.netLoosen(p)
	var r *txItem
	for _, own := range []bool{true, false} { // its own lines go before what it passes on
		for _, q := range [2]*[]*txItem{&p.rides, &p.q} {
			if i := slices.IndexFunc(*q, func(t *txItem) bool {
				return t.f.Type == TChat && t.make == nil && t.prio != prioAck && (!own || t.f.Src == n.Cfg.Call && t.f.Payload[0] == chatLine)
			}); i >= 0 && r == nil {
				r = (*q)[i]
				*q = slices.Delete(*q, i, i+1)
			}
		}
	}
	if r == nil {
		return 0
	}
	p.bundle(r)
	size := len(p.encode(r.f))
	air := p.air(size, false)
	if t, ok := p.m.(StepTimed); ok && p.chatQuick(size) < 0 && !n.chatMissed(r.f) {
		air = t.StepAirtime(size, p.chatQuick(size))
	}
	turn := (air + groupSpare + 99*time.Millisecond) / (100 * time.Millisecond)
	if turn > 255 {
		p.rides = append([]*txItem{r}, p.rides...)
		return 0
	}
	at := p.talkAt
	p.talkAt = at.Add(turn * 100 * time.Millisecond)
	p.setNav(p.talkAt)
	p.groupPause()
	n.after(at.Sub(n.L.Now()), func() {
		p.enqueue(&txItem{f: r.f, prio: prioAck, turn: true, done: r.done, make: func() *Frame {
			if n.L.Now().After(at.Add(groupLate)) {
				p.ride(r, func() { p.enqueue(r) }) // it would run into the next one's
				return nil
			}
			return r.f
		}})
	})
	return byte(turn)
}

// lineMark is a line of chat in two bytes. In full its name has 11, and the
// slots have no room for that beside a signature. Only its author looks for
// it, among the few that went out in the last minutes.
func lineMark(r chatRef) uint16 {
	return uint16(crc32.ChecksumIEEE(binary.BigEndian.AppendUint32(r.from[:], r.num)))
}

// groupGot adds which lines of chat have come to an answer, or to the names of
// those who are to answer: how many, or groupMany with it if there are more,
// and a mark for each. fits says whether the frame may be that much longer.
func (n *Node) groupGot(p *port, b []byte, fits func(more int) bool) []byte {
	at := len(b)
	b = append(b, 0)
	if !n.chatAttended() {
		b[at] = groupMany
		return b
	}
	for _, q := range [2]*[]*txItem{&p.rides, &p.q} {
		// One that waits to go out by itself need not.
		*q = slices.DeleteFunc(*q, func(t *txItem) bool {
			f := t.f
			if f.Type != TChat || t.make != nil || f.Src != n.Cfg.Call || len(f.Payload) < 3 || f.Payload[0] != chatGot {
				return false
			}
			r := reader{b: f.Payload[2:]}
			for i := int(r.u8()); i > 0; i-- {
				ref := chatRef{r.addr(), r.u32()}
				if _, ok := n.ct.owed[ref]; !ok && !r.bad {
					n.ct.owed[ref] = chatOwed{at: n.L.Now(), hops: int(f.Hops)}
				}
			}
			return true
		})
	}
	_, _, refs := n.chatOwing(1 << 10)
	for _, r := range refs {
		if reads, _ := n.readsGroups(r.from); !reads {
			continue
		}
		if b[at] == groupLines || !fits(len(b)-at+2) {
			b[at] |= groupMany
			break
		}
		b[at]++
		b = binary.BigEndian.AppendUint16(b, lineMark(r))
		delete(n.ct.owed, r)
	}
	return b
}

// readMarks reads that in a frame of a message for several stations. many says
// that not all are named.
func (f *Frame) readMarks() (marks []uint16, many, ok bool) {
	if f.Type != TGroup || len(f.Payload) < 2 {
		return nil, false, false
	}
	r := reader{b: f.Payload[1:]}
	r.take(8)
	switch f.Payload[0] {
	case groupAnswer:
		r.take(3)
	case groupPiece:
		r.take(2)
		named := int(r.u8() &^ groupRoom)
		if named == 0 {
			return nil, false, false
		}
		r.take(3 + groupName*named)
	default:
		return nil, false, false
	}
	k := r.u8()
	for i := k &^ groupMany; i > 0 && !r.bad; i-- {
		marks = append(marks, r.u16())
	}
	return marks, k&groupMany != 0, !r.bad
}

// chatWaits gives how long a frame of chat must wait because two others are
// exchanging mail. They cannot tell that it has started, nor it that they
// have, until about a second in. So it starts only where they leave room.
func (p *port) chatWaits(t *txItem) time.Duration {
	now := p.n.L.Now()
	if t.f.Type != TChat || t.turn || !p.between() {
		return 0
	}
	if now.Before(p.gap) || p.n.chatRushed() && now.Before(p.gap.Add(gapMore)) {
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

// chatBesides says whether someone in a lively chat is not among those who are
// asked for an answer.
func (n *Node) chatBesides(named []*groupTo) bool {
	return n.chatting() && slices.ContainsFunc(n.chatOthers(), func(a Addr) bool {
		return !slices.ContainsFunc(named, func(t *groupTo) bool { return t.a == a })
	})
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
	return n.chatLately() <= 3
}

// ackSoon says whether mail is coming whose next acknowledgement can name the
// lines that have come.
func (n *Node) ackSoon(refs []chatRef) bool {
	if slices.ContainsFunc(n.ports, func(p *port) bool { return p.groupSoon() || p.mailWith(Everyone) }) && !slices.ContainsFunc(refs, func(r chatRef) bool {
		reads, _ := n.readsGroups(r.from)
		o, ok := n.ct.owed[r]
		return !reads || ok && n.L.Now().Sub(o.at) > 2*ackWait
	}) {
		return true
	}
	for _, r := range refs {
		if o, ok := n.ct.owed[r]; !n.readsAcks(r.from) || ok && n.L.Now().Sub(o.at) > ackWait {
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
	if marks, _, ok := f.readMarks(); ok {
		for _, l := range n.ct.lines {
			if l.Mine && slices.Contains(marks, lineMark(chatRef{n.Cfg.Call, l.Num})) && n.L.Now().Sub(l.wrote) < chatLate {
				n.chatTaken(f.Prev, l.Num)
			}
		}
		return
	}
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

// openGap notes that two others now leave a moment in which a third may start.
func (p *port) openGap() { p.gap = p.n.L.Now().Add(gapOpen) }

// chatTurn says how long a line of chat has to wait for its turn, 0 if that is
// now. In a busy chat several wait for every moment that the channel is free,
// and for a second nobody notices that another has begun: they all started
// together and nobody read any of them. So each has its own moment, counted
// from when the channel came free. The last frame that all have heard says who
// is first, so that it is another every time.
func (p *port) chatTurn(t *txItem) time.Duration {
	n, now := p.n, p.n.L.Now()
	all := append(n.chatOthers(), n.Cfg.Call)
	// In an order drawn from that frame, so that two who do not know of the
	// same stations still agree on which of them goes first.
	over := p.groupOver()
	draw := func(a Addr) uint32 {
		if over {
			return 0 // what they heard last may differ after two have met, so by callsign
		}
		return crc32.ChecksumIEEE(a[:]) * (p.refID*2 + 1) >> 8
	}
	slices.SortFunc(all, func(a, b Addr) int { return cmp.Or(cmp.Compare(draw(a), draw(b)), bytes.Compare(a[:], b[:])) })
	if p.between() {
		all = slices.DeleteFunc(all, func(a Addr) bool { return a == p.navFrom || a == p.navTo })
	}
	i := slices.Index(all, n.Cfg.Call)
	if i < 0 || len(all) < 2 {
		return 0
	}
	free := p.freeAt
	if p.lastAir.After(free) {
		free = p.lastAir
	}
	if p.quiet.After(free) {
		free = p.quiet // the last one still lets go of its transmitter until then
	}
	if over {
		free = p.lastGroup // nor do all know when the channel came free
	}
	if t.f.Type == TData {
		return max(0, free.Add(2*gapSlot+gapMore).Sub(now)) // whoever has a line goes first
	}
	round := time.Duration(len(all)) * gapSlot
	at := time.Duration(i)*gapSlot + 50*time.Millisecond
	late := (now.Sub(free) - at) % round
	if late < 0 {
		return -late
	}
	if late < gapLate {
		return 0
	}
	return round - late
}

// ownMoment says whether a frame waits for its own moment: while lines come
// thick and fast chat does, and calls, and mail that begins or had no answer.
func (p *port) ownMoment(t *txItem) bool {
	if p.groupOver() && (t.first || t.prio != prioAck && (t.f.Type == TChat || t.f.Type == THello)) {
		return true
	}
	if t.prio == prioAck || t.quick || p.n.netPort() != p || !p.n.chatRushed() {
		return false
	}
	switch t.f.Type {
	case TChat:
		return true
	case THello:
		return t.f.Next == Everyone
	case TData:
		return t.f.Src == p.n.Cfg.Call && (p.lost > 0 || !p.mailEnd.IsZero() || p.n.L.Now().Sub(p.lastMail) > 6*time.Second)
	}
	return false
}

// groupOver says whether a message for several ended a moment ago and nobody
// has handed out turns since. All those who had to wait for it see its end at
// the same time. They started within half a second of each other, and a second
// time together after that.
func (p *port) groupOver() bool {
	n, now := p.n, p.n.L.Now()
	return !p.lastGroup.IsZero() && now.Sub(p.lastGroup) < groupAfterFor && p == n.netPort() && len(n.chatOthers()) >= 2 &&
		!p.between() && !n.mailOpen() && !p.rideSoon() &&
		(n.ct.net.host == n.Cfg.Call || n.ct.net.hostAt.Before(p.lastGroup))
}

// linesFirst says whether those who chat most likely have lines waiting, as a
// message for several has just ended. A call can wait then. Five of them took
// the writers' moments in the first twenty seconds, one from its own station.
func (p *port) linesFirst() bool {
	return !p.lastGroup.IsZero() && p.n.L.Now().Sub(p.lastGroup) < groupAfterFor && p == p.n.netPort() && len(p.n.chatOthers()) >= 2
}

// bundle puts other lines of ours that wait for the channel in the same frame:
// it is as long on the air with two as with one.
func (p *port) bundle(t *txItem) {
	n := p.n
	mine := func(q *txItem) bool {
		return q.f.Type == TChat && q.make == nil && q.f.Signed && q.f.Src == n.Cfg.Call && len(q.f.Payload) > 0 && q.f.Payload[0] == chatLine
	}
	if !mine(t) || !n.netAble() || !n.netRead() {
		return
	}
	rec := func(f *Frame) []byte {
		b := append(append([]byte(nil), f.Src[:]...), 0, 0, 0, 0, f.Hops, 0, 0)
		binary.BigEndian.PutUint32(b[7:], f.ID)
		binary.BigEndian.PutUint16(b[12:], uint16(len(f.Payload)))
		return append(b, f.Payload...)
	}
	b, with := append([]byte{chatPack, 0x10, 0}, rec(t.f)...), []*txItem{t}
	ref := func(f *Frame) chatRef { return chatRef{f.Src, binary.BigEndian.Uint32(f.Payload[2:])} }
	lines := []chatRef{ref(t.f)}
	for _, q := range slices.Concat(p.q, p.rides) {
		if q == t || !mine(q) || HeaderSize+len(b)+recHead+len(q.f.Payload) > packRoom {
			continue
		}
		b, with, lines = append(b, rec(q.f)...), append(with, q), append(lines, ref(q.f))
	}
	if len(with) < 2 {
		return
	}
	gone := func(q *txItem) bool { return q != t && slices.Contains(with, q) }
	p.q, p.rides = slices.DeleteFunc(p.q, gone), slices.DeleteFunc(p.rides, gone)
	done := make([]func(bool), len(with))
	for i, q := range with {
		done[i] = q.done
	}
	t.f = &Frame{Type: TChat, Hops: 1, Next: Everyone, Src: n.Cfg.Call, Dst: Everyone, ID: n.newID(), Payload: b, lines: lines}
	t.done = func(ok bool) {
		for _, d := range done {
			if d != nil {
				d(ok)
			}
		}
	}
}

// chatRushed says whether lines come so thick and fast that several are likely
// to be waiting for the same gap.
func (n *Node) chatRushed() bool {
	now, met, p := n.L.Now(), n.ct.net.met, n.netPort()
	again := !met.IsZero() && now.Sub(met) < netRush
	if len(n.chatOthers()) < 2 || p != nil && !n.netAble() {
		return false // two take turns by themselves, and an older station does not take part in this
	}
	if p == nil || p.lastMail.IsZero() || now.Sub(p.lastMail) > time.Minute {
		return again && n.chatLately() > 5 // without mail the one who leads sees to it, and sooner
	}
	return again || n.chatLately() > 3
}

// chatLately counts the lines of the last half minute.
func (n *Node) chatLately() (k int) {
	for _, l := range n.ct.lines {
		if n.L.Now().Sub(l.wrote) < 30*time.Second {
			k++
		}
	}
	return
}

// unsaid looks at an acknowledgement of mail between two others, from one who
// names in it the lines that have come. One of ours that went out before and is
// not in it met another: it goes again.
func (n *Node) unsaid(f *Frame) {
	_, many, group := f.readMarks()
	if many || !group && (f.Type != TAck || len(f.Payload) < 7) || !n.readsAcks(f.Prev) {
		return
	}
	now := n.L.Now()
	for _, l := range n.ct.lines {
		if !l.Mine || l.due || l.tries == 0 || l.tries > 4 || l.went.IsZero() || now.Sub(l.went) < 4*time.Second || l.Passed != None || l.net != 0 && !(group && l.net == netSent) || now.Sub(l.wrote) > chatStale {
			continue
		}
		// After a message for several each of them says what it has, and so
		// a line goes again for the one that lacks it.
		if len(l.Heard) > 0 {
			continue
		}
		l.due, l.went, l.net = true, time.Time{}, 0
		n.ct.net.met = now
		n.chatTransmit(l, true)
	}
}
