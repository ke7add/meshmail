package core

import (
	"encoding/binary"
	"sort"
	"time"
)

// Backbone repeaters keep one route to every other backbone repeater, using
// Babel's feasibility rule: never take a route that could pass back through us.

const unreachable = 0xffff
const updateEvery = 15 * time.Minute

// How long an advertised route is believed without being heard again.
const (
	advertLife   = time.Hour
	advertLifeHF = 150 * time.Minute // tables are rare there; see tables.go
	// What has been promised about a route counts for longer than any other
	// cloud can go on using it. Forgotten sooner, a cloud could take its own
	// old route back from a neighbour, and mail would go in circles.
	promiseLife = 12 * time.Hour
)

type advert struct {
	seq    uint32
	metric uint16 // expected airtime in 10 ms units
	at     time.Time
	hf     bool // it came over HF
}

func (a advert) better(b advert) bool {
	d := int32(a.seq - b.seq)
	return d > 0 || d == 0 && a.metric < b.metric
}

func (a advert) stale(now time.Time) bool {
	if a.hf {
		return now.Sub(a.at) > advertLifeHF
	}
	return now.Sub(a.at) > advertLife
}

type Route struct {
	Dest   Addr
	Via    Addr
	Seq    uint32
	Metric uint16
	At     time.Time
	rival  Addr      // a next cloud that has been somewhat cheaper
	since  time.Time // since then
}

// linkCost is the expected time on the air for a hop, in 10 ms units: a
// short frame sent the sturdy way on the VHF high band is the measure.
//
// The order of bands comes first (see bands.go). A hop on a lower group costs
// twice as much, so that where the number of hops is the same the higher band
// mostly wins, and several hops on VHF or UHF win over one on HF. Within a
// group it counts how fast the link carries a piece of mail that is passed on,
// which is never less than half as long as the sturdy way here, and how often
// it takes more than one try.
func (n *Node) linkCost(a Addr) uint16 {
	nb := n.nb[a]
	if nb == nil {
		return unreachable
	}
	p, lk := n.bestLink(nb)
	if lk == nil {
		return unreachable
	}
	c := Airtime(ShortFrame, false).Seconds() * 100 * n.pace(p, lk, nb)
	switch p.group() {
	case BandUHF:
		c *= 0.5
	case BandLow:
		c *= 2
	case BandHF:
		return uint16(c * 12 / max(lk.Quality, 0.3))
	}
	return uint16(c / max(lk.Quality, 0.1))
}

// pace is how long a piece of mail for others takes on a link, as a share of
// the sturdy way: from 0.5 to 1. Such pieces are small, so the fastest steps,
// which are for long runs to a neighbour, do not come into it. The far
// station's last reports are used however old they are: clouds that have
// nothing to send each other get no new ones, and a route that changed with
// every silence would be worse than one chosen on an old reading.
func (n *Node) pace(p *port, lk *Link, nb *Neighbor) float64 {
	size, quick := n.long(), false
	if r, ok := p.m.(Rated); ok {
		quick = n.Cfg.Wide && lk.theirAvg > 0 && r.Rate(lk.theirAvg)+lk.boost >= r.FastStep()
	} else {
		quick = n.Cfg.Wide && p.m.CanWide() && nb.Caps&capWide != 0 && lk.SNR > 18
	}
	if !quick {
		return 1
	}
	ack := p.air(HeaderSize+4, false).Seconds()
	return max(0.5, min(1, (p.air(size, true).Seconds()+ack)/(p.air(size, false).Seconds()+ack)))
}

func (n *Node) routeTick() {
	n.after(updateEvery+n.jitter(-60000, 60000), n.routeTick)
	now := n.L.Now()
	for d, m := range n.adv {
		for v := range m {
			if nb := n.nb[v]; nb == nil || m[v].stale(now) {
				delete(m, v)
			}
		}
		if len(m) == 0 {
			delete(n.adv, d)
		}
	}
	for d, a := range n.fd {
		if n.adv[d] == nil && now.Sub(a.at) > promiseLife {
			delete(n.fd, d)
		}
	}
	for d, r := range n.routes {
		if r.Metric != unreachable {
			n.pick(d)
		}
	}
	n.bumpSeq()
	n.sendRoutes()
}

