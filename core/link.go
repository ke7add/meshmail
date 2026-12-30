package core

import (
	"encoding/binary"
	"time"
)

const maxTries = 6

const (
	prioAck = iota
	prioControl
	prioShort
	prioBulk
)

func prioFor(f *Frame) int {
	switch {
	case f.Type != TData:
		return prioControl
	case len(f.Payload)+HeaderSize <= ShortFrame:
		return prioShort
	}
	return prioBulk
}

type txItem struct {
	f         *Frame
	prio      int
	quick     bool // relaying at once, so go ahead of other stations
	tries     int
	wideTries int
	wide      bool
	done      func(bool)
}

type airUse struct {
	at time.Time
	d  time.Duration
}

// port is one radio: it takes turns on the channel, repeats and acknowledges.
type port struct {
	n        *Node
	i        int
	name     string
	m        Modem
	q        []*txItem
	sending  bool
	waiting  *txItem
	waitTm   *Timer
	tryTm    *Timer
	hold     time.Time // no long frames before this
	use      []airUse
	lastMail time.Time // mail or an answer to it was last on this channel
}

// Timed is an extra a real modem offers: how long its own frames take, and
// how much longer than the simulated radio it needs to turn an answer round.
type Timed interface {
	Airtime(n int, wide bool) time.Duration
	Slack() time.Duration
}

// Sized is an extra a real modem offers: the largest frame it carries well.
// Mail is cut into pieces that fit, each acknowledged by itself.
type Sized interface {
	Largest() int
}

// long is the largest frame this station makes. It is the smallest that any
// of its radios wants, so a piece fits whichever way it leaves.
func (n *Node) long() int {
	size := LongFrame
	for _, p := range n.ports {
		if s, ok := p.m.(Sized); ok {
			if k := s.Largest(); k > ShortFrame && k < size {
				size = k
			}
		}
	}
	return size
}

func (p *port) air(n int, wide bool) time.Duration {
	if t, ok := p.m.(Timed); ok {
		return t.Airtime(n, wide)
	}
	return Airtime(n, wide)
}

func (p *port) slack() time.Duration {
	if t, ok := p.m.(Timed); ok {
		return t.Slack()
	}
	return 0
}

func (p *port) idle() bool {
	return !p.sending && p.waiting == nil && len(p.q) == 0 && !p.n.Cfg.TxOff
}

func (p *port) enqueue(t *txItem) {
	if len(p.q) >= 300 {
		if t.done != nil {
			t.done(false)
		}
		return
	}
	i := len(p.q)
	for i > 0 && p.q[i-1].prio > t.prio {
		i--
	}
	p.q = append(p.q, nil)
	copy(p.q[i+1:], p.q[i:])
	p.q[i] = t
	if i == 0 {
		p.tryTm.Stop()
		p.tryTm = nil
	}
	p.kick()
}

func (p *port) ack(f *Frame) {
	b := binary.BigEndian.AppendUint32(nil, f.ID)
	a := &Frame{Type: TAck, Hops: 1, Next: f.Prev, Src: p.n.Cfg.Call, Dst: f.Src, ID: f.ID, Payload: b}
	p.enqueue(&txItem{f: a, prio: prioAck})
}

func (p *port) next() *txItem {
	if len(p.q) == 0 || p.sending || p.n.Cfg.TxOff {
		return nil
	}
	if p.waiting != nil && p.q[0].prio != prioAck {
		return nil
	}
	return p.q[0]
}

func (p *port) kick() {
	t := p.next()
	if t == nil || p.tryTm != nil {
		return
	}
	var gap time.Duration
	switch {
	case t.prio == prioAck:
		gap = 50 * time.Millisecond
	case t.quick && t.tries == 0:
		gap = p.n.jitter(50, 250)
	default:
		// Leave room for someone else's acknowledgement, then take a random turn.
		gap = 300*time.Millisecond + p.n.jitter(0, 1500<<min(t.tries, 3))
	}
	if t.prio == prioBulk && !t.quick {
		gap += max(0, p.hold.Sub(p.n.L.Now()))
	}
	p.tryTm = p.n.after(gap, p.attempt)
}

func (p *port) attempt() {
	p.tryTm = nil
	t := p.next()
	if t == nil {
		return
	}
	if p.m.Busy() {
		gap := p.n.jitter(300, 1500<<min(t.tries, 3))
		if t.prio == prioAck {
			gap = p.n.jitter(60, 200)
		}
		p.tryTm = p.n.after(gap, p.attempt)
		return
	}
	p.q = p.q[1:]
	p.transmit(t)
}

