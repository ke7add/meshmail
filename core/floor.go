package core

import (
	"encoding/binary"
	"hash/crc32"
	"slices"
	"time"
)

// Turns for mail. Where several stations have mail for the same channel, and
// some do not hear each other, they used to start in the middle of each
// other's messages. Here a cloud, which hears them all, says whose mail goes
// next. It is the same idea as the turns of a busy chat (net.go).
//
// A turn is for one message, and holds back nothing but the start of other
// mail: chat, answers and calls keep to their own rules, and while people are
// chatting the cloud leaves a moment for them after every message.
//
// The cloud starts when somebody asks for a turn, and a station asks only if
// it finds the channel in use. So on a quiet channel, and between two stations
// with mail one way, everything is as it was. Who goes next is mostly said at
// the end of an acknowledgement or a receipt that goes out anyway. A station
// still listens before it starts. When the cloud falls silent each turn runs
// out by itself and mail finds its own way, as it does beside a cloud of an
// older version.
//
// Turns are not signed, as acknowledgements are not. A forged one can delay
// mail by some seconds and nothing more.

const (
	// In an acknowledgement's seventh byte.
	ackTurns = 4  // reads what stands at its end about turns
	ackDeaf  = 16 // and does not hear everyone that its neighbours send to

	floorTurn   = 14 * time.Second        // a turn: the longest run of pieces and its answer
	floorLively = 8 * time.Second         // while people chat it ends after the first answer later than this, for a pause
	floorReply  = 3800 * time.Millisecond // a cloud has answered a question by then
	floorHope   = 40 * time.Second        // and has named us again within this, if we still have a place
	floorAsks   = 2                       // after so many questions without an answer mail finds its own way
	floorTired  = 5 * time.Minute         // for so long, or until the cloud says something about turns
	floorEvery  = 25 * time.Second        // everything else gets a moment as often as this at the least
	floorStart  = 2300 * time.Millisecond // whoever has a turn is heard by then
	floorPause  = 4500 * time.Millisecond // and is not silent for longer than this in the middle of it
	floorNear   = 12 * time.Second        // the channel is in use if mail was heard this lately
	floorLed    = 30 * time.Second        // without a word from the cloud for this long, all is as without turns
	floorMail   = 2 * time.Minute         // what is lost is none of our business if there was no mail for this long
	floorThere  = 3 * time.Minute         // a cloud not heard for this long is not asked
	floorDeaf   = 30 * time.Minute        // a station not heard for this long is one we do not hear
	floorSlot   = 2 * time.Second         // a question, or a short message, fits

	pauseLead = 1200 * time.Millisecond // while people chat, mail stops after every turn, and questions leave them this much of a start
	pauseMost = 20 * time.Second        // and no longer than this for lines that keep coming

	turnGives = 1 // the sender hands out turns
	turnPause = 2 // mail stops for chat until the next word
)

// turnWord is what a station says about turns, in a frame of its own or at the
// end of an acknowledgement or an answer to mail.
type turnWord struct {
	gives bool
	pause bool
	want  int           // messages that the sender has waiting for this channel
	to    Addr          // whose turn it is. None: anyone's, for so long, or if that is 0 the turns are over. In a question, the cloud that is asked
	dur   time.Duration // how long at the most
	list  []uint16      // who is still waiting
}

var turnMark = []byte{0xFA, 0xF1} // no signal report looks like this

func shortName(a Addr) uint16 { return uint16(crc32.ChecksumIEEE(a[:])) }

func (w turnWord) encode() []byte {
	b := []byte{0, byte(min(w.want, 255))}
	if w.gives {
		b[0] |= turnGives
	}
	if w.pause {
		b[0] |= turnPause
	}
	b = append(b, w.to[:]...)
	b = append(b, byte(w.dur/(500*time.Millisecond)), byte(len(w.list)))
	for _, v := range w.list {
		b = binary.BigEndian.AppendUint16(b, v)
	}
	return b
}

