package core

import (
	"bytes"
	"encoding/binary"
	"maps"
	"math"
	"slices"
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
	looks     int  // times a quick frame found the channel still busy
	wide6     bool // sent in the wide layout on this try
	six       int  // and at which wide step
	step      int  // the speed step a full-size piece goes at on this try
	stepTries int  // tries at that step that went unanswered
	fastSmall bool // a small frame sent in a quick mode on this try
	fewer     int  // tries to leave out: mail passed on for others is given up sooner, so its sender hears of it
	f         *Frame
	prio      int
	quick     bool // relaying at once, so go ahead of other stations
	duo       bool // chat between just two, which take turns
	turn      bool // chat in its station's turn after a message for several
	sturdy    bool // no quick mode for it: one was not heard
	answer    bool // it goes in place of an acknowledgement, and whoever asked keeps quiet for it
	came      bool // something came after this question, so its answer was most likely sent and not heard
	gave      bool // and that has been waited for
	first     bool // the first round of a station that begins to lead the chat
	timed     bool // it starts at a time that was picked to follow the others
	tries     int
	putOff    int  // times this call has been put off
	probe     bool // a link test: sent once, and no blame if it is not answered
	trial     bool // a link test whose reading is not how the link is
	big       bool // a full-size piece on a modem with speed steps
	bigTries  int
	wideTries int
	wide      bool
	done      func(bool)
	again     func()        // a position report or board frame: starts its wait over if mail begins to move while it is queued
	turnAt    time.Time     // since when it has waited for another radio of this station
	hold      func() bool   // for a board frame, says whether it must wait
	lines     []*ChatLine   // of our own, in those
	rodes     int           // chat frames sent ahead of it
	rode      bool          // chat has just gone ahead of it in the same transmission
	groupStep int           // the speed step of a copy for several stations
	make      func() *Frame // settles what goes only as it leaves, or nil for nothing after all
}

type airUse struct {
	at time.Time
	d  time.Duration
}

// port is one radio: it takes turns on the channel, repeats and acknowledges.
type port struct {
	n         *Node
	i         int
	name      string
	m         Modem
	q         []*txItem
	rides     []*txItem // chat waiting to go along with mail: see ride.go
	sending   bool
	waiting   *txItem
	calls     map[Addr]*txItem // calls to one station that wait outside the queue: see calls.go
	waitTm    *Timer
	tryTm     *Timer
	spread    bool      // and that is a call's wide turn among many
	lastGroup time.Time // when a frame of a message for several was last heard or sent
	pause     *Timer    // until a message for several stations leaves others a moment: see groupPause
	talkAt    time.Time // when the answers to it are over, and the lines of those who said that they have one
	talkRoom  bool      // and whether others get a moment then

	groupTill time.Time // until then this station may still be asked for an answer to one
	groupNot  MailID    // the one that it has no more part in

	hold     time.Time // no long frames before this
	use      []airUse
	mailEnd  time.Time // the same, if that answer ended a message
	lastMail time.Time // mail or an answer to it was last on this channel
	lastChat time.Time
	rxSNR    float64   // signal of the frame now being handled
	rxSix    bool      // and whether it came in the wide layout
	quiet    time.Time // the station just heard is still letting go of its transmitter until then
	nav      time.Time // two other stations are in the middle of an exchange until then
	otherAt  time.Time // when two other stations were last heard exchanging frames
	pairAt   time.Time // when two others were last heard exchanging mail
	gap      time.Time // two others who exchange mail leave room for a third to start until then
	freeAt   time.Time // when the channel was last known to be taken
	refID    uint32    // the last frame heard whole: it says whose turn is first
	navFrom  Addr      // the station whose pieces were last overheard, and the one they were for
	navTo    Addr
	lost     int // frames in a row that went unanswered
	lostAt   time.Time
	left     bool      // the other one has the first word, until it is heard: see beside.go
	over     time.Time // and when the channel was free after it, if another had sent at the same time
	sentAt   time.Time // when a frame of ours last ended
	theirs   Addr      // who last sent something of its own, and when
	theirAt  time.Time
	lastAir  time.Time // when a frame was last heard or sent
	idAt     time.Time // when the callsign was last sent in Morse
	idWait   bool      // it is to be sent when the channel is free
	idSince  time.Time // and has been since then
	idTm     *Timer    // for what was sent since the last time
	txOff    bool      // this radio only listens
	band     Band      // which comes first; see bands.go
	turns    bool      // it takes turns with the others that are so marked
	fl       floor     // turns for mail on this channel
	runTill  time.Time // pieces of a run are still leaving until then
	upAt     time.Time // when it was last reported ready, see PortUp
	askedAt  time.Time // when it last called everyone
	cloudAt  time.Time // when another backbone cloud was last heard here
	// For a cloud's tables on HF; see tables.go.
	told     map[Addr]advert    // routes as last told there
	want     map[Addr]bool      // routes asked for from there
	repeat   map[Addr]bool      // told once, and now to be said once more
	askedHF  map[Addr]time.Time // when a route was last asked for there
	askLater map[Addr]bool      // questions put off until they are allowed again
	fullAt   time.Time          // when the whole table last went out
	newsAt   time.Time          // and when any part of it did
	newsTm   *Timer
	asks     int // and how many of those calls asked for an answer
}

// Upper is an extra a real modem offers: whether it is running.
type Upper interface{ Up() bool }

// Ranger is an extra a real modem offers: whether its radio is for long range,
// on HF. The channel there is slow and shared by many far away, so what can be
// spared is not sent on it, and a quicker radio is preferred where both reach.
type Ranger interface{ LongRange() bool }

func (p *port) longRange() bool {
	r, ok := p.m.(Ranger)
	return ok && r.LongRange()
}

// mute says whether this radio may not transmit: the station's switch is off,
// or its own is. With several radios one whose modem is down counts too: what
// is for it must find another way, or wait, and not be lost in it.
func (p *port) mute() bool {
	return p.n.Cfg.TxOff || p.txOff || len(p.n.ports) > 1 && !p.live()
}

// txOff says whether no radio of this station may transmit.
func (n *Node) txOff() bool {
	if n.Cfg.TxOff {
		return true
	}
	for _, p := range n.ports {
		if !p.txOff {
			return false
		}
	}
	return len(n.ports) > 0
}

// turnWait is the longest a radio waits for another that takes turns with it
// only because something is on the other's channel, which may be others'
// traffic without end.
const turnWait = 20 * time.Second

// mustWait says whether another radio that takes turns with this one is
// transmitting, or is listening for something this one would drown out. An
// acknowledgement waits only for a transmission.
func (p *port) mustWait(ack bool, since time.Time) bool {
	if !p.turns {
		return false
	}
	now := p.n.L.Now()
	for _, o := range p.n.ports {
		if o == p || !o.turns {
			continue
		}
		if o.sending || now.Before(o.runTill) {
			return true
		}
		if !ack && (o.waiting != nil || o.m.Busy() && now.Sub(since) < turnWait) {
			return true
		}
	}
	return false
}

// Timed is an extra a real modem offers: how long its own frames take, and
// how much longer than the simulated radio it needs to turn an answer round.
type Timed interface {
	Airtime(n int, wide bool) time.Duration
	Slack() time.Duration
}