func (n *Node) bumpSeq() {
	n.Store.State.RouteSeq = max(n.Store.State.RouteSeq+1, uint32(n.L.Now().Unix()))
	n.Store.SaveState()
}

func (n *Node) routesChangedSoon() {
	if n.Cfg.Role != Backbone || n.routeTimer != nil {
		return
	}
	wait := n.jitter(1000, 5000)
	if s := n.lastRoute.Add(20 * time.Second).Sub(n.L.Now()); s > wait {
		wait = s
	}
	n.routeTimer = n.after(wait, func() {
		n.routeTimer = nil
		n.sendRoutes()
		// Broadcasts are not acknowledged, so say it once more.
		n.after(n.jitter(8000, 18000), func() {
			if n.routeTimer == nil {
				n.sendRoutes()
			}
		})
	})
}

func (n *Node) broadcast(t Type, hops byte, b []byte) {
	f := &Frame{Type: t, Hops: hops, Next: Everyone, Src: n.Cfg.Call, Dst: Everyone, ID: n.newID(), Payload: b}
	n.seal(f)
	n.flood(f)
}

func (n *Node) flood(f *Frame) {
	for _, p := range n.ports {
		g := *f
		p.enqueue(&txItem{f: &g, prio: prioControl})
	}
}

func (n *Node) onRoutes(p *port, f *Frame) {
	if n.Cfg.Role != Backbone || !n.up(f.Prev) {
		return
	}
	r := reader{b: f.Payload}
	for len(r.b) > 0 {
		d := r.addr()
		a := advert{seq: r.u32(), metric: r.u16(), at: n.L.Now(), hf: p.longRange()}
		if r.bad {
			return
		}
		if d == n.Cfg.Call {
			// Someone remembers a newer number than ours: move past it.
			if int32(a.seq-n.Store.State.RouteSeq) > 0 && a.metric != unreachable {
				n.Store.State.RouteSeq = a.seq
				n.bumpSeq()
				n.routesChangedSoon()
			}
			continue
		}
		if n.adv[d] == nil {
			n.adv[d] = map[Addr]advert{}
		}
		if a.metric == unreachable {
			delete(n.adv[d], f.Prev)
		} else {
			n.adv[d][f.Prev] = a
		}
		n.pick(d)
		if was, ok := n.wanted[d]; ok {
			if r := n.routes[d]; r != nil && r.Metric != unreachable && int32(r.Seq-was) > 0 {
				// A neighbour asked for this, and would otherwise wait for
				// the next table.
				delete(n.wanted, d)
				n.routesChangedSoon()
			}
		}
	}
}

// pick chooses the best route to d that cannot loop.
func (n *Node) pick(d Addr) {
	old := n.routes[d]
	var best, keep *Route
	blocked := false
	for via, a := range n.adv[d] {
		c := uint32(n.linkCost(via)) + uint32(a.metric)
		if c >= unreachable || a.stale(n.L.Now()) {
			continue
		}
		if fd, ok := n.fd[d]; ok && !a.better(fd) {
			blocked = true
			continue
		}
		if old != nil && via == old.Via {
			keep = &Route{Dest: d, Via: via, Seq: a.seq, Metric: uint16(c), At: n.L.Now()}
		}
		if best == nil || uint16(c) < best.Metric || uint16(c) == best.Metric && string(via[:]) < string(best.Via[:]) {
			best = &Route{Dest: d, Via: via, Seq: a.seq, Metric: uint16(c), At: n.L.Now()}
		}
	}
	switch {
	case best == nil && old == nil:
	case best == nil:
		if old.Metric != unreachable {
			n.logf("Lost the route to %s", d)
			old.Metric, old.Via = unreachable, None
			n.routesChangedSoon()
			n.askSeq(d)
		} else if blocked {
			n.askSeq(d)
		}
	default:
		// Stay with the present route unless the new one is clearly cheaper,
		// or has been somewhat cheaper for a good while. Costs go up and down
		// with every lost frame, but a quicker link stays quicker.
		if keep != nil && best.Via != keep.Via {
			keep.rival, keep.since = old.rival, old.since
			share := float64(best.Metric) / float64(keep.Metric)
			if share > 0.9 {
				keep.rival = None
			} else if keep.rival != best.Via {
				keep.rival, keep.since = best.Via, n.L.Now()
			}
			if share > 0.75 && (keep.rival == None || n.L.Now().Sub(keep.since) < 10*time.Minute) {
				best = keep
			}
		}
		n.routes[d] = best
		if old == nil || old.Metric == unreachable || old.Via != best.Via {
			if best.Via == d {
				n.logf("Route to %s is now direct", d)
			} else {
				n.logf("Route to %s is now through %s", d, best.Via)
			}
			n.routesChangedSoon()
		} else if diff := int(best.Metric) - int(old.Metric); diff > 200 || diff < -200 {
			n.routesChangedSoon()
		}
	}
	if best != nil && (old == nil || old.Metric == unreachable) {
		n.kickAll()
	}
}

