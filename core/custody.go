package core

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

// Custody: a message always has one keeper that has it on disk. The keeper
// lets go only when the next keeper, or the addressee, confirms a full copy.

type Box string

const (
	Inbox Box = "inbox"
	Sent  Box = "sent" // ours, waiting or delivered
	Held  Box = "held" // someone else's, waiting here
	Trash Box = "trash"
)

type Status string

const (
	Waiting   Status = "waiting"
	Sending   Status = "sending"
	AtMailbox Status = "held"
	Delivered Status = "delivered"
	Expired   Status = "expired"
	Received  Status = "received"
)

type Step struct {
	At   time.Time `json:"at"`
	Text string    `json:"text"`
}

type Item struct {
	Mail      *Mail     `json:"mail"`
	Box       Box       `json:"box"`
	Was       Box       `json:"was,omitempty"` // box it was deleted from
	Status    Status    `json:"status"`
	HeldAt    Addr      `json:"heldAt"`
	Trail     []Addr    `json:"trail"` // mailboxes that have kept it
	Since     time.Time `json:"since"`
	Tries     int       `json:"tries"`
	Steps     []Step    `json:"steps"`
	Read      bool      `json:"read"`
	KeyState  string    `json:"keyState,omitempty"` // first, same or changed
	Receipted bool      `json:"receipted,omitempty"`
	Withdrawn bool      `json:"withdrawn,omitempty"` // a bulletin its author has taken back
	N         uint64    `json:"n,omitempty"`         // order of arrival here, whatever any clock says
	Outside   *OutState `json:"outside,omitempty"`   // to or from APRS, see outside.go
	Group     *GroupRef `json:"group,omitempty"`     // one of several with the same text, see group.go
	retry     *Timer
	form      map[Addr]byte // how it has gone to each station so far: see squeeze.go
	lastTry   time.Time
	offered   map[Addr]bool // stations it has been on its way to, since the start: see lateAccept
	vouched   map[Addr]bool // and those that were told that it is kept here: see vouch
}

const (
	mailLife     = 14 * 24 * time.Hour
	maxMailboxes = 3
	maxHeld      = 500
	maxHeldFor   = 50
	maxTransfers = 3
)

func (n *Node) step(it *Item, text string) {
	if k := len(it.Steps); k > 0 && it.Steps[k-1].Text == text {
		return
	}
	it.Steps = append(it.Steps, Step{n.L.Stamp(), text})
	if len(it.Steps) > 40 {
		it.Steps = append(it.Steps[:5:5], it.Steps[len(it.Steps)-30:]...)
	}
}

// Compose signs and saves a message, then starts sending it.
func (n *Node) Compose(to Addr, subject, body string) (*Item, error) {
	subject = strings.TrimSpace(subject)
	switch {
	case !to.Valid():
		return nil, errors.New("Enter a callsign to send to.")
	case to == n.Cfg.Call:
		return nil, errors.New("That is your own callsign.")
	case !utf8.ValidString(subject) || !utf8.ValidString(body):
		return nil, errors.New("The message has characters that cannot be sent.")
	case len(subject) > 4*MaxSubject || utf8.RuneCountInString(subject) > MaxSubject:
		return nil, errors.New("The subject is too long.")
	case strings.TrimSpace(body) == "" && subject == "":
		return nil, errors.New("Write a message first.")
	case len(body) > MaxBody:
		return nil, errors.New("The message is too long for the radio channel.")
	}
	return n.post(&Mail{Kind: KindMail, To: to, Subject: subject, Body: body})
}

// sign makes a message this station's own. It gets a number if it has none.
func (n *Node) sign(m *Mail) error {
	if m.ID == (MailID{}) {
		if _, err := rand.Read(m.ID[:]); err != nil {
			return err
		}
	}
	m.From = n.Cfg.Call
	m.Time = n.L.Stamp().Unix()
	m.Sign(n.Store.Key())
	return nil
}

func (n *Node) post(m *Mail) (*Item, error) { return n.postItem(m, nil) }

func (n *Node) postItem(m *Mail, out *OutState) (*Item, error) {
	if err := n.sign(m); err != nil {
		return nil, err
	}
	it := &Item{Mail: m, Box: Sent, Status: Waiting, Since: n.L.Stamp(), Read: true, Outside: out}
	n.step(it, "Signed and saved on this computer")
	if err := n.Store.Save(it); err != nil {
		return nil, errors.New("The message could not be saved, so it was not sent: " + err.Error())
	}
	n.startIn(it, 0)
	return it, nil
}

func (n *Node) resumeMail() {
	n.groupResume()
	for _, it := range n.Store.Items {
		if it.pending() {
			it.Status = Waiting
			it.Tries = 0
			n.startIn(it, n.jitter(8000, 20000))
		}
	}
}

func (it *Item) pending() bool {
	return (it.Box == Sent || it.Box == Held) && (it.Status == Waiting || it.Status == Sending)
}

func (n *Node) startIn(it *Item, d time.Duration) {
	it.retry.Stop()
	it.retry = n.after(d, func() { n.start(it) })
}

// SetTx is the owner's transmit switch.
func (n *Node) SetTx(on bool) {
	n.Cfg.TxOff = !on
	for _, p := range n.ports {
		p.asks = 0
	}
	n.switched()
}

// SetPortTx is the switch of one radio, counted from 0. It sends only while
// both this and the station's own switch are on.
func (n *Node) SetPortTx(i int, on bool) {
	if i < 0 || i >= len(n.ports) || n.ports[i].txOff == !on {
		return
	}
	n.ports[i].txOff, n.ports[i].asks = !on, 0
	n.switched()
	n.chooseHome()
}

// SetPortName renames a radio, for the screens and the log.
func (n *Node) SetPortName(i int, name string) {
	if i >= 0 && i < len(n.ports) {
		n.ports[i].name = name
	}
}

// drop lets go of whatever was waiting to be sent: it is not kept for later.
func (p *port) drop() {
	q := p.q
	p.q = nil
	for _, t := range q {
		if t.done != nil {
			t.done(false)
		}
	}
}

// switched puts a change of a transmit switch into effect.
func (n *Node) switched() {
	for _, p := range n.ports {
		if p.mute() {
			p.drop()
		}
		p.kick()
	}
	if !n.txOff() && !n.started.IsZero() {
		n.sendHelloIn(n.jitter(200, 1000), true)
		n.kickAll()
	}
}

