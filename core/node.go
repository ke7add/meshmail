package core

import (
	"encoding/binary"
	"fmt"
	"math"
	"math/rand"
	"slices"
	"sort"
	"time"
)

type Role byte

const (
	Client   Role = 0
	Area     Role = 1
	Backbone Role = 2
)

func (r Role) String() string {
	return [...]string{"station", "area cloud", "backbone cloud"}[min(int(r), 2)]
}

const (
	helloEvery     = 10 * time.Minute
	neighborExpiry = 35 * time.Minute
	attachedExpiry = 24 * time.Hour
	seenExpiry     = 10 * time.Minute
)

const (
	capWide    = 1
	capMailbox = 2
	capAsk     = 4   // just started: please say hello back
	capShort   = 8   // takes a receipt without the key in it, when it has the key already
	capBurst   = 16  // takes the pieces of a message in a run, answering once at the end
	capWide6   = 32  // has the wide layout
	capResend  = 64  // a piece sent again stands for the acknowledgement of the list that asked for it
	capMore    = 128 // a length and that many more bytes follow the fixed part of the hello

	// What a station can do, as against what it says it is. Never part of its
	// claims. docs/PROTOCOL.md lists who uses what.
	capCan = capAsk | capWide | capShort | capBurst | capWide6 | capResend | capMore
)

type Config struct {
	Call     Addr
	Role     Role
	Lat, Lon float64 // both zero: no position
	Wide     bool    // owner allows wide data
	Mailbox  bool    // holds mail for other stations
	TxOff    bool
	HopLimit int
	MailFrom time.Time // hold all mail until then; zero for no wait
	Plain    bool      // neither squeeze mail nor say that it reads it squeezed, like a station before 0.3.29: for tests

	// Trace, when set, is told each step a frame takes: queued, sending,
	// sent, heard, unanswered. It is for timing exchanges in tests.
	Trace func(step string, f *Frame, n int)
	// TraceOn is the same with the name of the radio, for a station with several.
	TraceOn func(radio, step string, f *Frame, n int)
}

type Port struct {
	Name  string
	Modem Modem
	TxOff bool // this radio only listens, whatever the station's own switch says
	Band  Band // which comes first where several radios reach a station; see bands.go
	// Turns is set on radios that share an antenna or deafen each other.
	// Those never transmit at the same moment, and one waits while another
	// is being answered or is hearing something.
	Turns bool
}

type Neighbor struct {
	via        int // the radio last chosen for it, counted from 1; 0 for none yet
	Addr       Addr
	Role       Role
	Caps       byte
	rides      bool // it takes chat in front of an answer: see ride.go
	turns      bool // it reads what is said about turns for mail: see floor.go
	deaf       bool // and does not hear everyone around it
	Home       Addr
	HomeSeq    uint32
	Lat, Lon   float64
	Hang       time.Duration // how long its transmitter hangs on after a frame; 0 if it has not said
	proved     *claims       // what it last said of itself under its signature
	doubt      bool          // it has said something since that it has not signed
	introduced bool          // it has acknowledged a hello of ours that carried our key
	Links      map[int]*Link
}

type Link struct {
	SNR        float64
	Heard      time.Time
	Quality    float64 // share of tries that were acknowledged
	DownUntil  time.Time
	away       bool // another radio is used if the station answers there, until it answers here; see bands.go
	checks     int  // how often it has been asked since it was left
	want, need int  // how many answers in a row it takes to come back, and how many are still to come
	backTm     *Timer
	backAt     time.Time // when it last came back
	silent     int       // frames in a row unanswered, with nothing heard from it either
	NoWide     time.Time
	Their      float64   // how well the far station hears us, from its last acknowledgement
	TheirAt    time.Time // when it said so about ordinary traffic; zero if it never has
	latest     float64   // the last frame from it, where SNR is an average that lags behind
	word       float64   // how well it hears us by its last word on that, in an acknowledgement or in chat
	level      time.Time // when our own transmit audio last changed
	wordAt     time.Time
	wordSNR    float64 // how well it came in here at that time
	unsaid     int     // quick lines of chat since it last said anything of that
	unsaidAt   time.Time
	gotQuick   time.Time // when it last said that it has a line of chat that went in a quick mode
	said       time.Time // when it last said anything, test frames included
	NoFast     time.Time // big, fast frames failed: sturdy pieces only until then
	NoQuick    time.Time // small frames go the sturdy way until then
	NoWide6    time.Time // the wide layout is not used until then
	SNR6       float64   // the last wide frame heard from it, as measured here
	Heard6     time.Time
	Their6     float64 // how well it heard our last wide frames, by its own account
	Their6At   time.Time
	cap6       int                   // the highest wide step to use until cap6Until
	bans       map[int]time.Time     // speed steps not to be used, nor any above them, until then
	holds      map[int]time.Duration // how long each was last left alone, while it keeps failing
	boost      int                   // speed steps above (or below) what the modem's table gives for the far station's report
	stumbles   int                   // pieces unanswered and lists of missing pieces, ever: a message during which it does not grow went clean
	loss       map[int]float64       // each speed step's running share of full-size pieces lost
	cleanRun   int                   // long messages in a row with no piece lost, at cleanStep
	cleanStep  int
	before     *speeds // what was known of the steps before the last losses
	grace      int     // pieces cut for a step just left that may still go at it
	basis      float64 // the far station's report that the table's step was last read from
	based      bool
	sentStep   int // the speed step of the last full-size piece sent
	sentAt     time.Time
	met        time.Time // a piece lost before this met their mail, and is not counted again
	missed     int       // lists of missing pieces since the last whole message
	sent6      int       // the wide step of the last piece sent without its own acknowledgement
	sent6At    time.Time
	cap6Until  time.Time
	quickFails int
	theirAvg   float64 // the same reading, evened out, for choosing a speed
	fastFails  int
	unmet      bool // known only from a frame it sent us; its call has not been heard
	wideFails  int
	fails      int
	failed     time.Time
}

type dirRec struct {
	Home Addr
	Seq  uint32
	At   time.Time
}

type learned struct {
	via  Addr
	hops byte
	at   time.Time
}

type LogLine struct {
	At   time.Time
	Text string
}

