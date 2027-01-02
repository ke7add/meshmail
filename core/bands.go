package core

import "time"

// A station with several radios uses them in a fixed order: UHF, then the
// VHF high band, then the VHF low band, then HF. Higher bands are usually
// quicker, and this keeps those that reach far free for what needs them. The
// order holds among the bands that work to a station right now. A band is
// known to work when that station has answered on it. When it stops, or loses
// most frames, mail goes by the next one, and short checks that carry no mail
// find out when it may go back.

// Band is the group a radio's band belongs to. Lower is used sooner.
type Band int

const (
	BandUHF  Band = iota - 1 // 70 cm and up
	BandHigh                 // 1.25 m and 2 m, and any radio not said to be elsewhere
	BandLow                  // 6 m
	BandHF
)

func (p *port) group() Band {
	if p.longRange() {
		return BandHF
	}
	return p.band
}

// SetPortBand says which group a radio belongs to. HF is known from its modem.
func (n *Node) SetPortBand(i int, b Band) {
	if i < 0 || i >= len(n.ports) || n.ports[i].band == b {
		return
	}
	n.ports[i].band = b
	for d := range n.adv {
		n.pick(d)
	}
	n.chooseHome()
}

// poor is the share of answered tries below which a band is left for another.
const poor = 0.4

// goneQuiet is how many frames in a row go unanswered before a station is
// tried on another radio, if it answers there.
const goneQuiet = 4

// usable says whether a frame may go to a station over this link at all.
func (n *Node) usable(lk *Link) bool {
	now := n.L.Now()
	return lk != nil && now.Sub(lk.Heard) <= neighborExpiry && !now.Before(lk.DownUntil)
}

// elsewhere says whether the station is heard on another radio, and has not
// failed to answer there.
func (n *Node) elsewhere(p *port, a Addr) bool {
	nb := n.nb[a]
	if nb == nil || len(n.ports) == 1 {
		return false
	}
	for i, q := range n.ports {
		if lk := nb.Links[i]; i != p.i && n.usable(lk) && (!lk.away || lk.failed.IsZero()) && q.live() {
			return true
		}
	}
	return false
}

// answersElsewhere is called when a station speaks of our mail on one radio.
// If it has just left our frames on another unanswered, it cannot hear them
// there or cannot get through, and one more try is enough to move the mail.
func (n *Node) answersElsewhere(p *port, nb *Neighbor) {
	for i, lk := range nb.Links {
		if lk != nil && i != p.i && lk.silent > 0 {
			lk.silent = max(lk.silent, goneQuiet-1)
		}
	}
}

// setAway leaves a link for the others until the station has answered on it
// so many times in a row. Once would not do: a link that loses most frames
// gets one across now and then.
func (n *Node) setAway(p *port, a Addr, lk *Link, need int) {
	if len(n.ports) == 1 {
		return
	}
	if !lk.away && n.L.Now().Sub(lk.backAt) > 30*time.Minute {
		lk.checks = 0 // it has done well for a good while
	}
	lk.away, lk.need, lk.want, lk.checks = true, need, need, max(lk.checks, 1)
	n.checkBack(p, a, lk)
	n.moved(a)
}

// checkBack asks a station, now and then and ever less often, whether it
// answers on a radio it was lost on. One short frame is sent, and only if that
// radio comes before the one in use, or is the only one it is heard on. A
// station not heard there at all is not asked; hearing it starts the checks
// again. A radio on which the station has only been heard so far is asked in
// any case, up to three times and not on HF, so that it is known beforehand
// where mail can go if the one in use fails.
func (n *Node) checkBack(p *port, a Addr, lk *Link) {
	wait := n.jitter(2000, 6000)
	if lk.checks > 0 {
		wait = time.Minute<<min(lk.checks-1, 5) + n.jitter(0, 10000)
	}
	lk.backTm.Stop()
	lk.backTm = n.after(wait, func() {
		nb := n.nb[a]
		if !lk.away || nb == nil || nb.Links[p.i] != lk {
			return
		}
		q, _ := n.bestLink(nb)
		first := lk.failed.IsZero() && lk.checks < 3 && p.group() < BandHF
		// Its only way: whether it answers decides if mail may go around by it.
		only := q == p && p.group() < BandHF
		if !first && !only && (q == nil || q == p || q.group() < p.group()) || p.mute() || n.L.Now().Sub(lk.Heard) > neighborExpiry {
			lk.checks = max(lk.checks, 1)
			n.checkBack(p, a, lk)
			return
		}
		lk.checks++
		f := &Frame{Type: THello, Hops: 1, Next: a, Src: n.Cfg.Call, Dst: a, ID: n.newID(), Payload: n.helloBytes(p, false, false)}
		p.enqueue(&txItem{f: f, prio: prioControl, probe: true})
		n.checkBack(p, a, lk)
	})
}