func decodeTurn(b []byte) (w turnWord, ok bool) {
	r := reader{b: b}
	flags := r.u8()
	w.gives, w.pause = flags&turnGives != 0, flags&turnPause != 0
	w.want = int(r.u8())
	w.to = r.addr()
	w.dur = min(time.Duration(r.u8())*500*time.Millisecond, 2*floorTurn)
	for i := int(r.u8()); i > 0 && !r.bad; i-- {
		w.list = append(w.list, r.u16())
	}
	return w, !r.bad
}

// withTurn puts a word about turns at the end of an answer.
func withTurn(b []byte, w turnWord) []byte {
	e := w.encode()
	return append(append(append(b, e...), byte(len(e))), turnMark...)
}

// cutTurn takes it off again.
func cutTurn(b []byte) (rest []byte, w turnWord, ok bool) {
	k := len(b)
	if k < 3 || b[k-2] != turnMark[0] || b[k-1] != turnMark[1] {
		return b, w, false
	}
	n := int(b[k-3])
	if k-3-n < 0 {
		return b, w, false
	}
	w, ok = decodeTurn(b[k-3-n : k-3])
	if !ok {
		return b, w, false
	}
	return b[:k-3-n], w, true
}

type floorWant struct {
	since time.Time
	left  int
	lapse int // turns given that it did not use
}

// floor is what a radio knows about the turns on its channel.
type floor struct {
	host   Addr // who last handed out a turn
	hostAt time.Time
	led    bool      // the turns go on
	taken  time.Time // it is someone's turn until then
	mine   time.Time // it is ours until then
	paused time.Time // mail stops for chat until then
	slot   time.Time // when we may say something in the moment that is free for all
	listed time.Time // when we were last named as waiting
	asked  int
	askAt  time.Time
	hidden Addr // the last station that something was sent to, though we do not hear it
	hideAt time.Time
	mailAt time.Time // when anything of mail was
	chatAt time.Time // when chat was last on the channel

	// at the cloud that hands them out
	want   map[Addr]*floorWant
	on     bool      // a turn is running
	to     Addr      // whose
	gave   time.Time // since when
	stir   time.Time // when something of it was last heard
	till   time.Time
	used   bool
	open   time.Time // a moment for everyone until then
	opened time.Time
	ran    bool      // mail has moved since then
	ownAt  time.Time // when our own mail last had a turn
	told   bool      // the others think that the turns go on
	busyAt time.Time // since when something is on the channel
	heard  time.Time // when a frame last came whole
	spoilt int       // transmissions lately that nothing came of
	spAt   time.Time
	wide   int // slots in the next free moment
	tm     *Timer
	final  map[uint64]bool // pieces whose receipt went out with no acknowledgement wanted
}

// MailAsBefore makes this station send mail as versions without turns do. For tests.
func (n *Node) MailAsBefore() { n.noFloor = true }

func (n *Node) turnsWith(a Addr) bool {
	nb := n.nb[a]
	return !n.noFloor && nb != nil && nb.turns
}

// mailWaiting counts the messages this station has for a channel.
func (p *port) mailWaiting() (k int) {
	for _, x := range p.n.xfers {
		if x.over || x.began.IsZero() || len(x.todo) == 0 {
			continue
		}
		if _, o, ok := p.n.nextHop(x.target, None); ok && o == p {
			k++
		}
	}
	for _, pl := range p.n.gr.plans {
		for _, s := range pl.outs {
			if s.p == p && !s.over && len(s.asked) == 0 {
				k++
			}
		}
	}
	return k
}

// mailStops says whether mail is standing still to let people chat.
func (p *port) mailStops() bool { return p.n.L.Now().Before(p.fl.paused) }

// floorLed says whether a cloud hands out turns here now.
func (p *port) floorLed() bool {
	return p.fl.led && p.n.L.Now().Sub(p.fl.hostAt) < floorLed
}

// floorShared says whether another cloud is heard here. Then nobody hands out
// turns: mail goes on from one cloud to the next, and each of them would have
// to ask the other for every step.
func (p *port) floorShared() bool {
	for _, nb := range p.n.nb {
		if lk := nb.Links[p.i]; lk != nil && nb.Role != Client && p.n.L.Now().Sub(lk.Heard) < floorDeaf {
			return true
		}
	}
	return false
}