func (n *Node) askSeq(d Addr) {
	if n.L.Now().Sub(n.lastDir[askKey(d)]) < 30*time.Second {
		return
	}
	n.lastDir[askKey(d)] = n.L.Now()
	n.after(n.jitter(500, 3000), func() {
		f := &Frame{Type: TSeqReq, Hops: byte(n.Cfg.HopLimit), Next: Everyone, Src: n.Cfg.Call, Dst: Everyone, ID: n.newID(), Payload: append([]byte(nil), d[:]...)}
		n.seal(f)
		n.floodRoutes(f, d)
	})
}

// askKey keeps request times apart from directory times in the same map.
func askKey(d Addr) Addr { d[6] |= 0x80; return d }

func (n *Node) onSeqReq(p *port, f *Frame) {
	if n.Cfg.Role != Backbone || len(f.Payload) != 7 {
		return
	}
	var d Addr
	copy(d[:], f.Payload)
	if p.longRange() {
		if p.want == nil {
			p.want = map[Addr]bool{}
		}
		p.want[d] = true
	}
	if r := n.routes[d]; r != nil {
		n.wanted[d] = r.Seq
	} else if d != n.Cfg.Call {
		n.wanted[d] = 0
	}
	if d == n.Cfg.Call {
		if n.L.Now().Sub(n.lastRoute) > 3*time.Second {
			n.bumpSeq()
			n.routesChangedSoon()
		}
		return
	}
	if f.Hops > 1 {
		g := *f
		g.Hops--
		n.after(n.jitter(200, 1500), func() { n.floodRoutes(&g, d) })
	}
}

func (n *Node) linkLost(a Addr) {
	for d, l := range n.learn {
		if l.via == a {
			delete(n.learn, d)
		}
	}
	for d := range n.adv {
		if _, ok := n.adv[d][a]; ok || n.routes[d] != nil && n.routes[d].Via == a {
			n.pick(d)
		}
	}
}

// ---- directory: which repeater each callsign uses ----

func (n *Node) attach(a Addr, seq uint32) {
	if _, had := n.atch[a]; !had {
		n.logf("%s now uses this cloud", a)
	}
	n.atch[a] = n.L.Now()
	r, ok := n.dir[a]
	if ok && (int32(seq-r.Seq) < 0 || seq == r.Seq && r.Home == n.Cfg.Call) {
		return
	}
	n.dir[a] = dirRec{n.Cfg.Call, seq, n.L.Now()}
	n.dirAt = n.L.Now()
	if n.Cfg.Role == Backbone {
		n.share(None, a)
	} else if n.home != None {
		n.queueDir(n.home, a)
	}
}

// reportAll tells our backbone repeater about every station attached here.
func (n *Node) reportAll() {
	if n.Cfg.Role != Area || n.home == None {
		return
	}
	for a := range n.atch {
		n.queueDir(n.home, a)
	}
}

type pendDir struct {
	who   map[Addr]bool
	fails int
	waits int // times put off for passing mail
	last  time.Time
	timer *Timer
}

