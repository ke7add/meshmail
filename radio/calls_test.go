package radio

import (
	"fmt"
	"math/rand"
	"sort"
	"strings"
	"testing"
	"time"

	"meshmail/core"
)

// The tests in this file need no modem. Two stations share a pretend channel
// that has the real modem's table of modes, frame lengths and delays, and runs
// on a clock that is not the computer's, so hundreds of exchanges take
// seconds. What it copies of a real pair of radios: a station cannot hear
// while it sends, and it cannot tell that the other has started until the
// modem has found the frame's sync, about a second in.

type pairAir struct {
	l     *core.Loop
	rng   *rand.Rand
	snr   float64
	start time.Time
	ends  [2]*airLink
	lose  func(from int, f *core.Frame, size int) bool // a frame the far end is not to get
	log   []airFrame
	ids   []airFrame // callsigns in Morse
}

// airFrame is one transmission.
type airFrame struct {
	at, until time.Duration
	from      int
	f         *core.Frame
	size      int
	lost      bool
}

func (x airFrame) String() string {
	what := x.f.Type.String()
	if x.f.Type == core.THello {
		what = "unsigned call"
		if len(x.f.Payload) > 60 {
			what = "signed call"
		}
		if x.f.Payload[1]&4 != 0 {
			what += ", asking"
		}
		if x.f.Next == core.Everyone {
			what += ", to all"
		}
	}
	if x.lost {
		what += " (lost)"
	}
	return fmt.Sprintf("%6.1f-%6.1f %s %4d bytes  %s", x.at.Seconds(), x.until.Seconds(), [2]string{"laptop", "office"}[x.from], x.size, what)
}

// airLink is a Link whose frames go over a pairAir instead of to a modem.
type airLink struct {
	*Link
	air   *pairAir
	i     int
	rx    func(core.Rx)
	from  time.Time // our transmission now or last
	until time.Time
	heard time.Time // the far end's frame is known to be on the air until then
	sync  time.Time // from this moment
	chain bool      // the transmission goes on: another frame of a run follows
}

func (k *airLink) SetReceiver(f func(core.Rx)) { k.rx = f }

func (k *airLink) Busy() bool {
	now := k.air.l.Now()
	if k.chain {
		return false // this station's own run: the next piece may follow
	}
	return now.Before(k.until) || !now.Before(k.sync) && now.Before(k.heard)
}

func (k *airLink) Send(data []byte, wide bool, done func()) {
	k.send(data, pick(len(data), wide), false, done)
}

func (k *airLink) SendStep(data []byte, step int, more bool, done func()) {
	m, ok := stepMode(len(data), step)
	if step < 0 {
		m, ok = chatMode(len(data), step)
	}
	if !ok {
		m = pick(len(data), step >= fastStep)
	}
	k.send(data, m, more, done)
}

// send puts a frame on the air. With more to follow, the transmitter stays
// keyed: the next frame starts a fifth of a second after this one, with no
// key-up of its own, and only the last has the VOX tail.
func (k *airLink) send(data []byte, m mode, more bool, done func()) {
	a, o, now := k.air, k.air.ends[1-k.i], k.air.l.Now()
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
	n := len(a.log)
	a.log = append(a.log, airFrame{begin.Sub(a.start), k.until.Sub(a.start), k.i, f, len(data), false})
	lost := a.lose != nil && a.lose(k.i, f, len(data))
	// The far end notices the frame once its sync is in, if it was listening.
	a.l.After(begin.Add(lead+leadTime+200*time.Millisecond).Sub(now), func() {
		if o.until.Before(begin) {
			o.sync, o.heard = a.l.Now(), end.Add(k.Lag())
		}
	})
	snr := a.snr + a.rng.NormFloat64()*0.7
	a.l.After(end.Sub(now)+k.Lag(), func() {
		if lost = lost || o.until.After(begin) && o.from.Before(end); lost {
			a.log[n].lost = true
			return
		}
		o.rx(core.Rx{Data: data, SNR: snr})
	})
	if more {
		a.l.After(15*time.Millisecond, done)
	} else {
		a.l.After(k.until.Sub(now), done)
	}
}