// Rated is an extra a real modem offers: how fast it may send to a station
// that reports hearing this one at snr dB. 0 is the sturdy way, with mail in
// pieces no bigger than Largest. The steps from 1 to Steps are faster ways
// for full-size pieces, each with its own size of piece.
type Rated interface {
	Rate(snr float64) int
	Steps() int
	Frame(step int) int // the size to cut mail into at a speed step
	Room(step int) int  // the largest frame that can go at a step or below it
	FastStep() int      // the step from which small frames have quick modes too
	StepName(step int) string
	Need(step int) float64 // the report the modem's table asks for before a step
	// SendStep sends a full-size piece at a step. more says another frame
	// follows at once, so the transmitter need not be let go in between.
	SendStep(data []byte, step int, more bool, done func())
	Short(step int) int // the largest piece that goes in a frame of half the length at a speed step
	// ChatStep is the step for SendStep, less than 0, at which a small frame
	// may go to several stations of which the worst hears this one at snr dB.
	// 0 means the sturdy way: too weak, too big, or no gain.
	ChatStep(size int, snr float64) int
	Quick() int // the largest small frame that has a quick mode of its own
}

// Keyed is an extra a real modem offers: how long its transmitter hangs on
// after a frame, and how long after a frame's end the modem delivers it.
// Each station says its own hang time in its hello, and the others wait that
// long, and no longer, before answering it.
type Keyed interface {
	Hang() time.Duration
	Lag() time.Duration
}

// unknownHang is assumed for a station that has not said: a VOX interface.
const unknownHang = 700 * time.Millisecond

// letGo is waited beyond what a station says of itself. Up to 0.3.28 its
// modem handed every frame over 0.55 s late, which hid that the figure is too
// small: a station keyed directly says 60 ms, but modem73 keeps it keyed for
// about 150 ms after the last of the data, and an interface that keys from the
// audio may need more than the 200 ms counted for it. The figure on the air
// stays as it is, so this is right for stations of every version.
const letGo = 150 * time.Millisecond

// frameFor is the size of frame to cut mail into for a neighbour now.
func (n *Node) frameFor(p *port, to Addr) int {
	if r, ok := p.m.(Rated); ok {
		if step := n.rung(p, to); step > 0 {
			if n.wide6(p, to) > 0 {
				// The wide layout carries pieces of the old fastest step's size.
				return min(r.Frame(step), r.Frame(r.FastStep()))
			}
			return r.Frame(step)
		}
	}
	return n.long()
}

// reportAge is how long a station's word on how it hears us is trusted.
const reportAge = 15 * time.Minute

// rung is the speed step to use toward a neighbour over this port now.
func (n *Node) rung(p *port, to Addr) int {
	r, ok := p.m.(Rated)
	lk := n.link(p, to)
	now := n.L.Now()
	if !ok || lk == nil || !n.Cfg.Wide || lk.TheirAt.IsZero() || now.Sub(lk.TheirAt) > reportAge || now.Before(lk.NoFast) {
		return 0
	}
	// The modem's table says where to start from the far station's report.
	// From there the link finds its own level: lk.boost is how many steps
	// above or below the table it has settled, one step up after each long
	// message that went through clean, down when pieces are lost.
	k := max(0, min(r.Steps(), table(r, lk)+lk.boost))
	for step, until := range lk.bans {
		// A step that failed lately is left alone for a while, and so is
		// everything above it.
		if now.Before(until) {
			k = min(k, step-1)
		} else {
			delete(lk.bans, step)
		}
	}
	return k
}

// Wide6er is an extra a real modem offers: a second, wider layout that both
// ends must have. It carries the fastest step's frames in less than half the
// time. Everything a station without it must hear still goes the standard way.
type Wide6er interface {
	Wide6() bool           // switched on for this radio
	Step6(snr float64) int // the wide step for a station that hears our wide frames at snr; 0 for none
	Send6(data []byte, step int, done func())
}

// wide6 gives the wide step for a full-size frame to a neighbour now, or 0
// for the standard layout. Both ends must have the wide layout and the link
// must be at the fastest standard step. The step comes from what the far
// station says it measured on our wide frames. Until it has said, the
// sturdiest wide step is used, and its answer brings the first measurement.
func (n *Node) wide6(p *port, to Addr) int {
	w, ok := p.m.(Wide6er)
	nb, lk := n.nb[to], n.link(p, to)
	now := n.L.Now()
	if !ok || nb == nil || lk == nil || nb.Caps&capWide6 == 0 || !w.Wide6() || now.Before(lk.NoWide6) || n.rung(p, to) < p.m.(Rated).FastStep() {
		return 0
	}
	step := 1
	if !lk.Their6At.IsZero() && now.Sub(lk.Their6At) < reportAge {
		step = w.Step6(lk.Their6)
	}
	if now.Before(lk.cap6Until) {
		step = min(step, lk.cap6)
	}
	return step
}