// queueDir collects records for a neighbour for a few seconds, so that one
// frame carries many and records it already has are dropped.
func (n *Node) queueDir(to Addr, who ...Addr) {
	if len(who) == 0 {
		return
	}
	q := n.pend[to]
	if q == nil {
		q = &pendDir{who: map[Addr]bool{}}
		n.pend[to] = q
	}
	for _, a := range who {
		if a != to {
			q.who[a] = true
		}
	}
	if q.timer == nil {
		wait := n.jitter(3000, 9000) + time.Duration(q.fails)*30*time.Second
		if p, _ := n.bestLinkTo(to); p != nil && p.longRange() && !q.last.IsZero() {
			// On HF news of stations is collected for a while.
			wait = max(wait, q.last.Add(dirEveryHF).Sub(n.L.Now()))
		}
		q.timer = n.after(wait, func() { n.flushDir(to, q) })
	}
}

func (n *Node) flushDir(to Addr, q *pendDir) {
	q.timer = nil
	if p, _ := n.bestLinkTo(to); p != nil && q.waits < 6 {
		// Mail goes first: directory news keeps until the channel is quiet.
		if quiet := n.L.Now().Sub(p.lastMail); quiet < 8*time.Second {
			q.waits++
			q.timer = n.after(8*time.Second-quiet+n.jitter(0, 6000), func() { n.flushDir(to, q) })
			return
		}
	}
	q.waits, q.last = 0, n.L.Now()
	var which []Addr
	for a := range q.who {
		if _, ok := n.dir[a]; ok {
			which = append(which, a)
		}
	}
	sort.Slice(which, func(i, j int) bool { return string(which[i][:]) < string(which[j][:]) })
	q.who = map[Addr]bool{}
	n.sendRecords(to, which, func(ok bool, sent []Addr) {
		if ok {
			q.fails = 0
			return
		}
		if q.fails++; q.fails <= 5 && n.nb[to] != nil {
			n.queueDir(to, sent...)
		} else {
			delete(n.pend, to)
		}
	})
}

func (n *Node) allRecords() []Addr {
	var out []Addr
	for a := range n.dir {
		out = append(out, a)
	}
	return out
}

func (n *Node) recordBytes(a Addr) []byte {
	r := n.dir[a]
	b := append([]byte(nil), a[:]...)
	b = append(b, r.Home[:]...)
	return binary.BigEndian.AppendUint32(b, r.Seq)
}

func (n *Node) dirHash() uint32 {
	if n.Cfg.Role != Backbone {
		return 0
	}
	var h uint32
	for a, r := range n.dir {
		h ^= uint32(seenKey(a, r.Seq)) ^ uint32(seenKey(r.Home, r.Seq)>>32)
	}
	return h
}

// share passes records on to every other backbone repeater in reach.
func (n *Node) share(except Addr, who ...Addr) {
	for _, nb := range n.sortedNeighbors() {
		if nb.Role == Backbone && nb.Addr != except && n.up(nb.Addr) && !n.spareHF(nb.Addr) {
			n.queueDir(nb.Addr, who...)
		}
	}
}

func (n *Node) sendRecords(to Addr, which []Addr, done func(bool, []Addr)) {
	per := (ShortFrame - HeaderSize - sigWithKey) / 18
	if len(which) > per {
		per = (n.long() - HeaderSize - sigWithKey) / 18
	}
	for len(which) > 0 {
		k := min(per, len(which))
		part := which[:k]
		which = which[k:]
		var b []byte
		for _, a := range part {
			b = append(b, n.recordBytes(a)...)
		}
		p, lk := n.bestLinkTo(to)
		if lk == nil {
			done(false, part)
			continue
		}
		f := &Frame{Type: TDir, Hops: 1, Next: to, Src: n.Cfg.Call, Dst: to, ID: n.newID(), Payload: b}
		n.seal(f)
		p.enqueue(&txItem{f: f, prio: prioControl, done: func(ok bool) { done(ok, part) }})
	}
}

func (n *Node) bestLinkTo(a Addr) (*port, *Link) {
	if nb := n.nb[a]; nb != nil {
		return n.bestLink(nb)
	}
	return nil, nil
}

func (n *Node) onDirectory(f *Frame) {
	if n.Cfg.Role != Backbone {
		return
	}
	r := reader{b: f.Payload}
	var changed []Addr
	for len(r.b) > 0 {
		a, h, seq := r.addr(), r.addr(), r.u32()
		if r.bad || !a.Valid() || !h.Valid() {
			break
		}
		old, ok := n.dir[a]
		if ok && int32(seq-old.Seq) <= 0 {
			if seq == old.Seq && h == old.Home {
				old.At = n.L.Now()
				n.dir[a] = old
				if q := n.pend[f.Prev]; q != nil {
					delete(q.who, a) // it has this one already
				}
			}
			continue
		}
		n.dir[a] = dirRec{h, seq, n.L.Now()}
		if h != n.Cfg.Call {
			delete(n.atch, a)
		}
		changed = append(changed, a)
		n.stationHeard(a)
	}
	if len(changed) > 0 {
		n.dirAt = n.L.Now()
		n.share(f.Prev, changed...)
	}
}