type airPair struct {
	*pairAir
	t    *testing.T
	node [2]*core.Node
	st   [2]*core.Store
	seed int64
}

// newPair sets up the laptop and the office of the air test of 31 Dec 2026:
// a station keyed by a line, and an area repeater with a mailbox on VOX.
func newPair(t *testing.T, seed int64, snr float64) *airPair {
	start := time.Date(2026, 12, 31, 10, 0, 0, 0, time.UTC)
	p := &airPair{t: t, seed: seed * 7919}
	p.pairAir = &pairAir{l: core.NewLoop(start), rng: rand.New(rand.NewSource(seed)), snr: snr, start: start}
	for i := range p.st {
		p.st[i], _ = core.OpenStore(t.TempDir())
	}
	return p
}

// on switches a station on, or on again: it keeps only what is on its disk.
func (p *airPair) on(i int) {
	if p.node[i] != nil {
		p.node[i].Stop()
	}
	rc := Config{Call: "QK1AAA", TxDelay: 100, FastAt: 15}
	cc := core.Config{Call: core.MustAddr("QK1AAA"), Role: core.Client, Wide: true, HopLimit: 8, Plain: true} // what it sends must be as long as it looks
	if i == 1 {
		rc.Call, rc.PTT, rc.VoxLead, rc.VoxTail = "QK2BBB-4", "vox", 250, 150
		cc.Call, cc.Role, cc.Mailbox = core.MustAddr("QK2BBB-4"), core.Area, true
	}
	p.ends[i] = &airLink{Link: New(p.l, rc, ""), air: p.pairAir, i: i}
	p.seed++
	p.node[i] = core.NewNode(p.l, cc, p.st[i], []core.Port{{Name: "radio", Modem: p.ends[i]}}, p.seed)
	p.node[i].Start()
}

func (p *airPair) run(d time.Duration) { p.l.RunUntil(p.l.Now().Add(d)) }

func (p *airPair) until(limit time.Duration, f func() bool) time.Duration {
	from := p.l.Now()
	for !f() {
		if p.l.Now().Sub(from) > limit {
			p.t.Fatalf("not done in %v\n%s", limit, p.dump(from))
		}
		p.run(50 * time.Millisecond)
	}
	return p.l.Now().Sub(from)
}

func (p *airPair) knows(i int) bool { return len(p.node[i].Snapshot().Neighbors) > 0 }

// mail sends a message from one end and gives the time until its receipt.
func (p *airPair) mail(from, chars int) time.Duration {
	it, err := p.node[from].Compose(p.node[1-from].Cfg.Call, "test", strings.Repeat("The quick brown fox jumps over the lazy dog. 0123456789\n", chars/56+1)[:chars])
	if err != nil {
		p.t.Fatal(err)
	}
	return p.until(10*time.Minute, func() bool { return it.Status == core.Delivered })
}

func (p *airPair) dump(from time.Time) string {
	var s []string
	for _, x := range p.log {
		if x.until >= from.Sub(p.start) {
			s = append(s, x.String())
		}
	}
	return strings.Join(s, "\n")
}

func spread(ds []time.Duration) string {
	sort.Slice(ds, func(i, j int) bool { return ds[i] < ds[j] })
	r := func(i int) time.Duration { return ds[i].Round(100 * time.Millisecond) }
	return fmt.Sprintf("median %v, 90%% %v, worst %v", r(len(ds)/2), r(len(ds)*9/10), r(len(ds)-1))
}

// settled gives a pair that has met and then had some time to itself.
func settled(t *testing.T, seed int64, least, spread int) *airPair {
	p := newPair(t, seed, 27.5)
	p.on(0)
	p.on(1)
	p.until(5*time.Minute, func() bool { return p.knows(0) && p.knows(1) })
	p.run(time.Duration(least+p.rng.Intn(spread)) * time.Second)
	return p
}

