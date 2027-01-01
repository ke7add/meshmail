package core

import (
	"encoding/binary"
	"sort"
	"time"
)

// Where route tables go. A table is for the clouds that are neighbours, so it
// goes out on the radios by which those are reached now, the highest band
// each, and on no other. HF is slow and shared with stations far away, so it
// carries a table only for clouds that no higher band reaches straight, and
// rarely: the whole of it about once an hour. In between it carries only what
// matters to a cloud nothing better leads to: that another can no longer be
// reached, or can be again. To a single cloud it is sent by name, and so
// answered; for more than one, what is new is said twice.

const (
	tableEveryHF = 45 * time.Minute // at the first update after that, so 45 to 60 minutes
	newsEveryHF  = 3 * time.Minute  // the least between two parts of a table
	askEveryHF   = 5 * time.Minute  // the same for a question about one route
	dirEveryHF   = 10 * time.Minute // the same for news of which station uses which cloud
)

type routeRec struct {
	d Addr
	a advert
}

// spareHF says that a neighbour is reached straight on HF only, but also by
// way of other clouds on VHF or UHF. Those bring it the news.
func (n *Node) spareHF(a Addr) bool {
	p, _ := n.bestLinkTo(a)
	if p == nil || !p.longRange() {
		return false
	}
	r := n.routes[a]
	if r == nil || r.Metric == unreachable || r.Via == a {
		return false
	}
	q, _ := n.bestLinkTo(r.Via)
	return q != nil && !q.longRange()
}

// tablePorts gives the radios a table has to go out on. The value is false
// for an HF radio that leads only to clouds that get the news another way.
func (n *Node) tablePorts() map[*port]bool {
	to := map[*port]bool{}
	for _, nb := range n.nb {
		if nb.Role != Backbone {
			continue
		}
		if p, _ := n.bestLink(nb); p != nil {
			to[p] = to[p] || !p.longRange() || !n.spareHF(nb.Addr)
			continue
		}
		// It does not answer now, but may still hear this station.
		for i, p := range n.ports {
			if lk := nb.Links[i]; lk != nil && !p.longRange() && n.L.Now().Sub(lk.Heard) < neighborExpiry {
				to[p] = true
			}
		}
	}
	for _, p := range n.ports {
		if p.longRange() || to[p] || p.cloudAt.IsZero() || n.L.Now().Sub(p.cloudAt) > 2*time.Hour {
			continue
		}
		// The last cloud here has gone quiet. It may be back any moment, and
		// tables and questions find that out sooner than the calls do.
		gone := true
		for _, nb := range n.nb {
			gone = gone && (nb.Role != Backbone || nb.Links[p.i] == nil)
		}
		if gone {
			to[p] = true
		}
	}
	for p := range to {
		if p.mute() {
			delete(to, p)
		}
	}
	return to
}

// floodRoutes sends a question about the route to d, or passes one on.
func (n *Node) floodRoutes(f *Frame, d Addr) {
	to := n.tablePorts()
	for _, p := range n.ports {
		urgent, ok := to[p]
		if !ok {
			continue
		}
		if p.longRange() {
			if p.askedHF == nil {
				p.askedHF, p.askLater = map[Addr]time.Time{}, map[Addr]bool{}
			}
			wait := askEveryHF - n.L.Now().Sub(p.askedHF[d])
			if urgent && wait > 0 && f.Src == n.Cfg.Call && !p.askLater[d] {
				// Too soon after the last time. If it is still needed then:
				p.askLater[d] = true
				n.after(wait, func() {
					delete(p.askLater, d)
					if r := n.routes[d]; r != nil && r.Metric == unreachable {
						n.askSeq(d)
					}
				})
			}
			if !urgent || wait > 0 {
				continue
			}
			p.askedHF[d] = n.L.Now()
		}
		g := *f
		p.enqueue(&txItem{f: &g, prio: prioControl})
	}
}

func (n *Node) sendRoutes() {
	if n.Store.State.RouteSeq == 0 {
		n.bumpSeq()
	}
	n.lastRoute = n.L.Now()
	n.tables(false)
}