func (n *Node) SetWide(on bool) { n.Cfg.Wide = on; n.sendHelloIn(n.jitter(200, 1000), false) }

func (n *Node) SetHopLimit(h int) { n.Cfg.HopLimit = max(1, min(16, h)) }

// kickAll retries waiting mail soon, because the network has changed.
func (n *Node) kickAll() {
	for _, it := range n.Store.Items {
		if it.pending() && n.xfers[it.Mail.ID] == nil {
			n.startIn(it, n.jitter(3000, 9000))
		}
	}
}

// stationHeard offers waiting mail to a station that has just shown up.
func (n *Node) stationHeard(a Addr) {
	if n.up(a) {
		n.findDone(a, true) // no need to wait for the answer to a search
	}
	var due []*Item
	for _, it := range n.Store.Items {
		if it.Mail.To == a && it.pending() && n.xfers[it.Mail.ID] == nil && n.L.Now().Sub(it.lastTry) > 20*time.Second {
			due = append(due, it)
		}
	}
	sort.Slice(due, func(i, j int) bool { return due[i].N < due[j].N })
	d := n.jitter(2000, 8000)
	for _, it := range due {
		n.startIn(it, d)
		d += 2 * time.Second
	}
}

// ---- sending ----

type xfer struct {
	n         *Node
	it        *Item
	target    Addr
	frags     [][]byte
	packed    []byte // the message as it goes to that station: see pack
	packedAs  byte
	packedFor Addr
	todo      []int
	polls     int
	timer     *Timer
	places    []Addr // mailboxes to try if the addressee cannot be reached
	started   bool
	over      bool
	moves     int           // times it went on by another radio or another way
	big       bool          // cut into full-size pieces for a fast link
	round     int           // counts the cuts
	wasBig    bool          // and has been at some time: fast pieces were tried
	probes    int           // times the link was measured before cutting
	by        *port         // the radio it goes by
	cut       int           // the frame size it was cut for, when big
	ran       bool          // the piece before this one went unacknowledged, in a run
	stumbled  int           // lost pieces on the links to the target when it was cut
	moved     time.Time     // when a piece of it was last queued
	began     time.Time     // when it was last cut and started
	runAir    time.Duration // time on the air of the run of pieces now going
	yield     bool          // the run was ended to let others in
	has       spans         // what has arrived, by the receiver's lists
	hasAt     Addr          // and which station has it
	// when each piece of this cut last went out in a run
	sent map[int]time.Time

	short bool        // cut into short pieces, for a chat
	left  bool        // others have just had their moment: the next piece goes at once
	gave  time.Time   // when others last had a moment to send
	ask   bool        // the next piece goes alone, to hear what has arrived
	cuts  map[int]int // the piece sizes used so far, by the number of pieces
	hi    int         // one more than the highest piece sent so far
	board func(bool)  // set for what a bulletin board sends: called once, at the end, and nothing is kept or tried again
	took  bool        // the far station has it all
}

// stumbles counts the pieces lost so far on the links to a neighbour.
func (x *xfer) stumbles(nb *Neighbor) int {
	k := 0
	for _, lk := range nb.Links {
		if lk != nil {
			k += lk.stumbles
		}
	}
	return k
}

func (n *Node) start(it *Item) {
	if !it.pending() || n.gr.busy[it.Mail.ID] || n.xfers[it.Mail.ID] != nil || n.Store.Items[it.Mail.ID] != it {
		return
	}
	if d := n.Cfg.MailFrom.Sub(n.L.Now()); d > 0 {
		n.startIn(it, d+n.jitter(1000, 10000))
		return
	}
	if n.txOff() {
		n.step(it, "Waiting: transmit is switched off")
		n.startIn(it, time.Minute)
		return
	}
	load := 0.0
	for _, p := range n.ports {
		load = max(load, p.load())
	}
	if len(n.xfers)+len(n.gr.plans) >= maxTransfers || load > 0.4 && it.Box == Held {
		n.startIn(it, n.jitter(8000, 20000))
		return
	}
	if n.Cfg.Role == Client && n.home == None && !n.up(it.Mail.To) && n.L.Now().Sub(n.started) < time.Minute {
		// Just switched on. Finding a repeater starts this again at once.
		n.step(it, "Waiting for a cloud (repeater) to answer")
		n.startIn(it, 15*time.Second)
		return
	}
	if n.groupStart(it) {
		return // it goes together with the others it belongs to
	}
	it.Status = Sending
	it.lastTry = n.L.Now()
	x := &xfer{n: n, it: it, target: it.Mail.To}
	n.xfers[it.Mail.ID] = x
	if _, _, ok := n.nextHop(x.target, None); ok {
		x.begin()
		return
	}
	n.step(it, "Looking for "+x.target.String())
	n.search(x.target, func(ok bool) {
		if x.over {
			return
		}
		if ok {
			x.begin()
			return
		}
		x.failed(whyUnknown, None)
	})
}

const dataHeader = 8 + 2 // message number, piece, pieces