// Node is one station. Every method must be called on the Loop.
type Node struct {
	noFloor bool // for tests: no turns for mail
	L       *Loop
	Cfg     Config
	Store   *Store
	kept    time.Time // when the neighbours were last written down
	Log     []LogLine

	// OnMail is called when a message for this station has been saved.
	OnMail func(*Item)

	// OnPosition is called, on the Loop, with each new position report whose
	// signature is good, and with this station's own.
	OnPosition func(Addr, Position)

	// OnChat is called, on the Loop, with each new line of chat from another
	// station. Having it counts as someone reading.
	OnChat func(from Addr, text string)

	rng      *rand.Rand
	ports    []*port
	nextID   uint32
	seen     map[uint64]time.Time
	nb       map[Addr]*Neighbor
	home     Addr
	lostHome Addr // the home repeater that last stopped answering
	started  time.Time
	dirAt    time.Time // last change to the directory
	pend     map[Addr]*pendDir
	met      map[Addr]time.Time
	atch     map[Addr]time.Time
	dir      map[Addr]dirRec
	routes   map[Addr]*Route
	adv      map[Addr]map[Addr]advert
	fd       map[Addr]advert
	learn    map[Addr]learned
	finds    map[Addr]*find
	wanted   map[Addr]uint32    // clouds a neighbour asked for a fresh route to, and the number it had then
	straight map[Addr]time.Time // stations HF is used for until then, because the way around it failed
	lastDir  map[Addr]time.Time
	xfers    map[MailID]*xfer
	hasKey   map[Addr]bool // stations that have taken mail of ours, and so our key
	opened   openedMail
	tell     map[Addr]bool // stations to tell in the next receipt how we read mail
	wantsKey map[Addr]bool // stations that could not read mail of ours without our key
	rxs      map[rxKey]*rxMail

	helloTimer *Timer
	helloAt    time.Time
	lastHello  time.Time
	lonely     int                // hellos sent without finding a repeater
	answered   map[Addr]time.Time // when each asking station was last greeted directly
	lastStamp  uint32
	savedStamp map[string]uint32
	distrusted map[Addr]time.Time
	asked      map[Addr]time.Time // when each station was last asked to sign what it says
	said       claims             // what our last signed call to everyone said
	saidAny    bool
	plainRun   int    // calls to everyone since the last signed one
	introNext  bool   // the next call to everyone answers a newcomer, so it is signed
	fold       *Frame // the mail piece being handled, which a receipt may acknowledge
	foldPort   *port
	folded     bool
	listOnly   bool      // a list of missing pieces is being handled that the re-sent piece may acknowledge
	roomTill   time.Time // until then no message of ours goes on: others have a moment to send
	listComes  bool      // the piece just acknowledged was answered with such a list, which is handled next
	resent     bool      // and the piece has been queued
	introSoft  bool      // the same, for a station already known that asked again
	signedAt   time.Time // when a signed call last went to everyone
	regHome    Addr      // the home repeater last told that we use it, and when
	regAt      time.Time
	regOK      time.Time // when our home cloud last acknowledged a signed call
	routeTimer *Timer
	lastRoute  time.Time
	stopped    bool

	sharing  PositionConfig
	posTimer *Timer
	posDue   time.Time // when our next report may go
	posNote  time.Time // when our own place is next noted here
	posAired posMark   // the last report sent
	posNoted posMark   // and the last place noted here
	posSent  time.Time
	posFirst bool // the first report since sharing began has not gone out
	pos      map[Addr]*heardPos

	bd board // the bulletin board, see board.go
	ct chat  // live chat, see chat.go

	brief map[Addr]bool // stations that showed that they read the brief header, see brief.go

	gr groups // messages for several stations, see group.go

	repeating bool // the next call is one of these
	repeats   int  // calls since someone new was heard, see callAgain

	out outside // messages to and from APRS, see outside.go

	Sent, Relayed int
	Unproven      int                // routing frames refused for want of a good signature
	KeyChanged    map[Addr]time.Time // stations heard signing with a different key than the one on file
	newKeys       map[Addr]*newKey   // and that key, see newkey.go
	provenAt      map[Addr]time.Time // when each station last signed with the key on file
}

func NewNode(l *Loop, cfg Config, st *Store, ports []Port, seed int64) *Node {
	if cfg.HopLimit < 1 || cfg.HopLimit > 16 {
		cfg.HopLimit = 8
	}
	// Two stations started at the same moment must not draw the same waits.
	for _, c := range cfg.Call.String() {
		seed = seed*1099511628211 ^ int64(c)
	}
	n := &Node{L: l, Cfg: cfg, Store: st, rng: rand.New(rand.NewSource(seed)),
		seen: map[uint64]time.Time{}, nb: map[Addr]*Neighbor{}, atch: map[Addr]time.Time{}, answered: map[Addr]time.Time{},
		dir: map[Addr]dirRec{}, routes: map[Addr]*Route{}, adv: map[Addr]map[Addr]advert{},
		fd: map[Addr]advert{}, learn: map[Addr]learned{}, finds: map[Addr]*find{}, straight: map[Addr]time.Time{}, wanted: map[Addr]uint32{},
		lastDir: map[Addr]time.Time{}, xfers: map[MailID]*xfer{}, hasKey: map[Addr]bool{}, wantsKey: map[Addr]bool{}, tell: map[Addr]bool{}, rxs: map[rxKey]*rxMail{}, pend: map[Addr]*pendDir{}, met: map[Addr]time.Time{}, pos: map[Addr]*heardPos{}, brief: map[Addr]bool{}}
	n.nextID = n.rng.Uint32()
	n.groupInit()
	n.savedStamp, n.distrusted, n.asked, n.KeyChanged = map[string]uint32{}, map[Addr]time.Time{}, map[Addr]time.Time{}, map[Addr]time.Time{}
	n.newKeys, n.provenAt = map[Addr]*newKey{}, map[Addr]time.Time{}
	n.lastStamp = st.State.Stamp
	n.loadCopies()
	for i, p := range ports {
		pt := &port{n: n, i: i, name: p.Name, m: p.Modem, txOff: p.TxOff, turns: p.Turns, band: p.Band}
		n.ports = append(n.ports, pt)
		p.Modem.SetReceiver(func(rx Rx) {
			if !n.stopped {
				n.receive(pt, rx)
			}
		})
	}
	return n
}

func (n *Node) Start() {
	n.started = n.L.Now()
	if !n.Cfg.Plain {
		go primed() // takes a moment on a small computer, and the first message should not wait for it
	}
	n.recall()
	n.recallPositions()
	n.recallRoutes()
	// A station that remembers its neighbours has no need to ask them all to
	// call back: those answers used to land on top of the first message sent
	// after a restart.
	n.sendHelloIn(n.jitter(500, 3000), len(n.nb) == 0)
	n.after(time.Minute, n.housekeep)
	if n.Cfg.Role == Backbone {
		n.after(15*time.Minute, n.routeTick)
	}
	n.resumeMail()
	if n.isRepeater() {
		for _, p := range n.ports {
			p.floorWatch()
		}
	}
}

// Reconnected says the channel is back after a break.
func (n *Node) Reconnected() {
	n.sendHelloIn(n.jitter(300, 1500), true)
	n.kickAll()
}