// TestCallsDuringLostPiece loses the first, full-size piece of a two-piece
// message twice, as happened on the air on 31 Dec 2026, at many moments in the
// two minutes after the stations have met, when both still have calls to make.
// Once the receiving station has heard any of the message, both ends know that
// mail is moving, and neither may call until it has arrived.
func TestCallsDuringLostPiece(t *testing.T) {
	const n = 200
	for from, name := range []string{"laptop sends", "office sends"} {
		var ds []time.Duration
		calls, hit := 0, 0
		for seed := int64(1); seed <= n; seed++ {
			p := settled(t, seed, 20, 100)
			lost := 0
			p.lose = func(_ int, f *core.Frame, size int) bool {
				if f.Type == core.TData && size > 5000 && lost < 2 {
					lost++
					return true
				}
				return false
			}
			start, first := p.l.Now(), len(p.log)
			ds = append(ds, p.mail(from, 7500))
			k, known := 0, time.Duration(-1)
			for _, x := range p.log[first:] {
				if known >= 0 && x.at > known && x.f.Type == core.THello {
					k++
				}
				if known < 0 && x.f.Type == core.TData && !x.lost {
					known = x.until + time.Second // the receiver has it from here on
				}
			}
			calls += k
			if k > 0 {
				if hit++; hit == 1 {
					t.Logf("%s, seed %d:\n%s", name, seed, p.dump(start))
				}
			}
		}
		t.Logf("%s: %s; %d calls in the middle of %d of %d messages", name, spread(ds), calls, hit, n)
		if calls > 0 {
			t.Errorf("%s: %d calls went out in the middle of a message", name, calls)
		}
	}
}

// TestLostList loses, besides the first piece, the receiver's list of what is
// missing or the piece sent again for it. The list has no acknowledgement of
// its own any more, so these are the cases that could leave both ends waiting.
func TestLostList(t *testing.T) {
	for _, c := range []struct {
		name       string
		big, lists int // how many of the full-size pieces, and of the lists, are lost
		limit      time.Duration
	}{
		{"one piece lost", 1, 0, 55 * time.Second},
		// In about one round in thirty a signed call meets the question that
		// goes ahead of the message, which costs 9 to 17 s before it begins,
		// and in one in a hundred the next one does too.
		{"and the piece sent again", 2, 0, 65 * time.Second},
		{"and the list", 1, 1, 65 * time.Second},
		{"and the list twice", 1, 2, 70 * time.Second},
	} {
		for from := 0; from < 2; from++ {
			var ds []time.Duration
			for seed := int64(1); seed <= 100; seed++ {
				p := settled(t, seed, 240, 1)
				big, lists := 0, 0
				p.lose = func(by int, f *core.Frame, size int) bool {
					switch {
					case f.Type == core.TData && size > 5000:
						big++
						return big <= c.big
					case f.Type == core.TStatus && by != from && f.Payload[8] == 0:
						lists++
						return lists <= c.lists
					}
					return false
				}
				start, first := p.l.Now(), len(p.log)
				ds = append(ds, p.mail(from, 7500))
				acks, heard := 0, false
				for _, x := range p.log[first:] {
					heard = heard || x.f.Type == core.TStatus && x.from != from && !x.lost
					if heard && x.f.Type == core.TAck && x.from == from {
						acks++
					}
				}
				if acks > 0 {
					t.Errorf("%s: the sender acknowledged the list by itself\n%s", c.name, p.dump(start))
				}
			}
			t.Logf("%s, %s sends: %s", c.name, [2]string{"laptop", "office"}[from], spread(ds))
			if ds[len(ds)-1] > c.limit {
				t.Errorf("%s: a message took %v", c.name, ds[len(ds)-1])
			}
		}
	}
}

