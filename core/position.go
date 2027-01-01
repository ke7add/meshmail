package core

import (
	"encoding/binary"
	"errors"
	"math"
	"sort"
	"time"
)

// Position reports say where a station is. They are signed like routing
// traffic, passed on by repeaters for a hop or two, and never acknowledged:
// a lost one is made good by the next. Sharing is off until the operator turns
// it on, and a report goes on the air only while transmit is on.
//
// Versions before this one leave the frames alone: they neither show them
// nor pass them on.

const (
	PosHops     = 2 // the usual hop limit: our own transmission and one relay
	MaxPosHops  = 4 // a repeater passes nothing on further than this, whatever a frame says
	PosEvery    = 30 * time.Minute
	MinPosEvery = 10 * time.Minute
	MaxComment  = 43 // the most an APRS position report may carry

	posGap    = 2 * time.Minute // never two reports of our own closer than this
	posRelay  = time.Minute     // nor two passed on for the same station
	posExpiry = 6 * time.Hour
	posMost   = 500 // stations remembered

	// How long a report may wait for mail to stop moving. One being passed on
	// waits less: if it is held long after its sender has signed something
	// newer, the next station takes it for an old one played back.
	posWait      = 3 * time.Minute
	posRelayWait = 50 * time.Second
)

// Position is where a station says it is.
type Position struct {
	Lat, Lon float64   // degrees, north and east positive
	Symbol   string    // the two characters APRS uses for a map symbol
	Comment  string    // short, plain ASCII
	Fix      time.Time // when it was there, by its own clock
	Private  bool      // for the mesh only: gateways must not pass it to the internet

	// What a GPS receiver adds. A place typed in has neither.
	Motion bool    // Speed and Course are known
	Speed  float64 // metres a second
	Course float64 // degrees from true north
	High   bool    // Alt is known
	Alt    float64 // metres above sea level

	limit byte // the hop limit it set out with, which tells how many hops it took
}

// Check says what is wrong with a position. Whatever comes off the air goes
// through it too, so a comment can never hold a line break.
func (p Position) Check() error {
	switch {
	case math.IsNaN(p.Lat) || math.IsNaN(p.Lon) || math.Abs(p.Lat) > 90 || math.Abs(p.Lon) > 180:
		return errors.New("latitude goes from -90 to 90 and longitude from -180 to 180")
	case p.Lat == 0 && p.Lon == 0:
		return errors.New("enter a latitude and a longitude")
	case len(p.Symbol) != 2 || !symbolTable(p.Symbol[0]) || p.Symbol[1] < '!' || p.Symbol[1] > '~':
		return errors.New("that is not an APRS map symbol")
	case len(p.Comment) > MaxComment:
		return errors.New("the comment may have 43 characters at most")
	}
	for i := 0; i < len(p.Comment); i++ {
		if c := p.Comment[i]; c < ' ' || c > '~' || c == '|' || c == '~' {
			return errors.New("the comment may have only plain letters, numbers and punctuation, without | or ~")
		}
	}
	return nil
}

func symbolTable(c byte) bool {
	return c == '/' || c == '\\' || c >= '0' && c <= '9' || c >= 'A' && c <= 'Z'
}

// PositionSource is the slot a GPS receiver plugs into. It is asked when a
// report is due, on the Loop, so it must answer at once with the last fix it
// has; ok is false when it has none worth sending.
type PositionSource interface {
	Position(now time.Time) (p Position, ok bool)
}

// Fixed is a position typed in by hand. It is always current.
type Fixed Position

func (f Fixed) Position(now time.Time) (Position, bool) {
	p := Position(f)
	p.Fix = now
	return p, true
}

// PositionConfig is how a station shares its position.
type PositionConfig struct {
	Source PositionSource // nil: not shared, which is how every station starts
	Every  time.Duration
	Hops   int
	Follow bool // report more often while on the move
}

// posMark is when and where the last report was made.
type posMark struct {
	at time.Time
	p  Position
}

const (
	posMoving = 1.4             // metres a second, about 3 mph: slower counts as standing
	posFast   = 27.0            // about 60 mph, at which reports are as often as they get
	posRoad   = 3 * time.Minute // which is this often
	posStray  = 100             // metres from the last report that a station must have come to rest to say so
)

