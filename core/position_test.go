package core

import (
	"math"
	"strings"
	"testing"
	"time"
)

var home = Position{Lat: 44.0582, Lon: -121.3153, Symbol: "/-", Comment: "Bend", Fix: time.Unix(1800000000, 0)}

func TestPositionPayload(t *testing.T) {
	p := home
	p.Private, p.limit = true, 2
	got, err := decodePosition(append(p.encode(), 1, 2, 3)) // what a later version may add
	if err != nil || got != p {
		t.Fatal(got, err)
	}
	long := p
	long.Comment = strings.Repeat("x", MaxComment)
	if n := HeaderSize + len(long.encode()) + sigWithKey; n > ShortFrame {
		t.Fatal("a report of ", n, " bytes needs a long frame")
	}
	for i := range p.encode() {
		if _, err := decodePosition(p.encode()[:i]); err == nil {
			t.Error("took one cut to ", i)
		}
	}
	for name, f := range map[string]func(*Position){
		"north of the pole": func(p *Position) { p.Lat = 90.1 }, "too far west": func(p *Position) { p.Lon = -181 },
		"not a number": func(p *Position) { p.Lat = math.NaN() }, "nowhere": func(p *Position) { p.Lat, p.Lon = 0, 0 },
		"line break": func(p *Position) { p.Comment = "x\r\nW7AAA>APRS:!" }, "not plain": func(p *Position) { p.Comment = "café" },
		"long comment": func(p *Position) { p.Comment = strings.Repeat("x", 44) }, "symbol": func(p *Position) { p.Symbol = "/\n" },
	} {
		q := home
		f(&q)
		if q.Check() == nil {
			t.Error(name, ": accepted")
		}
	}
}

// posFrame is a signed report from a station, as it would come off the air.
func posFrame(a *Node, p Position, hops byte) *Frame {
	f := &Frame{Type: TPos, Hops: hops, Prev: a.Cfg.Call, Next: Everyone, Src: a.Cfg.Call, Dst: Everyone, ID: a.newID(), Payload: p.encode()}
	a.seal(f)
	return f
}

func TestPositionTrust(t *testing.T) {
	a, b := signNode(t, "W7AAA"), signNode(t, "W7BBB")
	n := 0
	b.OnPosition = func(Addr, Position) { n++ }
	try := func(f *Frame) { g := *f; g.Payload = append([]byte(nil), f.Payload...); b.handle(nil, &g, 20) }

	good := posFrame(a, home, 2)
	bare := *good
	bare.Payload, bare.Signed = home.encode(), false
	bent := *good
	bent.Payload = append([]byte(nil), good.Payload...)
	bent.Payload[3]++
	other := *good
	other.Src = MustAddr("W7CCC")
	try(&bare)
	try(&bent)
	try(&other)
	if n != 0 || len(b.pos) != 0 {
		t.Fatal("believed a report without a good signature")
	}
	try(good)
	if n != 1 || b.pos[a.Cfg.Call].pos != home {
		t.Fatal("a good report was not taken")
	}
	try(good) // played back after its number was forgotten
	if n != 1 {
		t.Fatal("took the same report twice")
	}
	old := posFrame(a, home, 2)
	a.lastStamp += 600
	try(posFrame(a, home, 2))
	try(old)
	if n != 2 {
		t.Fatal("took an old report after a newer one: ", n)
	}
	// Someone with another key cannot move the station.
	z := signNode(t, "W7AAA")
	z.lastStamp = a.lastStamp + 1000
	q := home
	q.Lat = 10
	try(posFrame(z, q, 2))
	if n != 2 || b.pos[a.Cfg.Call].pos.Lat == 10 {
		t.Fatal("took a report signed with a different key")
	}
}