// answeredBack is called when a station answers on a link that had been left.
func (n *Node) answeredBack(p *port, a Addr, lk *Link) {
	if lk.need > 1 {
		lk.need--
		lk.checks = 0 // the next check follows at once
		n.checkBack(p, a, lk)
		return
	}
	lk.away, lk.backAt = false, n.L.Now()
	lk.Quality = max(lk.Quality, 0.6)
	lk.backTm.Stop()
	if !lk.failed.IsZero() {
		n.logf("%s answers on %s again", a, p.name)
	}
	n.after(0, func() { n.moved(a) })
}

// moved looks again at what depends on the radio a station is reached by.
func (n *Node) moved(a Addr) {
	for d := range n.adv {
		if _, ok := n.adv[d][a]; ok {
			n.pick(d)
		}
	}
	n.chooseHome()
}

// letGo hands back what waits on a radio for a station that has stopped
// answering there, so that it goes by another at once.
func (p *port) letGo(a Addr) {
	var keep, gone []*txItem
	for _, t := range p.q {
		if t.f.Next == a && t.f.Type != TAck && t.done != nil {
			gone = append(gone, t)
		} else {
			keep = append(keep, t)
		}
	}
	p.q = keep
	for _, t := range gone {
		t.done(false)
	}
}

// detour looks for a way around HF. A station that only HF reaches straight
// may use a cloud that is in reach on a higher band, and then the mail goes
// by that cloud. Between the other bands straight is best: one transmission
// in place of two.
func (n *Node) detour(dst, exclude Addr) (Addr, *port, bool) {
	nb := n.nb[dst]
	if nb == nil || len(n.ports) == 1 || n.L.Now().Before(n.straight[dst]) {
		return None, nil, false
	}
	by := func(a Addr) (Addr, *port, bool) {
		if a == None || a == dst || a == exclude || a == n.Cfg.Call || n.nb[a] == nil || n.nb[a].Role < Area {
			return None, nil, false
		}
		p, lk := n.bestLink(n.nb[a])
		return a, p, lk != nil && (!lk.away || lk.failed.IsZero()) && p.group() < BandHF
	}
	if n.Cfg.Role == Backbone {
		for _, at := range []Addr{dst, n.dir[dst].Home} {
			if at == n.Cfg.Call {
				break
			}
			if a, p, ok := by(at); ok {
				return a, p, true
			}
			if r := n.routes[at]; r != nil && r.Metric != unreachable {
				if a, p, ok := by(r.Via); ok {
					return a, p, true
				}
			}
		}
		return None, nil, false
	}
	if nb.Home == n.Cfg.Call {
		return None, nil, false
	}
	if a, p, ok := by(nb.Home); ok {
		return a, p, true
	}
	if l, ok := n.learn[dst]; ok && n.L.Now().Sub(l.at) < neighborExpiry {
		return by(l.via)
	}
	return None, nil, false
}

// goStraight gives up the way around HF to a station for a while. It is false
// if there was none to give up.
func (n *Node) goStraight(dst Addr) bool {
	if _, _, ok := n.detour(dst, None); !ok {
		return false
	}
	if p, lk := n.bestLinkTo(dst); lk == nil || p.group() < BandHF {
		return false
	}
	n.straight[dst] = n.L.Now().Add(30 * time.Minute)
	return true
}
