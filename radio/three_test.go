package radio

import (
	"math/rand"
	"slices"
	"strings"
	"testing"
	"time"

	"meshmail/core"
)

// trio is pairAir with any number of stations that all hear each other: two
// that send at once spoil each other's frames for everyone.
type trio struct {
	l     *core.Loop
	rng   *rand.Rand
	start time.Time
	blind time.Duration // how long after another keys up a station can tell
	snr   float64       // what each measures of the others
	noise float64       // the share of full-size pieces that noise spoils
	ends  []*trioLink
	node  []*core.Node
	log   []airFrame
	lose  func(*core.Frame) bool // frames that nobody gets
	deaf  map[[2]int]bool        // pairs that do not hear each other
	path  map[[2]int]float64     // how well the second hears the first, where that is not snr; the quick small modes fail below what they take
	quick int                    // frames sent in those
}

func (a *trio) hears(i, j int) bool { return !a.deaf[[2]int{min(i, j), max(i, j)}] }

type trioLink struct {
	*Link
	air   *trio
	i     int
	rx    func(core.Rx)
	from  time.Time
	until time.Time
	chain bool
}

func (k *trioLink) SetReceiver(f func(core.Rx)) { k.rx = f }

func (k *trioLink) Busy() bool {
	now := k.air.l.Now()
	if k.chain {
		return false
	}
	if now.Before(k.until) {
		return true
	}
	for _, o := range k.air.ends {
		// A frame keeps the channel taken until the modem has delivered it.
		if o != k && k.air.hears(k.i, o.i) && (o.chain || now.Before(o.until.Add(o.Lag()+20*time.Millisecond))) {
			if !now.Before(o.from.Add(k.air.blind)) {
				return true
			}
		}
	}
	return false
}

func (k *trioLink) Send(data []byte, wide bool, done func()) {
	k.send(data, pick(len(data), wide), false, done)
}

func (k *trioLink) SendStep(data []byte, step int, more bool, done func()) {
	m, ok := stepMode(len(data), step)
	if step < 0 {
		m, ok = chatMode(len(data), step)
	}
	if !ok {
		m = pick(len(data), step >= fastStep)
	}
	k.send(data, m, more, done)
}

func (k *trioLink) send(data []byte, m mode, more bool, done func()) {
	a, now := k.air, k.air.l.Now()
	f, _ := core.Decode(data)
	lead, tail := time.Duration(k.cfg.TxDelay)*time.Millisecond, time.Duration(0)
	if k.cfg.PTT == "vox" {
		lead, tail = lead+k.cfg.voxLead(), k.cfg.voxTail()
	}
	begin := now
	if k.chain {
		begin, lead = k.until.Add(200*time.Millisecond), 0
	} else {
		k.from = now
	}
	end := begin.Add(lead + m.airtime(0))
	k.until, k.chain = end, more
	if !more {
		k.until = end.Add(tail)
	}
	if m.oper&^0xF == 3<<4 {
		a.quick++
	}
	n := len(a.log)
	a.log = append(a.log, airFrame{begin.Sub(a.start), end.Sub(a.start), k.i, f, len(data), false})
	a.l.After(end.Sub(now)+k.Lag(), func() {
		x := &a.log[n]
		var met []int
		for j := max(0, n-40); j < len(a.log); j++ {
			if y := a.log[j]; y.from != x.from && y.at < x.until && x.at < y.until {
				if len(a.deaf) == 0 {
					x.lost = true
					return
				}
				met = append(met, y.from)
			}
		}
		if len(data) > 1000 && a.rng.Float64() < a.noise || a.lose != nil && a.lose(f) {
			x.lost = true
			return
		}
		for _, o := range a.ends {
			if o != k && a.hears(k.i, o.i) {
				if slices.ContainsFunc(met, func(j int) bool { return j == o.i || a.hears(j, o.i) }) {
					x.lost = true
					continue
				}
				snr, ok := a.path[[2]int{k.i, o.i}]
				if !ok {
					snr = a.snr
				}
				snr += a.rng.NormFloat64() * 0.7
				if m.oper>>4 == 3 && snr < map[bool]float64{true: 8, false: 10}[m.oper&2 == 0] {
					x.lost = true
					continue
				}
				o.rx(core.Rx{Data: data, SNR: snr})
			}
		}
	})
	if more {
		a.l.After(15*time.Millisecond, done)
	} else {
		a.l.After(k.until.Sub(now), done)
	}
}

func newTrio(t *testing.T, seed int64, blind time.Duration, calls ...string) *trio {
	return newParty(t, seed, blind, nil, calls...)
}

func newParty(t *testing.T, seed int64, blind time.Duration, deaf map[[2]int]bool, calls ...string) *trio {
	a := newPartyOff(t, seed, blind, deaf, calls...)
	for _, n := range a.node {
		n.Start()
	}
	a.run(6 * time.Minute)
	for i, n := range a.node {
		if len(deaf) == 0 && len(n.Snapshot().Neighbors) < len(calls)-1 {
			a.run(6 * time.Minute)
			if len(n.Snapshot().Neighbors) < len(calls)-1 {
				t.Logf("seed %d: %s has not met them all", seed, calls[i])
			}
		}
	}
	a.run(time.Duration(a.rng.Intn(60)) * time.Second)
	return a
}

