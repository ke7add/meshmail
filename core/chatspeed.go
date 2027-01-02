package core

import (
	"encoding/binary"
	"math"
	"slices"
	"time"
)

// A line of chat goes to everyone at once, and nobody answers for the others.
// So it goes in a quicker mode only while each of those who should read it has
// said lately that it hears this station well enough for that. In any doubt it
// goes the sturdy way: a line that someone misses costs more time than the
// quick mode saves.

const (
	speedGuess  = 3.0              // dB less than it comes in here that a station is taken to hear us, where it has not said
	speedUnsaid = 3                // quick lines after which a station must have shown that it still gets them
	speedHeard  = 15 * time.Minute // a station not heard for this long may no longer be there as it was
	speedNear   = 30 * time.Minute // and one that is not in the chat counts for this long
	speedFade   = 6.0              // dB that a station may come in weaker than when it said how it hears us
	speedSlow   = 10 * time.Minute // the sturdy way for this long after quick lines were missed
	speedFirst  = 3 * time.Minute  // for this long after joining, a station in reach may be in the chat without our knowing
	speedJoin   = 10 * time.Minute // how long after joining it takes to know who else is in the chat
	speedSilent = time.Minute      // a station that misses lines and has sent nothing for the chat for this long says again that it is here
)

// chatSpeed is what is known of how quick chat may go.
type chatSpeed struct {
	went     map[chatRef]wentOut // lines that have been on the air already
	score    float64             // quick lines missed lately
	spokeAt  time.Time           // when a frame of our own for the chat last went out
	unheard  int                 // times that others had what did not come here
	until    time.Time           // the sturdy way until then
	calledAt time.Time           // when this station last asked who else is in the chat
}

type wentOut struct {
	at    time.Time
	quick bool
	times int // in a row that it went quickly
}

// chatStep is the speed step for a frame of chat of that many bytes, for
// SendStep: 0 is the sturdy way, and less than 0 one of the quick ones.
func (p *port) chatStep(f *Frame, size int) int {
	n := p.n
	s := &n.ct.speed
	if len(f.Payload) == 0 {
		return 0
	}
	step := 0
	switch f.Payload[0] {
	case chatLine, chatGot, chatPack:
		step = p.chatQuick(size)
	}
	now := n.L.Now()
	if f.Src == n.Cfg.Call {
		s.spokeAt = now
	}
	refs := f.refs()
	_, two := n.beside()
	for _, r := range refs {
		if w, ok := s.went[r]; ok {
			if w.quick && w.times < 2 && two {
				continue // it met a frame of the other one, most likely
			}
			step = 0 // somebody missed it
			if w.quick {
				s.missed(now)
			}
		}
	}
	for _, r := range refs {
		n.chatWent(r, step < 0)
	}
	if step < 0 && len(refs) > 0 {
		for a, nb := range n.nb {
			if lk := nb.Links[p.i]; lk != nil && (n.ct.who[a] != nil || a == n.home) {
				if now.Sub(lk.unsaidAt) > speedSlow {
					lk.unsaid = 0
				}
				lk.unsaid, lk.unsaidAt = lk.unsaid+1, now
			}
		}
	}
	return step
}

// chatUnheard is called when another station says that it has something which
// never came here. If that happens again, the others may not know that this
// station reads along, as happens when its first word met another frame: they
// reckon with those they know of. So it says that it is here.
func (n *Node) chatUnheard() {
	s, now := &n.ct.speed, n.L.Now()
	if !n.chatAttended() || now.Sub(s.spokeAt) < speedSilent || now.Sub(n.ct.since) < speedSilent/2 {
		s.unheard = 0
		return
	}
	if s.unheard++; s.unheard >= 2 {
		s.unheard, s.spokeAt = 0, now
		n.chatSayHere(n.jitter(3000, 12000), false)
	}
}

