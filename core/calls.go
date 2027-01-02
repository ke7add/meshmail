package core

import "time"

// A call to one station (a signed introduction, an answer to a call, a test of
// a link that failed) must not run into an exchange that is going on:
//
//   - into mail: on the air, 31 Dec 2026, three of them went out in the middle
//     of a message and cost it 20 seconds;
//   - into the answer to a line of chat between two: 1 Jan 2027.
//
// So it leaves the queue and comes back a little later. Calls go before mail,
// and there may be many on a busy channel. Taken out one by one, each after a
// turn of its own, the first were back before the last had gone: then the mail
// behind them never went, and they waited for that very mail. So all of them
// leave at once, one for each station is kept, and none waits for ever.

// callPuts is how often a call is put off, for whichever reason: 3 to 5
// minutes in all.
const callPuts = 40

// aCall says whether a frame is a call to one station.
func aCall(f *Frame) bool { return f.Type == THello && f.Next != Everyone }

func asksBack(f *Frame) bool { return len(f.Payload) > 1 && f.Payload[1]&capAsk != 0 }

// callWaits says whether a call must be put off now.
func (p *port) callWaits(t *txItem) bool {
	return t.f.Type == THello && t.putOff < callPuts && (p.duoDue() || aCall(t.f) && p.n.mailMoving(p))
}

// putOffCalls takes every call that must wait out of the queue.
func (p *port) putOffCalls() {
	mail := p.n.mailMoving(p)
	var stay, off []*txItem
	for _, t := range p.q {
		if p.callWaits(t) {
			off = append(off, t)
		} else {
			stay = append(stay, t)
		}
	}
	p.q = stay
	for _, t := range off {
		t.putOff++
		d := p.n.jitter(3000, 5000)
		if mail {
			d = p.n.jitter(6000, 10000)
		}
		p.putOff(t, d)
	}
}

// putOff brings a call back after a while. Of two for one station the newer
// goes, or the one that asks for an answer.
func (p *port) putOff(t *txItem, d time.Duration) {
	a := t.f.Next
	if !aCall(t.f) {
		p.n.after(d, func() { p.enqueue(t) })
		return
	}
	if o := p.calls[a]; o != nil {
		if asksBack(t.f) || !asksBack(o.f) {
			o.f, o.done, o.probe = t.f, t.done, t.probe
		}
		return
	}
	if p.calls == nil {
		p.calls = map[Addr]*txItem{}
	}
	p.calls[a] = t
	p.n.after(d, func() {
		delete(p.calls, a)
		p.enqueue(t)
	})
}

// hasCall says whether a signed call to a station waits to go already, one
// that asks for an answer if that is wanted.
func (p *port) hasCall(a Addr, ask bool) bool {
	same := func(t *txItem) bool {
		return t != nil && aCall(t.f) && t.f.Next == a && !t.probe && (!ask || asksBack(t.f))
	}
	for _, t := range p.q {
		if same(t) {
			return true
		}
	}
	return same(p.calls[a])
}

// callYields says whether a call that went unanswered must leave the channel to
// people who chat. Stations that hear only a cloud do not hear each other's
// calls, so those met, and each went again within seconds: with five of them
// calls alone took more time than there is, for ten minutes after the cloud
// had started, and hardly a line of chat came through. Nothing in a chat needs
// the call, so it waits longer each time.
func (p *port) callYields(t *txItem) bool {
	return aCall(t.f) && !p.longRange() && !p.lastChat.IsZero() && p.n.L.Now().Sub(p.lastChat) < 3*time.Minute && !p.n.Sending()
}

// hearsLately says whether a station has been heard in the last minutes.
func (p *port) hearsLately(a Addr) bool {
	lk := p.n.link(p, a)
	return lk != nil && p.n.L.Now().Sub(lk.Heard) < 2*time.Minute
}

// callLater gives up a call without blaming the link: the station is there, and
// a crowd of others in the chat is the likely reason that it did not answer.
func (p *port) callLater(t *txItem) {
	a := t.f.Next
	if t.done != nil {
		t.done(false)
	}
	p.n.after(p.n.jitter(60000, 120000), func() {
		if a == p.n.home {
			p.n.register()
		}
	})
}