func (x *xfer) begin() {
	x.timer.Stop()
	if x.barred() {
		return
	}
	it := x.it
	b := []byte{byte(len(it.Trail))}
	for _, a := range it.Trail {
		b = append(b, a[:]...)
	}
	b = append(b, x.pack()...)
	n := x.n
	if nb := n.nb[x.target]; nb != nil {
		x.stumbled = x.stumbles(nb)
	}
	x.began = n.L.Now()
	if x.hi == 0 {
		x.gave = x.began
	}
	size := n.long() - HeaderSize - dataHeader
	x.big = false
	if _, p, ok := n.nextHop(x.target, None); ok {
		x.goesBy(p)
	}
	if nh, p, ok := n.nextHop(x.target, None); ok && nh == x.target && len(b) > size {
		// Straight to a neighbour, and more than one sturdy piece. If that
		// station has not said lately how well it hears us, ask first: one
		// short frame, and its answer says how fast the pieces may go.
		if _, rated := p.m.(Rated); rated && n.Cfg.Wide {
			lk := n.link(p, nh)
			if x.probes < 2 && lk != nil && n.L.Now().After(lk.NoFast) && (lk.TheirAt.IsZero() || n.L.Now().Sub(lk.TheirAt) > reportAge) {
				// Asked twice at most: one test frame can be lost to another
				// station calling at the same moment, and going the slow way
				// for a whole long message costs more than asking again.
				x.probes++
				n.Probe(nh, HeaderSize+60, func(ok, said bool, _ float64) {
					if ok && !said {
						x.probes = 2 // it answers, but is too old a version to say
					}
					if !x.over {
						x.begin()
					}
				})
				return
			}
			f := n.frameFor(p, nh)
			if x.short = n.shortCut(p, nh); x.short {
				if g := n.cutFor(p, nh, true); len(b)/(g-HeaderSize-dataHeader) < maxPieces-1 {
					f = g
				}
			}
			if f > n.long() {
				x.big, x.wasBig, x.cut = true, true, f
				size = f - HeaderSize - dataHeader
			}
		}
	}
	if len(b) <= ShortFrame-HeaderSize-dataHeader {
		size = len(b)
	}
	x.round++
	x.sent = map[int]time.Time{}
	again := x.hi > 0 // pieces of another cut have gone out
	if nb := n.nb[x.target]; nb == nil || nb.Caps&capResend == 0 {
		// A version before 0.3.23 tells one cut from another only by the
		// number of pieces. A cut into as many as before gets one more, or
		// that station puts pieces of both together and refuses the message.
		for k := (len(b) + size - 1) / size; k > 1 && x.cuts[k] > 0 && x.cuts[k] != size; k++ {
			size = (len(b) + k) / (k + 1)
		}
	}
	x.frags, x.todo, x.polls, x.started = nil, nil, 0, false
	x.hi = 0
	for len(b) > 0 {
		k := min(size, len(b))
		x.frags = append(x.frags, b[:k])
		b = b[k:]
	}
	if x.cuts == nil {
		x.cuts = map[int]int{}
	}
	x.cuts[len(x.frags)] = size
	if len(x.frags) > maxPieces {
		x.n.step(it, "It is too long to send in pieces this small")
		x.end()
		return
	}
	for i := range x.frags {
		x.todo = append(x.todo, i)
	}
	x.skip()
	x.sound(again)
	it.offeredTo(x.target)
	if x.target == it.Mail.To {
		x.n.step(it, "Sending to "+x.target.String())
	} else {
		x.n.step(it, "Passing to the mailbox at "+x.target.String())
	}
	x.next()
}

// afterAnother says whether another long message to the same station has to
// finish first. With their runs in turn, the far station grew tired of waiting
// for the one that stood still, and its reminders ran into others' frames.
func (x *xfer) afterAnother() bool {
	if !x.moved.IsZero() || len(x.frags) < longPieces {
		return false
	}
	for _, y := range x.n.xfers {
		if y != x && y.target == x.target && !y.over && !y.moved.IsZero() && len(y.frags) >= longPieces && x.n.L.Now().Sub(y.moved) < time.Minute {
			return true
		}
	}
	return false
}

func (x *xfer) next() {
	if x.over {
		return
	}
	if len(x.todo) == 0 {
		x.wait()
		return
	}
	if d := x.n.roomTill.Sub(x.n.L.Now()); d > 0 && !x.ran {
		// Another message of ours has just left others a moment to send.
		x.timer.Stop()
		x.timer = x.n.after(d+x.n.jitter(0, 200), x.next)
		return
	}
	if !x.ran && x.afterAnother() {
		x.timer.Stop()
		x.timer = x.n.after(x.n.jitter(500, 1000), x.next)
		return
	}
	if x.board != nil && !x.ran && x.n.mailUnderWay() {
		// Private mail goes first. A run already on the air is finished.
		x.timer.Stop()
		x.timer = x.n.after(x.n.jitter(2000, 4000), x.next)
		return
	}
	nh0, p0, hop0 := x.n.nextHop(x.target, None)
	if hop0 {
		x.goesBy(p0)
	}
	if x.faster() || x.big && hop0 && nh0 != x.target {
		x.begin() // also when it now goes through a cloud, in pieces any link takes
		return
	}
	if hop0 && nh0 == x.target && x.big && !x.ran && len(x.todo) > 1 && x.short != x.n.shortCut(p0, nh0) {
		x.begin() // a chat has begun or ended
		return
	}
	i := x.todo[0]
	x.hi = max(x.hi, i+1)
	x.moved = x.n.L.Now()
	target := x.target
	b := append([]byte(nil), x.it.Mail.ID[:]...)
	b = append(b, byte(i), byte(len(x.frags)))
	b = append(b, x.frags[i]...)
	// To a neighbour that takes them so, the pieces go one after another
	// and only the last is answered: with the receipt if all arrived, or a
	// list of what is missing. Waiting for an acknowledgement of each piece
	// took as long as sending it.
	more := len(x.todo) > 1 && x.n.burstTo(target)
	if _, p, ok := x.n.nextHop(target, None); ok && more {
		// A run holds the channel, so it is kept to about twelve seconds.
		// Its last piece is acknowledged like any other, and before the
		// next run other stations get a moment to send theirs: a short
		// message does not wait behind the whole of a long one, and two
		// stations with long ones take turns.
		if x.runAir += p.air(len(b)+40, true); x.runAir > x.n.runMost(target) {
			more, x.yield, x.runAir = false, true, 0
		}
	} else {
		x.runAir = 0
	}
	if x.ask {
		more, x.ask, x.runAir = false, false, 0
	}
	follows := x.ran || x.left
	x.left = false
	x.ran = more
	round := x.round
	then := func(ok bool) {
		if x.over || x.target != target || x.round != round {
			// Of an earlier cut: a list may have set a second piece going
			// while the first still waited to go again. Its failure once
			// ended the message for two minutes, with the new cut under way.
			return
		}
		x.sent[i] = x.n.L.Now()
		if !ok {
			if nh, p, hop := x.n.nextHop(target, None); x.big && hop && nh == target && x.n.cutFor(p, nh, x.short) != x.cut && x.n.frameFor(p, nh) != x.cut {
				// The fast pieces did not get through, and the link has
				// stepped down. Cut it again, smaller.
				x.begin()
				return
			}
			if nh, p, hop := x.n.nextHop(target, None); hop && (nh != nh0 || p != p0) && x.moves < 6 {
				// That station or cloud stopped answering, but there is
				// another radio or another way.
				x.moves++
				x.ran, x.runAir = false, 0
				x.next()
				return
			}
			x.failed(x.n.whyNot(target), x.n.homeOf(target))
			return
		}
		if len(x.todo) > 0 && x.todo[0] == i {
			x.todo = x.todo[1:]
			if x.n.listComes {
				x.yield = false
				x.wait() // the answer says what to send next, and is read in a moment
				return
			}
			if yield := x.yield; yield {
				x.yield = false
				if x.n.roomWanted(x, target) {
					x.timer.Stop()
					// Longer than the latest moment a waiting station starts
					// (see receive), plus the time it takes to hear that it has.
					wait, quick := x.n.jitter(2800, 3000), x.n.chatting()
					if x.n.chatRushed() {
						wait += gapMore
					}
					x.n.leaveRoom(target, wait)
					x.timer = x.n.after(wait, func() {
						if !x.over && x.target == target {
							x.left = quick
							x.next()
						}
					})
					return
				}
			}
			x.next()
		}
	}
	if x.board != nil && x.n.boardPiece(target, b, more, then) {
		return
	}
	if !x.n.routeRun(TData, target, b, more, follows, then) {
		x.failed(x.n.whyNot(target), x.n.homeOf(target))
	}
}