// chatWent notes that a line has been on the air.
func (n *Node) chatWent(r chatRef, quick bool) {
	s, now := &n.ct.speed, n.L.Now()
	if s.went == nil {
		s.went = map[chatRef]wentOut{}
	}
	if len(s.went) > 100 {
		for k, w := range s.went {
			if now.Sub(w.at) > 2*chatLate {
				delete(s.went, k)
			}
		}
	}
	w := wentOut{now, quick, 0}
	if quick {
		w.times = s.went[r].times + 1
	}
	s.went[r] = w
}

// missed notes that a quick line has to go again. One may have met another
// frame, but after two in a short while the quick mode is left alone.
func (s *chatSpeed) missed(now time.Time) {
	if s.score++; s.score >= 2 {
		s.score, s.until = 0, now.Add(speedSlow)
	}
}

// chatQuick gives the quick step that everyone who is to read a frame of chat
// hears well enough, or 0.
func (p *port) chatQuick(size int) int {
	n := p.n
	r, ok := p.m.(Rated)
	if !ok || p.longRange() || n.L.Now().Before(n.ct.speed.until) {
		return 0
	}
	low, ok := p.chatWorst()
	if !ok {
		return 0
	}
	return r.ChatStep(size, low)
}

// chatWorst is how well the one who hears us worst does, among those that a
// frame of chat is meant for. ok is false when it is not known of someone.
func (p *port) chatWorst() (low float64, ok bool) {
	n, now := p.n, p.n.L.Now()
	low = 99
	some, clouds := false, n.home != None && n.ct.cfg.Hops > 1 && n.chatCloud() && n.link(p, n.home) != nil
	mail := n.mailMoving(p) || p.between()
	hear := func(a Addr) bool {
		snr, ok := p.hearsUs(a)
		if w, lk := n.ct.who[a], n.link(p, a); lk != nil {
			silent := lk.unsaid >= speedUnsaid && now.Sub(lk.unsaidAt) < speedSlow
			ok = ok && !silent && (w == nil || !lk.wordAt.Before(w.came))
			if !ok && (mail || a == n.home) && !silent && now.Sub(lk.Heard) < speedHeard {
				// How well it is heard here has to do for its own word, with
				// some to spare. Between two pieces of mail there is room for
				// a short frame only, and a longer one waits for many more.
				// And our cloud passes the line on at once if it has got it,
				// so nobody waits long for one that it has not.
				if snr == 0 || lk.now()-speedGuess < snr {
					snr = lk.now() - speedGuess
				}
				ok = true
			}
		}
		low, some = min(low, snr), true
		return ok
	}
	in := n.chatOthers()
	for _, a := range in {
		w := n.ct.who[a]
		if w.missed > 0 {
			return 0, false // it left our last line without a word
		}
		if lk := n.link(p, a); lk != nil && now.Sub(lk.Heard) < speedNear {
			if !hear(a) {
				return 0, false
			}
			continue
		}
		if !n.otherRadio(p, a) {
			clouds = true // it reads what a cloud passes on
		}
	}
	met := false
	for a, nb := range n.nb {
		lk := nb.Links[p.i]
		if lk == nil || slices.Contains(in, a) || now.Sub(lk.Heard) > speedNear {
			continue
		}
		if clouds && nb.Role != Client {
			if met = true; !hear(a) {
				return 0, false
			}
			continue
		}
		if d := now.Sub(n.ct.since); d < speedFirst || len(in) >= chatFew && d < speedJoin {
			return 0, false // it may be in the chat; where many are, not all of them answer a newcomer
		}
		// It is not in the chat, and may yet look in. What is known of it
		// counts, but nobody asks it.
		low = min(low, lk.now())
		if !lk.wordAt.IsZero() && now.Sub(lk.wordAt) < speedNear {
			low = min(low, lk.word)
		}
	}
	if clouds && !met && !slices.ContainsFunc(in, func(a Addr) bool {
		nb := n.nb[a]
		return nb != nil && nb.Role != Client && nb.Links[p.i] != nil && now.Sub(nb.Links[p.i].Heard) < speedNear
	}) {
		return 0, false
	}
	return low, some
}