// PortUp says one radio of several is ready after the others: only it calls.
// A modem that keeps failing and starting does not call each time.
func (n *Node) PortUp(i int) {
	if i < 0 || i >= len(n.ports) {
		return
	}
	p, now := n.ports[i], n.L.Now()
	if !p.upAt.IsZero() && now.Sub(p.upAt) < time.Minute {
		return
	}
	p.upAt = now
	n.after(n.jitter(300, 1500), func() {
		f := &Frame{Type: THello, Hops: 1, Next: Everyone, Src: n.Cfg.Call, Dst: Everyone, ID: n.newID(), Payload: n.helloBytes(p, true, false)}
		p.enqueue(&txItem{f: f, prio: prioControl})
	})
	n.kickAll()
}

// Stop switches the station off. Everything not on disk is gone.
func (n *Node) Stop() {
	if !n.stopped && !n.started.IsZero() {
		n.remember()
	}
	n.stopped = true
}

func (n *Node) after(d time.Duration, f func()) *Timer {
	return n.L.After(d, func() {
		if !n.stopped {
			f()
		}
	})
}

func (n *Node) jitter(minMs, maxMs int) time.Duration {
	return time.Duration(minMs+n.rng.Intn(maxMs-minMs+1)) * time.Millisecond
}

func (n *Node) logf(format string, a ...any) {
	n.Log = append(n.Log, LogLine{n.L.Stamp(), fmt.Sprintf(format, a...)})
	if len(n.Log) > 200 {
		n.Log = append([]LogLine(nil), n.Log[len(n.Log)-150:]...)
	}
}

func (n *Node) newID() uint32 { n.nextID++; return n.nextID }

func seenKey(a Addr, id uint32) uint64 {
	h := uint64(14695981039346656037)
	for _, c := range a {
		h = (h ^ uint64(c)) * 1099511628211
	}
	for i := 0; i < 4; i++ {
		h = (h ^ uint64(byte(id>>(8*i)))) * 1099511628211
	}
	return h
}

func (n *Node) isRepeater() bool { return n.Cfg.Role != Client }

// ---- hello ----

func (n *Node) sendHelloIn(d time.Duration, ask bool) {
	at := n.L.Now().Add(d)
	if n.helloTimer != nil && n.helloAt.Before(at) && !ask {
		return
	}
	n.helloTimer.Stop()
	n.helloAt, n.repeating = at, false
	n.helloTimer = n.after(d, func() { n.hello(ask) })
}

func (n *Node) helloBytes(p *port, ask, signed bool) []byte {
	caps := byte(0)
	if n.Cfg.Mailbox {
		caps |= capMailbox
	}
	if ask {
		caps |= capAsk
	}
	if n.Cfg.Wide && p.m.CanWide() {
		caps |= capWide
	}
	caps |= capShort | capBurst | capResend
	if w, ok := p.m.(Wide6er); ok && w.Wide6() {
		caps |= capWide6
	}
	b := []byte{byte(n.Cfg.Role), caps}
	b = append(b, n.home[:]...)
	b = binary.BigEndian.AppendUint32(b, n.Store.State.HomeSeq)
	lat, lon := int32(math.MaxInt32), int32(math.MaxInt32)
	if n.Cfg.Lat != 0 || n.Cfg.Lon != 0 {
		lat, lon = int32(math.Round(n.Cfg.Lat*1e5)), int32(math.Round(n.Cfg.Lon*1e5))
	}
	b = binary.BigEndian.AppendUint32(b, uint32(lat))
	b = binary.BigEndian.AppendUint32(b, uint32(lon))
	b = binary.BigEndian.AppendUint32(b, n.dirHash())
	// Last, how long this station's transmitter hangs on after a frame, in
	// 20 ms steps; 0 is not said. Versions before 0.3.8 stop reading before it.
	hang := byte(0)
	if k, ok := p.m.(Keyed); ok {
		hang = byte(max(1, min(255, int(k.Hang()/(20*time.Millisecond)))))
	}
	b = append(b, hang)
	// A signed hello is 100 bytes longer and takes a longer frame, so calls
	// to everyone are signed only when they say something new, answer a
	// newcomer, or now and then. A hello to one station is always signed.
	if signed {
		b = n.intro(b)
	}
	return b
}

func (n *Node) claims() claims {
	caps := byte(0)
	if n.Cfg.Mailbox {
		caps = capMailbox
	}
	return claims{n.Cfg.Role, caps, n.home, n.Store.State.HomeSeq}
}

func (n *Node) hello(ask bool) {
	n.helloTimer = nil
	for _, p := range n.ports {
		// Do not call into the middle of a message: wait until the channel
		// has carried no mail for a little while.
		if n.mailMoving(p) || p.linesFirst() {
			n.sendHelloIn(n.jitter(8000, 15000), ask)
			return
		}
	}
	repeat := n.repeating
	if n.repeating = false; repeat && !n.introNext && n.trafficLately() {
		// Whoever takes part is heard without it, and it would be in the way.
		if ask { // a repeater is still to be found
			n.lonely = max(3, min(n.lonely+1, 6))
			ms := int(min(10*time.Second<<n.lonely, helloEvery) / time.Millisecond)
			n.sendHelloIn(n.jitter(ms*6/10, ms*14/10), true)
		} else {
			n.sendHelloIn(helloEvery+n.jitter(-30000, 30000), false)
		}
		return
	}
	n.lastHello = n.L.Now()
	// The first calls of a station just switched on stay short, so that
	// stations meet quickly. Its first call after it has heard someone is
	// signed, and so is any call that says something new.
	// A station already known that asks again gets a signed call too, but
	// not if one went out moments ago: it takes two and a half times as long.
	again := n.introSoft && n.lastHello.Sub(n.signedAt) >= 30*time.Second
	n.introSoft = false
	signed := n.introNext || again || !ask && !n.saidAny || n.saidAny && n.said != n.claims() || n.plainRun >= 5
	if signed {
		n.said, n.saidAny, n.plainRun, n.introNext, n.signedAt = n.claims(), true, 0, false, n.lastHello
	} else {
		n.plainRun++
	}
	for _, p := range n.ports {
		if p.mute() {
			continue
		}
		if p.longRange() && ask && !signed {
			// Asking over and over is for a quick local channel. A call here
			// takes four seconds, and may be heard a thousand miles away. A
			// signed one says something new, often to a station just met.
			if p.asks > 0 && n.lastHello.Sub(p.askedAt) < 15*time.Second<<min(p.asks-1, 4) {
				continue
			}
			p.asks++
		}
		if p.longRange() && !ask && !signed && !p.askedAt.IsZero() && n.lastHello.Sub(p.askedAt) < helloEvery-time.Minute {
			continue // repeats are for a local channel too
		}
		p.askedAt = n.lastHello
		f := &Frame{Type: THello, Hops: 1, Next: Everyone, Src: n.Cfg.Call, Dst: Everyone, ID: n.newID(), Payload: n.helloBytes(p, ask, signed)}
		p.enqueue(&txItem{f: f, prio: prioControl})
	}
	if n.home == None && n.Cfg.Role != Backbone {
		// Nobody has answered yet. Ask again soon, then less and less often.
		n.lonely = min(n.lonely+1, 6)
		if n.lonely < 3 && n.inReach() {
			// Some station is in reach, so only a repeater is still to be
			// found. That can wait: asking often would get in the way of mail.
			n.lonely = 3
		}
		base := 10 * time.Second
		if !n.inReach() {
			base = 5 * time.Second // nobody at all yet, and so no mail to get in the way of
		}
		if d := n.callAgain(); d > 0 && d < base<<n.lonely {
			n.sendHelloIn(d, true)
			n.repeating = true
			return
		}
		if d := base << n.lonely; d < helloEvery {
			// Spread widely: two stations switched on together would
			// otherwise keep calling at the same moments, when neither
			// can hear the other.
			ms := int(d / time.Millisecond)
			n.sendHelloIn(n.jitter(ms*6/10, ms*14/10), true)
			return
		}
	} else {
		n.lonely = 0
	}
	if d := n.callAgain(); d > 0 {
		n.sendHelloIn(d, false)
		n.repeating = true
		return
	}
	n.sendHelloIn(helloEvery+n.jitter(-30000, 30000), false)
}