// goesBy notes the radio a message goes by. On another than before nothing is
// known yet of how fast it can go: that fast pieces failed on the old one,
// perhaps because its band died, must not keep it slow here.
func (x *xfer) goesBy(p *port) {
	if x.by != nil && x.by != p {
		x.wasBig, x.probes = false, 0
	}
	x.by = p
}

// lostSince says whether any of the pieces a list has just named as missing
// went out after a moment. Those before it met the far station's own mail
// and have been forgiven (see metTheirs): the list that names them often comes
// long after, and on the air it took the link down a step all the same.
func (x *xfer) lostSince(met time.Time) bool {
	for _, i := range x.todo {
		if at, ok := x.sent[i]; i < x.hi-1 && (!ok || at.After(met)) {
			return true
		}
	}
	return false
}

// faster says whether a message that is going out in sturdy pieces had better
// be cut again into fast ones. It was cut without word of how well the far
// station hears this one, because the link tests met other frames, and its
// answers to the first pieces have brought that word since. What has arrived
// is kept (see recut.go).
func (x *xfer) faster() bool {
	n, nb := x.n, x.n.nb[x.target]
	if x.wasBig || x.ran || x.hi == 0 || nb == nil || nb.Caps&capResend == 0 {
		return false
	}
	nh, p, ok := n.nextHop(x.target, None)
	if !ok || nh != x.target || n.frameFor(p, nh) <= n.long() {
		return false
	}
	left := 0
	for _, i := range x.todo {
		left += len(x.frags[i])
	}
	return left > 4*n.long()
}

// wait gives the far end time to answer, then asks again.
func (x *xfer) wait() {
	x.timer.Stop()
	d := 70*time.Second + time.Duration(len(x.frags)*4)*time.Second
	for _, p := range x.n.ports {
		if p.longRange() {
			// Some of the way may be by HF, at seven seconds a piece.
			d = 120*time.Second + time.Duration(len(x.frags)*12)*time.Second
			break
		}
	}
	x.timer = x.n.after(d, func() {
		if x.over {
			return
		}
		x.polls++
		if x.polls >= 3 {
			if x.n.goStraight(x.target) {
				x.begin()
				return
			}
			x.failed(whySilent, None)
			return
		}
		x.todo = []int{len(x.frags) - 1} // a repeat makes the far end answer
		x.next()
	})
}

func (x *xfer) end() {
	x.over = true
	x.timer.Stop()
	delete(x.n.xfers, x.it.Mail.ID)
	if f := x.board; f != nil {
		x.board = nil
		x.n.after(0, func() { f(x.took) })
	}
}

// failed moves on: to a mailbox that can hold the message, or to a later try.
func (x *xfer) failed(why byte, home Addr) {
	if x.over {
		return
	}
	n, it := x.n, x.it
	if x.board != nil {
		x.end()
		return
	}
	if x.target == it.Mail.To {
		switch why {
		case whyHops:
			n.step(it, "The path is longer than the hop limit")
		case whyAsleep:
			n.step(it, it.Mail.To.String()+" is not answering")
		case whyUnknown:
			n.step(it, "Nobody in reach knows "+it.Mail.To.String())
		case whyNoRoute:
			n.step(it, "There is no route to "+it.Mail.To.String()+" right now")
		case whyDamaged:
			n.step(it, "All of it reached "+it.Mail.To.String()+", but it did not fit together there")
		default:
			n.step(it, "No answer came back from "+it.Mail.To.String())
		}
		known := None
		if nb := n.nb[it.Mail.To]; nb != nil {
			known = nb.Home
		}
		// The addressee's own repeater first, then ours.
		for _, a := range []Addr{home, known, n.homeOf(it.Mail.To), n.home} {
			ok := a != None && a != n.Cfg.Call && a != it.Mail.To && len(it.Trail) < maxMailboxes
			for _, b := range append(append([]Addr(nil), it.Trail...), x.places...) {
				ok = ok && a != b
			}
			if ok {
				x.places = append(x.places, a)
			}
		}
		// A mailbox that is already the right place just keeps it.
		if it.Box == Held && (home == n.Cfg.Call || n.homeOf(it.Mail.To) == n.Cfg.Call || home == None) {
			x.places = nil
		}
	}
	for len(x.places) > 0 {
		x.target = x.places[0]
		x.places = x.places[1:]
		if _, _, ok := n.nextHop(x.target, None); ok {
			x.begin()
			return
		}
	}
	x.end()
	it.Status = Waiting
	waits := []int{2, 5, 15, 30, 60, 120, 240}
	d := time.Duration(waits[min(it.Tries, len(waits)-1)]) * time.Minute
	it.Tries++
	if it.Box == Held {
		n.step(it, "Kept here until "+it.Mail.To.String()+" is heard")
	} else {
		n.step(it, "Kept on this computer. It will be tried again by itself")
	}
	n.Store.Save(it)
	n.startIn(it, d+n.jitter(0, 30000))
}

