package sim

import (
	"testing"
	"time"

	"meshmail/core"
)

// chain puts repeaters in a row, each in reach only of the next, with a
// station at each end, and counts the position frames on the air.
func chain(t *testing.T, repeaters int, frames map[string]int) (*bench, []string) {
	b := newBench(t, 5)
	b.a.Tap = func(_ string, d []byte) {
		if f, err := core.Decode(d); err == nil && f.Type == core.TPos {
			frames[f.Prev.String()]++
		}
	}
	names := []string{"QK1AAA"}
	b.add("QK1AAA", core.Client, -20, 0, Local)
	for i := 0; i < repeaters; i++ {
		c := "QA" + string(rune('1'+i)) + "RPT"
		names = append(names, c)
		b.add(c, core.Area, float64(i)*28, 0, Local)
	}
	b.add("QK9ZZZ", core.Client, float64(repeaters-1)*28+20, 0, Local)
	names = append(names, "QK9ZZZ")
	b.run(12 * time.Minute)
	return b, names
}

func share(hops int) core.PositionConfig {
	return core.PositionConfig{Source: core.Fixed{Lat: 44, Lon: -121, Symbol: "/-"}, Every: core.PosEvery, Hops: hops}
}

func hopsFrom(n *core.Node, call string) int {
	for _, p := range n.Positions() {
		if p.Call.String() == call {
			return p.Hops
		}
	}
	return -1
}

func knows(n *core.Node, call string) bool { return hopsFrom(n, call) >= 0 }

func TestPositionHops(t *testing.T) {
	for hops := 1; hops <= 4; hops++ {
		b, names := chain(t, 4, map[string]int{})
		if len(b.n["QK1AAA"].Positions()) != 0 {
			t.Fatal("a position was shared before the operator asked")
		}
		b.n["QK1AAA"].SharePosition(share(hops))
		b.run(3 * time.Hour) // several, since one may be lost
		for i, c := range names[1:] {
			if got, want := knows(b.n[c], "QK1AAA"), i < hops; got != want {
				t.Errorf("hop limit %d: %s, %d hops away, knows it: %v", hops, c, i+1, got)
			}
			if k := hopsFrom(b.n[c], "QK1AAA"); k >= 0 && k != i+1 {
				t.Errorf("%s says the report took %d hops, not %d", c, k, i+1)
			}
		}
	}
}

func TestPositionDuplicates(t *testing.T) {
	// Three repeaters that all hear each other: each passes a report on
	// once, and each station takes it once.
	b := newBench(t, 7)
	sent, took, ids := map[string]int{}, 0, map[uint32]bool{}
	b.a.Tap = func(_ string, d []byte) {
		if f, err := core.Decode(d); err == nil && f.Type == core.TPos {
			sent[f.Prev.String()]++
			ids[f.ID] = true
		}
	}
	b.add("QK1AAA", core.Client, 0, 5, Local)
	for i, c := range []string{"QA1RPT", "QA2RPT", "QA3RPT"} {
		b.add(c, core.Area, float64(i)*4, 0, Local)
	}
	b.add("QK9ZZZ", core.Client, 4, 5, Local).OnPosition = func(core.Addr, core.Position) { took++ }
	b.run(12 * time.Minute)
	b.n["QK1AAA"].SharePosition(share(4))
	b.run(6*time.Hour - time.Minute)
	n := len(ids)
	if n < 11 || n > 13 {
		t.Errorf("%d reports in 6 hours, at one every 30 minutes", n)
	}
	for c, k := range sent {
		if k > n {
			t.Errorf("%s sent %d frames for %d reports", c, k, n)
		}
	}
	if took > n || took < n-2 {
		t.Errorf("%d reports taken %d times", n, took)
	}
	if sent["QA2RPT"] == 0 || sent["QK9ZZZ"] != 0 {
		t.Error("repeaters pass reports on and stations do not: ", sent)
	}
}

func TestPositionNeedsTransmit(t *testing.T) {
	frames := map[string]int{}
	b, _ := chain(t, 1, frames)
	n := b.n["QK1AAA"]
	n.SetTx(false)
	sent := n.Sent
	n.SharePosition(share(2))
	b.run(2 * time.Hour)
	if n.Sent != sent || frames["QK1AAA"] != 0 {
		t.Fatal("sharing a position switched transmit on")
	}
	n.SetTx(true)
	b.run(3 * time.Minute)
	if frames["QK1AAA"] != 1 {
		t.Fatal("sent ", frames["QK1AAA"], " reports in the first minutes of transmit on")
	}
	n.SharePosition(core.PositionConfig{})
	b.run(2 * time.Hour)
	if frames["QK1AAA"] != 1 || knows(n, "QK1AAA") {
		t.Fatal("still sharing after it was switched off")
	}
}