// early tells whether a station on the move should report before its time.
// The rules are those APRS trackers use ("SmartBeaconing"), only slower,
// because mail shares this channel: more often the faster it goes, at once
// when it turns a corner, and once more when it has stopped somewhere new.
func (m posMark) early(p Position, now time.Time) bool {
	ago := now.Sub(m.at)
	switch {
	case m.at.IsZero() || ago < posGap || !p.Motion:
		return false
	case p.Speed < posMoving:
		return metres(m.p, p) > posStray
	case ago >= time.Duration(float64(posRoad)*max(1, posFast/p.Speed)):
		return true
	}
	// The slower, the sharper the turn has to be: a slow course wanders.
	turn := math.Abs(math.Remainder(p.Course-m.p.Course, 360))
	return m.p.Motion && m.p.Speed >= posMoving && turn > 30+110/p.Speed
}

func metres(a, b Position) float64 {
	const r = math.Pi / 180
	dx := math.Remainder(b.Lon-a.Lon, 360) * math.Cos((a.Lat+b.Lat)/2*r)
	return math.Hypot(dx, b.Lat-a.Lat) * r * 6371000
}

type heardPos struct {
	pos    Position
	id     uint32
	hops   int // transmissions it took to get here; 0 for our own
	via    Addr
	at     time.Time // when it was last heard, on the loop's clock
	passed time.Time // when one was last passed on
}

// The payload: a format number, flags, latitude and longitude in 1/100,000
// degree, the time of the fix, the symbol, the hop limit it set out with, and
// the comment after its length. Then, if the flags say so, speed in 1/10
// metre a second and course in degrees, and height in metres, two bytes each.
// Anything further is for later versions and is ignored.
const (
	posFormat  = 1
	posPrivate = 1
	posMotion  = 2
	posHigh    = 4
	posFixed   = 1 + 1 + 4 + 4 + 4 + 2 + 1 + 1
)

func (p Position) encode() []byte {
	flags := byte(0)
	if p.Private {
		flags = posPrivate
	}
	if p.Motion {
		flags |= posMotion
	}
	if p.High {
		flags |= posHigh
	}
	b := []byte{posFormat, flags}
	b = binary.BigEndian.AppendUint32(b, uint32(int32(math.Round(p.Lat*1e5))))
	b = binary.BigEndian.AppendUint32(b, uint32(int32(math.Round(p.Lon*1e5))))
	b = binary.BigEndian.AppendUint32(b, uint32(p.Fix.Unix()))
	b = append(b, p.Symbol...)
	b = append(b, p.limit, byte(len(p.Comment)))
	b = append(b, p.Comment...)
	if p.Motion {
		b = binary.BigEndian.AppendUint16(b, uint16(max(0, min(math.Round(p.Speed*10), 65535))))
		b = binary.BigEndian.AppendUint16(b, uint16(int(math.Round(p.Course))%360))
	}
	if p.High {
		b = binary.BigEndian.AppendUint16(b, uint16(int16(max(-32768, min(math.Round(p.Alt), 32767)))))
	}
	return b
}

func decodePosition(b []byte) (Position, error) {
	if len(b) < posFixed || b[0] != posFormat || len(b) < posFixed+int(b[posFixed-1]) {
		return Position{}, errors.New("not a position report")
	}
	p := Position{
		Private: b[1]&posPrivate != 0,
		Lat:     float64(int32(binary.BigEndian.Uint32(b[2:]))) / 1e5,
		Lon:     float64(int32(binary.BigEndian.Uint32(b[6:]))) / 1e5,
		Fix:     time.Unix(int64(binary.BigEndian.Uint32(b[10:])), 0),
		Symbol:  string(b[14:16]),
		limit:   b[16],
		Comment: string(b[posFixed : posFixed+int(b[posFixed-1])]),
	}
	rest := b[posFixed+len(p.Comment):]
	if p.Motion = b[1]&posMotion != 0; p.Motion {
		if len(rest) < 4 {
			return Position{}, errors.New("not a position report")
		}
		p.Speed = float64(binary.BigEndian.Uint16(rest)) / 10
		p.Course = float64(binary.BigEndian.Uint16(rest[2:]) % 360)
		rest = rest[4:]
	}
	if p.High = b[1]&posHigh != 0; p.High {
		if len(rest) < 2 {
			return Position{}, errors.New("not a position report")
		}
		p.Alt = float64(int16(binary.BigEndian.Uint16(rest)))
	}
	return p, p.Check()
}