func (n *Node) onUnreach(f *Frame) {
	r := reader{b: f.Payload}
	why, dst, home := r.u8(), r.addr(), r.addr()
	if r.bad {
		return
	}
	delete(n.learn, dst)
	n.boardUnreach(dst)
	for _, x := range n.sortedXfers() {
		if x.target != dst || x.over || len(x.frags) == 0 {
			continue // or it is still asking for the way or the speed, and has sent nothing
		}
		// When the notice is from our own mailbox there is nothing to wait
		// for: the mail goes there next, and the mailbox keeps trying.
		atHome := false
		if nb := n.nb[n.home]; f.Src == n.home && nb != nil && nb.Caps&capMailbox != 0 && x.target == x.it.Mail.To {
			atHome = true
		}
		if x.polls++; why == whyNoRoute && x.polls < 3 && !atHome {
			// Often a crowded channel. Ask what arrived before giving up.
			x.todo = nil
			x.timer.Stop()
			x.timer = n.after(n.jitter(10000, 25000), func() {
				if !x.over {
					x.todo = []int{len(x.frags) - 1}
					x.next()
				}
			})
			continue
		}
		if n.goStraight(dst) {
			n.step(x.it, "No way through the cloud, so straight to "+dst.String()+" on HF")
			x.begin()
			continue
		}
		x.failed(why, home)
	}
}

func (n *Node) sortedXfers() []*xfer {
	var out []*xfer
	for _, x := range n.xfers {
		out = append(out, x)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].it.Mail.ID.String() < out[j].it.Mail.ID.String() })
	return out
}

// ---- answers ----

const (
	stPartial  = 0 // some pieces are missing; a bitmap follows
	stAccepted = 1
	stNoRoom   = 2
	stNotHere  = 3 // not a mailbox
	stDamaged  = 4
	stRefused  = 5 // the operator removed this message
)

func receiptText(id MailID, by Addr) []byte {
	b := append([]byte("delivered"), id[:]...)
	return append(b, by[:]...)
}

func (n *Node) sendStatus(to Addr, id MailID, code byte, rest []byte) {
	if n.gr.take != nil {
		*n.gr.take = code // it came in a copy for several, which is answered as a whole
		return
	}
	b := append(append([]byte(nil), id[:]...), code)
	b = append(b, rest...)
	// The answer may have no way back yet: mail can arrive from a station
	// whose call was missed, and the two are only now getting to know each
	// other. Try again for a minute before leaving it to the sender to ask,
	// which it does only after more than a minute.
	var try func(left int)
	try = func(left int) {
		out := b
		if code == stAccepted && !n.Cfg.Plain {
			out = append(slices.Clip(b), squeezeTail...)
		}
		n.route(TStatus, to, out, func(ok bool) {
			if !ok && left > 0 && !n.stopped {
				n.after(n.jitter(4000, 6000), func() { try(left - 1) })
			}
		})
	}
	if f, p := n.fold, n.foldPort; f != nil && !n.folded && (code == stAccepted || code == stPartial) && to == f.Prev {
		// Sent in place of the acknowledgement, under the piece's own
		// number so that the sender takes it as one.
		// Like an acknowledgement it ends by saying how well the piece was heard.
		n.folded = true
		g := &Frame{Type: TStatus, Hops: byte(n.Cfg.HopLimit), Next: to, Src: n.Cfg.Call, Dst: to, ID: f.ID, Payload: append(append([]byte(nil), b...), p.heardAs(to)...)}
		if code == stAccepted && n.tell[to] {
			g.Payload = append(g.Payload, squeezeTail...)
		}
		p.statusTurn(g, code == stAccepted)
		p.enqueue(&txItem{f: g, prio: prioAck, done: func(ok bool) {
			if !ok && !n.stopped {
				try(3)
			}
		}})
		return
	}
	try(12)
}

func (n *Node) onStatus(f *Frame) {
	r := reader{b: f.Payload}
	var id MailID
	copy(id[:], r.take(8))
	code := r.u8()
	x := n.xfers[id]
	if r.bad || x == nil || f.Src != x.target {
		if code == stAccepted && !r.bad {
			n.lateReceipt(f.Src, id, r)
			n.lateAccept(f.Src, id, r)
		}
		if it := n.Store.Items[id]; x == nil && code == stPartial && !r.bad && it != nil && it.pending() && f.Src == it.Mail.To && n.L.Now().Sub(it.lastTry) > 20*time.Second {
			// It has part of a message that was put off, and asks for the
			// rest: it can be reached after all.
			n.startIn(it, n.jitter(1000, 3000))
		}
		return
	}
	it := x.it
	if code == stAccepted && tailSays(r.b)&ackSqueeze != 0 {
		n.noteSqueeze(f.Src, tailSays(r.b))
	}
	switch code {
	case stPartial:
		m := r.take(min(len(r.b), listBytes(len(x.frags))))
		if len(m) < 8 {
			return
		}
		x.todo = nil
		for i := range x.frags {
			// A piece past the end of a short list, as a version before
			// 0.3.22 sends, counts as missing.
			if i/8 >= len(m) || m[i/8]&(1<<(i%8)) == 0 {
				x.todo = append(x.todo, i)
			}
		}
		if x.hasAt != x.target {
			x.has, x.hasAt = nil, x.target
		}
		x.arrived()
		x.timer.Stop()
		// Only a piece that was sent can have been lost: the list also
		// names those still to come.
		if nb := n.nb[x.target]; nb != nil && len(x.todo) > 0 && x.todo[0] < x.hi-1 {
			// Pieces sent wide in a run are not answered one by one, so
			// this list is the only word that some did not arrive.
			for pi, lk := range nb.Links {
				if lk == nil {
					continue
				}
				if lk.sent6 > 0 && n.L.Now().Sub(lk.sent6At) < time.Minute {
					n.wide6Failed(lk, x.target, lk.sent6)
					lk.sent6 = 0
				} else if lk.sentStep > 0 && n.L.Now().Sub(lk.sentAt) < time.Minute && x.lostSince(lk.met) {
					// The same for the standard layout, but one lost piece is
					// only bad luck: the second list in a message steps down.
					down := n.lostPiece(n.ports[pi], lk, x.target, lk.sentStep)
					if lk.missed++; lk.missed >= 2 && !down {
						lk.missed = 0
						n.stepDown(n.ports[pi], lk, x.target, lk.sentStep)
					}
				}
			}
		}
		if len(x.todo) == 0 || x.polls > 6 {
			x.wait()
			return
		}
		x.polls++
		if _, p, ok := n.nextHop(x.target, None); ok && p.otherAt.After(x.gave) {
			x.gave = p.otherAt // another station has just had a turn
		}
		if n.L.Now().Sub(x.gave) > n.turnMost(x.target) && n.othersNear(x.target) {
			// One run after another was answered with a list, which the
			// next piece follows at once. Were it always so, a short message
			// from another station would wait for the end of this one. That
			// station reckons that the list is answered, and starts within
			// about four seconds of it (see receive). The list is acknowledged
			// meanwhile, or the far station would wait for the piece and
			// answer no one else.
			x.gave = n.L.Now()
			target := x.target
			wait := n.jitter(4900, 5100)
			n.leaveRoom(x.target, wait)
			x.timer = n.after(wait, func() {
				if !x.over && x.target == target {
					x.next()
				}
			})
			return
		}
		if n.listOnly {
			x.ran = true // it answers the list, so it goes without taking a turn
		}
		x.next()
		n.resent = !x.over && !n.floorHolds(x.target)
	case stAccepted:
		if len(x.frags) >= longPieces && n.othersNear(x.target) {
			n.leaveRoom(x.target, n.jitter(4900, 5100)) // before the next message too
		}
		if nb := n.nb[x.target]; nb != nil {
			for pi, lk := range nb.Links {
				if lk == nil {
					continue
				}
				lk.missed = 0
				if len(x.frags) >= 2 && x.stumbles(nb) == x.stumbled {
					n.cleanMessage(n.ports[pi], lk, x.target, len(x.frags)) // every piece arrived first time
				}
			}
		}
		if x.board != nil {
			x.took = true
			x.end()
			return
		}
		if x.target != it.Mail.To {
			x.end()
			if it.Box == Held && it.vouched[x.target] && bytes.Compare(n.Cfg.Call[:], x.target[:]) < 0 {
				// Each has told the other that it keeps the message. One of
				// the two has to.
				it.Status = Waiting
				n.startIn(it, 30*time.Minute+n.jitter(0, 60000))
				return
			}
			if it.Box == Held {
				n.logf("Passed mail for %s to %s", it.Mail.To, x.target)
				n.Store.Remove(id)
				return
			}
			n.atMailbox(it, x.target)
			return
		}
		if it.Box == Held {
			x.end()
			n.logf("Delivered held mail to %s", it.Mail.To)
			n.Store.markDone(id, n.L.Now()) // whoever missed our word may offer it again
			n.Store.Remove(id)
			return
		}
		if key := n.receiptKey(it, r); key != nil {
			if it.Mail.Kind == KindMail {
				n.hasKey[x.target] = true // it came with a message, this one or an earlier one
			}
			x.end()
			n.delivered(it, n.checkKey(it.Mail.To, key))
		}
	case stRefused:
		x.end()
		if n.Store.Items[id] != it {
			return // a bulletin board's, kept in no box
		}
		if it.Box == Held {
			n.Store.Remove(id)
			if it.Mail.Kind == KindBulletin && x.target == it.Mail.To {
				n.post(&Mail{Kind: KindBounce, To: it.Mail.From, Ref: id})
			}
			return
		}
		if it.Mail.Kind == KindWithdraw {
			n.Store.Remove(id)
			return
		}
		it.Status = Expired
		if it.Mail.Kind == KindBulletin {
			n.step(it, x.target.String()+" did not take this bulletin. The thread or the board is switched off, or its owner has blocked this station")
		} else {
			n.step(it, x.target.String()+" refused this message")
		}
		n.Store.Save(it)
	case stDamaged:
		if x.plainAgain() {
			x.has, x.hasAt = nil, None
			x.begin()
			return
		}
		x.failed(whyDamaged, None)
	default:
		x.failed(whySilent, None)
	}
}