// trafficLately says whether there was chat or mail within the last minutes.
func (n *Node) trafficLately() bool {
	now := n.L.Now()
	recent := func(t time.Time) bool { return !t.IsZero() && now.Sub(t) < 3*time.Minute }
	return slices.ContainsFunc(n.ports, func(p *port) bool { return recent(p.lastMail) || recent(p.lastChat) })
}

// callAgain says when to call again after someone new was heard, or 0 for the
// usual time. Stations that come on together (the power is back, a net opens)
// all call at the same moments. A call that met another is missed by some, and
// nobody can tell: the next one came ten minutes later, and six stations took
// twenty minutes to find each other. So it is said again after half a minute,
// then after one, two and four.
func (n *Node) callAgain() time.Duration {
	d := 30 * time.Second << n.repeats
	if n.repeats > 3 || !n.inReach() {
		return 0
	}
	n.repeats++
	ms := int(d / time.Millisecond)
	return n.jitter(ms*6/10, ms*14/10)
}

// helloTo greets one station and gets an acknowledgement for it.
// inReach reports whether any station has been heard and still answers.
func (n *Node) inReach() bool {
	now := n.L.Now()
	for _, nb := range n.nb {
		for _, lk := range nb.Links {
			if lk != nil && now.After(lk.DownUntil) {
				return true
			}
		}
	}
	return false
}

func (n *Node) helloTo(p *port, a Addr, ask bool) {
	if p.hasCall(a, ask) {
		return
	}
	f := &Frame{Type: THello, Hops: 1, Next: a, Src: n.Cfg.Call, Dst: a, ID: n.newID(), Payload: n.helloBytes(p, ask, true)}
	p.enqueue(&txItem{f: f, prio: prioControl, done: func(ok bool) { n.gotOurs(a, ok) }})
}

// gotOurs notes that a station acknowledged a signed hello of ours, and so
// has our key.
func (n *Node) gotOurs(a Addr, ok bool) {
	if nb := n.nb[a]; ok && nb != nil {
		nb.introduced = true
	}
	if ok && a == n.home {
		n.regOK = n.L.Now()
	}
}

// askIntro asks a station that said something unsigned to sign it, a little
// later and unless it has by then.
func (n *Node) askIntro(p *port, a Addr) {
	now := n.L.Now()
	if t, ok := n.asked[a]; ok && now.Sub(t) < 3*time.Minute {
		return
	}
	n.asked[a] = now
	// Its own signed call normally follows within seconds of hearing us.
	// Ask by name only if that has not come after a good while.
	n.after(n.jitter(60000, 90000), func() {
		if nb := n.nb[a]; nb != nil && nb.doubt && nb.Links[p.i] != nil && n.up(a) {
			n.helloTo(p, a, true)
		}
	})
}

// answer greets one station that asked, once: it is a courtesy, not worth
// repeating if it goes unanswered, and not more than once a minute to the
// same station however often it asks. It is left out when something else is
// already waiting to go to that station, since any frame from us tells it
// we are here.
func (n *Node) answer(p *port, a Addr, signed bool) {
	now := n.L.Now()
	if t, ok := n.answered[a]; ok && now.Sub(t) < time.Minute {
		return
	}
	for _, t := range p.q {
		if t.f.Next == a && t.f.Type != TAck {
			return
		}
	}
	if w := p.waiting; w != nil && w.f.Next == a {
		return
	}
	n.answered[a] = now
	f := &Frame{Type: THello, Hops: 1, Next: a, Src: n.Cfg.Call, Dst: a, ID: n.newID(), Payload: n.helloBytes(p, false, signed)}
	p.enqueue(&txItem{f: f, prio: prioControl, probe: true, done: func(ok bool) { n.gotOurs(a, ok && signed) }})
}

// register tells our home repeater that we use it.
func (n *Node) register() {
	now := n.L.Now()
	if n.regHome == n.home && now.Sub(n.regAt) < 30*time.Second {
		return // it has just been told
	}
	if n.ct.in && n.regHome == n.home && now.Sub(n.regOK) < 3*time.Minute {
		return // it has said that it knows, and people are chatting
	}
	if p, lk := n.bestLinkTo(n.home); lk != nil {
		n.regHome, n.regAt = n.home, now
		if home := n.home; n.ct.in && !p.longRange() && !n.Sending() {
			// Others in the chat want to do the same, and may not hear us.
			n.after(n.jitter(500, 40000), func() {
				if n.home == home && n.L.Now().Sub(n.regOK) > time.Minute {
					n.helloTo(p, home, false)
				}
			})
			return
		}
		n.helloTo(p, n.home, false)
	}
}

// stranger is called for traffic from a station whose hello we missed.
func (n *Node) stranger(p *port, a Addr) {
	now := n.L.Now()
	if t, ok := n.met[a]; ok && now.Sub(t) < time.Minute {
		return
	}
	n.met[a] = now
	n.after(n.jitter(1000, 10000), func() {
		if lk := n.link(p, a); lk == nil || lk.unmet {
			n.helloTo(p, a, true)
		}
	})
}