// SharePosition starts, changes or stops the station's own reports.
func (n *Node) SharePosition(c PositionConfig) {
	c.Every = max(c.Every, MinPosEvery)
	c.Hops = max(1, min(c.Hops, MaxPosHops))
	n.sharing, n.posDue, n.posNote, n.posFirst = c, time.Time{}, time.Time{}, true
	n.posAired, n.posNoted = posMark{}, posMark{}
	n.posTimer.Stop()
	n.posTimer = nil
	if c.Source == nil {
		delete(n.pos, n.Cfg.Call)
		return
	}
	n.posTimer = n.after(n.jitter(2000, 10000), n.posTick)
}

// posTick looks once a minute whether a report is due. A station with
// transmit off keeps looking, so its first goes out soon after the switch. One
// that may be on the move looks every ten seconds.
func (n *Node) posTick() {
	wait := n.jitter(50000, 70000)
	if n.sharing.Follow {
		wait = n.jitter(8000, 12000)
	}
	n.posTimer = n.after(wait, n.posTick)
	now := n.L.Now()
	var p Position
	var ok, airSoon, noteSoon bool
	if n.sharing.Follow {
		if p, ok = n.sharing.Source.Position(n.L.Stamp()); !ok {
			return
		}
		airSoon, noteSoon = n.posAired.early(p, now), n.posNoted.early(p, now)
	}
	air := (airSoon || !now.Before(n.posDue)) && !n.txOff() && !n.started.IsZero() && (n.posSent.IsZero() || now.Sub(n.posSent) >= posGap)
	note := noteSoon || !now.Before(n.posNote)
	if !air && !note {
		return
	}
	if !ok {
		p, ok = n.sharing.Source.Position(n.L.Stamp())
	}
	if !ok || p.Check() != nil {
		return
	}
	if note {
		// Our own place is known here, and to a gateway here, without the radio.
		n.posNote, n.posNoted = now.Add(n.sharing.Every), posMark{now, p}
		n.notePosition(n.Cfg.Call, p, 0, 0, None)
	}
	if air {
		p.limit = byte(n.sharing.Hops)
		n.posDue, n.posSent, n.posAired = now.Add(n.sharing.Every), now, posMark{now, p}
		if n.posFirst {
			// Nobody answers a report, so one that met another frame is
			// lost unseen. The first goes twice, so that the others need not
			// wait half an hour to learn where this station is.
			n.posFirst = false
			n.posDue = now.Add(n.jitter(150000, 270000))
		}
		n.floodPosition(&Frame{Type: TPos, Hops: byte(n.sharing.Hops), Next: Everyone, Src: n.Cfg.Call, Dst: Everyone, ID: n.newID(), Payload: p.encode()})
	}
}

// floodPosition sends a report on every radio. Like a call, it waits while
// mail is moving on that radio's channel, and it goes behind everything else.
func (n *Node) floodPosition(f *Frame) {
	wait := posWait
	if f.Src != n.Cfg.Call {
		wait = posRelayWait
	}
	until := n.L.Now().Add(wait)
	for _, p := range n.ports {
		if p.mute() || p.longRange() {
			continue // it only listens, or is for mail; the others carry the report
		}
		p.sendPosition(f, until)
	}
}

// sendPosition queues a report once no mail is moving. attempt hands one back
// here if mail has begun since it was queued. One that has waited too long is
// dropped, because another will follow: our own is made afresh.
func (p *port) sendPosition(f *Frame, until time.Time) {
	n := p.n
	own := f.Src == n.Cfg.Call
	drop := func() {
		if own {
			n.posDue = time.Time{}
		}
	}
	switch now := n.L.Now(); {
	case p.mute():
		drop()
	case n.mailMoving(p):
		if now.After(until) {
			drop()
			return
		}
		n.after(n.jitter(6000, 10000), func() { p.sendPosition(f, until) })
	default:
		g := *f
		if own {
			n.seal(&g) // only now, so that the wait does not make it look old
		}
		p.enqueue(&txItem{f: &g, prio: prioBulk, again: func() { p.sendPosition(f, until) }, done: func(ok bool) {
			if !ok {
				drop()
			}
		}})
	}
}