// receiptKey gives the key that signed a receipt for a message of ours, or
// nil if it is no good.
func (n *Node) receiptKey(it *Item, r reader) []byte {
	// A receipt without the key is from a station whose key we hold.
	key := n.Store.State.Contacts[it.Mail.To.String()]
	if len(r.b) >= 32+64 {
		key = r.take(32)
	}
	sig := r.take(64)
	if r.bad || len(key) != 32 || !ed25519.Verify(key, receiptText(it.Mail.ID, it.Mail.To), sig) {
		return nil
	}
	return key
}

// lateReceipt takes the addressee's signed receipt when this station has
// given up on the message for now, or has gone on to a mailbox with it. A
// piece already on its way can complete it at the far end after that.
func (n *Node) lateReceipt(from Addr, id MailID, r reader) {
	it := n.Store.Items[id]
	if it == nil || it.Box != Sent || it.Status == Delivered || from != it.Mail.To {
		return
	}
	key := n.receiptKey(it, r)
	if key == nil {
		return
	}
	if x := n.xfers[id]; x != nil {
		x.end()
	}
	n.delivered(it, n.checkKey(from, key))
}

func (n *Node) delivered(it *Item, keyState string) {
	it.Status = Delivered
	n.step(it, "Delivered. "+it.Mail.To.String()+" signed a receipt")
	if keyState == "changed" {
		n.step(it, "Warning: the receipt was signed with a different key than before")
	}
	if it.Mail.Kind == KindWithdraw {
		n.Store.Remove(it.Mail.Ref) // the bulletin is gone, so our own note of it can go
	}
	if it.Mail.Kind != KindMail && it.Mail.Kind != KindBulletin {
		n.Store.Remove(it.Mail.ID)
		return
	}
	n.Store.Save(it)
	n.outsideDelivered(it)
}

// checkKey remembers the first key a callsign uses and notices a change.
func (n *Node) checkKey(a Addr, key []byte) string {
	old, ok := n.Store.State.Contacts[a.String()]
	if !ok {
		n.Store.State.Contacts[a.String()] = append([]byte(nil), key...)
		n.Store.SaveState()
		return "first"
	}
	if string(old) == string(key) {
		return "same"
	}
	return "changed"
}

// ---- receiving ----

type rxKey struct {
	from Addr
	id   MailID
}

type rxMail struct {
	parts [][]byte
	at    time.Time
	timer *Timer

	// From pieces of an earlier cut: see recut.go.
	buf    []byte
	has    spans
	fresh  bool // cut again, and the sender not told yet what that leaves missing
	length int  // of the whole, once its last piece has been heard
	bad    int  // times that all pieces were there and did not fit together
}