// TestMeetingTimes measures how long stations take to meet, and how soon a
// first message gets through. The limits leave room above what 0.3.21 took,
// so that a change that makes stations slow to meet is noticed.
func TestMeetingTimes(t *testing.T) {
	const n = 150
	for _, c := range []struct {
		name  string
		again int // the station restarted after both have met; -1 for a first start of both
	}{{"both switched on together", -1}, {"laptop restarted", 0}, {"office restarted", 1}, {"both restarted", 2}} {
		for _, chars := range []int{0, 30, 7500} {
			var ds []time.Duration
			for seed := int64(1); seed <= n; seed++ {
				p := newPair(t, seed, 27.5)
				p.on(0)
				p.on(1)
				if c.again >= 0 {
					p.run(5 * time.Minute)
					if c.again != 1 {
						p.on(0)
					}
					if c.again != 0 {
						p.on(1)
					}
				}
				var d time.Duration
				if chars == 0 {
					d = p.until(10*time.Minute, func() bool {
						return (c.again == 1 || p.knows(0)) && (c.again == 0 || p.knows(1))
					})
				} else {
					d = p.mail(0, chars)
				}
				ds = append(ds, d)
			}
			what := "they know each other"
			if chars > 0 {
				what = fmt.Sprintf("%d characters written at once, with receipt", chars)
			}
			t.Logf("%s; %s: %s", c.name, what, spread(ds))
			mid, worst := ds[n/2], ds[n-1]
			if chars == 0 && mid > 20*time.Second || mid > 50*time.Second || worst > 3*time.Minute {
				t.Errorf("%s; %s: too slow", c.name, what)
			}
		}
	}
}

// TestCutAgain makes every piece bigger than 3,500 bytes fail from the third
// one on, so the sender must go several steps down and cut the message again
// on the way. What had arrived by then must not be sent a second time.
func TestCutAgain(t *testing.T) {
	const chars = 30000
	for from := 0; from < 2; from++ {
		var ds []time.Duration
		var got []int
		for seed := int64(1); seed <= 60; seed++ {
			p := settled(t, seed, 240, 1)
			big := 0
			p.lose = func(by int, f *core.Frame, size int) bool {
				if f.Type == core.TData && size > 3500 {
					big++
					return big > 2
				}
				return false
			}
			first := len(p.log)
			ds = append(ds, p.mail(from, chars))
			sum := 0
			for _, x := range p.log[first:] {
				if x.f.Type == core.TData && !x.lost {
					sum += x.size - core.HeaderSize - 10
				}
			}
			got = append(got, sum)
			if to := p.st[1-from]; len(to.List(core.Inbox)) != 1 || len(to.List(core.Inbox)[0].Mail.Body) != chars {
				t.Fatal("the message did not arrive whole")
			}
		}
		sort.Ints(got)
		name := [2]string{"laptop", "office"}[from]
		t.Logf("%s sends: %s; for %d characters, bytes of mail that arrived: median %d, 90%% %d, worst %d",
			name, spread(ds), chars, got[30], got[54], got[59])
		if got[30] > chars*115/100 {
			t.Errorf("%s sends: much of the message arrived twice", name)
		}
	}
}

// TestSameCount: a message that is cut again into as many pieces as before,
// as 30,000 characters are at steps 12 and 11. On the air on 31 December
// 2026 0.3.22 put pieces of both cuts together and refused the message as
// damaged. Every choice of pieces lost from the first cut is tried.
func TestSameCount(t *testing.T) {
	refused, same := 0, 0
	for from := 0; from < 2; from++ {
		for lost := 1; lost < 32; lost++ {
			p := newPair(t, int64(lost), 34) // strong enough for step 12
			p.on(0)
			p.on(1)
			p.until(5*time.Minute, func() bool { return p.knows(0) && p.knows(1) })
			p.run(4 * time.Minute)
			sizes := map[int]int{} // piece sizes seen, and into how many
			first := 0
			p.lose = func(by int, f *core.Frame, size int) bool {
				if f.Type != core.TData || by != from {
					return false
				}
				i, total := int(f.Payload[8]), int(f.Payload[9])
				if i < total-1 {
					sizes[len(f.Payload)] = total
					if first == 0 {
						first = len(f.Payload)
					}
				}
				return len(sizes) < 2 && lost&(1<<i) != 0
			}
			p.mail(from, 30000)
			if len(sizes) > 1 {
				n := map[int]bool{}
				for _, v := range sizes {
					n[v] = true
				}
				if len(n) == 1 {
					same++
				}
			}
			for _, x := range p.log {
				if x.f.Type == core.TStatus && x.f.Payload[8] == 4 {
					refused++
					break
				}
			}
			if to := p.st[1-from]; len(to.List(core.Inbox)) != 1 || len(to.List(core.Inbox)[0].Mail.Body) != 30000 {
				t.Errorf("sender %d, lost %05b: the message did not arrive whole", from, lost)
			}
		}
	}
	t.Logf("62 messages, %d cut again into as many pieces, %d refused as damaged", same, refused)
	if refused > 0 || same == 0 {
		t.Errorf("refused %d, cut again into as many pieces %d", refused, same)
	}
}