// meet records a station known only from a frame it sent us, until its
// call is heard.
func (n *Node) meet(p *port, a Addr, snr float64) {
	nb := n.nb[a]
	if nb == nil {
		nb = &Neighbor{Addr: a, Role: Client, Links: map[int]*Link{}}
		n.nb[a] = nb
	}
	if nb.Links[p.i] == nil {
		nb.Links[p.i] = &Link{SNR: snr, Quality: 0.5, Heard: n.L.Now(), unmet: true, away: len(n.ports) > 1}
		n.logf("%s sent us a frame on %s before we heard it call", a, p.name)
	}
}

func (n *Node) onHello(p *port, f *Frame, snr float64) {
	r := reader{b: f.Payload}
	role, caps, home, seq := Role(r.u8()), r.u8(), r.addr(), r.u32()
	lat, lon := int32(r.u32()), int32(r.u32())
	hash := r.u32()
	if r.bad || role > Backbone {
		return
	}
	hang := time.Duration(0)
	if len(r.b) > 0 {
		hang = time.Duration(r.u8()) * 20 * time.Millisecond
	}
	if caps&capMore != 0 {
		// Room for what the capability byte has no bits left for. Nothing is
		// sent here yet and what comes is skipped, but it is under the
		// signature. A station of 0.3.22 or older refuses such a hello, so
		// send one only when every station can be expected to read it.
		r.take(int(r.u8()))
		if r.bad {
			return
		}
	}
	proven, drop := n.checkIntro(f.Prev, f.Payload[:len(f.Payload)-len(r.b)], r.b)
	now := n.L.Now()
	if drop {
		// One with a new key is not believed, but when it asks us by name for
		// our signature it gets it. Else it asks every few minutes, for good.
		if k := n.newKeys[f.Prev]; k != nil && k.last.Equal(now) && caps&capAsk != 0 && f.Next == n.Cfg.Call {
			n.answer(p, f.Prev, true)
		}
		return
	}
	nb := n.nb[f.Prev]
	fresh := nb == nil
	if fresh {
		nb = &Neighbor{Addr: f.Prev, Links: map[int]*Link{}}
		n.nb[f.Prev] = nb
	}
	lk := nb.Links[p.i]
	if lk == nil {
		lk = &Link{SNR: snr, Quality: 0.9}
		nb.Links[p.i] = lk
		fresh = true
	}
	if len(n.ports) > 1 && (fresh || lk.unmet) {
		// It is heard here. Whether it hears us too is not known yet.
		lk.away = true
	}
	if lk.unmet {
		lk.unmet, fresh = false, true
		lk.Quality = max(lk.Quality, 0.9)
	}
	// What a station says of itself counts only under its signature. An
	// unsigned hello shows that the station is there, and nothing more: it
	// cannot make itself a repeater or a mailbox, or move its home.
	if said := (claims{role, caps &^ capCan, home, seq}); proven {
		nb.proved, nb.doubt = &said, false
	} else if nb.proved == nil || *nb.proved != said {
		if nb.proved != nil {
			role, home, seq, caps = nb.proved.role, nb.proved.home, nb.proved.seq, nb.proved.caps|caps&capCan
		} else {
			role, home, seq, caps = Client, None, 0, caps&capCan
		}
		nb.doubt = true
		n.askIntro(p, f.Prev)
	}
	wasDown := now.Before(lk.DownUntil) || now.Sub(lk.Heard) > neighborExpiry
	lk.Heard = now
	lk.SNR += (snr - lk.SNR) * 0.3
	lk.latest = snr
	if caps&capAsk != 0 || now.Sub(lk.failed) > 20*time.Second {
		lk.DownUntil = time.Time{}
		if lk.Quality < 0.5 {
			lk.Quality = 0.5
		}
	}
	nb.Role, nb.Home, nb.HomeSeq = role, home, seq
	nb.Caps = caps
	nb.Hang = hang
	if lat != math.MaxInt32 {
		nb.Lat, nb.Lon = float64(lat)/1e5, float64(lon)/1e5
	}
	if fresh {
		n.logf("Heard %s (%s) on %s", f.Prev, role, p.name)
		n.introNext = true // it does not have our signature yet
		n.repeats = 0
	}
	// Answer someone who has just started, so they need not wait ten minutes.
	if n.ct.in && !n.isRepeater() && f.Next == Everyone && (f.Prev == n.home || n.home == None && nb.Role != Client) && !p.longRange() {
		// Our cloud: it gets a call of its own below. One to everyone besides
		// would meet those of others in the chat who do not hear us.
		n.introSoft = n.introSoft || caps&capAsk != 0
	} else if f.Next == n.Cfg.Call {
		if caps&capAsk != 0 {
			n.answer(p, f.Prev, true) // asked by name: it wants our signature
		}
	} else if since := now.Sub(n.lastHello); caps&capAsk != 0 && since > 10*time.Second || fresh && since > time.Minute {
		n.introSoft = true
		n.sendHelloIn(n.jitter(600, 8000), false)
	} else if caps&capAsk != 0 {
		// A station is asking, and we called only moments ago. It may well
		// have missed that: two stations switched on together call at the
		// same time, and a station cannot hear while it sends. Answer it
		// alone, so it need not wait for our next call. This holds for a
		// station we already know too: it may have been restarted.
		to := f.Prev
		if len(n.nb) < 2 || p.longRange() {
			n.after(n.jitter(400, 2500), func() { n.answer(p, to, false) })
		}
		// That answer is short and unsigned, to be quick. With more about, all
		// of them would answer at once. The signed call follows when the
		// channel is free of mail.
		n.introSoft = true
		n.sendHelloIn(n.jitter(7000, 14000), false)
	}
	if n.isRepeater() {
		if home == n.Cfg.Call {
			n.attach(f.Prev, seq)
		} else if _, ok := n.atch[f.Prev]; ok {
			delete(n.atch, f.Prev)
			if n.Cfg.Role == Area {
				delete(n.dir, f.Prev)
			}
		}
	}
	if n.Cfg.Role == Backbone && role == Backbone {
		p.cloudAt = now
		asks := caps&capAsk != 0
		if p.longRange() && (fresh || wasDown || asks && now.Sub(p.fullAt) > 10*time.Minute) {
			p.fullAt = time.Time{} // it may know nothing yet, so it gets the whole table
		}
		if fresh || wasDown || asks && now.Sub(n.lastRoute) > 2*time.Minute {
			n.routesChangedSoon()
		}
		least, every := time.Duration(0), 5*time.Minute
		if q, _ := n.bestLink(nb); q != nil && q.longRange() {
			least, every = 10*time.Minute, tableEveryHF
		}
		last := now.Sub(n.lastDir[f.Prev])
		settled := now.Sub(n.dirAt) > 2*time.Minute && last > every
		if hash != n.dirHash() && ((fresh || asks) && last >= least || settled) {
			n.lastDir[f.Prev] = now
			n.queueDir(f.Prev, n.allRecords()...)
		}
	}
	if lk.away && (fresh || wasDown || lk.checks > 1) {
		lk.checks = 0
		n.checkBack(p, f.Prev, lk)
	}
	n.chooseHome()
	if caps&capAsk != 0 && f.Next == Everyone && f.Prev == n.home {
		n.register()
		n.reportAll() // it has restarted, so tell it again who is here
	}
	n.stationHeard(f.Prev)
}