// ---- next hop ----

func (n *Node) nextHop(dst, exclude Addr) (Addr, *port, bool) {
	try := func(a Addr) (Addr, *port, bool) {
		if a == None || a == exclude || a == n.Cfg.Call {
			return None, nil, false
		}
		p, lk := n.bestLinkTo(a)
		return a, p, lk != nil
	}
	if a, p, ok := try(dst); ok {
		if p.group() == BandHF {
			if a, p, ok := n.detour(dst, exclude); ok {
				return a, p, true
			}
		}
		return a, p, true
	}
	if n.Cfg.Role == Backbone {
		// Station, then its area repeater, then that repeater's backbone repeater.
		at := dst
		for i := 0; i < 3 && at != None && at != n.Cfg.Call; i++ {
			if a, p, ok := try(at); ok {
				return a, p, true
			}
			if r := n.routes[at]; r != nil && r.Metric != unreachable {
				return try(r.Via)
			}
			at = n.dir[at].Home
		}
	}
	if l, ok := n.learn[dst]; ok {
		if a, p, ok := try(l.via); ok {
			return a, p, true
		}
	}
	if n.Cfg.Role != Backbone {
		return try(n.home)
	}
	return None, nil, false
}

// ---- searching, for when no directory answers ----

const findHops = 4

type find struct {
	at   time.Time
	done []func(bool)
}

// search floods a question for dst up to four hops.
func (n *Node) search(dst Addr, done func(bool)) {
	if f := n.finds[dst]; f != nil {
		if f.done != nil {
			f.done = append(f.done, done)
			return
		}
		// One lost frame is enough for a search to fail, so it may be
		// tried again after a few minutes, not half an hour.
		if n.L.Now().Sub(f.at) < 3*time.Minute {
			done(false)
			return
		}
	}
	n.finds[dst] = &find{at: n.L.Now(), done: []func(bool){done}}
	n.logf("Searching for %s", dst)
	n.broadcast(TFind, byte(min(findHops, n.Cfg.HopLimit)), dst[:])
	n.after(40*time.Second, func() { n.findDone(dst, false) })
}

func (n *Node) findDone(dst Addr, ok bool) {
	f := n.finds[dst]
	if f == nil || f.done == nil {
		return
	}
	d := f.done
	f.done = nil
	if ok {
		delete(n.finds, dst)
	}
	for _, g := range d {
		g(ok)
	}
}

func (n *Node) learnFrom(f *Frame) {
	if f.Src != f.Prev {
		n.learn[f.Src] = learned{f.Prev, f.Hops, n.L.Now()}
	}
	if f.Type == TFound && len(f.Payload) == 7 {
		var t Addr
		copy(t[:], f.Payload)
		if t != n.Cfg.Call && t != f.Prev {
			n.learn[t] = learned{f.Prev, f.Hops, n.L.Now()}
		}
	}
}

func (n *Node) onFind(f *Frame) {
	if len(f.Payload) != 7 || n.nb[f.Prev] == nil {
		return
	}
	n.learnFrom(f)
	var t Addr
	copy(t[:], f.Payload)
	if t == n.Cfg.Call || n.isRepeater() && n.up(t) {
		n.after(n.jitter(300, 1500), func() { n.route(TFound, f.Src, t[:], func(bool) {}) })
		return
	}
	if n.isRepeater() && f.Hops > 1 {
		g := *f
		g.Hops--
		n.after(n.jitter(200, 1500), func() { n.flood(&g) })
	}
}

func (n *Node) onFound(f *Frame) {
	if len(f.Payload) != 7 {
		return
	}
	n.learnFrom(f)
	var t Addr
	copy(t[:], f.Payload)
	n.logf("Found %s", t)
	n.findDone(t, true)
}
