package core

import (
	"slices"
	"time"
)

// Two in a chat take turns by themselves. Each answers what comes at once,
// with its own lines if it has any, and the other leaves it the moment to do
// so. What is written meanwhile waits for that answer, and goes together in
// one frame, which takes the same time on the air with several lines as with
// one. So the only frames that can meet are two that begin within the same
// second after a silence. Then neither is answered, and both try again: one
// at once, the other late enough to hear it, and the next time the other way
// round.

const (
	duoAnswer = 250 * time.Millisecond  // what comes is answered this soon
	duoWait   = 2600 * time.Millisecond // an answer has been noticed by then
	duoLater  = 3 * time.Second         // the one that goes second after two frames met
	duoTries  = 4
)

type chatDuo struct {
	out    []*ChatLine // sent, and not known to have come
	waitTm *Timer      // for the answer to them
	sendTm *Timer
	going  bool // a frame with lines is on its way out
	met    int  // times in a row that no answer came
	looks  int
}

// duo is the other one if just two are in the chat, who hear each other and
// of whom neither needs what it says to be passed on.
func (n *Node) duo() (Addr, bool) {
	c, p := &n.ct, n.netPort()
	o := n.chatOthers()
	if p == nil || !c.in || len(o) != 1 || !c.net.known[o[0]] || !n.netHears(o[0]) || c.who[o[0]].missed >= 2 {
		return None, false
	}
	if n.home != None && n.home != o[0] && n.up(n.home) {
		return None, false
	}
	if n.isRepeater() {
		for a, nb := range n.nb {
			if a != o[0] && nb.Role != Client && n.up(a) {
				return None, false
			}
		}
	}
	return o[0], true
}

// duoDue says whether one of two in a chat is about to answer the other.
func (p *port) duoDue() bool {
	d := &p.n.ct.duo
	if _, ok := p.n.duo(); !ok || p != p.n.netPort() {
		return false
	}
	return d.waitTm != nil || d.sendTm != nil || d.going || len(p.n.ct.owed) > 0 ||
		slices.ContainsFunc(p.q, func(t *txItem) bool { return t.f.Type == TChat })
}

// duoOwn takes a line of our own.
func (n *Node) duoOwn(l *ChatLine) bool {
	d := &n.ct.duo
	if _, ok := n.duo(); !ok {
		return false
	}
	l.net = netWaits
	n.ct.net.pend = append(n.ct.net.pend, &packRec{l: l, src: n.Cfg.Call, line: true, at: n.L.Now()})
	if d.going || d.waitTm != nil || d.sendTm != nil {
		return true // it goes when the answer has come
	}
	n.duoIn(20 * time.Millisecond)
	return true
}

// duoIn sends after a while what there is: lines, or else what we have got.
func (n *Node) duoIn(d time.Duration) {
	k := &n.ct.duo
	k.sendTm.Stop()
	k.sendTm = n.after(d, func() {
		k.sendTm = nil
		switch p := n.netPort(); {
		case p == nil || n.ct.net.queued || k.going || k.waitTm != nil: // what waits goes as soon as it can
		case len(n.ct.net.pend) > 0:
			n.ct.net.queued = true
			n.ct.owedTm.Stop()
			n.netFlush(p, n.L.Now())
		case len(n.ct.owed) > 0:
			n.chatGive()
		}
	})
}

// duoSent is called when lines have gone out.
func (n *Node) duoSent(lines []*ChatLine) bool {
	d := &n.ct.duo
	if _, ok := n.duo(); !ok {
		return false
	}
	for _, l := range lines {
		if !slices.Contains(d.out, l) {
			d.out = append(d.out, l)
		}
	}
	d.looks = 0
	d.waitTm.Stop()
	d.waitTm = n.after(duoWait, n.duoSilent)
	return true
}

// duoSilent looks whether an answer is on its way, and if not sends again.
func (n *Node) duoSilent() {
	d, p := &n.ct.duo, n.netPort()
	d.waitTm = nil
	if p != nil && p.m.Busy() && d.looks < 40 {
		d.looks++
		d.waitTm = n.after(n.jitter(200, 300), n.duoSilent)
		return
	}
	o, ok := n.duo()
	d.met++
	n.netRollSoon(0) // as a cloud: others may have answered at the same moment, whom we do not know
	n.duoAgain()
	if !ok || len(n.ct.net.pend) == 0 {
		return
	}
	wait := 50 * time.Millisecond
	if (n.Cfg.Call.String() < o.String()) == (d.met%2 == 0) {
		wait = duoLater
	}
	n.duoIn(wait + n.jitter(0, 200))
}

// duoAgain puts back what the other has not said to have.
func (n *Node) duoAgain() {
	c, d := &n.ct, &n.ct.duo
	was := d.out
	d.out = nil
	var back []*packRec
	for _, l := range was {
		if len(l.Heard) > 0 || l.net != netSent {
			continue
		}
		if _, ok := n.duo(); !ok || n.netMail(n.netPort()) {
			l.net = 0 // others have come, or mail: it goes their way
			n.chatCheck(l, false)
			continue
		}
		if l.tries >= duoTries || n.L.Now().Sub(l.wrote) > chatLate {
			for _, w := range c.who {
				w.missed++
			}
			continue
		}
		l.net = netWaits
		back = append(back, &packRec{l: l, src: n.Cfg.Call, line: true, at: n.L.Now()})
	}
	c.net.pend = append(back, c.net.pend...)
}

// duoHeard is called when a frame of chat has come and been read.
func (n *Node) duoHeard(f *Frame) {
	d := &n.ct.duo
	o, ok := n.duo()
	if !ok || f.Prev != o {
		return
	}
	d.waitTm.Stop()
	d.waitTm = nil
	d.met = 0
	n.duoAgain()
	if len(n.ct.net.pend) == 0 && len(n.ct.owed) == 0 || n.netMail(n.netPort()) {
		return
	}
	n.ct.owedTm.Stop()
	wait := duoAnswer
	if nb := n.nb[o]; nb != nil && nb.Role != Client && (n.ct.net.able[o]&127 != 1 || n.L.Now().Sub(n.ct.net.met) < time.Second) {
		// A cloud that has not said that we are the only one. Others may hear
		// it and not us, and each of them takes itself for the only one too:
		// all their answers met, time after time. So it is when it says its line
		// again.
		wait += n.jitter(0, 1500*(2+min(int(n.ct.net.able[o]&127), 4)))
	}
	n.duoIn(wait)
}