// chooseHome picks the repeater this station relies on.
func (n *Node) chooseHome() {
	if n.Cfg.Role == Backbone {
		return
	}
	need := Area
	if n.Cfg.Role == Area {
		need = Backbone
	}
	score := func(a Addr) float64 {
		nb := n.nb[a]
		if nb == nil || nb.Role < need {
			return -1
		}
		_, lk := n.bestLink(nb)
		if lk == nil {
			return -1
		}
		return lk.SNR * lk.Quality
	}
	// The order of bands comes first here too; see bands.go.
	place := func(a Addr) int {
		if nb := n.nb[a]; nb != nil {
			if p, lk := n.bestLink(nb); lk != nil {
				return n.place(p, lk)
			}
		}
		return 0
	}
	best, bs := None, 0.0
	for _, nb := range n.sortedNeighbors() {
		if s := score(nb.Addr); s > 0 && (best == None || place(nb.Addr) < place(best) || place(nb.Addr) == place(best) && s > bs) {
			best, bs = nb.Addr, s
		}
	}
	if cur := score(n.home); cur > 0 && place(best) >= place(n.home) && bs < cur+8 {
		return // stay put unless another is clearly better
	}
	if best == n.home {
		return
	}
	n.home = best
	n.Store.State.HomeSeq = max(n.Store.State.HomeSeq+1, uint32(n.L.Now().Unix()))
	n.Store.SaveState()
	if best == None {
		n.logf("No cloud (repeater) in reach")
		n.sendHelloIn(max(0, n.lastHello.Add(time.Minute).Sub(n.L.Now()))+n.jitter(5000, 20000), false)
		return
	}
	n.logf("Now using %s as home cloud", best)
	n.register()
	n.reportAll()
	n.kickAll()
}

func (n *Node) sortedNeighbors() []*Neighbor {
	out := make([]*Neighbor, 0, len(n.nb))
	for _, nb := range n.nb {
		out = append(out, nb)
	}
	sort.Slice(out, func(i, j int) bool { return string(out[i].Addr[:]) < string(out[j].Addr[:]) })
	return out
}

// live says whether a radio can send now, as far as this station knows.
func (p *port) live() bool {
	u, ok := p.m.(Upper)
	return !p.txOff && (!ok || u.Up())
}

// viaSlack is how much sooner a second radio must have a frame across before
// frames to a neighbour move over to it. Without it a message would hop
// between two radios that do equally well.
const viaSlack = 0.85

// cost is the time a full-size piece of mail takes on a link, for each byte
// that arrives: shorter on a faster radio, longer where frames are lost.
func (n *Node) cost(p *port, a Addr, lk *Link) float64 {
	if len(n.ports) == 1 {
		return 1 / max(lk.Quality, 0.01)
	}
	size, air := n.pieceTo(p, a)
	return air.Seconds() / float64(max(size, 1)) / max(lk.Quality, 0.01)
}

// place ranks a link by the order of bands, those that answer first.
func (n *Node) place(p *port, lk *Link) int {
	if len(n.ports) == 1 {
		return 0
	}
	at := int(p.group())
	if lk.away {
		at += 10
	}
	return at
}

// bestLink returns the usable link that comes first in the order of bands,
// and within one band the one with the least expected airtime, or nil.
// A radio that only listens, or whose modem is down, is passed over, unless
// that is so of all of them: then mail waits for it as for a single radio.
func (n *Node) bestLink(nb *Neighbor) (*port, *Link) {
	var bp *port
	var bl *Link
	var best float64
	var at int
	anyLive := false
	for _, p := range n.ports {
		anyLive = anyLive || p.live()
	}
	for i, p := range n.ports {
		lk := nb.Links[i]
		if !n.usable(lk) || anyLive && !p.live() {
			continue
		}
		c := n.cost(p, nb.Addr, lk)
		if nb.via == i+1 {
			c *= viaSlack
		}
		if w := n.place(p, lk); bl == nil || w < at || w == at && c < best {
			bp, bl, best, at = p, lk, c, w
		}
	}
	if bp != nil {
		nb.via = bp.i + 1
	}
	return bp, bl
}

func (n *Node) up(a Addr) bool {
	nb := n.nb[a]
	if nb == nil {
		return false
	}
	_, lk := n.bestLink(nb)
	return lk != nil
}

func (n *Node) housekeep() {
	now := n.L.Now()
	n.after(time.Minute, n.housekeep)
	if now.Sub(n.kept) >= 5*time.Minute {
		n.kept = now
		n.remember() // in case the station is closed without being stopped
	}
	for k, t := range n.seen {
		if now.Sub(t) > seenExpiry {
			delete(n.seen, k)
		}
	}
	for a, nb := range n.nb {
		gone := true
		for _, lk := range nb.Links {
			if now.Sub(lk.Heard) < neighborExpiry {
				gone = false
			}
		}
		if gone {
			delete(n.nb, a)
			n.logf("%s has gone quiet", a)
			for _, m := range n.adv {
				delete(m, a)
			}
			n.linkLost(a)
		}
	}
	for a, t := range n.atch {
		if now.Sub(t) > attachedExpiry {
			delete(n.atch, a)
		}
	}
	for a, l := range n.learn {
		if now.Sub(l.at) > time.Hour {
			delete(n.learn, a)
		}
	}
	for a, r := range n.dir {
		if now.Sub(r.At) > 30*24*time.Hour {
			delete(n.dir, a)
		}
	}
	for k, r := range n.rxs {
		if now.Sub(r.at) > 30*time.Minute {
			delete(n.rxs, k)
		}
	}
	for _, p := range n.ports {
		p.trimUse()
	}
	for d := range n.adv {
		n.pick(d) // links that were down may be worth another try
	}
	n.chooseHome()
	n.expireMail()
	n.expireGroups()
	n.expirePositions()
	n.expireBoard()
	n.expireChat()
}

// ---- receiving and forwarding ----