// wide6Failed notes that a wide frame at a step did not arrive: the next
// lower wide step for ten minutes, or the standard layout if it was the lowest.
func (n *Node) wide6Failed(lk *Link, to Addr, step int) {
	until := n.L.Now().Add(10 * time.Minute)
	if step <= 1 {
		lk.NoWide6 = until
		n.logf("The wide mode to %s is failing, using the standard one for 10 minutes", to)
		return
	}
	lk.cap6, lk.cap6Until = step-1, until
	n.logf("Wide step %d to %s is failing, one step down for 10 minutes", step, to)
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

func (p *port) setNav(until time.Time) {
	if until.After(p.nav) {
		p.nav = until
	}
}

// StepTimed is an extra a real modem offers: how long a full-size piece at a
// speed step holds the channel.
type StepTimed interface {
	StepAirtime(n, step int) time.Duration
}

// pieceTo is the size of a full-size piece of mail to a neighbour now, headers
// left out, and how long it holds the channel. It is for the screens.
func (n *Node) pieceTo(p *port, to Addr) (bytes int, air time.Duration) {
	f := n.frameFor(p, to)
	air = p.air(f, false)
	if t, ok := p.m.(StepTimed); ok {
		air = t.StepAirtime(f, n.rung(p, to))
	}
	return f - HeaderSize - dataHeader, air
}

func (p *port) slack() time.Duration {
	if t, ok := p.m.(Timed); ok {
		return t.Slack()
	}
	return 0
}

func (p *port) idle() bool {
	return !p.sending && p.waiting == nil && len(p.q) == 0 && !p.mute()
}

func (p *port) trace(step string, f *Frame, n int) {
	if p.n.Cfg.Trace != nil {
		p.n.Cfg.Trace(step, f, n)
	}
	if p.n.Cfg.TraceOn != nil {
		p.n.Cfg.TraceOn(p.name, step, f, n)
	}
}

func (p *port) enqueue(t *txItem) {
	p.trace("queued", t.f, t.tries)
	// Nothing waits for the transmit switch. An acknowledgement or a call
	// sent minutes late is of no use to anyone, and a pile of them would go
	// out ahead of the first mail when the switch is turned on.
	if len(p.q) >= 300 || p.mute() {
		if t.done != nil {
			t.done(false)
		}
		p.kick() // a frame that went unanswered comes back here too, and the rest must still go
		return
	}
	i := len(p.q)
	for i > 0 && (p.q[i-1].prio > t.prio || t.quick && p.q[i-1].prio > prioAck && !p.q[i-1].quick) {
		// What was told to go at once goes ahead of all but answers. A call
		// that was waiting for the channel once kept it back for seconds.
		i--
	}
	if own := func(t *txItem) bool { return t.f.Src == p.n.Cfg.Call }; t.f.Type == TChat && t.make == nil && own(t) {
		for i > 0 && p.q[i-1].prio == t.prio && p.q[i-1].f.Type == TChat && p.q[i-1].make == nil && !own(p.q[i-1]) {
			i-- // a line of our own goes ahead of those we pass on
		}
	}
	if _, ok := p.n.beside(); ok && t.duo {
		for i > 0 && p.q[i-1].prio != prioAck && p.q[i-1].f.Type == THello {
			i-- // a line that goes again has its moment, and a call before it took that away
		}
	}
	p.q = append(p.q, nil)
	copy(p.q[i+1:], p.q[i:])
	p.q[i] = t
	if i == 0 || p.spread && t.f.Type != THello {
		// Nothing else waits for the wide turn that a call takes: see crowd.
		p.tryTm.Stop()
		p.tryTm = nil
	}
	p.kick()
}

// An acknowledgement ends with one byte saying how well the frame was
// heard, so each station knows how it is received and not only how it
// receives. Half decibels above -20 dB; 0 means not said. Older versions
// send four bytes and ignore a fifth.
func snrByte(snr float64) byte {
	return byte(max(1, min(255, math.Round((snr+20)*2)+1)))
}

func byteSNR(b byte) float64 { return float64(b-1)/2 - 20 }

// heardAs is the two bytes an answer ends with: how well the frame being
// answered was heard if it came the standard way (0 if it came wide), and how
// well the last wide frame from that station was heard (0 if none lately).
// The two are told apart because the wide layout reads lower on the same path.
func (p *port) heardAs(from Addr) []byte {
	b := []byte{0, 0}
	if !p.rxSix {
		b[0] = snrByte(p.rxSNR)
	}
	if lk := p.n.link(p, from); lk != nil && !lk.Heard6.IsZero() && p.n.L.Now().Sub(lk.Heard6) < reportAge {
		b[1] = snrByte(lk.SNR6)
	}
	return b
}

func (p *port) ack(f *Frame) {
	b := binary.BigEndian.AppendUint32(nil, f.ID)
	b = append(b, p.heardAs(f.Prev)...)
	b = p.n.ackGot(append(b, p.n.ackFlags()))
	more := p.n.saysBeside(ackBeside, f.Prev)
	if !p.n.Cfg.Plain {
		more |= ackGroups
	}
	if more != 0 {
		b[6] |= ackMore
		b = append(b, more)
	}
	b = p.ackTurn(f, b)
	a := &Frame{Type: TAck, Hops: 1, Next: f.Prev, Src: p.n.Cfg.Call, Dst: f.Src, ID: f.ID, Payload: b}
	p.enqueue(&txItem{f: a, prio: prioAck})
}

func (p *port) next() *txItem {
	if len(p.q) == 0 || p.sending || p.mute() {
		return nil
	}
	// While an answer is awaited only acknowledgements go out. A receipt sent
	// in place of one waits its turn, since it wants an answer itself.
	if p.waiting != nil && (p.q[0].prio != prioAck || p.q[0].f.Type != TAck) {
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
	again := false // a call that went unanswered
	switch {
	case t.prio == prioAck || t.rode:
		gap = 50 * time.Millisecond
	case t.f.Type == THello && t.tries > 0 && p.onlyCalls() && !p.n.trafficLately() && !p.n.Sending():
		// A call can wait. Stations that hear a cloud and not each other each
		// think that only two are about, and would go again almost at once:
		// three of them met each other so for minutes. With mail to send it
		// may be the test of a link that the mail waits for, and during mail
		// or chat it must not hang about.
		gap = p.n.jitter(50, 4000<<min(t.tries, 3))
		again = true
	case t.answer && p.lost > 0 && p.lost <= 2 && p.n.L.Now().Sub(p.lostAt) < 20*time.Second:
		gap = p.n.jitter(50, 300)
	case p.lost > 0 && p.n.L.Now().Sub(p.lostAt) < 20*time.Second && p.n.besideTo(p.besideFor(t)):
		gap = p.besideRetry(p.besideFor(t), p.lost)
	case p.lost > 0 && p.n.L.Now().Sub(p.lostAt) < 20*time.Second && t.f.Next != Everyone && !isList(t.f) && !p.n.othersNear(t.f.Next) && !(t.f.Type == THello && t.f.Next == p.n.home):
		// (Not so for a call to our cloud: others may hear it and not us.)
		// Only the two of us are about, so an unanswered frame met either
		// noise or a frame that the other station sent at the same moment.
		// Then its frame went unanswered too, at about the same time as
		// ours. So that the two do not meet again, one goes on at once and
		// the other, by the order of their callsigns, leaves it long enough
		// to be heard. Two frames of very different lengths can still meet that
		// way, so every second wait is drawn instead.
		gap = p.n.jitter(50, 300)
		if bytes.Compare(p.n.Cfg.Call[:], t.f.Next[:]) > 0 {
			if p.lost%2 == 1 {
				gap += 1800 * time.Millisecond
			} else {
				gap += p.n.jitter(0, 2400)
			}
		}
	case (t.tries == 0 || p.lost%2 == 1) && p.lost > 0 && p.n.L.Now().Sub(p.lostAt) < 20*time.Second && !isList(t.f) && p.n.othersNear(t.f.Next):
		// The last frame from here went unanswered, most likely because
		// another station sent at the same moment. That station is about to
		// go on too. As above they go by the order of their callsigns, each
		// leaving the ones before it long enough to be heard. Stations that
		// do not all hear each other may reckon that order differently, so
		// every second wait is drawn instead.
		if p.lost%2 == 1 {
			gap = p.n.jitter(50, 300) + time.Duration(p.turn())*1500*time.Millisecond
		} else {
			gap = 300*time.Millisecond + p.n.jitter(0, 1200<<min(p.lost, 3))
		}
	case t.f.Type == TChat && t.tries == 0 && p.between():
		gap = p.n.jitter(0, p.n.chatSpread()) // it still has to find a gap
	case t.duo:
		gap = p.n.jitter(20, 120)
	case (t.quick || t.timed) && t.tries == 0:
		gap = p.n.jitter(50, 250)
	default:
		// Leave room for someone else's acknowledgement, then take a random
		// turn. A frame that went unanswered most likely met another
		// station's frame, and that station is about to try again too: the
		// turns must be spread over much more than the second or so in which
		// neither can yet tell that the other has started.
		gap = 300 * time.Millisecond
		if t.tries == 0 && p.n.L.Now().Sub(p.lastAir) > 3*time.Second {
			// Nothing has been on the channel for a while, so there is no
			// acknowledgement to leave room for and no one to take turns with.
			gap = p.n.jitter(50, 300)
		} else if t.tries == 0 {
			gap += p.n.jitter(0, 1500)
		} else {
			gap += p.n.jitter(0, 2500<<min(t.tries, 3))
		}
	}
	if t.prio == prioBulk && !t.quick {
		gap += max(0, p.hold.Sub(p.n.L.Now()))
	}
	c := p.crowd(t)
	if p.spread = c > 0 || again; c > 0 {
		gap += p.n.jitter(0, crowdGap*c)
	}
	p.left = false
	if d, first := p.besideGap(t); first {
		gap = min(gap, d)
	} else if d > 0 {
		gap, p.left = max(gap, d+p.n.jitter(0, 200)), true
	}
	p.tryTm = p.n.after(gap, p.attempt)
}

// turn is this station's place in the order of callsigns among those heard on
// this radio in the last quarter of an hour, counted from 0 and 3 at most.
func (p *port) turn() int {
	k, now := 0, p.n.L.Now()
	for a, nb := range p.n.nb {
		if lk := nb.Links[p.i]; lk != nil && now.Sub(lk.Heard) < 15*time.Minute && bytes.Compare(a[:], p.n.Cfg.Call[:]) < 0 {
			k++
		}
	}
	return min(k, 3)
}

// crowdGap is how far, in ms, a call's turn is spread for each station that may
// want to call at the same moment.
const crowdGap = 4000

// crowd is how many others than the one it is for may want to call at the
// moment this call goes. One greeting is answered by everyone who heard it, and
// for about a second a station cannot tell that another has started: with six
// about, more than half of all calls met another. Nothing is slower for two,
// nor for mail that waits behind a call.
func (p *port) crowd(t *txItem) int {
	if t.f.Type != THello || !p.onlyCalls() {
		return 0
	}
	k, now := 0, p.n.L.Now()
	for _, nb := range p.n.nb {
		if lk := nb.Links[p.i]; lk != nil && now.Sub(lk.Heard) < 15*time.Minute {
			k++
		}
	}
	return min(max(k-1, 0), 6)
}

// onlyCalls says whether nothing but calls waits to go.
func (p *port) onlyCalls() bool {
	return !slices.ContainsFunc(p.q, func(o *txItem) bool { return o.f.Type != THello })
}

func (p *port) attempt() {
	p.tryTm = nil
	if p.mute() {
		p.drop() // its modem has gone since, or been switched off
		return
	}
	t := p.next()
	if t == nil {
		return
	}
	if t.prio != prioAck && isList(t.f) && t.f.Src == p.n.Cfg.Call {
		// The rest of the message may have come while its list of missing
		// pieces waited for the channel: nothing is left to ask for.
		k := rxKey{from: t.f.Dst}
		copy(k.id[:], t.f.Payload)
		if p.n.rxs[k] == nil {
			p.q = p.q[1:]
			if t.done != nil {
				t.done(true)
			}
			p.kick()
			return
		}
	}
	if p.callWaits(t) {
		p.putOffCalls()
		p.kick()
		return
	}
	if t.f.Type == THello && t.f.Next == Everyone && (p.n.mailMoving(p) || p.linesFirst()) {
		// A call that has waited in the queue must not go out into the middle
		// of an exchange of mail: the other station's next frame is about to
		// start, and neither can hear the other in its first second. Put it off.
		p.q = p.q[1:]
		if len(t.f.Payload) > 60 {
			p.n.introNext = true // it was a signed one
		}
		p.n.sendHelloIn(p.n.jitter(8000, 15000), len(t.f.Payload) > 1 && t.f.Payload[1]&capAsk != 0)
		p.kick()
		return
	}
	if t.again != nil && (t.hold != nil && t.hold() || t.hold == nil && p.n.mailMoving(p)) {
		// Nor may a position report, or a question to a bulletin board.
		p.q = p.q[1:]
		t.again()
		p.kick()
		return
	}
	if d := p.n.roomTill.Sub(p.n.L.Now()); d > 0 && t.f.Src == p.n.Cfg.Call && !t.quick && (t.f.Type == TData && p.n.burstTo(t.f.Next) || t.f.Type == TGroup && t.f.Next == Everyone) {
		p.tryTm = p.n.after(d+p.n.jitter(10, 100), p.attempt)
		return
	}
	if d := p.floorWaits(t); d > 0 {
		// Chat and the like need not wait behind it.
		if i := slices.IndexFunc(p.q, func(q *txItem) bool { return q.f.Type == TChat || q.f.Type != TData && t.f.Type == TData }); i > 0 && t.f.Type != TChat {
			o := p.q[i]
			p.q = slices.Insert(slices.Delete(p.q, i, i+1), 0, o)
			p.attempt()
			return
		}
		if p.tryTm != nil && p.q[0] != t {
			return // a question for a turn is on its way
		}
		p.tryTm.Stop()
		p.tryTm = p.n.after(d, p.attempt)
		return
	}
	if p.besideWaits(t) {
		p.tryTm = p.n.after(p.n.jitter(100, 200), p.attempt)
		return
	}
	if d := p.chatWaits(t); d > 0 {
		p.tryTm = p.n.after(d, p.attempt)
		return
	}
	if now := p.n.L.Now(); now.Before(p.quiet) {
		most := 40
		if t.f.Type == TChat && t.prio != prioAck && p.between() && !p.n.chatRushed() {
			most = max(most, p.n.chatSpread()) // others wait for the same moment
		}
		p.tryTm = p.n.after(p.quiet.Sub(now)+p.n.jitter(10, most), p.attempt)
		return
	}
	if now := p.n.L.Now(); now.Before(p.nav) && t.prio != prioAck {
		// Another station is owed an acknowledgement, or has more pieces
		// coming. Everyone who is waiting sees the end of that at the same
		// moment, so each takes a turn at a well-spread time after it.
		p.tryTm = p.n.after(p.nav.Sub(now)+p.n.jitter(100, 1500), p.attempt)
		return
	}
	if p.m.Busy() && p.ownMoment(t) {
		p.freeAt = p.n.L.Now()
		p.tryTm = p.n.after(p.n.jitter(80, 160), p.attempt)
		return
	}
	if p.m.Busy() {
		// Everyone waiting for the channel sees it come free at the same
		// moment. Looking again at well-spread times keeps them from all
		// starting together.
		c := p.crowd(t)
		p.spread = c > 0
		gap := p.n.jitter(400, 4000<<min(t.tries, 2)+crowdGap*c)
		if t.prio == prioAck || t.duo || p.floorOurs(t) || p.n.besideTo(p.theirs) || t.f.Type == TChat && p.n.L.Now().Before(p.gap) {
			gap = p.n.jitter(60, 200)
		} else if t.quick && t.tries == 0 && t.looks < 8 {
			// The channel was handed to this station, and what it hears is
			// most likely the last of the answer that did so. Waiting longer
			// would run into whoever reckons that the turn is over.
			t.looks++
			gap = p.n.jitter(60, 200)
		}
		p.tryTm = p.n.after(gap, p.attempt)
		return
	}
	if p.ownMoment(t) {
		if d := p.chatTurn(t); d > 0 {
			p.tryTm = p.n.after(min(d, 200*time.Millisecond), p.attempt)
			return
		}
		p.bundle(t)
	}
	if t.turnAt.IsZero() {
		t.turnAt = p.n.L.Now()
	}
	if p.mustWait(t.prio == prioAck, t.turnAt) {
		gap := p.n.jitter(100, 400)
		if t.prio == prioAck {
			gap = p.n.jitter(40, 100)
		}
		p.tryTm = p.n.after(gap, p.attempt)
		return
	}
	t.turnAt = time.Time{}
	if o := p.besideCarrier(t); o != nil {
		t = o // the line goes along with that
	}
	if p.rideBefore(t) {
		return // and then this one follows at once
	}
	t.rode = false
	p.q = p.q[1:]
	if t.make != nil {
		if t.f = t.make(); t.f == nil {
			p.kick()
			return
		}
	}
	p.transmit(t)
}

// isList says whether a frame is an answer listing the missing pieces of a message.
func isList(f *Frame) bool {
	return f.Type == TStatus && len(f.Payload) >= 8+1+8 && f.Payload[8] == stPartial
}

// resendFor reports whether f is a piece sent again because of the list in
// ours, which shows that the list arrived. The piece must be one that was
// missing: the sender repeats the last piece of a run when it has heard no
// answer to it, and that shows the opposite.
func (n *Node) resendFor(ours, f *Frame) bool {
	if !isList(ours) || f.Type != TData || f.Src != ours.Next || f.Prev != ours.Next || f.Next != n.Cfg.Call || len(f.Payload) < dataHeader {
		return false
	}
	if string(ours.Payload[:8]) != string(f.Payload[:8]) {
		return false
	}
	i, total := int(f.Payload[8]), int(f.Payload[9])
	var id MailID
	copy(id[:], f.Payload)
	if m := n.rxs[rxKey{f.Src, id}]; m != nil && i < total && m.cutAgain(i, total, f.Payload[dataHeader:]) {
		return true // cut again, smaller, so it all comes afresh
	}
	list := ours.Payload[9:]
	return i < total && len(list) >= listBytes(total) && list[i/8]&(1<<(i%8)) == 0
}

// resendTime is how much longer to wait for a piece sent again than for an
// acknowledgement: until its sender, if the piece is lost, has begun to send
// it once more. Repeating the list before then would run into that.
func (p *port) resendTime() time.Duration {
	size := p.n.long()
	if r, ok := p.m.(Rated); ok {
		size = r.Room(r.Steps())
	}
	return p.air(size, false) + 5*time.Second
}

// sayAgain repeats an answer that was sent in place of an acknowledgement,
// when its piece comes again: the sender has not heard it. A plain
// acknowledgement would leave the sender waiting for the answer.
func (p *port) sayAgain(f *Frame) bool {
	if p.askedAgain(f) {
		return true
	}
	t := p.waiting
	if t == nil || t.f.Type != TStatus || t.f.ID != f.ID || t.f.Next != f.Prev {
		return false
	}
	p.waitTm.Stop()
	p.waiting = nil
	p.enqueue(t)
	return true
}

func (p *port) transmit(t *txItem) {
	n := p.n
	t.f.Prev = n.Cfg.Call
	data := p.encode(t.f)
	unicast := t.f.Next != Everyone && t.f.Type != TAck
	t.wide = false
	if _, rated := p.m.(Rated); rated {
		// Only full-size pieces go faster, and the fastest way only while
		// the far station reports a signal strong enough for it.
		r := p.m.(Rated)
		t.big = unicast && len(data) > n.long()
		if p.longRange() && !t.big {
			// On HF the steps have pieces of one size and differ in speed.
			t.big = unicast && t.f.Type == TData && len(data) > r.Room(-1) && n.rung(p, t.f.Next) > 0
		}
		t.step = 0
		if t.big {
			t.step = n.rung(p, t.f.Next)
		}
		t.wide = t.big && t.step >= r.FastStep()
		if lk := n.link(p, t.f.Next); t.big && len(data) > r.Room(t.step) && lk != nil && lk.grace > 0 {
			// Cut for a step the link has just left. A message under way
			// is not thrown away for one lost piece: a couple of its pieces
			// may still go the way they were cut. If those are lost too,
			// the sender cuts it again.
			for s := t.step + 1; s <= r.Steps(); s++ {
				if len(data) <= r.Room(s) {
					lk.grace--
					t.step = s
					break
				}
			}
		}
		if t.big && len(data) > r.Room(t.step) {
			// Cut for a faster step than may be used now, and too big for
			// the steps that may: the sender must cut it again.
			if t.done != nil {
				n.after(0, func() { t.done(false) })
			}
			p.kick()
			return
		}
		// Small frames go in a quick mode too when the link is good enough:
		// a short message and its receipt then take half the time on the
		// air. First try only; a repeat goes the sturdy way.
		t.fastSmall = false
		if lk := n.link(p, t.f.Next); unicast && !t.big && !t.probe && !t.sturdy && t.tries == 0 && t.f.Type != THello && t.f.Type != TAck && lk != nil && n.L.Now().After(lk.NoQuick) {
			if step := n.rung(p, t.f.Next); step >= r.FastStep() || step >= 1 && len(data) <= r.Quick() {
				t.wide, t.fastSmall = true, true
			}
		}
	} else if unicast && len(data) > ShortFrame && n.Cfg.Wide && p.m.CanWide() {
		if nb := n.nb[t.f.Next]; nb != nil && nb.Caps&capWide != 0 {
			lk := nb.Links[p.i]
			t.wide = lk != nil && lk.SNR > 16 && n.L.Now().After(lk.NoWide)
		}
	}
	p.sending = true
	p.sawMail(t.f)
	p.floorStir(t.f, false)
	p.used(p.air(len(data), t.wide))
	n.Sent++
	n.seen[seenKey(t.f.Src, t.f.ID)] = n.L.Now()
	p.trace("sending", t.f, len(data))
	t.six = 0
	if t.big && t.wide {
		t.six = n.wide6(p, t.f.Next)
	}
	t.wide6 = t.six > 0
	if lk := n.link(p, t.f.Next); lk != nil && t.wide6 && t.f.NoAck {
		lk.sent6, lk.sent6At = t.six, n.L.Now()
	}
	send := func(done func()) { p.m.Send(data, t.wide, done) }
	if r, ok := p.m.(Rated); ok && (t.big && t.step > 0 || t.f.NoAck && t.f.Type == TData) {
		// Sturdy pieces of a run take this way too, so that they leave in
		// one transmission like the fast ones.
		send = func(done func()) { r.SendStep(data, t.step, t.f.NoAck, done) }
		if lk := n.link(p, t.f.Next); lk != nil && t.step > 0 {
			lk.sentStep, lk.sentAt = t.step, n.L.Now()
		}
	}
	if r, ok := p.m.(Rated); ok && t.f.Type == TChat && t.f.NoAck {
		step := p.chatStep(t.f, len(data))
		send = func(done func()) { r.SendStep(data, step, true, done) }
	} else if ok && t.f.Type == TChat {
		if step := p.chatStep(t.f, len(data)); step < 0 {
			send = func(done func()) { r.SendStep(data, step, false, done) }
		}
	}
	if r, ok := p.m.(Rated); ok && t.f.Type == TGroup && t.f.Next == Everyone {
		send = func(done func()) { r.SendStep(data, t.groupStep, t.f.NoAck, done) }
	}
	if t.wide6 {
		send = func(done func()) { p.m.(Wide6er).Send6(data, t.six, done) }
	}
	send(func() {
		if n.stopped {
			return
		}
		p.trace("sent", t.f, len(data))
		p.sending = false
		p.lastAir, p.refID = n.L.Now(), t.f.ID
		p.sentAt, p.over = p.lastAir, p.lastAir
		p.watchOver(p.sentAt)
		if t.f.Type == TGroup {
			p.lastGroup = p.lastAir // the others count from its end
		}
		p.runTill = time.Time{}
		if p.lastAir.Before(n.roomTill) && t.f.Type == TAck {
			// Others start after this one.
			if d := p.lastAir.Add(n.jitter(2900, 3100)); d.After(n.roomTill) {
				n.roomTill = d
			}
		}
		if t.f.NoAck {
			// The modem may have been handed the piece and not sent it yet.
			p.runTill = p.lastAir.Add(p.air(len(data), t.wide) + time.Second)
		}
		p.sentOne()
		if unicast && !t.f.NoAck {
			p.waiting = t
			d := 100*time.Millisecond + p.air(HeaderSize+4, false) + 300*time.Millisecond + p.slack()
			if t.f.Next != t.f.Dst {
				d = max(d, 300*time.Millisecond+p.air(len(data), false)+300*time.Millisecond+p.slack())
			}
			if nb := n.nb[t.f.Next]; isList(t.f) && t.f.Next == t.f.Dst && nb != nil && nb.Caps&capResend != 0 {
				d += p.resendTime()
			}
			if t.came, t.gave = false, false; t.f.Type == TBoard {
				p.watchFor(t)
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
	if t != nil && p.n.resendFor(t.f, f) {
		p.waitTm.Stop()
		p.waiting = nil
		p.lost = 0
		p.n.linkResult(p, t.f.Next, true, t.wide)
		if t.done != nil {
			t.done(true)
		}
		p.kick()
		return
	}
	if t != nil && p.otherAnswer(t, f) {
		return
	}
	if t == nil || f.Prev != t.f.Next || f.ID != t.f.ID && !answers(f, t.f) {
		p.answeredLate(f)
		return
	}
	if answers(f, t.f) {
		// The list or the bulletin that it asked for.
	} else if f.Type == TAck {
		if f.Next != p.n.Cfg.Call || f.Dst != t.f.Src {
			return
		}
	} else if f.Type == TStatus && t.f.Type == TData && f.Src == t.f.Next && f.Next == p.n.Cfg.Call {
		// The answer to the mail itself, sent in place of an acknowledgement.
	} else if f.Src != t.f.Src || f.Type != t.f.Type {
		return
	}
	p.waitTm.Stop()
	p.waiting = nil
	p.lost = 0
	p.floorRan(t.f)
	report, report6 := byte(0), byte(0)
	if f.Type == TAck && len(f.Payload) >= 5 {
		report = f.Payload[4]
		if len(f.Payload) >= 6 {
			report6 = f.Payload[5]
		}
	} else if k := len(f.Payload); f.Type == TStatus && (k == 8+1+2 || k == 8+1+8+2 || k == 8+1+64+2 || k == 8+1+32+64+2 ||
		k > 8+1+8+2 && k <= 8+1+listBytes(maxPieces)+2 && f.Payload[8] == stPartial) {
		report, report6 = f.Payload[k-2], f.Payload[k-1]
	}
	if lk := p.n.link(p, t.f.Next); lk != nil && report6 != 0 {
		lk.Their6, lk.Their6At = byteSNR(report6), p.n.L.Now()
	}
	if lk := p.n.link(p, t.f.Next); lk != nil && report != 0 {
		p.hearsSo(t.f.Next, byteSNR(report), !t.trial)
	}
	if lk := p.n.link(p, t.f.Next); lk != nil && t.big {
		lk.fastFails = 0
	}
	if lk := p.n.link(p, t.f.Next); lk != nil && t.fastSmall {
		lk.quickFails = 0
	}
	p.n.linkResult(p, t.f.Next, true, t.wide)
	if t.prio == prioBulk && t.f.Next != t.f.Dst {
		// Let this piece get two hops ahead before sending another, because
		// the station after next cannot be heard from here.
		p.hold = p.n.L.Now().Add(2*p.air(p.n.long(), false) + time.Second + 2*p.slack())
	}
	p.n.listComes = isList(f)
	if t.done != nil {
		t.done(true)
	}
	p.n.listComes = false
	p.kick()
}

// hearsSo takes a station's word on how well it hears us. counts is false for
// a test whose reading is not how the link is.
func (p *port) hearsSo(a Addr, said float64, counts bool) {
	lk, now := p.n.link(p, a), p.n.L.Now()
	if lk == nil {
		return
	}
	lk.Their, lk.said = said, now
	p.takeWord(a, said)
	if !counts {
		return
	}
	if lk.TheirAt.IsZero() || now.Sub(lk.TheirAt) > reportAge {
		lk.theirAvg = said
	} else {
		lk.theirAvg += (said - lk.theirAvg) * 0.5
	}
	lk.TheirAt = now
}

func (p *port) noAnswer(t *txItem, checks int) {
	if p.waiting != t {
		return
	}
	most := 20
	if t.f.Type == TBoard {
		most = 45 // its answer may be a long frame
	}
	if p.m.Busy() && checks < most || p.sending {
		p.waitTm = p.n.after(300*time.Millisecond, func() { p.noAnswer(t, checks+1) })
		return
	}
	if t.came && !t.gave {
		// The answer was spoilt on the way. The cloud sends it again when it
		// has waited in vain for our receipt, and a question now would meet it.
		t.gave = true
		p.waitTm = p.n.after(p.answerAgain(), func() { p.noAnswer(t, 0) })
		return
	}
	p.trace("unanswered", t.f, t.tries)
	p.waiting = nil
	defer p.rodeLost(t)
	if lk := p.n.link(p, t.f.Next); lk != nil && lk.away {
		lk.need = lk.want
	}
	p.lost, p.lostAt = p.lost+1, p.n.L.Now()
	if t.probe {
		if t.done != nil {
			t.done(false)
		}
		p.kick()
		return
	}
	if lk := p.n.link(p, t.f.Next); lk != nil {
		if lk.silent++; lk.silent >= goneQuiet && p.n.elsewhere(p, t.f.Next) {
			lk.silent = 0
			p.n.linkFailed(p, t.f.Next)
			if t.done != nil {
				t.done(false)
			}
			p.letGo(t.f.Next)
			p.kick()
			return
		}
	}
	if t.wide6 {
		// The wide layout did not get through. Back to the standard one for
		// ten minutes; this frame goes again at once, the standard way.
		if lk := p.n.link(p, t.f.Next); lk != nil {
			p.n.wide6Failed(lk, t.f.Next, t.six)
		}
		p.enqueue(t)
		return
	}
	if t.big {
		// A full-size piece went unanswered. Twice at one step, and the link
		// goes one step down for a while. The piece goes again if it
		// fits the lower step; if not, the sender cuts the message again.
		lk := p.n.link(p, t.f.Next)
		if lk != nil && lk.sentAt.Before(lk.met) {
			// Mail of theirs came while its answer was awaited: they met.
			p.enqueue(t)
			return
		}
		down := lk != nil && p.n.lostPiece(p, lk, t.f.Next, t.step)
		if t.stepTries++; t.stepTries >= 2 {
			t.stepTries = 0
			if lk != nil && !down {
				p.n.stepDown(p, lk, t.f.Next, t.step)
				down = true
			}
		}
		if down && p.n.rung(p, t.f.Next) == 0 && !p.longRange() {
			// On HF a piece of either speed is of one size, so there it goes
			// again as it is. Given up here, the whole message began anew.
			if t.done != nil {
				t.done(false)
			}
			p.kick()
			return
		}
		p.enqueue(t)
		return
	}
	if t.fastSmall {
		// Three quick frames in a row unanswered, and small frames to this
		// station go the sturdy way for ten minutes.
		t.fastSmall, t.wide = false, false
		if lk := p.n.link(p, t.f.Next); lk != nil {
			if lk.quickFails++; lk.quickFails >= 3 {
				lk.quickFails = 0
				lk.NoQuick = p.n.L.Now().Add(10 * time.Minute)
				p.n.logf("Quick small frames to %s are failing, using the sturdy mode for 10 minutes", t.f.Next)
			}
		}
	}
	p.n.linkResult(p, t.f.Next, false, t.wide)
	if t.wide && t.wideTries < 2 {
		t.wideTries++
	} else {
		t.tries++
	}
	if t.tries < max(1, min(maxTries, maxTries-t.fewer)) {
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
		lk.fails, lk.silent = 0, 0
		if lk.away {
			n.answeredBack(p, a, lk)
		}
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
	if lk.Quality < poor && !lk.away && n.elsewhere(p, a) {
		n.logf("%s loses most frames on %s, so mail goes by another radio for now", a, p.name)
		n.setAway(p, a, lk, 3)
	}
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
	n.setAway(p, a, lk, 2)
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
	if f.Type == TChat {
		p.lastChat = p.n.L.Now()
	}
	if f.Type == TData || f.Type == TStatus || f.Type == TProbe || f.Type == TGroup {
		p.lastMail = p.n.L.Now()
		if f.Type == TGroup {
			p.lastGroup = p.lastMail
		}
		if p.mailEnd = (time.Time{}); f.Type == TStatus && len(f.Payload) > 8 && f.Payload[8] != stPartial {
			p.mailEnd = p.lastMail
		}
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

// Probe sends one test frame of about size bytes to a neighbour and reports
// whether it was acknowledged and how well the neighbour says it heard it.
// said is false when the neighbour answered without a signal report, as
// versions before 0.3.4 do.
func (n *Node) Probe(to Addr, size int, done func(ok, said bool, snr float64)) {
	n.probe(-1, to, size, true, done)
}

// Measure is Probe for trying out a setting, such as a transmit level: the
// reading is reported but is not taken as how the link is.
func (n *Node) Measure(to Addr, size int, done func(ok, said bool, snr float64)) {
	n.probe(-1, to, size, false, done)
}

// MeasureOn is Measure on one radio of several, counted from 0.
func (n *Node) MeasureOn(radio int, to Addr, size int, done func(ok, said bool, snr float64)) {
	n.probe(radio, to, size, false, done)
}

func (n *Node) probe(radio int, to Addr, size int, counts bool, done func(ok, said bool, snr float64)) {
	var p *port
	if nb := n.nb[to]; nb != nil {
		for i, q := range n.ports {
			if nb.Links[i] != nil && p == nil && (radio < 0 || radio == i) {
				p = q
			}
		}
	}
	if p == nil || p.mute() || n.stopped {
		done(false, false, 0)
		return
	}
	pad := make([]byte, max(0, size-HeaderSize))
	f := &Frame{Type: TProbe, Hops: 1, Next: to, Src: n.Cfg.Call, Dst: to, ID: n.newID(), Payload: pad}
	asked := n.L.Now()
	// A test frame of the level test goes out at once: the channel is in use
	// by the test anyway, and each second counts twenty times over.
	p.enqueue(&txItem{f: f, prio: prioShort, probe: true, trial: !counts, quick: !counts, done: func(ok bool) {
		lk := n.link(p, to)
		said := ok && lk != nil && !lk.said.IsZero() && !lk.said.Before(asked)
		snr := 0.0
		if said {
			snr = lk.Their
		}
		done(ok, said, snr)
	}})
}

// LevelChanged tells the mesh that this station's transmit audio changed, so
// what neighbours said about hearing it no longer holds. The next long
// message asks again before choosing a speed.
func (n *Node) LevelChanged() { n.LevelChangedOn(-1) }

// LevelChangedOn is the same for one radio, counted from 0.
func (n *Node) LevelChangedOn(radio int) {
	for _, nb := range n.nb {
		for i, lk := range nb.Links {
			if lk != nil && (radio < 0 || radio == i) {
				lk.TheirAt, lk.wordAt, lk.gotQuick = time.Time{}, time.Time{}, time.Time{}
				lk.level = n.L.Now()
				// A step that failed at the old level may do at the new one.
				lk.bans, lk.holds, lk.loss = nil, nil, nil
			}
		}
	}
}

// table is the speed step the modem's table gives for the far station's
// report. The report wanders a decibel or so from frame to frame, and near a
// step's threshold that would move the link up and down with it, so the
// figure used only follows the report once it has moved 2 dB.
func table(r Rated, lk *Link) int {
	if d := lk.theirAvg - lk.basis; !lk.based || d >= 2 || d <= -2 {
		lk.basis, lk.based = lk.theirAvg, true
	}
	return r.Rate(lk.basis)
}

// lostPiece notes that a full-size piece at a speed step did not arrive, and
// says whether the link stepped down for it. Each step keeps a running share
// of pieces lost (a tenth of the weight on the newest piece). A link that has
// climbed above the step its modem's table gives drops back at the first
// loss: it was there on trial. At or below the table one loss may be bad
// luck, and it drops when the share lost passes 15 in 100, which two losses
// within seven pieces do.
func (n *Node) lostPiece(p *port, lk *Link, to Addr, step int) bool {
	lk.remember(n.L.Now(), true)
	lk.stumbles++
	lk.cleanRun = 0
	if n.L.Now().Sub(p.otherAt) < 30*time.Second {
		// Other stations are using the channel. A piece lost now most
		// likely met one of their frames, which says nothing about the
		// speed: sending slower would only hold the channel longer.
		return false
	}
	if lk.loss == nil {
		lk.loss = map[int]float64{}
	}
	lk.loss[step] = lk.loss[step]*0.9 + 0.1
	r, ok := p.m.(Rated)
	if !ok || step < 1 || n.rung(p, to) < step {
		return false // already below it
	}
	if step > table(r, lk) || lk.loss[step] > 0.15 {
		n.stepDown(p, lk, to, step)
		return true
	}
	return false
}

// stepDown takes the link to the step below, or the sturdy way if it was the
// lowest, and leaves the failed step alone for 20 seconds. The link climbs
// back by clean messages, so a step that failed is tried once more before
// long; each time it fails again it is left twice as long, up to five
// minutes, and each clean message at it halves that again. It gives the
// step now in use. The fastest step is left alone far longer: see topHold.
func (n *Node) stepDown(p *port, lk *Link, to Addr, step int) int {
	now := n.L.Now()
	lk.remember(now, false)
	if now.Sub(p.otherAt) < 30*time.Second {
		return n.rung(p, to)
	}
	if now.Before(lk.bans[step]) {
		return n.rung(p, to) // already left alone
	}
	first, most := 20*time.Second, 5*time.Minute
	if p.longRange() {
		first, most = hfHold, 16*hfHold
	} else if r, ok := p.m.(Rated); ok && step == r.Steps() {
		first, most = topHold, 24*time.Hour
	}
	hold := first
	if h := lk.holds[step]; h > 0 {
		hold = min(2*h, most)
	}
	if lk.holds == nil {
		lk.holds, lk.bans = map[int]time.Duration{}, map[int]time.Time{}
	}
	lk.holds[step] = hold
	lk.cleanRun = 0
	lk.grace = 2
	if r, ok := p.m.(Rated); ok {
		// Above the table's step the link gives up its climb to here. At or
		// below it the table still stands: when the failed step's time is
		// up the link goes straight back, with no climbing to do.
		lk.boost = max(0, step-1-table(r, lk))
	}
	lk.bans[step] = now.Add(hold)
	if step <= 1 {
		lk.NoFast = now.Add(hold)
		n.logf("Fast data to %s is failing, using the sturdy mode for %d seconds", to, int(hold.Seconds()))
		return 0
	}
	n.logf("Speed step %d to %s is losing pieces, one step down for %d seconds", step, to, int(hold.Seconds()))
	return step - 1
}

// speeds is what a link knows of its speed steps, kept from before a loss.
type speeds struct {
	at     time.Time // of the first loss since
	losses int
	bans   map[int]time.Time
	holds  map[int]time.Duration
	loss   map[int]float64
	boost  int
	clean  [2]int
}

const (
	metWithin = 90 * time.Second // a loss older than this is not looked at again
	metGap    = 16 * time.Second // their mail follows ours this closely if it was waiting: the end of a longer run, a turn and a full piece
	metMost   = 2                // more losses than this in a row are not one collision
)

// remember keeps what is known of the steps before a loss changes it, in case
// the loss turns out to have been a collision.
func (lk *Link) remember(now time.Time, loss bool) {
	if b := lk.before; b == nil || now.Sub(b.at) > metWithin {
		lk.before = &speeds{at: now, bans: maps.Clone(lk.bans), holds: maps.Clone(lk.holds), loss: maps.Clone(lk.loss),
			boost: lk.boost, clean: [2]int{lk.cleanRun, lk.cleanStep}}
	}
	if loss {
		lk.before.losses++
	}
}

// metTheirs is called when mail, or the link test before it, comes from a
// station. If a piece to that station was lost a moment ago and its mail
// follows on the same exchange, it had mail to send too: the two most likely
// met, which says nothing about the speed. What was known of the steps before
// is put back. Without this, two stations that began together round after
// round on the air went from step 11 to step 8 with a signal as good as ever.
func (n *Node) metTheirs(p *port, a Addr) {
	lk, now := n.link(p, a), n.L.Now()
	if lk == nil {
		return
	}
	// The run that met it may have ended with a short piece, whose loss does
	// not count against the speed, or the answer to it is still awaited. Then
	// there is nothing to put back yet, but the list to come will name its
	// full pieces.
	if t := p.waiting; t != nil && t.f.Next == a && t.f.Type == TData ||
		p.lost > 0 && p.lost <= metMost && now.Sub(p.lostAt) <= metGap {
		lk.met = now
	}
	if lk.before == nil {
		return
	}
	b := lk.before
	if now.Sub(b.at) <= metWithin && b.losses <= metMost && now.Sub(p.lastMail) <= metGap {
		was := n.rung(p, a)
		lk.bans, lk.holds, lk.loss, lk.boost = b.bans, b.holds, b.loss, b.boost
		lk.cleanRun, lk.cleanStep = b.clean[0], b.clean[1]
		lk.met = now
		if k := n.rung(p, a); k > was {
			n.logf("The lost piece met mail from %s, so back to speed step %d", a, k)
		}
	}
	lk.before = nil
}

// topHold is how long the fastest step is left alone once it has failed, twice
// as long each time up to a day. Its pieces take as long on the air as those
// of the step below and hold only a ninth more, so it saves about a second a
// piece, and one lost piece costs seven or more. On the air on 31 December
// 2026 it lost 9 pieces of 14, the step below 3 of 36. Trying it again every
// few minutes cost more than it can ever give.
const topHold = time.Hour

// hfHold is the same on HF, which has one fast step. It halves the time a
// piece takes, and the signal changes within minutes, so there it is worth
// another try far sooner.
const hfHold = 2 * time.Minute

// climbSlack is how far below the table's figure for a step, in dB, the far
// station's report may be for that step still to be tried.
const climbSlack = 6

// stepUp is called when a long message has been taken whole by a neighbour
// with no piece lost on the way: the next one is tried a step faster.
// cleanNeeded is how many long messages in a row must go through with no
// piece lost before the next is tried a step faster. One was too eager on
// the air (31 Dec 2026): a link at the edge of a step lost a piece in three
// messages of seven, and a lost piece of 6,000 bytes costs 25 seconds.
const cleanNeeded = 3

// cleanMessage is called when a long message of so many pieces has been
// taken whole by a neighbour with no piece lost on the way.
func (n *Node) cleanMessage(p *port, lk *Link, to Addr, pieces int) {
	r, ok := p.m.(Rated)
	if !ok || lk == nil {
		return
	}
	now := n.rung(p, to)
	for i := 0; i < pieces && lk.loss != nil; i++ {
		lk.loss[now] *= 0.9
	}
	if h := lk.holds[now] / 2; h >= 20*time.Second {
		lk.holds[now] = h
	} else {
		delete(lk.holds, now)
	}
	if lk.cleanStep != now {
		lk.cleanStep, lk.cleanRun = now, 0
	}
	if lk.cleanRun++; lk.cleanRun < cleanNeeded {
		return
	}
	table := table(r, lk)
	if now != max(0, min(r.Steps(), table+lk.boost)) || now >= r.Steps()-1 {
		// Held down by a step that failed lately, or as high as a link may
		// climb: the fastest step is for a signal that the table gives it to.
		return
	}
	if lk.theirAvg < r.Need(now+1)-climbSlack {
		return // the far station hears too little for the next step to be worth a try
	}
	lk.boost, lk.cleanRun = now+1-table, 0
}

// mailMoving says whether mail is on its way over a channel: a frame of it in
// the last eight seconds, a message this station is sending that has not been
// answered yet, or one it has part of. Calls wait for it to stop. Eight
// seconds alone was not enough: when a piece is lost, the gap before it is
// sent again is longer than that.
func (n *Node) mailMoving(p *port) bool {
	if p.mailStops() {
		return false // it lets people chat
	}
	return !p.lastMail.IsZero() && n.L.Now().Sub(p.lastMail) < 8*time.Second || n.mailOpen()
}

// mailOpen says whether this station is itself in the middle of a message. When
// its last one has just ended, nothing of it will follow.
func (n *Node) mailOpen() bool {
	now := n.L.Now()
	for _, pl := range n.gr.plans {
		if now.Sub(pl.moved) < 3*time.Minute {
			return true
		}
	}
	for _, x := range n.xfers {
		if !x.over && !x.began.IsZero() && now.Sub(x.began) < 3*time.Minute {
			return true
		}
	}
	for _, m := range n.rxs {
		if now.Sub(m.at) < 40*time.Second {
			return true
		}
	}
	return false
}