// TestFastestStep: the fastest step loses two pieces in three, as it did on
// the air on 31 December 2026 from the laptop to the office. A link that the
// table does not give it to must never use it, and one that it does must soon
// leave it alone. Where nothing is lost it must stay in use.
func TestFastestStep(t *testing.T) {
	top := rungs[len(rungs)-2].m.room // pieces above this size are of the fastest step
	for _, c := range []struct {
		snr, loss   float64
		least, most int // pieces of the fastest step, per 20 messages
	}{{27.5, 0.64, 0, 1}, {31, 0.64, 1, 12}, {31, 0, 60, 200}} {
		var ds []time.Duration
		sent := 0
		for seed := int64(1); seed <= 10; seed++ {
			from := int(seed % 2)
			p := newPair(t, seed, c.snr)
			p.on(0)
			p.on(1)
			p.until(5*time.Minute, func() bool { return p.knows(0) && p.knows(1) })
			p.run(4 * time.Minute)
			p.lose = func(by int, f *core.Frame, size int) bool {
				if f.Type != core.TData || size <= top {
					return false
				}
				sent++
				return p.rng.Float64() < c.loss
			}
			for i := 0; i < 20; i++ {
				ds = append(ds, p.mail(from, 30000))
				p.run(20 * time.Second)
			}
		}
		t.Logf("signal %.1f dB, %.0f%% lost at the fastest step: %d of its pieces in 200 messages; %s", c.snr, c.loss*100, sent, spread(ds))
		if sent < 10*c.least || sent > 10*c.most {
			t.Errorf("%d pieces went at the fastest step, wanted %d to %d", sent, 10*c.least, 10*c.most)
		}
	}
}

// TestNoLateList: a station that has the whole message does not ask for
// pieces of it. On the air on 31 December 2026 its list of missing pieces had
// waited for the channel while they came, and went out after the receipt.
func TestNoLateList(t *testing.T) {
	late, lists := 0, 0
	for seed := int64(1); seed <= 120; seed++ {
		from := int(seed % 2)
		p := newPair(t, seed, 31)
		p.on(0)
		p.on(1)
		p.until(5*time.Minute, func() bool { return p.knows(0) && p.knows(1) })
		p.run(4 * time.Minute)
		big := 0
		p.lose = func(by int, f *core.Frame, size int) bool {
			if f.Type != core.TData || size < 6000 {
				return false
			}
			big++
			return big <= 1+int(seed)%4
		}
		first := len(p.log)
		p.mail(from, 7500)
		p.run(time.Minute)
		done := false
		for _, x := range p.log[first:] {
			if x.f.Type == core.TStatus && x.from != from {
				list := x.f.Payload[8] == 0
				done = done || !list && !x.lost
				if list {
					lists++
				}
				if list && done {
					late++
				}
			}
		}
	}
	t.Logf("%d lists of missing pieces, %d of them after the receipt", lists, late)
	if late > 0 || lists == 0 {
		t.Errorf("%d of %d lists came after the receipt", late, lists)
	}
}