func (n *Node) tables(hfOnly bool) {
	recs := []routeRec{{n.Cfg.Call, advert{seq: n.Store.State.RouteSeq}}}
	for d, r := range n.routes {
		recs = append(recs, routeRec{d, advert{seq: r.Seq, metric: r.Metric}})
	}
	sort.Slice(recs, func(i, j int) bool { return string(recs[i].d[:]) < string(recs[j].d[:]) })
	to := n.tablePorts()
	for _, p := range n.ports {
		if urgent, ok := to[p]; ok && p.longRange() {
			n.tableHF(p, recs, urgent)
		} else if ok && !hfOnly {
			n.say(p, recs, None, nil)
		}
	}
}

// onlyCloud gives the one cloud reached by a radio, or None if there are more.
func (n *Node) onlyCloud(p *port) Addr {
	a := None
	for _, nb := range n.nb {
		if q, _ := n.bestLink(nb); q == p && nb.Role == Backbone {
			if a != None {
				return None
			}
			a = nb.Addr
		}
	}
	return a
}

// tableHF sends what is due on HF: the whole table, or the news, or nothing.
func (n *Node) tableHF(p *port, recs []routeRec, urgent bool) {
	now := n.L.Now()
	if p.told == nil {
		p.told = map[Addr]advert{}
	}
	one := n.onlyCloud(p)
	soon := now.Add(updateEvery - 2*time.Minute - tableEveryHF) // the whole table is due again at the next update
	if now.Sub(p.fullAt) >= tableEveryHF {
		first := p.fullAt.IsZero()
		p.fullAt, p.newsAt, p.repeat = now, now, nil
		if first && one == None {
			p.fullAt = soon // a cloud just met knows nothing else, and may have missed it
		}
		n.say(p, recs, one, func() { p.fullAt = soon })
		return
	}
	if !urgent {
		return
	}
	var news []routeRec
	again := map[Addr]bool{}
	for _, r := range recs {
		was, had := p.told[r.d]
		can, could := r.a.metric != unreachable, had && was.metric != unreachable
		if can != could || p.want[r.d] && can && (!had || int32(r.a.seq-was.seq) > 0) {
			news, again[r.d] = append(news, r), true
		} else if p.repeat[r.d] {
			news = append(news, r)
		}
	}
	if len(news) == 0 {
		return
	}
	if d := newsEveryHF - now.Sub(p.newsAt); d > 0 && p.repeat == nil {
		p.newsTm.Stop()
		p.newsTm = n.after(d, func() { n.tables(true) })
		return
	}
	p.repeat, p.newsAt = nil, now
	n.say(p, news, one, func() { p.fullAt = soon })
	if len(again) > 0 && one == None {
		// Say it once more, since nobody answers a table.
		p.newsTm.Stop()
		p.newsTm = n.after(n.jitter(45000, 75000), func() {
			p.repeat = again
			n.tables(true)
			p.repeat = nil
		})
	}
}

// say sends routes on one radio, and notes the best that has been promised.
// They are for everyone there, or for one cloud, which then has to answer;
// lost is called if it does not.
func (n *Node) say(p *port, recs []routeRec, to Addr, lost func()) {
	for _, r := range recs {
		if p.longRange() {
			p.told[r.d] = r.a
			delete(p.want, r.d)
		}
		if r.d != n.Cfg.Call && r.a.metric != unreachable {
			best, ok := n.fd[r.d]
			if !ok || r.a.better(best) {
				best = r.a
			}
			best.at = n.L.Now()
			n.fd[r.d] = best
		}
	}
	const per = (ShortFrame - HeaderSize - sigWithKey) / 13
	for len(recs) > 0 {
		k := min(per, len(recs))
		var b []byte
		for _, r := range recs[:k] {
			b = append(b, r.d[:]...)
			b = binary.BigEndian.AppendUint32(b, r.a.seq)
			b = binary.BigEndian.AppendUint16(b, r.a.metric)
		}
		recs = recs[k:]
		f := &Frame{Type: TRoute, Hops: 1, Next: Everyone, Src: n.Cfg.Call, Dst: Everyone, ID: n.newID(), Payload: b}
		t := &txItem{f: f, prio: prioControl}
		if to != None {
			f.Next, f.Dst = to, to
			t.fewer = 3
			t.done = func(ok bool) {
				if !ok {
					lost()
				}
			}
		}
		n.seal(f)
		p.enqueue(t)
	}
}
