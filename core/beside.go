package core

import (
	"slices"
	"time"
)

// Two stations that send each other mail and chat at the same time. On the
// air, 2 January 2027, most lines took 1.6 seconds there and a few 15 to 48.
// Each of those had met a frame that the other station began in the same
// second, and then waited for the mail to stop before it went again. So
// between just two, when both know how:
//
//   - a line goes along with whatever leaves for the other one next, be it a
//     short message, an answer or an acknowledgement, and not only with the
//     pieces of a long message;
//   - one that went along with a frame that is not answered goes again with the
//     next try of that frame;
//   - one that went by itself is answered at once, beside mail as without it,
//     and goes again when it is not;
//   - and after a frame of its own each leaves the other the first word, so
//     that the two begin together only after a silence.

const (
	ackBeside = 2  // in an acknowledgement's second byte of flags: chats beside mail as told here
	gotBeside = 16 // the same in the byte after receipts for chat, and in "I am here"

	besideTurn  = 1700 * time.Millisecond // until another station has been noticed that answers or goes on at once
	besideWait  = 3200 * time.Millisecond // an answer has been noticed by then, whatever it follows
	besideLate  = 3 * time.Second         // a turn that was left this long ago is over
	besideTail  = 900 * time.Millisecond  // what is on the channel this soon after our own frame began before its end
	besideBusy  = 90 * time.Second        // the other has said something of its own this lately: it may have more
	besideRide  = 6 * time.Second         // a line waits this long in the middle of a message for something to go along with
	besideTries = 6                       // and goes this often at the most
)

// noteBeside keeps whether a station does this too. Its acknowledgements say so,
// its receipts for chat, and its word that it is in the chat.
func (n *Node) noteBeside(a Addr, does bool) {
	if nb := n.nb[a]; nb != nil {
		nb.beside = does
	}
}

// ackMoreFlags is the second byte of flags of an acknowledgement.
func ackMoreFlags(f *Frame) byte {
	b := f.Payload
	if len(b) < 8 || b[6]&ackMore == 0 {
		return 0
	}
	at := 7
	if b[6]&ackTells != 0 {
		at += 1 + 11*int(b[7])
	}
	if len(b) <= at {
		return 0
	}
	return b[at]
}

// beside gives the other one of just two that are about and chat, if it goes by these rules.
func (n *Node) beside() (Addr, bool) {
	o, ok := n.duo()
	if !ok || n.noBeside {
		return None, false
	}
	nb, p := n.nb[o], n.netPort()
	if nb == nil || !nb.beside || nb.Links[p.i] == nil || nb.Links[p.i].away || n.othersNear(o) || p.between() || p.groupSoon() || p.mailWith(Everyone) {
		return None, false
	}
	return o, true
}

// besideMail says whether mail is moving that chat has to find its way around
// as it does where more than two are about.
func (n *Node) besideMail(p *port) bool {
	if !n.netMail(p) {
		return false
	}
	_, ok := n.beside()
	return !ok
}

// besideOpen says whether we are in the middle of a message to or from the
// other one, so that something will soon leave here for a line to go along with.
func (n *Node) besideOpen(p *port, o Addr) bool {
	return p.waiting != nil && p.waiting.f.Next == o || n.mailFrom(o) || p.mailWith(o) || p.besideNext(o) >= 0
}

// besideNext finds mail for the other one that waits here and can take lines along.
func (p *port) besideNext(o Addr) int {
	return slices.IndexFunc(p.q, func(t *txItem) bool { return t.f.Type == TData && t.f.Next == o && p.carries(t) })
}