func (n *Node) onData(f *Frame) {
	r := reader{b: f.Payload}
	var id MailID
	copy(id[:], r.take(8))
	i, total := int(r.u8()), int(r.u8())
	if r.bad || total == 0 || i >= total {
		return
	}
	if _, no := n.Store.State.Refused[id.String()]; no {
		n.sendStatus(f.Src, id, stRefused, nil)
		return
	}
	if n.Store.isDone(id) || n.Store.Items[id] != nil && n.Store.Items[id].Box != Sent {
		n.vouch(n.Store.Items[id], f.Src)
		n.accept(f.Src, id)
		n.receipt(n.Store.Items[id], f.Src)
		return
	}
	k := rxKey{f.Src, id}
	m := n.rxs[k]
	if m != nil && m.cutAgain(i, total, r.b) {
		m.recut(total)
		if i == total-1 {
			m.length = 0 // what it was reckoned from does not fit this piece
		}
	}
	if m == nil {
		if len(n.rxs) > 100 {
			return
		}
		m = &rxMail{parts: make([][]byte, total)}
		n.rxs[k] = m
	}
	m.at = n.L.Now()
	repeat := m.parts[i] != nil
	m.parts[i] = r.b
	m.refill()
	m.timer.Stop()
	var blob []byte
	missing := false
	for _, p := range m.parts {
		missing = missing || p == nil
		blob = append(blob, p...)
	}
	if missing {
		gap := false
		for j := 0; j < i; j++ {
			gap = gap || m.parts[j] == nil
		}
		if n.fold != nil && (gap || i == total-1 || m.fresh) {
			m.fresh = false
			// A piece that wants an answer, from a neighbour, and something
			// before it has not arrived: the list of what is missing goes
			// now, in place of the acknowledgement. A sender of 0.3.22 ends
			// every run with such a piece, so nothing more need be asked
			// while it is sending.
			m.timer = n.after(25*time.Second, func() { n.askWhenFree(k, m, 0) })
			n.askMissing(k, m)
			return
		}
		d := 25 * time.Second
		if n.fold == nil && (i == total-1 || repeat) {
			// Relayed, or from an older version: ask soon after the end.
			d = 3 * time.Second
			if i == total-1 && !repeat {
				d = 1200 * time.Millisecond
			}
		}
		m.timer = n.after(d, func() { n.askWhenFree(k, m, 0) })
		return
	}
	if total > 1 && m.bad < 2 && !n.fits(f.Src, id, blob) {
		m.mixed()
		m.timer = n.after(25*time.Second, func() { n.askWhenFree(k, m, 0) })
		n.askMissing(k, m)
		return
	}
	delete(n.rxs, k)
	n.complete(f.Src, id, blob)
}

// maxPieces is the most pieces a message may be cut into. It was 64 while
// messages were short. From 0.3.20 a message may be 60,000 characters, which
// is about 130 of the sturdy pieces a weak link uses: 0.3.20 and 0.3.21
// could not carry that, and the sending station stopped with an error when
// it was told which of them were missing.
const maxPieces = 255

// listBytes is the length of the list of pieces that have arrived: a bit for
// each, and never fewer than the eight bytes older versions send.
func listBytes(pieces int) int { return max(8, (pieces+7)/8) }

// askWhenFree asks for the pieces still missing once nothing has come for
// a while. A sender that is taking turns with another station is not late,
// only waiting: while other mail is on the channel the question waits too,
// for some minutes at most.
func (n *Node) askWhenFree(k rxKey, m *rxMail, waited int) {
	if n.rxs[k] != m {
		return
	}
	if waited < 20 {
		for _, p := range n.ports {
			if p.m.Busy() || n.L.Now().Before(p.nav) || !p.lastMail.IsZero() && n.L.Now().Sub(p.lastMail) < 6*time.Second {
				m.timer = n.after(8*time.Second, func() { n.askWhenFree(k, m, waited+1) })
				return
			}
		}
	}
	n.askMissing(k, m)
}

func (n *Node) askMissing(k rxKey, m *rxMail) {
	bits := make([]byte, listBytes(len(m.parts)))
	for i, p := range m.parts {
		if p != nil {
			bits[i/8] |= 1 << (i % 8)
		}
	}
	n.sendStatus(k.from, k.id, stPartial, bits)
}

func (n *Node) complete(from Addr, id MailID, blob []byte) {
	trail, m, err := n.open(from, id, blob)
	n.opened = openedMail{} // not needed again
	if err != nil || m.ID != id {
		n.logf("Refused mail from %s: %v", from, err)
		n.sendStatus(from, id, stDamaged, nil)
		return
	}
	// A receipt that stands in for the acknowledgement has no room for flags
	// that an older version would read past. So whoever still sends the longer
	// forms is told in it only once it has shown that it knows these bytes.
	n.tell[from] = !n.Cfg.Plain && n.Store.State.Mixed[from.String()] && !isMixed(blob)
	now := n.L.Now()
	if n.boardMail(from, m) {
		return
	}
	if m.To != n.Cfg.Call {
		if !n.Cfg.Mailbox {
			n.sendStatus(from, id, stNotHere, nil)
			return
		}
		held, same := 0, 0
		for _, it := range n.Store.Items {
			if it.Box == Held {
				held++
				if it.Mail.To == m.To {
					same++
				}
			}
		}
		it := &Item{Mail: m, Box: Held, Status: Waiting, Trail: append(trail, n.Cfg.Call), Since: n.L.Stamp()}
		n.step(it, "Accepted from "+from.String())
		if held >= maxHeld || same >= maxHeldFor || len(trail) >= n.mostTrail() || n.Store.Save(it) != nil {
			n.sendStatus(from, id, stNoRoom, nil)
			return
		}
		n.logf("Holding mail for %s", m.To)
		n.accept(from, id)
		n.startIn(it, n.jitter(30000, 60000))
		return
	}
	if n.outsideMail(from, m, trail) {
		return
	}
	switch m.Kind {
	case KindMail:
		it := &Item{Mail: m, Box: Inbox, Status: Received, Trail: trail, Since: n.L.Stamp(), KeyState: n.checkKey(m.From, m.Key)}
		how := "Came straight from " + from.String()
		if from != m.From {
			how = "Waited in the mailbox at " + from.String()
		}
		n.step(it, how)
		if n.Store.Save(it) != nil {
			n.sendStatus(from, id, stNoRoom, nil)
			return
		}
		n.Store.markDone(id, now)
		n.accept(from, id)
		n.receipt(it, from)
		if n.OnMail != nil {
			n.OnMail(it)
		}
	case KindReceipts:
		n.Store.markDone(id, now)
		n.accept(from, id)
		n.onReceipts(m)
	case KindReceipt, KindBounce:
		n.Store.markDone(id, now)
		n.accept(from, id)
		it := n.Store.Items[m.Ref]
		if it == nil || it.Box != Sent || it.Status == Delivered {
			return
		}
		if x := n.xfers[m.Ref]; x != nil {
			x.end()
		}
		if m.Kind == KindReceipt && m.From == it.Mail.To {
			n.delivered(it, n.checkKey(m.From, m.Key))
		} else if m.Kind == KindBounce && m.From == it.HeldAt {
			it.Status = Expired
			if it.fromOutside() {
				n.stopOutside(it, m.From.String()+" kept it for a day without reaching "+it.Mail.To.String())
				return
			}
			if it.Mail.Kind == KindBulletin {
				n.step(it, "Not put up: "+m.From.String()+" held it, but "+it.Mail.To.String()+" did not answer for 14 days or did not take it")
			} else {
				n.step(it, "Not delivered: "+m.From.String()+" kept it for 14 days without hearing "+it.Mail.To.String())
			}
			n.Store.Save(it)
		}
	default:
		n.sendStatus(from, id, stDamaged, nil)
	}
}