// floorCloud is the cloud to ask for a turn, or None.
func (p *port) floorCloud(next Addr) Addr {
	n := p.n
	if n.isRepeater() {
		return None
	}
	for _, a := range []Addr{p.fl.host, next, n.home} {
		if a != None && n.turnsWith(a) && n.nb[a].Role != Client && n.nb[a].Links[p.i] != nil && n.L.Now().Sub(n.nb[a].Links[p.i].Heard) < floorThere && n.up(a) {
			return a
		}
	}
	return None
}

// floorLeads says whether this station hands out turns.
func (p *port) floorLeads() bool {
	return !p.n.noFloor && p.n.isRepeater() && !p.longRange() && !p.floorShared()
}

// floorBusy says whether there is reason to hand out turns: someone waits, or
// mail moves through here while people chat.
func (p *port) floorBusy() bool {
	return len(p.fl.want) > 0 || p.n.chatting() && p.mailWaiting() > 0 && p.floorAny() || p.fl.spoilt >= 2 && p.n.L.Now().Sub(p.fl.mailAt) < floorMail && p.floorAny()
}

// inUse says whether others' mail has been on the channel lately.
func (p *port) inUse(next Addr) bool {
	now, n := p.n.L.Now(), p.n
	if !p.floorLed() && (p.lost == 0 || now.Sub(p.lostAt) > time.Minute || !p.floorDeaf()) {
		return false // listening first is enough, and quicker
	}
	return now.Before(p.nav) || now.Sub(p.otherAt) < floorNear || now.Sub(p.fl.hostAt) < floorNear ||
		p.lost > 0 && now.Sub(p.lostAt) < floorNear || n.mailFrom(next)
}

// floorWaits says whether a frame has to wait for its turn, and for how long
// before it looks again. It asks for a turn if that is due.
func (p *port) floorWaits(t *txItem) time.Duration {
	n, k, now := p.n, &p.fl, p.n.L.Now()
	look := 300 * time.Millisecond
	if n.noFloor || p.runs() || p.longRange() || t.rode {
		return 0
	}
	switch t.f.Type {
	case TAck, TStatus, TTurn:
		return 0
	case TGroup:
		if t.f.Next != Everyone {
			return 0 // an answer, which has a slot
		}
	case TChat:
		if t.prio != prioAck && (p.floorLed() && now.Before(k.taken) || p.floorLeads() && k.on && k.to != n.Cfg.Call) {
			return look
		}
		return 0
	}
	mail := (t.f.Type == TData || t.f.Type == TGroup) && t.f.Src == n.Cfg.Call
	if p.floorLeads() {
		if !mail {
			if k.on {
				return look
			}
			return 0
		}
		if !p.floorBusy() && !k.on || k.on && k.to == n.Cfg.Call {
			return 0
		}
		if k.tm == nil || k.tm.dead {
			p.floorSoon(50 * time.Millisecond)
		}
		return look
	}
	if now.Before(k.mine) {
		if mail {
			return 0
		}
		return look
	}
	a := p.floorCloud(t.f.Next)
	if a == None {
		return 0
	}
	if p.floorLed() {
		if k.slot.IsZero() || now.Before(k.slot) {
			return look
		}
		late := now.Sub(k.slot) > 400*time.Millisecond || p.m.Busy()
		k.slot = time.Time{}
		if late {
			return look
		}
		if mail && now.Sub(k.listed) < floorHope {
			return look // it has its place already
		}
		if !mail || len(t.f.Payload)+HeaderSize <= ShortFrame {
			return 0
		}
		p.floorAsk(a)
		return look
	}
	if !mail {
		return 0
	}
	if k.asked >= floorAsks {
		if now.Sub(k.askAt) > floorTired {
			k.asked = 0
		}
		return 0
	}
	if now.Sub(k.askAt) < floorReply {
		return look + n.jitter(0, 900)
	}
	if len(t.f.Payload)+HeaderSize <= ShortFrame && p.lost == 0 || !p.inUse(t.f.Next) {
		return 0 // no longer than the question would be, or nobody to wait for
	}
	p.floorAsk(a)
	return look
}