func (n *Node) onPosition(f *Frame) {
	if f.Src == n.Cfg.Call || f.Dst != Everyone {
		return // our own, passed on by a repeater
	}
	c := *f // the signature comes off the copy; the frame is passed on whole
	if !n.proven(&c) {
		return
	}
	p, err := decodePosition(c.Payload)
	if err != nil {
		return
	}
	old := n.pos[f.Src]
	if old != nil && old.id == f.ID {
		return // the newest one we have, played back after its number was forgotten
	}
	now := n.L.Now()
	h := n.notePosition(f.Src, p, f.ID, max(1, int(p.limit)-int(f.Hops)+1), f.Prev)
	// The hop count is not under the signature, since each repeater lowers
	// it, so no repeater trusts a large one.
	hops := min(f.Hops, MaxPosHops)
	if !n.isRepeater() || hops <= 1 || !h.passed.IsZero() && now.Sub(h.passed) < posRelay {
		return
	}
	h.passed = now
	g := *f
	g.Hops = hops - 1
	n.after(n.jitter(200, 1500), func() { n.floodPosition(&g) })
}

func (n *Node) notePosition(a Addr, p Position, id uint32, hops int, via Addr) *heardPos {
	h := n.pos[a]
	if h == nil {
		if len(n.pos) >= posMost {
			var oldest Addr
			for k, v := range n.pos {
				if k != n.Cfg.Call && (oldest == None || v.at.Before(n.pos[oldest].at)) {
					oldest = k
				}
			}
			delete(n.pos, oldest)
		}
		h = &heardPos{}
		n.pos[a] = h
		if a != n.Cfg.Call {
			n.logf("%s shares its position", a)
		}
	}
	h.pos, h.id, h.hops, h.via, h.at = p, id, hops, via, n.L.Now()
	if n.OnPosition != nil {
		n.OnPosition(a, p)
	}
	return h
}

// TellPositions gives OnPosition, just set, the places heard lately, and has
// our own noted afresh within the minute.
func (n *Node) TellPositions() {
	n.posNote = time.Time{}
	for a, h := range n.pos {
		if a != n.Cfg.Call && n.L.Now().Sub(h.at) < 10*time.Minute {
			n.OnPosition(a, h.pos)
		}
	}
}

func (n *Node) expirePositions() {
	for a, h := range n.pos {
		if a != n.Cfg.Call && n.L.Now().Sub(h.at) > posExpiry {
			delete(n.pos, a)
		}
	}
}

// PositionView is one station's place, for the screens.
type PositionView struct {
	Call    Addr    `json:"call"`
	Lat     float64 `json:"lat"`
	Lon     float64 `json:"lon"`
	Symbol  string  `json:"symbol"`
	Comment string  `json:"comment"`
	Private bool    `json:"private"`
	Via     Addr    `json:"via"`  // the station it was heard from; empty for our own
	Hops    int     `json:"hops"` // 1 if heard directly, 2 through one repeater; 0 for our own
	Ago     int     `json:"ago"`
	Motion  bool    `json:"motion"` // speed and course are known
	Speed   float64 `json:"speed"`  // metres a second
	Course  float64 `json:"course"`
	High    bool    `json:"high"` // alt is known
	Alt     float64 `json:"alt"`  // metres
}

// Positions lists every station whose place is known, by callsign.
func (n *Node) Positions() []PositionView {
	out := []PositionView{}
	for a, h := range n.pos {
		out = append(out, PositionView{a, h.pos.Lat, h.pos.Lon, h.pos.Symbol, h.pos.Comment, h.pos.Private, h.via, h.hops, int(n.L.Now().Sub(h.at).Seconds()),
			h.pos.Motion, h.pos.Speed, h.pos.Course, h.pos.High, h.pos.Alt})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Call.String() < out[j].Call.String() })
	return out
}