// newPartyOff makes the stations and leaves them off.
func newPartyOff(t *testing.T, seed int64, blind time.Duration, deaf map[[2]int]bool, calls ...string) *trio {
	start := time.Date(2026, 12, 31, 10, 0, 0, 0, time.UTC)
	a := &trio{l: core.NewLoop(start), rng: rand.New(rand.NewSource(seed)), start: start, blind: blind, deaf: deaf, snr: 27.5}
	for i, c := range calls {
		st, _ := core.OpenStore(t.TempDir())
		rc := Config{Call: c, TxDelay: 100, FastAt: 15}
		cc := core.Config{Call: core.MustAddr(c), Role: core.Client, Wide: true, HopLimit: 8, Plain: true} // what it sends must be as long as it looks
		if strings.Contains(c, "-") {
			rc.PTT, rc.VoxLead, rc.VoxTail = "vox", 250, 150
			cc.Role, cc.Mailbox = core.Area, true
		}
		a.ends = append(a.ends, &trioLink{Link: New(a.l, rc, ""), air: a, i: i})
		a.node = append(a.node, core.NewNode(a.l, cc, st, []core.Port{{Name: "radio", Modem: a.ends[i]}}, seed*31+int64(i)))
	}
	return a
}

func (a *trio) run(d time.Duration) { a.l.RunUntil(a.l.Now().Add(d)) }

// mail has stations send at the same moment to one, and gives the time until
// each message was through and how often frames met.
func (a *trio) mail(t *testing.T, to int, chars int, from ...int) (ds []time.Duration, met int) {
	first, start := len(a.log), a.l.Now()
	body := strings.Repeat("The quick brown fox jumps over the lazy dog. 0123456789\n", chars/56+1)[:chars]
	its := make([]*core.Item, len(from))
	ds = make([]time.Duration, len(from))
	for i, k := range from {
		its[i], _ = a.node[k].Compose(a.node[to].Cfg.Call, "x", body)
	}
	for left := len(from); left > 0; {
		a.run(50 * time.Millisecond)
		for i, it := range its {
			if ds[i] == 0 && it.Status == core.Delivered {
				ds[i] = a.l.Now().Sub(start)
				left--
			}
		}
		if a.l.Now().Sub(start) > 30*time.Minute {
			t.Fatal("not through in half an hour")
		}
	}
	last := -time.Hour
	for _, x := range a.log[first:] {
		if x.lost && x.at > last {
			met++
		}
		if x.lost {
			last = max(last, x.until)
		}
	}
	return ds, met
}

// Two stations, and three, begin a message to another at the same moment. A
// station that was told to go on once found the channel still busy with the
// end of the very answer that said so, waited up to four seconds, and met
// the station that had counted its turn as over. Two messages of 56,000
// characters took four and a half minutes that way on the real modem.
func TestShareChannel(t *testing.T) {
	calls := []string{"QK1AAA", "QK2BBB-1", "QK3CCC", "QK4DDD"}
	for _, c := range []struct {
		senders, chars int
		median, most   time.Duration // the most the middle round and the 36th of 40 may take
	}{
		{2, 60, 25 * time.Second, 35 * time.Second},
		{2, 7500, 42 * time.Second, 50 * time.Second},
		{2, 56000, 165 * time.Second, 195 * time.Second},
		{3, 7500, 70 * time.Second, 90 * time.Second},
	} {
		for _, blind := range []time.Duration{350 * time.Millisecond, 1100 * time.Millisecond} {
			var ds []time.Duration
			met := 0
			for seed := int64(1); seed <= 40; seed++ {
				a := newTrio(t, seed, blind, calls[:c.senders+1]...)
				from := []int{0, 2, 3}[:c.senders]
				for _, k := range from {
					a.mail(t, 1, 7500, k)
					a.run(25 * time.Second)
				}
				d, m := a.mail(t, 1, c.chars, from...)
				ds = append(ds, slices.Max(d))
				met += m
			}
			slices.Sort(ds)
			t.Logf("%d stations, %d characters each, %v until one hears another: all through %s; frames met %.1f times a round", c.senders, c.chars, blind, spread(ds), float64(met)/40)
			if ds[20] > c.median || ds[36] > c.most {
				t.Errorf("%d characters took %v, and %v in the slowest tenth", c.chars, ds[20], ds[36])
			}
		}
	}
}

// A short message from a third station begins while a long one is under way
// and noise spoils some of its pieces. Every run of the long one is then
// answered with a list of what is missing, which its sender follows at once:
// it must still give the others a moment now and then.
func TestShortDuringLong(t *testing.T) {
	long := strings.Repeat("The quick brown fox jumps over the lazy dog. 0123456789\n", 1000)
	for _, noise := range []float64{0, 0.3} {
		var ds []time.Duration
		for seed := int64(1); seed <= 40; seed++ {
			for _, wait := range []time.Duration{3, 8, 13, 17} {
				a := newTrio(t, seed, 350*time.Millisecond, "QK1AAA", "QK2BBB-1", "QK3CCC")
				for _, k := range []int{0, 2} {
					a.mail(t, 1, 7500, k)
					a.run(25 * time.Second)
				}
				a.noise = noise
				a.node[0].Compose(a.node[1].Cfg.Call, "long", long)
				a.run(wait * time.Second)
				d, _ := a.mail(t, 1, 14, 2)
				ds = append(ds, d[0])
			}
		}
		slices.Sort(ds)
		t.Logf("%.0f%% of pieces spoiled: a short message took %s", noise*100, spread(ds))
		if most := ds[len(ds)*9/10]; most > 60*time.Second {
			t.Errorf("one in ten took %v or more", most)
		}
	}
}