func (n *Node) receive(p *port, rx Rx) {
	f, err := Decode(rx.Data)
	if err != nil || f.Prev == n.Cfg.Call || f.brief && n.ct.net.off {
		return
	}
	now := n.L.Now()
	p.rxSNR, p.rxSix = rx.SNR, rx.Six
	p.lastAir = now
	p.trace("heard", f, len(rx.Data))
	if k, ok := p.m.(Keyed); ok {
		// The sender is still letting go of its transmitter. Nothing sent
		// before it has would be heard by it.
		hang := unknownHang
		if nb := n.nb[f.Prev]; nb != nil && nb.Hang > 0 {
			hang = nb.Hang
		}
		if q := now.Add(hang + letGo - k.Lag()); q.After(p.quiet) {
			p.quiet = q
		}
	}
	p.used(p.air(len(rx.Data), rx.Wide))
	if f.Prev == f.Src && f.Next == n.Cfg.Call && (f.Type == TData || f.Type == TProbe) {
		n.metTheirs(p, f.Src)
	}
	p.sawMail(f)
	if nb := n.nb[f.Prev]; nb != nil {
		if lk := nb.Links[p.i]; lk != nil {
			lk.Heard, lk.silent = now, 0
			if f.Type == TStatus && f.Next == n.Cfg.Call {
				n.answersElsewhere(p, nb)
			}
			if rx.Six {
				// A wide frame reads several dB lower than a standard one on the
				// same path. Kept apart, so it does not pull the speed steps down.
				lk.SNR6, lk.Heard6 = rx.SNR, now
			} else {
				lk.SNR += (rx.SNR - lk.SNR) * 0.3
				lk.latest = rx.SNR
			}
		}
	}
	if f.Type != THello && n.link(p, f.Prev) == nil && !(n.Cfg.Role == Client && f.Type == TAck) {
		if f.Next == n.Cfg.Call && f.Type != TAck {
			// It sent this straight to us, so it hears us and we hear it:
			// that is a link, and an answer can go straight back without
			// waiting to hear its call. What kind of station it is comes
			// with the call, which stranger still asks for.
			n.meet(p, f.Prev, rx.SNR)
		}
		n.stranger(p, f.Prev)
	}
	p.freeAt, p.refID = now, f.ID
	word, said := p.readTurn(f)
	p.noteRides(f)
	n.readGot(f)
	p.groupTalk(f)
	defer n.unsaid(f) // once the gap that it begins is known
	p.overheard(f)
	p.floorStir(f, true)
	p.notePair(f)
	if f.Next != Everyone && f.Next != n.Cfg.Call {
		// Between two other stations. What comes next on the channel is
		// theirs, and this station cannot tell that a frame has begun until
		// most of a second into it: so it reckons the time instead.
		if f.Type != TAck && f.Type != THello {
			p.otherAt = now
		}
		switch {
		case f.NoAck:
			// One of a run of pieces: the next follows at once.
			p.setNav(now.Add(1500 * time.Millisecond))
			p.navFrom, p.navTo = f.Prev, f.Next
		case f.Type != TAck:
			// The station it is for now acknowledges it.
			p.setNav(now.Add(unknownHang + p.air(HeaderSize+20, false) + 400*time.Millisecond))
			if f.Type == TData {
				p.navFrom, p.navTo = f.Prev, f.Next
			}
		case f.Prev == p.navTo && f.Next == p.navFrom:
			// The acknowledgement of a run of pieces ends that station's
			// turn. Whoever is waiting takes a turn now, at a well-spread
			// time; the station that had the channel leaves room for that
			// (see maxRun).
			p.openGap()
			if t := p.next(); t != nil && p.tryTm != nil && t.prio != prioAck && p.waiting == nil {
				p.tryTm.Stop()
				most := 1500
				if t.f.Type == TChat {
					p.nav = now // that was for the answer just heard
					if most = 100 + n.chatSpread(); n.chatRushed() {
						most = 110 // each has its own moment
					}
				}
				p.tryTm = n.after(n.jitter(100, most), p.attempt)
			}
		case f.Prev == p.navFrom && f.Next == p.navTo:
			// The sender has acknowledged a list of missing pieces instead of
			// following it with one: it too leaves a moment now.
			p.openGap()
		}
	}
	if said {
		p.turnHeard(f.Prev, word)
	}
	if f.Type == TAck || f.Type == TTurn {
		return
	}
	if f.Next != Everyone && f.Next != n.Cfg.Call {
		return
	}
	if f.Type == TChat {
		n.chatEcho(f)
		n.netHeard(p, f)
	}
	k := seenKey(f.Src, f.ID)
	_, dup := n.seen[k]
	n.seen[k] = now
	if f.NoAck && f.Type != TStatus && (f.Type != TGroup || f.Next == Everyone) {
		// One of a run of pieces to this station: the next follows at once,
		// so nothing of ours goes out for a moment.
		if hold := now.Add(1500 * time.Millisecond); hold.After(p.quiet) {
			p.quiet = hold
		}
	}
	if f.Next == n.Cfg.Call && f.NoAck {
		// One of a run of pieces. Nothing is sent back until the last one.
		if !dup && f.Dst == n.Cfg.Call && (f.Type == TData || f.Type == TStatus || f.Type == TGroup) {
			n.handle(p, f, rx.SNR)
		}
		return
	}
	if f.Next == n.Cfg.Call {
		if dup && !n.saidFinal(f) {
			if p.sayAgain(f) {
				return
			}
			p.ack(f) // our earlier acknowledgement was lost
			return
		}
		if f.Dst != n.Cfg.Call {
			n.forward(p, f)
			return
		}
		if f.Type == TData && f.Src == f.Prev {
			// The piece that completes a message is answered with the
			// receipt itself, which tells the sender all an
			// acknowledgement would and saves a transmission each way.
			n.fold, n.foldPort, n.folded = f, p, false
			n.handle(p, f, rx.SNR)
			n.fold = nil
			if !n.folded {
				p.ack(f)
			}
			return
		}
		if n.boardQuestion(p, f, rx.SNR) {
			return
		}
		if nb := n.nb[f.Prev]; f.Type == TStatus && f.Src == f.Prev && nb != nil && nb.Caps&capResend != 0 {
			// If this is a list of missing pieces, the first of them goes at
			// once and tells the far station that its list arrived.
			n.listOnly, n.resent = true, false
			n.handle(p, f, rx.SNR)
			n.listOnly = false
			if !n.resent {
				p.ack(f)
			}
			return
		}
		p.ack(f)
	} else if dup {
		return
	}
	n.handle(p, f, rx.SNR)
}