func (p *port) floorAsk(a Addr) {
	n, k := p.n, &p.fl
	k.askAt = n.L.Now()
	p.enqueue(&txItem{f: &Frame{Type: TTurn}, prio: prioAck, make: func() *Frame {
		k.askAt = n.L.Now()
		k.asked++
		return p.turnFrame(turnWord{want: p.mailWaiting(), to: a})
	}})
}

func (p *port) turnFrame(w turnWord) *Frame {
	n := p.n
	return &Frame{Type: TTurn, Hops: 1, Next: Everyone, Src: n.Cfg.Call, Dst: Everyone, ID: n.newID(), Payload: w.encode()}
}

// turnHeard takes in what another station says about turns.
func (p *port) turnHeard(from Addr, w turnWord) {
	n, k, now := p.n, &p.fl, p.n.L.Now()
	nb := n.nb[from]
	if n.noFloor || nb == nil || p.longRange() {
		return
	}
	nb.turns = true
	if !w.gives {
		if w.to == n.Cfg.Call && p.floorLeads() {
			p.floorWish(from, w.want)
			p.floorSoon(150 * time.Millisecond)
		}
		return
	}
	if nb.Role == Client {
		return
	}
	if n.isRepeater() {
		if w.to != None && w.to != n.Cfg.Call {
			p.setNav(now.Add(2 * time.Second)) // not ours to follow, but its mail is about to go
		}
		return
	}
	k.host, k.hostAt, k.led, k.asked = from, now, true, 0
	k.mine, k.taken, k.paused, k.slot = time.Time{}, time.Time{}, time.Time{}, time.Time{}
	// A question that still waits for the channel would go at the same moment
	// as everybody else's.
	p.q = slices.DeleteFunc(p.q, func(t *txItem) bool { return t.f.Type == TTurn })
	if slices.Contains(w.list, shortName(n.Cfg.Call)) {
		k.listed, k.asked = now, 0
	} else {
		k.listed = time.Time{}
	}
	switch {
	case w.to == n.Cfg.Call:
		k.mine, k.asked, k.askAt = now.Add(w.dur), 0, time.Time{}
		p.nav = now
		p.floorKick()
	case w.to != None:
		k.taken = now.Add(w.dur)
		p.pairAt = now
	case w.dur == 0:
		k.led = false
	default:
		p.nav = now
		p.gap, p.pairAt = now.Add(w.dur), time.Time{}
		lead := n.rng.Intn(700)
		if w.pause {
			k.paused = now.Add(pauseMost)
			lead += int(pauseLead / time.Millisecond) // chat first
		}
		k.slot = now.Add(time.Duration(lead+n.rng.Intn(max(1, int(w.dur/floorSlot)))*int(floorSlot/time.Millisecond)) * time.Millisecond)
	}
}

// floorKick has mail of ours that waits go on at once.
func (p *port) floorKick() {
	if i := slices.IndexFunc(p.q, func(q *txItem) bool { return q.f.Type == TData && q.f.Src == p.n.Cfg.Call }); i >= 0 && !p.sending && p.waiting == nil {
		t := p.q[i]
		p.q = slices.Insert(slices.Delete(p.q, i, i+1), 0, t)
		p.tryTm.Stop()
		p.tryTm = p.n.after(50*time.Millisecond, p.attempt)
	}
}

// ---- handing them out ----

func (p *port) floorWish(a Addr, many int) {
	k := &p.fl
	if many == 0 {
		delete(k.want, a)
		return
	}
	if k.want == nil {
		k.want = map[Addr]*floorWant{}
	}
	if w := k.want[a]; w != nil {
		w.left = many
		return
	}
	k.want[a] = &floorWant{since: p.n.L.Now(), left: many}
}

func (p *port) floorSoon(d time.Duration) {
	p.fl.tm.Stop()
	p.fl.tm = p.n.after(d, p.floorStep)
}