// receipt tells the author by separate message when a mailbox, not the author,
// handed us the mail and so got our answer.
func (n *Node) receipt(it *Item, from Addr) {
	if n.gr.take != nil || it == nil || it.Mail.To != n.Cfg.Call || it.Mail.Kind != KindMail || it.Receipted || from == it.Mail.From {
		return
	}
	it.Receipted = true
	n.Store.Save(it)
	n.post(&Mail{Kind: KindReceipt, To: it.Mail.From, Ref: it.Mail.ID})
}

// accept confirms a full copy, with a signed receipt when it is for us.
func (n *Node) accept(to Addr, id MailID) {
	if it := n.Store.Items[id]; it != nil && it.Box == Held {
		n.sendStatus(to, id, stAccepted, nil)
		return
	}
	k := n.Store.Key()
	sig := ed25519.Sign(k, receiptText(id, n.Cfg.Call))
	if nb := n.nb[to]; nb != nil && nb.introduced && nb.Caps&capShort != 0 {
		// It has our key already, from our signed hello. Without the key
		// the receipt fits the smallest frame.
		n.sendStatus(to, id, stAccepted, sig)
		return
	}
	b := append([]byte(nil), k.Public().(ed25519.PublicKey)...)
	n.sendStatus(to, id, stAccepted, append(b, sig...))
}

func (n *Node) expireMail() {
	now := n.L.Stamp()
	for id, it := range n.Store.Items {
		old := now.Sub(it.Since) > mailLife
		if it.Box == Held && it.fromOutside() {
			old = now.Sub(it.Since) > outLife // older than that it is of no use to anyone
		}
		switch {
		case !old:
		case it.Box == Trash:
			n.Store.Remove(id)
		case it.Box == Held:
			if x := n.xfers[id]; x != nil {
				x.end()
			}
			n.Store.Remove(id)
			n.logf("Mail for %s was not delivered in time", it.Mail.To)
			if it.Mail.Kind == KindMail || it.Mail.Kind == KindBulletin {
				n.post(&Mail{Kind: KindBounce, To: it.Mail.From, Ref: id})
			}
		case it.Box == Sent && it.Status != Delivered && it.Status != Expired &&
			(it.Status != AtMailbox || now.Sub(it.Since) > 2*mailLife):
			if x := n.xfers[id]; x != nil {
				x.end()
			}
			if it.Mail.Kind != KindMail && it.Mail.Kind != KindBulletin {
				n.Store.Remove(id)
				continue
			}
			it.Status = Expired
			n.step(it, "Not delivered: no receipt came back in time")
			n.Store.Save(it)
		}
	}
}

// Delete moves a message to the trash, or drops held mail for good. A held
// message that the operator removes is refused if it comes back.
func (n *Node) Delete(id MailID) error {
	it := n.Store.Items[id]
	if it == nil {
		return errors.New("That message is no longer here.")
	}
	if x := n.xfers[id]; x != nil {
		x.end()
	}
	it.retry.Stop()
	if it.Box == Held || it.Box == Trash {
		if it.Box == Held {
			n.logf("Operator removed held mail for %s", it.Mail.To)
			n.Store.State.Refused[id.String()] = n.L.Now().Unix()
			n.Store.SaveState()
		}
		n.Store.Remove(id)
		return nil
	}
	if it.pending() {
		it.Status = Expired
		n.step(it, "Stopped by you before it was delivered")
	}
	it.Was, it.Box, it.Since = it.Box, Trash, n.L.Stamp()
	return n.Store.Save(it)
}

func (n *Node) Restore(id MailID) error {
	it := n.Store.Items[id]
	if it == nil || it.Box != Trash {
		return errors.New("That message is no longer here.")
	}
	it.Box = it.Was
	return n.Store.Save(it)
}

func mailSize(subject, body string) int {
	return 1 + 2 + 1 + 8 + 7 + 7 + 4 + 1 + len(subject) + 2 + len(body) + 32 + 64
}

// Cost estimates the airtime of one hop for a new message, answers included.
func Cost(subject, body string) (frames int, air time.Duration) {
	size := mailSize(subject, body)
	if size <= ShortFrame-HeaderSize-dataHeader {
		frames = 1
		air = Airtime(ShortFrame, false)
	} else {
		per := LongFrame - HeaderSize - dataHeader
		frames = (size + per - 1) / per
		air = time.Duration(frames) * Airtime(LongFrame, false)
	}
	return frames, air + time.Duration(frames)*Airtime(HeaderSize, false)
}

// Sending reports whether a message is on its way right now.
func (n *Node) Sending() bool { return len(n.xfers) > 0 || n.groupMoving() }

// CheckModem asks every modem for its state, without transmitting.
func (n *Node) CheckModem() error {
	if len(n.ports) == 0 {
		return errors.New("no modem")
	}
	for _, p := range n.ports {
		p.m.Busy()
		p.m.CanWide()
	}
	return nil
}

// maxRun is the longest a run of unacknowledged pieces holds the channel.
const maxRun = 12 * time.Second

// maxTurn is the longest a message goes on, one run after another, without a
// moment for other stations to start. It is looked at between runs.
const maxTurn = 30 * time.Second

// othersNear says whether any station but one has been heard in the last
// quarter of an hour: someone a pause between runs could be of use to.
func (n *Node) othersNear(but Addr) bool {
	now := n.L.Now()
	for a, nb := range n.nb {
		if a == but {
			continue
		}
		for _, lk := range nb.Links {
			if lk != nil && now.Sub(lk.Heard) < 15*time.Minute {
				return true
			}
		}
	}
	return false
}