// carryLines sends the lines that wait ahead of a frame for the other one. It
// says whether there were any.
func (p *port) carryLines(t *txItem) bool {
	n := p.n
	k := &n.ct.net
	o, ok := n.beside()
	if !ok || p != n.netPort() || t.f.Next != o {
		return false
	}
	if !slices.ContainsFunc(k.pend, func(r *packRec) bool { return r.l != nil }) {
		if t.f.Type == TData {
			// What we have of the other's lines goes along then. Without it
			// they would be taken as lost when this comes.
			n.takeBackAll()
			if b, hops, refs := n.chatOwing(chatAlone); len(refs) > 0 && n.chatSays() {
				n.ct.owedTm.Stop()
				n.chatGiveNow(b, hops, refs)
			}
		}
		return false
	}
	f := n.netBuild(nil, false, false)
	if f == nil {
		return false
	}
	var lines []*ChatLine
	for _, r := range k.out {
		if r.l.net == netSent {
			lines = append(lines, r.l)
		}
	}
	k.out = nil
	if len(k.pend) == 0 && k.queued {
		// The frame that was to take them has nothing to do any more.
		p.q = slices.DeleteFunc(p.q, func(q *txItem) bool { return q.duo && q.make != nil })
		k.queued = false
	}
	f.NoAck = true
	t.lines = append(t.lines, lines...)
	t.rode = true
	t.rodes++
	p.transmit(&txItem{f: f, prio: prioShort, done: func(bool) { n.duoRode(lines, t) }})
	return true
}

// duoRode is called when lines have gone out ahead of another frame.
func (n *Node) duoRode(lines []*ChatLine, t *txItem) {
	d := &n.ct.duo
	for _, l := range lines {
		l.went, l.rode = n.L.Now(), true
		if !slices.Contains(d.out, l) {
			d.out = append(d.out, l)
		}
	}
	d.looks = 0
	d.waitTm.Stop()
	d.waitTm = nil
	if t.f.Type == TAck {
		// Nothing answers that, so the line's own answer comes next.
		d.waitTm = n.after(duoWait+n.netPort().air(HeaderSize+20, false), n.duoSilent)
		return
	}
	d.rodeTm.Stop()
	d.rodeTm = n.after(besideTold, n.duoUntold)
}

// besideTold is how long after going along with mail a line should have been
// answered for.
const besideTold = 7 * time.Second

// duoUntold looks after lines that went along with mail and were not answered for.
func (n *Node) duoUntold() {
	d, p := &n.ct.duo, n.netPort()
	d.rodeTm = nil
	if len(d.out) == 0 || d.waitTm != nil {
		return
	}
	if p != nil && (p.m.Busy() || p.waiting != nil) && d.looks < 40 {
		d.looks++
		d.rodeTm = n.after(n.jitter(300, 600), n.duoUntold)
		return
	}
	n.duoAgain()
	if len(n.ct.net.pend) > 0 {
		n.duoIn(n.jitter(50, 250))
	}
}

// rodeLost is called when a frame was not answered: the lines that went ahead
// of it were most likely lost with it, and go along with its next try.
func (p *port) rodeLost(t *txItem) {
	n := p.n
	lines := t.lines
	t.lines, t.rodes = nil, 0
	if len(lines) == 0 {
		return
	}
	if _, ok := n.beside(); ok {
		n.duoAgain()
		if len(n.ct.net.pend) > 0 {
			n.duoIn(50 * time.Millisecond)
		}
		return
	}
	for _, l := range lines {
		if l.due || l.net != 0 || l.tries >= 4 || l.Passed != None || len(l.Heard) > 0 || n.L.Now().Sub(l.wrote) > chatStale {
			continue
		}
		n.chatTransmit(l, true)
	}
}

// heardMail is called when a frame of mail has come from the other one. It
// would have answered a line of ours first, so it has not got it.
func (n *Node) heardMail(p *port, f *Frame) {
	d := &n.ct.duo
	if o, ok := n.beside(); !ok || f.Prev != o || f.Next != n.Cfg.Call || p != n.netPort() || d.waitTm == nil && d.rodeTm == nil {
		return
	}
	d.waitTm.Stop()
	d.rodeTm.Stop()
	d.waitTm, d.rodeTm = nil, nil
	n.duoAgain()
	if len(n.ct.net.pend) > 0 {
		n.duoIn(duoAnswer)
	}
}