// floorStir notes that whoever has the turn is using it, and when chat was last
// on the channel.
func (p *port) floorStir(f *Frame, heard bool) {
	k, me, now := &p.fl, p.n.Cfg.Call, p.n.L.Now()
	if heard {
		k.heard = now
		if f.Next != Everyone && f.Next != me && !p.hears(f.Next) {
			k.hidden, k.hideAt = f.Next, now
		}
	}
	if f.Type == TChat {
		k.chatAt = now
	}
	if f.Type == TData || f.Type == TStatus || f.Type == TTurn || f.Type == TGroup {
		k.mailAt = now
	}
	if !k.on || f.Type == TChat || f.Type == THello || f.Type == TTurn {
		return
	}
	if f.Prev == k.to || f.Next == k.to || k.to == me && (!heard || f.Next == me) {
		k.stir = now
		k.used = true
	}
}

// floorWatch runs at a cloud all the time. Transmissions that nothing comes of
// are stations that do not hear each other, sending at once.
func (p *port) floorWatch() {
	n, k, now := p.n, &p.fl, p.n.L.Now()
	n.after(400*time.Millisecond, p.floorWatch)
	if n.noFloor || p.longRange() {
		return
	}
	busy := !p.sending && p.m.Busy()
	if busy && k.busyAt.IsZero() {
		k.busyAt = now
	}
	if !busy && !k.busyAt.IsZero() {
		if now.Sub(k.busyAt) > 1200*time.Millisecond && k.heard.Before(k.busyAt) && !p.sending {
			if now.Sub(k.spAt) > 20*time.Second {
				k.spoilt = 0
			}
			k.spoilt++
			k.spAt = now
			k.wide = min(6, max(2, k.wide)+1)
			if k.spoilt >= 2 && now.Sub(k.mailAt) < floorMail && p.floorAny() && p.floorLeads() && !k.on {
				p.floorSoon(50 * time.Millisecond)
			}
		}
		k.busyAt = time.Time{}
	}
	if k.spoilt > 0 && now.Sub(k.spAt) > 20*time.Second {
		k.spoilt, k.wide = 0, 0
	}
}

// floorDeaf says whether there are stations here that we do not hear.
func (p *port) floorDeaf() bool {
	return p.fl.hidden != None && p.n.L.Now().Sub(p.fl.hideAt) < floorDeaf && !p.hears(p.fl.hidden)
}

// hears says whether a station was heard here lately.
func (p *port) hears(a Addr) bool {
	nb := p.n.nb[a]
	return nb != nil && nb.Links[p.i] != nil && p.n.L.Now().Sub(nb.Links[p.i].Heard) < floorDeaf
}

// floorAny says whether any station here reads turns and does not hear everyone.
func (p *port) floorAny() bool {
	for _, nb := range p.n.nb {
		if nb.turns && nb.Links[p.i] != nil && nb.deaf {
			return true
		}
	}
	return false
}

// floorPick settles who is next, and says so in w. ok is false if there is
// nothing to say.
func (p *port) floorPick() (w turnWord, ok bool) {
	n, k, now := p.n, &p.fl, p.n.L.Now()
	w = turnWord{gives: true, dur: floorTurn}
	k.on = false
	if !p.floorBusy() {
		ok, k.told = k.told, false
		w.dur = 0
		return w, ok
	}
	own := p.mailWaiting()
	best, since := None, time.Time{}
	for a, v := range k.want {
		if best == None || v.since.Before(since) || v.since.Equal(since) && a.String() < best.String() {
			best, since = a, v.since
		}
	}
	if own > 0 && (best == None || k.ownAt.Before(since)) {
		best = n.Cfg.Call
	}
	rest := k.open.Before(now) && now.Sub(k.open) < 1500*time.Millisecond // it has just been everyone's
	lively := n.chatting()
	due := best == None || !rest && (lively && (k.ran || p.chatSettles()) || now.Sub(k.opened) > floorEvery || k.spoilt >= 2)
	for a := range k.want {
		if (a != best || due) && len(w.list) < 12 {
			w.list = append(w.list, shortName(a))
		}
	}
	slices.Sort(w.list)
	k.told = true
	if due {
		slots := max(1, k.wide)
		if k.wide > 0 {
			k.wide--
		}
		if k.spoilt >= 2 {
			k.spoilt = 0
		}
		w.dur, w.pause = time.Duration(slots)*floorSlot, lively
		k.opened, k.ran = now, false
		// Until the last who may say something has been noticed, counted from the end of this.
		k.open = now.Add(p.air(ShortFrame, false) + w.dur)
		if lively {
			k.open = k.open.Add(pauseLead)
			k.paused = now.Add(pauseMost)
		}
		return w, true
	}
	k.paused, k.ran = time.Time{}, true
	w.to = best
	k.on, k.to, k.gave, k.stir, k.used = true, best, now, now, false
	k.till = now.Add(2 * floorTurn)
	if best == n.Cfg.Call {
		k.ownAt = now
	} else {
		k.want[best].since = now
	}
	return w, true
}