func (p *port) transmit(t *txItem) {
	n := p.n
	t.f.Prev = n.Cfg.Call
	data := t.f.Encode()
	unicast := t.f.Next != Everyone && t.f.Type != TAck
	t.wide = false
	if unicast && len(data) > ShortFrame && n.Cfg.Wide && p.m.CanWide() {
		if nb := n.nb[t.f.Next]; nb != nil && nb.Caps&capWide != 0 {
			lk := nb.Links[p.i]
			t.wide = lk != nil && lk.SNR > 16 && n.L.Now().After(lk.NoWide)
		}
	}
	p.sending = true
	p.sawMail(t.f)
	p.used(p.air(len(data), t.wide))
	n.Sent++
	n.seen[seenKey(t.f.Src, t.f.ID)] = n.L.Now()
	p.m.Send(data, t.wide, func() {
		if n.stopped {
			return
		}
		p.sending = false
		if unicast {
			p.waiting = t
			d := 100*time.Millisecond + p.air(HeaderSize+4, false) + 300*time.Millisecond + p.slack()
			if t.f.Next != t.f.Dst {
				d = max(d, 300*time.Millisecond+p.air(len(data), false)+300*time.Millisecond+p.slack())
			}
			p.waitTm = n.after(d, func() { p.noAnswer(t, 0) })
		} else if t.done != nil {
			t.done(true)
		}
		p.kick()
	})
}

// overheard looks for proof that our last frame arrived: an acknowledgement,
// or the next station passing it on.
func (p *port) overheard(f *Frame) {
	t := p.waiting
	if t == nil || f.Prev != t.f.Next || f.ID != t.f.ID {
		return
	}
	if f.Type == TAck {
		if f.Next != p.n.Cfg.Call || f.Dst != t.f.Src {
			return
		}
	} else if f.Src != t.f.Src || f.Type != t.f.Type {
		return
	}
	p.waitTm.Stop()
	p.waiting = nil
	p.n.linkResult(p, t.f.Next, true, t.wide)
	if t.prio == prioBulk && t.f.Next != t.f.Dst {
		// Let this piece get two hops ahead before sending another, because
		// the station after next cannot be heard from here.
		p.hold = p.n.L.Now().Add(2*p.air(p.n.long(), false) + time.Second + 2*p.slack())
	}
	if t.done != nil {
		t.done(true)
	}
	p.kick()
}

func (p *port) noAnswer(t *txItem, checks int) {
	if p.waiting != t {
		return
	}
	if p.m.Busy() && checks < 20 || p.sending {
		p.waitTm = p.n.after(300*time.Millisecond, func() { p.noAnswer(t, checks+1) })
		return
	}
	p.waiting = nil
	p.n.linkResult(p, t.f.Next, false, t.wide)
	if t.wide && t.wideTries < 2 {
		t.wideTries++
	} else {
		t.tries++
	}
	if t.tries < maxTries {
		p.enqueue(t)
		return
	} else {
		p.n.linkFailed(p, t.f.Next)
		if t.done != nil {
			t.done(false)
		}
	}
	p.kick()
}

func (n *Node) link(p *port, a Addr) *Link {
	if nb := n.nb[a]; nb != nil {
		return nb.Links[p.i]
	}
	return nil
}

func (n *Node) linkResult(p *port, a Addr, ok, wide bool) {
	lk := n.link(p, a)
	if lk == nil {
		return
	}
	if ok {
		lk.Quality += (1 - lk.Quality) * 0.15
		lk.fails = 0
		if n.L.Now().Before(lk.DownUntil) {
			lk.DownUntil = time.Time{} // it answered, so the link works after all
			n.after(0, n.chooseHome)
		}
		if wide {
			lk.wideFails = 0
		}
		return
	}
	if wide {
		if lk.wideFails++; lk.wideFails >= 4 {
			lk.wideFails = 0
			lk.NoWide = n.L.Now().Add(15 * time.Minute)
			n.logf("Wide data to %s is failing, using narrow for 15 minutes", a)
		}
		return
	}
	lk.Quality -= lk.Quality * 0.15
}

// linkFailed is called after four unanswered tries.
func (n *Node) linkFailed(p *port, a Addr) {
	lk := n.link(p, a)
	if lk == nil {
		return
	}
	lk.fails++
	lk.failed = n.L.Now()
	// It may only have been a crowded channel, so look again soon, then less often.
	lk.DownUntil = n.L.Now().Add(min(neighborExpiry, 40*time.Second<<min(lk.fails-1, 6)))
	n.logf("%s did not answer on %s", a, p.name)
	if a == n.home || a == n.lostHome {
		// Without this one we may be cut off, so check soon whether it is back.
		n.lostHome = a
		if lk.fails <= 5 {
			n.after(4*time.Second<<(lk.fails-1)+n.jitter(0, 4000), func() {
				if lk.fails > 0 && n.home == None {
					n.helloTo(p, a, true)
				}
			})
		}
	}
	if !n.up(a) {
		n.linkLost(a)
	}
	n.chooseHome()
}

func (p *port) used(d time.Duration) {
	p.use = append(p.use, airUse{p.n.L.Now(), d})
}

func (p *port) sawMail(f *Frame) {
	if f.Type == TData || f.Type == TStatus {
		p.lastMail = p.n.L.Now()
	}
}

func (p *port) trimUse() {
	cut := p.n.L.Now().Add(-10 * time.Minute)
	i := 0
	for i < len(p.use) && p.use[i].at.Before(cut) {
		i++
	}
	p.use = append([]airUse(nil), p.use[i:]...)
}

// Load is the share of the last ten minutes this radio heard or made traffic.
func (p *port) load() float64 {
	cut := p.n.L.Now().Add(-10 * time.Minute)
	var sum time.Duration
	for _, u := range p.use {
		if u.at.After(cut) {
			sum += u.d
		}
	}
	return min(1, sum.Seconds()/600)
}