// besideGap is how long a frame has to leave the other one the first word,
// after a frame of our own.
//
// first says that it was the other one who spoke last, and so it is our turn.
func (p *port) besideGap(t *txItem) (d time.Duration, first bool) {
	n, now := p.n, p.n.L.Now()
	if !p.besideTo(p.theirs) || t.prio == prioAck || t.rode || now.Sub(p.lastAir) > besideLate || p.theirAt.IsZero() || now.Sub(p.theirAt) > besideBusy {
		return 0, false
	}
	if p.sentAt.Before(p.lastAir) {
		return n.jitter(50, 250), t.f.Type != THello
	}
	return max(0, p.sentAt.Add(besideTurn).Sub(now)), false
}

// ourWord has what was waiting for the other one's first word go on, as that
// has now been heard.
func (p *port) ourWord() {
	if p.left && p.tryTm != nil {
		p.tryTm.Stop()
		p.tryTm, p.left = nil, false
		p.kick()
	}
}

// watchOver notes how long something else stays on the channel after a frame of
// ours: that one was sent at the same time. Both then count from its end.
func (p *port) watchOver(at time.Time) {
	seen := false
	var look func()
	look = func() {
		now := p.n.L.Now()
		if p.sending || !p.sentAt.Equal(at) {
			return
		}
		if p.m.Busy() {
			seen, p.over = true, now
		} else if seen || now.Sub(at) > besideTail {
			return // what begins later is an answer
		}
		p.n.after(100*time.Millisecond, look)
	}
	p.n.after(100*time.Millisecond, look)
}

// besideRetry is how long to wait before sending again what the other one has
// not answered. It most likely sent at the same moment, and is about to send
// again too. One of the two goes first, and the other leaves it long enough
// to be heard. Mail and chat must go by the same order and count from the same
// moment: when each had its own, the two met up to five times in a row.
func (p *port) besideRetry(o Addr, lost int) time.Duration {
	n := p.n
	at := p.over.Add(besideWait)
	if n.Cfg.Call.String() > o.String() {
		at = at.Add(besideTurn)
		if lost > 2 {
			at = at.Add(n.jitter(0, 2000))
		}
	}
	return max(0, at.Sub(n.L.Now())) + n.jitter(20, 120)
}

// besideFor is who a frame is for, if that is the other one.
func (p *port) besideFor(t *txItem) Addr {
	if o, ok := p.n.beside(); ok && t.duo {
		return o
	}
	return t.f.Next
}

// besideTo says whether a station is the only one about and knows these rules.
// On long range everything takes longer, and these times do not fit.
func (p *port) besideTo(a Addr) bool {
	n := p.n
	nb := n.nb[a]
	return nb != nil && nb.beside && !n.noBeside && !p.longRange() && !n.othersNear(a)
}

// BesideAsBefore makes this station do as versions before this one do beside
// mail. For tests.
func (n *Node) BesideAsBefore() { n.noBeside = true }

// saysBeside gives the flag that says so, or nothing. It is said only by one
// that hears nobody but the other one. Three that hear a cloud and not each
// other each think that only two are about, and would start in step: the
// cloud hears all of them, and its silence about this tells them.
func (n *Node) saysBeside(flag byte, to Addr) byte {
	if n.noBeside || n.othersNear(to) {
		return 0
	}
	return flag
}

// besideWord is the same for what is said to everyone in the chat. Whether the
// other one is known to be in it makes no difference: left out then, it took
// back what an acknowledgement had said.
func (n *Node) besideWord() byte {
	if len(n.nb) == 0 {
		return n.saysBeside(gotBeside, None)
	}
	for a := range n.nb {
		if f := n.saysBeside(gotBeside, a); f != 0 {
			return f
		}
	}
	return 0
}

func (n *Node) isBeside(a Addr) bool {
	o, ok := n.beside()
	return ok && o == a
}

// besideWaits says whether a frame has to wait for the answer to a line that
// has just gone out by itself.
func (p *port) besideWaits(t *txItem) bool {
	d := &p.n.ct.duo
	due := d.waitTm != nil || d.sendTm != nil && d.met > 0 // or for that line to go again
	if t.prio == prioAck || t.f.Type == TChat || t.rode || !due || p != p.n.netPort() {
		return false
	}
	_, ok := p.n.beside()
	return ok
}