// chatSettles says whether people are still busy with a line.
func (p *port) chatSettles() bool {
	k, now, net := &p.fl, p.n.L.Now(), &p.n.ct.net
	return now.Sub(k.chatAt) < 2200*time.Millisecond || net.leading && now.Before(net.until.Add(200*time.Millisecond)) || len(net.pend) > 0
}

// floorStep looks after the turn that is running, and gives the next one when
// it has not gone along with an answer.
func (p *port) floorStep() {
	n, k, now := p.n, &p.fl, p.n.L.Now()
	k.tm = nil
	if !p.floorLeads() {
		k.on = false
		clear(k.want)
		return
	}
	if p.m.Busy() || p.sending || p.waiting != nil || p.runs() {
		if k.on {
			k.stir = now
		}
		p.floorSoon(300 * time.Millisecond)
		return
	}
	if k.on {
		limit := floorStart
		if k.used {
			limit = floorPause
		}
		if now.Sub(k.stir) < limit && now.Before(k.till) {
			p.floorSoon(300 * time.Millisecond)
			return
		}
		if w := k.want[k.to]; w != nil && !k.used {
			if w.lapse++; w.lapse >= 2 {
				delete(k.want, k.to)
			}
		}
		k.on = false
	}
	if now.Before(k.open) || now.Before(k.paused) && p.chatSettles() {
		p.floorSoon(250 * time.Millisecond)
		return
	}
	if now.Before(k.paused) {
		k.open = now.Add(-time.Millisecond) // it was everyone's until now
	}
	if now.Before(p.quiet) || now.Before(p.nav) {
		p.floorSoon(200 * time.Millisecond)
		return
	}
	w, ok := p.floorPick()
	if !ok {
		p.kick()
		return
	}
	p.floorSoon(300 * time.Millisecond)
	if w.to == n.Cfg.Call {
		p.floorKick() // our own mail needs no announcement: it is one
		return
	}
	p.enqueue(&txItem{f: p.turnFrame(w), prio: prioAck})
}

// floorEnds gives what goes at the end of an answer that ends a message, or a
// run in the middle of one.
func (p *port) floorEnds(to Addr, done bool) (w turnWord, ok bool) {
	n, k := p.n, &p.fl
	if !p.floorLeads() {
		if m := p.mailWaiting(); m > 0 && (p.floorDeaf() || p.floorLed()) && p.floorCloud(to) == to {
			return turnWord{want: m, to: to}, true
		}
		return w, false
	}
	if k.on && k.to != to && k.to != n.Cfg.Call {
		return w, false // it is not the one whose turn it is
	}
	if !done && to != n.Cfg.Call {
		now := n.L.Now()
		if n.chatting() && (p.floorBusy() || k.on) && (!k.on || now.Sub(k.gave) > floorLively) || k.on && !now.Before(k.till) {
			// The rest has its place after the others.
			if k.want[to] == nil {
				p.floorWish(to, 1)
			}
			k.want[to].since = now
		} else if !k.on {
			return w, false
		} else {
			k.stir, k.used = now, true
			w = turnWord{gives: true, to: to, dur: floorTurn}
			for a := range k.want {
				if a != to && len(w.list) < 12 {
					w.list = append(w.list, shortName(a))
				}
			}
			slices.Sort(w.list)
			return w, true
		}
	}
	w, ok = p.floorPick()
	if ok {
		p.floorSoon(300 * time.Millisecond)
	}
	return w, ok
}