// TestBothAtOnce: both stations begin to send at the same moment, so that
// neither hears the other. On the air on 31 December 2026 their second tries
// met again in three rounds of six. They must meet once at most, and lengths
// that differ must not keep them meeting for long.
func TestBothAtOnce(t *testing.T) {
	for _, c := range []struct {
		chars, again int           // in how many rounds of 60 they may meet again
		limit        time.Duration // for nine in ten of the messages
	}{{60, 1, 30 * time.Second}, {7500, 1, 50 * time.Second}, {30000, 6, 120 * time.Second}} {
		var ds []time.Duration
		again := 0
		for seed := int64(1); seed <= 60; seed++ {
			p := settled(t, seed, 240, 60)
			first, start := len(p.log), p.l.Now()
			var it [2]*core.Item
			for i := range it {
				it[i], _ = p.node[i].Compose(p.node[1-i].Cfg.Call, "x", strings.Repeat("The quick brown fox. ", c.chars/21+1)[:c.chars])
			}
			for i := range it {
				p.until(10*time.Minute, func() bool { return it[i].Status == core.Delivered })
				ds = append(ds, p.l.Now().Sub(start))
			}
			met, last := 0, -time.Hour
			for i, x := range p.log[first:] {
				for _, y := range p.log[first+i+1:] {
					if x.from != y.from && y.at < x.until && x.at < y.until {
						if x.at > last+4*time.Second {
							met++
						}
						last = x.until
						break
					}
				}
			}
			if met > 1 {
				again++
			}
		}
		t.Logf("%d characters each way: %s; they met again in %d of 60", c.chars, spread(ds), again)
		if again > c.again || ds[len(ds)*9/10] > c.limit {
			t.Errorf("%d characters: met again in %d of 60, nine in ten within %v", c.chars, again, ds[len(ds)*9/10])
		}
	}
}

// TestSpeedFoundLate: the link tests before a long message are lost, so it
// starts in the sturdiest pieces. It must not stay so once the far station
// has answered and said how well it hears.
func TestSpeedFoundLate(t *testing.T) {
	for from := 0; from < 2; from++ {
		var ds []time.Duration
		for seed := int64(1); seed <= 40; seed++ {
			p := settled(t, seed, 960, 1)
			p.lose = func(by int, f *core.Frame, size int) bool { return f.Type == core.TProbe }
			ds = append(ds, p.mail(from, 30000))
		}
		t.Logf("sender %d: %s", from, spread(ds))
		if ds[len(ds)*9/10] > 90*time.Second {
			t.Errorf("sender %d stayed slow", from)
		}
	}
}

// TestCollisionKeepsSpeed: both stations begin at the same moment, round
// after round. Nothing but their own frames is in the way, so the speed must
// stay. Noise that loses pieces must still bring it down.
func TestCollisionKeepsSpeed(t *testing.T) {
	downs, fast, all := 0, 0, 0
	for seed := int64(1); seed <= 20; seed++ {
		p := settled(t, seed, 240, 60)
		var size [2]int // of each station's first piece, before anything was lost
		for round := 0; round < 6; round++ {
			first := len(p.log)
			var it [2]*core.Item
			for i := range it {
				it[i], _ = p.node[i].Compose(p.node[1-i].Cfg.Call, "x", strings.Repeat("The quick brown fox. ", 360)[:7500])
			}
			p.until(10*time.Minute, func() bool { return it[0].Status == core.Delivered && it[1].Status == core.Delivered })
			for _, x := range p.log[first:] {
				if x.f.Type == core.TData && x.f.Payload[8] == 0 {
					size[x.from] = max(size[x.from], x.size)
					all++
					if x.size == size[x.from] {
						fast++
					}
				}
			}
			// Less than the shortest time a step is left alone, so that
			// one that was given up shows in the next round.
			p.run(5 * time.Second)
		}
		for _, n := range p.node {
			for _, l := range n.Snapshot().Log {
				if strings.Contains(l.Text, "losing pieces") {
					downs++
				}
			}
		}
	}
	t.Logf("20 pairs, 6 rounds: %d steps down in the logs; %d of %d first pieces as fast as at the start", downs, fast, all)
	if fast*100 < all*98 {
		t.Errorf("the speed fell: %d of %d", fast, all)
	}
}