func (n *Node) handle(p *port, f *Frame, snr float64) {
	if f.Type == TPos {
		n.onPosition(f) // checks the signature itself, on a copy
		return
	}
	if f.Type == TChat {
		n.onChat(p, f) // so does this, since a line from a stranger is shown too
		n.duoHeard(f)
		return
	}
	if !n.proven(f) {
		return
	}
	switch f.Type {
	case THello:
		n.onHello(p, f, snr)
	case TRoute:
		n.onRoutes(p, f)
	case TSeqReq:
		n.onSeqReq(p, f)
	case TDir:
		n.onDirectory(f)
	case TFind:
		n.onFind(f)
	case TFound:
		n.onFound(f)
	case TData:
		n.onData(f)
	case TStatus:
		n.onStatus(f)
	case TUnreach:
		n.onUnreach(f)
	case TBoard:
		n.onBoard(f)
	case TGroup:
		n.onGroup(p, f)
	}
}

func (n *Node) forward(p *port, f *Frame) {
	if !n.isRepeater() {
		p.ack(f)
		return
	}
	if f.Type == TFound {
		// Passed on as it is, but not believed without its signature.
		c := *f
		if n.unseal(&c) != "" {
			p.ack(f)
			return
		}
		n.learnFrom(&c)
	}
	if f.Type == TData {
		n.learnFrom(f) // the answer can go back this way before directories catch up
	}
	g := *f
	g.Hops--
	if f.Hops <= 1 {
		p.ack(f)
		n.logf("Dropped %s from %s for %s: hop limit reached", f.Type, f.Src, f.Dst)
		n.unreach(f, whyHops)
		return
	}
	nh, out, ok := n.nextHop(f.Dst, f.Prev)
	if !ok {
		p.ack(f)
		n.unreach(f, n.whyNot(f.Dst))
		return
	}
	if f.Type == TData && out.longRange() && outsidePiece(f.Payload) {
		p.ack(f)
		n.unreach(f, whyNoRoute) // so that a mailbox keeps it until there is another way
		return
	}
	if f.Type == TBoard && n.privateMoving() {
		p.ack(f)
		n.Relayed++
		n.holdRelay(&g, n.L.Now().Add(jobLife))
		return
	}
	// The previous station will hear us pass this on, which saves an
	// acknowledgement, unless we are about to send on another band or are busy.
	quick := out == p && p.idle()
	if !quick {
		p.ack(f)
	}
	n.Relayed++
	n.relayVia(&g, nh, out, quick, func(ok bool) {
		if !ok {
			n.reroute(f, &g, nh, out)
		}
	})
}

// reroute tries once more after a link failed, if there is another way.
func (n *Node) reroute(orig, g *Frame, failed Addr, was *port) {
	nh, out, ok := n.nextHop(g.Dst, orig.Prev)
	if !ok || nh == failed && out == was || g.Type == TData && out.longRange() && outsidePiece(g.Payload) {
		n.unreach(orig, n.whyNot(g.Dst))
		return
	}
	n.sendVia(g, nh, out, false, func(ok bool) {
		if !ok {
			n.unreach(orig, n.whyNot(g.Dst))
		}
	})
}

// relayVia passes on a frame for others. Four tries, not six: the sender is
// waiting to hear whether it got through, and will send it again itself
// long before six tries are over.
func (n *Node) relayVia(f *Frame, nh Addr, out *port, quick bool, done func(bool)) {
	g := *f
	g.Next = nh
	out.enqueue(&txItem{f: &g, prio: prioFor(&g), quick: quick, done: done, fewer: 0})
}

func (n *Node) sendVia(f *Frame, nh Addr, out *port, quick bool, done func(bool)) {
	g := *f
	g.Next = nh
	out.enqueue(&txItem{f: &g, prio: prioFor(&g), quick: quick, done: done})
}

// route sends a frame of our own. It reports whether a way existed; done says
// whether the first hop took it.
func (n *Node) route(t Type, dst Addr, payload []byte, done func(bool)) bool {
	return n.routeRun(t, dst, payload, false, false, done)
}

// burstTo reports whether pieces of mail can go to dst in a run: it is in
// reach directly and has said it takes them that way.
func (n *Node) burstTo(dst Addr) bool {
	nh, _, ok := n.nextHop(dst, None)
	nb := n.nb[dst]
	return ok && nh == dst && nb != nil && nb.Caps&capBurst != 0
}

// routeRun is route for the pieces of a run. A piece with more to follow
// (noAck) is not acknowledged; one that follows another (follows) goes out
// at once, since the channel is ours.
func (n *Node) routeRun(t Type, dst Addr, payload []byte, noAck, follows bool, done func(bool)) bool {
	nh, out, ok := n.nextHop(dst, None)
	if !ok {
		return false
	}
	f := &Frame{Type: t, Hops: byte(n.Cfg.HopLimit), Src: n.Cfg.Call, Dst: dst, ID: n.newID(), Payload: payload}
	if noAck || follows {
		if nh != dst {
			noAck, follows = false, false
		}
		g := *f
		g.Next, g.NoAck = nh, noAck
		out.enqueue(&txItem{f: &g, prio: prioFor(&g), quick: follows, done: done})
		return true
	}
	n.seal(f)
	n.sendVia(f, nh, out, false, func(ok bool) {
		if ok {
			done(true)
			return
		}
		nh2, out2, ok2 := n.nextHop(dst, None)
		if !ok2 || nh2 == nh && out2 == out {
			done(false)
			return
		}
		n.sendVia(f, nh2, out2, false, done)
	})
	return true
}

const (
	whyUnknown = 1 // nobody here knows that callsign
	whyAsleep  = 2 // known, but not answering
	whyHops    = 3
	whyNoRoute = 4 // known, but no way to its repeater
	whySilent  = 5 // sent, but no answer came back
	whyDamaged = 6 // it arrived, but did not make up the message
)

func (n *Node) whyNot(dst Addr) byte {
	if _, ok := n.atch[dst]; ok {
		return whyAsleep
	}
	if _, ok := n.dir[dst]; ok {
		return whyNoRoute
	}
	if n.nb[dst] != nil {
		return whyAsleep
	}
	if n.Cfg.Role == Area && n.home == None {
		return whyNoRoute // cut off from the backbone, so we cannot tell
	}
	return whyUnknown
}

func (n *Node) homeOf(dst Addr) Addr {
	if _, ok := n.atch[dst]; ok {
		return n.Cfg.Call
	}
	return n.dir[dst].Home
}

func (n *Node) unreach(f *Frame, why byte) {
	if f.Type == TUnreach || f.Type == TFound || f.Src == n.Cfg.Call {
		return
	}
	b := append([]byte{why}, f.Dst[:]...)
	h := n.homeOf(f.Dst)
	b = append(b, h[:]...)
	n.route(TUnreach, f.Src, b, func(bool) {})
}