// besideCarrier finds mail for the other one that waits behind a line, and
// brings it to the front, so that both leave in one transmission.
func (p *port) besideCarrier(t *txItem) *txItem {
	o, ok := p.n.beside()
	if !ok || !t.duo {
		return nil
	}
	i := p.besideNext(o)
	if i < 0 {
		return nil
	}
	c := p.q[i]
	p.q = slices.Insert(slices.Delete(p.q, i, i+1), 0, c)
	return c
}

// besideAnswers says whether an exchange with the other one goes on, in which
// a receipt for a line has no place of its own yet.
func (n *Node) besideAnswers() bool {
	p := n.netPort()
	o, ok := n.beside()
	return ok && (n.L.Now().Before(p.quiet) || p.sending || p.m.Busy() || n.besideOpen(p, o) || len(p.q) > 0 && p.q[0].prio == prioAck)
}

// noteTheirs notes that a station has sent something of its own.
func (p *port) noteTheirs(f *Frame) {
	if f.Src == f.Prev && f.Type != TAck && f.Type != TStatus && !(f.Type == TChat && len(f.Payload) > 0 && f.Payload[0] == chatGot) {
		p.theirs, p.theirAt = f.Prev, p.n.L.Now()
	}
}

// takeBack takes receipts that wait here to go out by themselves, so that what
// leaves sooner can name those lines.
func (n *Node) takeBack(p *port) {
	for _, q := range [2]*[]*txItem{&p.rides, &p.q} {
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
}

// takeBackAll is takeBack on every radio. What is not named after all goes out
// by itself a little later.
func (n *Node) takeBackAll() {
	c, was := &n.ct, len(n.ct.owed)
	for _, p := range n.ports {
		n.takeBack(p)
	}
	if len(c.owed) > was && (c.owedTm == nil || c.owedTm.dead) {
		c.owedTm = n.after(n.jitter(1500, 3000), n.chatGive)
	}
}

// chatEnough drops a line that waits to go again, now that all who should have
// it have said so. One went out again 0.3 s after that had been heard.
func (n *Node) chatEnough(l *ChatLine) {
	if l.tries == 0 || slices.ContainsFunc(l.wanted, func(a Addr) bool { return n.ct.who[a] != nil && !slices.Contains(l.Heard, a) }) {
		return
	}
	if _, ok := n.duo(); ok && l.net == netWaits {
		n.ct.net.pend = slices.DeleteFunc(n.ct.net.pend, func(r *packRec) bool { return r.l == l })
		l.net = netSent
	}
	if !l.due || l.net != 0 {
		return
	}
	gone := func(t *txItem) bool {
		f := t.f
		return f.Type == TChat && t.make == nil && t.prio != prioAck && f.Src == n.Cfg.Call && len(f.lines) == 0 && slices.Contains(f.refs(), chatRef{n.Cfg.Call, l.Num})
	}
	for _, p := range n.ports {
		p.q, p.rides = slices.DeleteFunc(p.q, gone), slices.DeleteFunc(p.rides, gone)
	}
	l.due = false
}

// duoNew is called when the other one has been heard, and sends it what went out
// before it was known to be in the chat. Nobody was missed then, so a first
// line that met something only went again with the next, half a minute later.
func (n *Node) duoNew(o Addr) {
	if _, ok := n.beside(); !ok || !n.ct.who[o].came.Equal(n.L.Now()) {
		return
	}
	var back []*packRec
	for _, l := range n.ct.lines {
		if l.Mine && !l.due && (l.net == 0 || l.net == netSent) && l.tries == 1 && len(l.Heard) == 0 && l.Passed == None && n.L.Now().Sub(l.wrote) < time.Minute {
			l.net = netWaits
			back = append(back, &packRec{l: l, src: n.Cfg.Call, line: true, at: n.L.Now()})
		}
	}
	n.ct.net.pend = append(back, n.ct.net.pend...)
}

// ownLines lists the lines of our own in a frame of chat.
func (n *Node) ownLines(f *Frame) (out []*ChatLine) {
	for _, l := range n.ct.lines {
		if l.Mine && n.L.Now().Sub(l.wrote) < chatLate && slices.ContainsFunc(f.refs(), func(r chatRef) bool { return r == chatRef{n.Cfg.Call, l.Num} }) {
			out = append(out, l)
		}
	}
	return
}