// otherRadio says whether a station is in reach of another radio of ours,
// which sends the line as well.
func (n *Node) otherRadio(p *port, a Addr) bool {
	for _, q := range n.ports {
		if lk := n.link(q, a); q != p && lk != nil && n.L.Now().Sub(lk.Heard) < speedHeard && !q.mute() {
			return true
		}
	}
	return false
}

// hearsUs is how well a station hears us by its own account. ok is false when
// that is not known, or may hold no longer.
func (p *port) hearsUs(a Addr) (snr float64, ok bool) {
	lk, now := p.n.link(p, a), p.n.L.Now()
	if lk == nil || lk.wordAt.IsZero() || now.Sub(lk.Heard) > speedHeard || lk.now() < lk.wordSNR-speedFade {
		return 0, false
	}
	at := lk.wordAt
	if lk.gotQuick.After(at) {
		at = lk.gotQuick
	}
	return lk.word, now.Sub(at) < reportAge
}

// chatProved notes that a station has got a line of ours. If that went in a
// quick mode and no cloud passed it on, what it said of hearing us still holds.
func (n *Node) chatProved(a Addr, l *ChatLine) {
	s := &n.ct.speed
	if w := s.went[chatRef{n.Cfg.Call, l.Num}]; !w.quick || l.Passed != None && l.Passed != a {
		return
	}
	s.score = max(0, s.score-0.1)
	for _, p := range n.ports {
		if lk := n.link(p, a); lk != nil {
			lk.gotQuick, lk.unsaid = n.L.Now(), 0
		}
	}
}

// now is how well the station comes in, without waiting for the average to
// follow when it gets weaker.
func (lk *Link) now() float64 {
	if lk.latest == 0 {
		return lk.SNR // kept from before a restart
	}
	return min(lk.SNR, lk.latest)
}

// takeWord keeps what a station says of how well it hears us.
func (p *port) takeWord(a Addr, snr float64) {
	if lk := p.n.link(p, a); lk != nil {
		lk.word, lk.wordAt, lk.wordSNR, lk.unsaid = snr, p.n.L.Now(), lk.SNR, 0
	}
}

// Receipts, and what a station says of itself in a line, hold one byte on how
// well it hears the others in the chat and its cloud: the worst of them in
// whole dB above -21, and wordSome if it does not hear all of the chat itself.
// 0 says nothing.
const wordSome = 128

func (n *Node) chatWord() byte {
	now, worst, some := n.L.Now(), 200.0, byte(0)
	in := n.chatOthers()
	if n.home != None && !slices.Contains(in, n.home) {
		in = append(in, n.home)
	}
	for _, a := range in {
		heard := false
		for _, p := range n.chatPorts(false) {
			if lk := n.link(p, a); lk != nil && now.Sub(lk.Heard) < speedHeard {
				worst, heard = min(worst, lk.now()), true
			}
		}
		if !heard {
			some = wordSome
		}
	}
	if worst == 200 {
		return 0
	}
	return byte(max(1, min(127, math.Floor(worst)+21))) | some
}

// readWord takes such a byte from a station. It is about us only if that
// station knows that we are in the chat and hears everyone there, or if we are
// its cloud.
func (n *Node) readWord(p *port, from Addr, b byte) {
	w, nb := n.ct.who[from], n.nb[from]
	if b&127 == 0 || w == nil || nb == nil {
		return
	}
	if w.knows && b&wordSome == 0 || n.isRepeater() && nb.Home == n.Cfg.Call {
		p.takeWord(from, float64(b&127)-21)
	}
}

// refs lists the lines in a frame of chat.
func (f *Frame) refs() []chatRef {
	if len(f.lines) == 0 && len(f.Payload) >= 6 && f.Payload[0] == chatLine {
		return []chatRef{{f.Src, binary.BigEndian.Uint32(f.Payload[2:])}}
	}
	return f.lines
}

// chatMissed says whether a line in a frame has gone out before, so that it
// goes the sturdy way now.
func (n *Node) chatMissed(f *Frame) bool {
	return slices.ContainsFunc(f.refs(), func(r chatRef) bool { _, went := n.ct.speed.went[r]; return went })
}