// A report must keep out of a long message, at the sender, at the receiver and
// at a repeater that is only listening, and still go out afterwards.
func TestPositionWaitsForMail(t *testing.T) {
	inside, reports := 0, 0
	for seed := int64(1); seed <= 40; seed++ {
		b := newBench(t, seed)
		b.add("QK1AAA", core.Client, 0, 5, Local)
		b.add("QA1RPT", core.Area, 4, 0, Local)
		b.add("QK9ZZZ", core.Client, 8, 5, Local)
		b.run(12 * time.Minute)
		began, sent := time.Time{}, map[string]bool{}
		var it *core.Item
		b.a.Tap = func(_ string, d []byte) {
			f, err := core.Decode(d)
			if err != nil {
				return
			}
			if f.Type == core.TData && began.IsZero() {
				began = b.l.Now()
			}
			if f.Type != core.TPos {
				return
			}
			reports++
			if f.Src == f.Prev {
				sent[f.Src.String()] = true
			}
			// The first moments do not count: the others have yet to hear
			// that a message has begun.
			if !began.IsZero() && b.l.Now().Sub(began) > 4*time.Second && it.Status != core.Delivered {
				inside++
				t.Logf("seed %d: %s sent one %v into the message", seed, f.Prev, b.l.Now().Sub(began))
			}
		}
		it = b.send("QK1AAA", "QK9ZZZ", string(make([]byte, 12000)))
		for i, c := range []string{"QK1AAA", "QA1RPT", "QK9ZZZ"} {
			n := b.n[c]
			b.l.After(time.Duration((seed*7+int64(i)*11)%30)*time.Second, func() { n.SharePosition(share(2)) })
		}
		if _, ok := b.until(20*time.Minute, func() bool { return it.Status == core.Delivered }); !ok {
			t.Fatalf("seed %d: %s", seed, steps(it))
		}
		b.run(6 * time.Minute)
		if len(sent) != 3 {
			t.Errorf("seed %d: only %v sent a report within 6 minutes of the message", seed, sent)
		}
	}
	if inside > 0 {
		t.Errorf("%d of %d reports went out in the middle of a message", inside, reports)
	}
}

// A report is not answered, so the first goes out twice, some minutes apart:
// on the air on 31 December 2026 one met a call and the place was not known
// for half an hour.
func TestFirstPositionTwice(t *testing.T) {
	frames := map[string]int{}
	b, _ := chain(t, 1, frames)
	b.n["QK1AAA"].SharePosition(share(2))
	b.run(2 * time.Minute)
	one := frames["QK1AAA"]
	b.run(6 * time.Minute)
	two := frames["QK1AAA"]
	b.run(20 * time.Minute)
	if last := frames["QK1AAA"]; one != 1 || two != 2 || last != 2 {
		t.Errorf("%d reports after 2 minutes, %d after 8, %d after 28; wanted 1, 2, 2", one, two, last)
	}
}

// drive is a GPS in a van: an hour at home, an hour on the road with one
// corner, then parked. For a while in the middle it loses its satellites.
type drive struct{ start time.Time }

func (d drive) Position(now time.Time) (core.Position, bool) {
	p := core.Position{Lat: 44, Lon: -121, Symbol: "/>", Fix: now, Motion: true}
	const v = 27.0
	on := (now.Sub(d.start) - time.Hour).Seconds()
	switch {
	case on > 0 && on < 1800:
		p.Speed, p.Course = v, 0
	case on >= 1800 && on < 3600:
		p.Speed, p.Course = v, 90
	}
	on = max(0, min(on, 3600))
	p.Lat += min(on, 1800) * v / 111320
	p.Lon += max(0, on-1800) * v / 80000
	return p, !(on > 1000 && on < 1400)
}

// A moving station reports often enough to be followed, and no more often than
// the channel can bear. One that stands still keeps to its half hour.
func TestPositionDrive(t *testing.T) {
	b := newBench(t, 5)
	var sent []time.Duration
	b.add("QK1AAA", core.Client, 0, 0, Local)
	b.add("QK9ZZZ", core.Client, 5, 0, Local)
	b.run(2 * time.Minute)
	start := b.l.Stamp()
	b.a.Tap = func(_ string, d []byte) {
		if f, err := core.Decode(d); err == nil && f.Type == core.TPos {
			sent = append(sent, b.l.Stamp().Sub(start))
		}
	}
	b.n["QK1AAA"].SharePosition(core.PositionConfig{Source: drive{start}, Every: core.PosEvery, Hops: 1, Follow: true})
	b.run(3 * time.Hour)
	home, road, parked := 0, 0, 0
	for i, at := range sent {
		if i > 0 && at-sent[i-1] < 110*time.Second {
			t.Error("two reports ", at-sent[i-1], " apart")
		}
		switch {
		case at < time.Hour:
			home++
		case at < 2*time.Hour:
			road++
			if at > time.Hour+1010*time.Second && at < time.Hour+1400*time.Second {
				t.Error("reported without satellites")
			}
		default:
			parked++
		}
	}
	if home < 2 || home > 4 || road < 14 || road > 20 || parked < 2 || parked > 4 {
		t.Errorf("%d reports at home, %d on the road, %d parked: %v", home, road, parked, sent)
	}
	for _, p := range b.n["QK9ZZZ"].Positions() {
		if p.Call.String() == "QK1AAA" && (!p.Motion || p.Speed != 0 || p.Lat < 44.43 || p.Lon < -120.4) {
			t.Errorf("the other station does not know where it parked: %+v", p)
		}
	}
}