// readTurn takes the word about turns out of a frame, whoever it is for.
func (p *port) readTurn(f *Frame) (w turnWord, ok bool) {
	if p.n.noFloor {
		return w, false
	}
	switch f.Type {
	case TTurn:
		return decodeTurn(f.Payload)
	case TStatus:
		f.Payload, w, ok = cutTurn(f.Payload)
	case TAck:
		turns := len(f.Payload) >= 7 && f.Payload[6]&ackTurns != 0
		if nb := p.n.nb[f.Prev]; nb != nil {
			nb.turns, nb.deaf = turns, turns && f.Payload[6]&ackDeaf != 0
		}
		if !turns {
			return w, false
		}
		f.Payload, w, ok = cutTurn(f.Payload)
	}
	return w, ok
}

// ackTurn adds to an acknowledgement that we read turns, and what there is to
// say about them: the next turn, if what it acknowledges is the receipt for
// mail of ours.
func (p *port) ackTurn(f *Frame, b []byte) []byte {
	if p.n.noFloor {
		return b
	}
	if p.n.isRepeater() && !p.floorLeads() {
		return b // so that nobody asks it
	}
	b[6] |= ackTurns
	if p.floorDeaf() {
		b[6] |= ackDeaf
	}
	k := &p.fl
	switch {
	case f.Type == TStatus && (!isList(f) || !k.on) && (k.on && k.to == p.n.Cfg.Call || !k.on):
		if p.floorLeads() {
			if w, ok := p.floorEnds(f.Prev, true); ok {
				return withTurn(b, w)
			}
		}
	case f.Type == TData:
		if w, ok := p.floorEnds(f.Prev, false); ok {
			return withTurn(b, w)
		}
	}
	return b
}

// statusTurn does the same for an answer to mail. One that ends a message and
// gives the next turn is not acknowledged: that would run into whoever has it.
func (p *port) statusTurn(g *Frame, done bool) {
	n := p.n
	if !n.turnsWith(g.Next) {
		return
	}
	if v := p.fl.want[g.Next]; v != nil && done {
		v.lapse = 0
		if v.left--; v.left <= 0 {
			delete(p.fl.want, g.Next)
		}
	}
	w, ok := p.floorEnds(g.Next, done)
	if !ok {
		return
	}
	g.Payload = withTurn(g.Payload, w)
	if w.gives && w.to != g.Next {
		g.NoAck = true
		if p.fl.final == nil {
			p.fl.final = map[uint64]bool{}
		}
		if len(p.fl.final) > 200 {
			clear(p.fl.final)
		}
		p.fl.final[seenKey(g.Dst, g.ID)] = true
	}
}

// saidFinal says whether f is a piece whose receipt we sent without asking for
// an acknowledgement. Its sender has missed it, so it has to go again.
func (n *Node) saidFinal(f *Frame) bool {
	for _, p := range n.ports {
		if p.fl.final[seenKey(f.Src, f.ID)] {
			return true
		}
	}
	return false
}

// floorRan ends our own turn after one run of pieces while people chat.
func (p *port) floorRan(f *Frame) {
	if k := &p.fl; k.on && k.to == p.n.Cfg.Call && f.Type == TData && p.n.chatting() && p.floorLeads() && p.n.L.Now().Sub(k.gave) > floorLively {
		k.on, k.ownAt = false, p.n.L.Now()
		p.floorSoon(150 * time.Millisecond)
	}
}

// floorHolds says whether the next piece to a station has to wait for a turn.
func (n *Node) floorHolds(to Addr) bool {
	_, p, ok := n.nextHop(to, None)
	return ok && !n.noFloor && p.floorLeads() && p.floorBusy() && !p.fl.on
}

// floorOurs says whether a frame is mail that has its turn now.
func (p *port) floorOurs(t *txItem) bool {
	k := &p.fl
	return t.f.Type == TData && (p.n.L.Now().Before(k.mine) || k.on && k.to == p.n.Cfg.Call)
}
