package sim

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"meshmail/core"
)

type bench struct {
	t    *testing.T
	l    *core.Loop
	a    *Air
	n    map[string]*core.Node
	r    map[string][]*Radio
	st   map[string]*core.Store
	cfg  map[string]func() *core.Node
	old  bool // those added now send and read mail as an older version
	seed int64
}

var t0 = time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)

func newBench(t *testing.T, seed int64) *bench {
	l := core.NewLoop(t0)
	return &bench{t, l, NewAir(l, seed), map[string]*core.Node{}, map[string][]*Radio{}, map[string]*core.Store{}, map[string]func() *core.Node{}, false, seed}
}

func (b *bench) add(call string, role core.Role, x, y float64, bands ...string) *core.Node {
	b.st[call], _ = core.OpenStore("")
	seed := int64(len(b.st))*7919 + b.seed*104729
	old := b.old
	b.cfg[call] = func() *core.Node {
		var ps []core.Port
		b.r[call] = nil
		for _, bd := range bands {
			r := b.a.Radio(bd, Site{x, y, int(role)}, true)
			b.r[call] = append(b.r[call], r)
			ps = append(ps, core.Port{Name: bd, Modem: r})
		}
		seed++
		n := core.NewNode(b.l, core.Config{Call: core.MustAddr(call), Role: role, Wide: true, Mailbox: role != core.Client, HopLimit: 8, Plain: old}, b.st[call], ps, seed)
		n.Start()
		return n
	}
	b.n[call] = b.cfg[call]()
	return b.n[call]
}
func (b *bench) off(call string) {
	b.n[call].Stop()
	for _, r := range b.r[call] {
		r.Close()
	}
}
func (b *bench) on(call string)      { b.n[call] = b.cfg[call]() }
func (b *bench) run(d time.Duration) { b.l.RunUntil(b.l.Now().Add(d)) }
func (b *bench) dump(calls ...string) {
	for _, c := range calls {
		sn := b.n[c].Snapshot()
		for _, nb := range sn.Neighbors {
			b.t.Logf("%s knows %s as %s, signed %v, home %s, down %v", c, nb.Call, nb.Role, nb.Signed, nb.Home, nb.Down)
		}
		b.t.Logf("%s refused %d unsigned or badly signed frames", c, sn.Unproven)
		for _, l := range b.n[c].Log {
			b.t.Logf("%s %s: %s", c, l.At.Sub(t0).Round(time.Second), l.Text)
		}
	}
}

const warm = 35 * time.Minute

func region(t *testing.T, seed int64) *bench { return region0(t, seed, warm) }

func region0(t *testing.T, seed int64, warm time.Duration) *bench {
	b := newBench(t, seed)
	for _, s := range Practice {
		var bands []string
		switch s.Role {
		case core.Client:
			bands = []string{Local}
		case core.Area:
			bands = []string{Local, Trunk}
		default:
			bands = []string{Trunk}
		}
		if s.Off {
			continue
		}
		b.add(s.Call, s.Role, s.X, s.Y, bands...)
	}
	b.add("QK4YOU", core.Client, Places[0].X, Places[0].Y, Local)
	b.run(warm)
	return b
}

func (b *bench) send(from, to, body string) *core.Item {
	b.t.Helper()
	it, err := b.n[from].Compose(core.MustAddr(to), "test", body)
	if err != nil {
		b.t.Fatal(err)
	}
	return it
}
func (b *bench) until(d time.Duration, f func() bool) (time.Duration, bool) {
	s := b.l.Now()
	for b.l.Now().Sub(s) < d {
		if f() {
			return b.l.Now().Sub(s), true
		}
		b.run(time.Second)
	}
	return d, f()
}
func (b *bench) held(at, to string) bool {
	for _, it := range b.st[at].List(core.Held) {
		if it.Mail.To.String() == to {
			return true
		}
	}
	return false
}
func (b *bench) inbox(call string) int { return len(b.st[call].List(core.Inbox)) }

func steps(it *core.Item) string {
	var s []string
	for _, x := range it.Steps {
		s = append(s, x.At.Sub(t0).Round(time.Second).String()+" "+x.Text)
	}
	return strings.Join(s, " | ")
}

func TestAcrossRegion(t *testing.T) {
	for seed := int64(1); seed <= 20; seed++ {
		b := region(t, seed)
		it := b.send("QK4YOU", "QK7PAL", "Hello from the far side of the hills.")
		got, ok := b.until(10*time.Minute, func() bool { return b.inbox("QK7PAL") == 1 })
		done, ok2 := b.until(10*time.Minute, func() bool { return it.Status == core.Delivered })
		if !ok || !ok2 {
			b.dump("QK4YOU", "QR1VAL", "QB1WST", "QB2MID", "QB3EST", "QR3BAY", "QK7PAL")
			t.Fatalf("seed %d: arrived %v receipt %v: %s", seed, ok, ok2, steps(it))
		}
		t.Logf("seed %d arrived after %v, receipt %v later", seed, got, done)
	}
}

func TestLongMessage(t *testing.T) {
	for seed := int64(1); seed <= 5; seed++ {
		b := region(t, seed)
		body := strings.Repeat("0123456789", 800)
		it := b.send("QK4YOU", "QK7PAL", body)
		d, ok := b.until(40*time.Minute, func() bool { return it.Status == core.Delivered })
		if !ok || b.st["QK7PAL"].List(core.Inbox)[0].Mail.Body != body {
			t.Fatalf("seed %d: %s", seed, steps(it))
		}
		t.Logf("8,000 characters and receipt: %v", d)
	}
}

func TestHeldForSleepingStation(t *testing.T) {
	for seed := int64(1); seed <= 20; seed++ {
		b := region(t, seed)
		b.off("QK7PAL")
		it := b.send("QK4YOU", "QK7PAL", "Read this when you are back.")
		if _, ok := b.until(20*time.Minute, func() bool { return it.Status == core.AtMailbox }); !ok {
			b.dump("QK4YOU", "QR3BAY")
			t.Fatalf("seed %d not held: %s", seed, steps(it))
		}
		if it.HeldAt.String() != "QR3BAY" {
			t.Errorf("seed %d held at %s", seed, it.HeldAt)
		}
		b.run(3 * time.Hour)
		b.on("QK7PAL")
		d, ok := b.until(20*time.Minute, func() bool { return it.Status == core.Delivered })
		// The receipt can overtake the mailbox's own confirmation.
		let, gone := b.until(5*time.Minute, func() bool { return !b.held("QR3BAY", "QK7PAL") })
		if let > 0 {
			t.Logf("seed %d mailbox let go %v after the receipt", seed, let)
		}
		if !ok || !gone || b.inbox("QK7PAL") != 1 {
			b.dump("QR3BAY", "QK7PAL")
			t.Fatalf("seed %d not delivered on return: %s", seed, steps(it))
		}
		t.Logf("seed %d receipt %v after it came back", seed, d)
	}
}

func TestRepeaterFailure(t *testing.T) {
	for seed := int64(1); seed <= 20; seed++ {
		b := region(t, seed)
		b.off("QB2MID")
		it := b.send("QK4YOU", "QK7PAL", "Go round the other way.")
		d, ok := b.until(30*time.Minute, func() bool { return it.Status == core.Delivered })
		if !ok {
			b.dump("QK4YOU", "QB1WST", "QB4STH", "QB3EST")
			t.Fatalf("seed %d: %s", seed, steps(it))
		}
		t.Logf("seed %d delivered in %v around the failure", seed, d)
	}
}

func TestMailboxRestart(t *testing.T) {
	b := region(t, 3)
	b.off("QK7PAL")
	it := b.send("QK4YOU", "QK7PAL", "Kept through a power cut.")
	b.until(20*time.Minute, func() bool { return it.Status == core.AtMailbox })
	b.off("QR3BAY")
	b.run(5 * time.Minute)
	b.on("QR3BAY")
	b.run(5 * time.Minute)
	b.on("QK7PAL")
	if _, ok := b.until(30*time.Minute, func() bool { return it.Status == core.Delivered }); !ok {
		b.dump("QR3BAY", "QK7PAL")
		t.Fatal(steps(it))
	}
}

func TestNoBackbone(t *testing.T) {
	for seed := int64(1); seed <= 10; seed++ {
		b := newBench(t, seed)
		b.add("QA1AAA", core.Area, 0, 0, Local)
		b.add("QA2BBB", core.Area, 25, 0, Local)
		b.add("QK1ONE", core.Client, -15, 0, Local)
		b.add("QK2TWO", core.Client, 40, 0, Local)
		b.run(12 * time.Minute)
		it := b.send("QK1ONE", "QK2TWO", "No backbone here.")
		d, ok := b.until(30*time.Minute, func() bool { return it.Status == core.Delivered })
		if !ok {
			b.dump("QK1ONE", "QA1AAA", "QA2BBB", "QK2TWO")
			t.Fatalf("seed %d: %s", seed, steps(it))
		}
		t.Logf("seed %d: %v", seed, d)
	}
}

func TestMoves(t *testing.T) {
	b := region(t, 5)
	b.off("QK7PAL")
	it := b.send("QK4YOU", "QK7PAL", "Follow me.")
	b.until(20*time.Minute, func() bool { return it.Status == core.AtMailbox })
	s := b.st["QK7PAL"]
	b.add("QK7PAL", core.Client, 62, 54, Local) // now near the middle repeater
	*b.st["QK7PAL"] = *s
	d, ok := b.until(5*time.Hour, func() bool { return it.Status == core.Delivered })
	if !ok {
		b.dump("QR3BAY", "QR2RIV", "QK7PAL")
		t.Fatal(steps(it))
	}
	t.Logf("followed after %v", d)
}

func TestHopLimit(t *testing.T) {
	b := region(t, 2)
	b.n["QK4YOU"].SetHopLimit(5) // the path takes 6
	it := b.send("QK4YOU", "QK7PAL", "Too far")
	if _, ok := b.until(40*time.Minute, func() bool { return it.Status == core.Delivered }); !ok {
		t.Fatal(steps(it))
	}
	// It has to go by way of a mailbox, which starts a fresh count.
	if s := steps(it); !strings.Contains(s, "longer than the hop limit") || !strings.Contains(s, "mailbox at") {
		t.Fatal(s)
	}
}

func TestTransmitOff(t *testing.T) {
	b := region(t, 2)
	n := b.n["QK4YOU"]
	n.SetTx(false)
	b.run(time.Minute)
	sent := n.Sent
	it := b.send("QK4YOU", "QK7SAM", "x")
	b.run(2 * time.Hour)
	if n.Sent != sent || it.Status == core.Delivered {
		t.Fatal("transmitted while switched off")
	}
	n.SetTx(true)
	b.on2("QK7SAM")
	if _, ok := b.until(30*time.Minute, func() bool { return it.Status == core.Delivered || it.Status == core.AtMailbox }); !ok {
		t.Fatal(steps(it))
	}
}
func (b *bench) on2(string) {}

func TestExpiry(t *testing.T) {
	b := region(t, 4)
	b.off("QK7PAL")
	it := b.send("QK4YOU", "QK7PAL", "never read")
	b.run(15 * 24 * time.Hour)
	if it.Status != core.Expired || len(b.st["QR3BAY"].List(core.Held)) != 0 {
		t.Fatal(steps(it))
	}
	t.Log(steps(it))
}

func TestLossy(t *testing.T) {
	okc := 0
	for seed := int64(1); seed <= 20; seed++ {
		b := region(t, seed)
		b.a.Loss = 0.3
		it := b.send("QK4YOU", "QK7PAL", "Through the noise.")
		if d, ok := b.until(60*time.Minute, func() bool { return it.Status == core.Delivered }); ok {
			okc++
			t.Log(d)
		} else {
			t.Log("FAILED ", steps(it))
		}
		if b.inbox("QK7PAL") > 1 {
			t.Fatal("duplicate shown")
		}
	}
	if okc < 20 {
		t.Fatal(okc, "of 20 delivered at 30% loss")
	}
}

func TestBusy(t *testing.T) {
	b := region(t, 9)
	var its []*core.Item
	who := []string{"QK4YOU", "QK7PAL", "QK7JOE"}
	for i := 0; i < 30; i++ {
		f := who[i%3]
		its = append(its, b.send(f, who[(i+1+i/3%2)%3], fmt.Sprint("message ", i)))
		b.run(45 * time.Second)
	}
	b.run(3 * time.Hour)
	n := 0
	for _, it := range its {
		if it.Status == core.Delivered {
			n++
		} else {
			t.Log(steps(it))
		}
	}
	t.Logf("%d of 30 delivered, %d frames, %d collisions", n, b.a.Frames, b.a.Collisions)
	if n != 30 || b.inbox("QK4YOU")+b.inbox("QK7PAL")+b.inbox("QK7JOE") != 30 {
		t.Fatal("lost or doubled")
	}
}

func TestQuietNetworkLoad(t *testing.T) {
	b := region(t, 1)
	b.run(time.Hour)
	s := b.a.Airtime
	b.run(24 * time.Hour)
	t.Logf("a quiet day uses %.1f%% of one channel, all stations added up", (b.a.Airtime-s).Seconds()/864)
}

// Everything switched on at the same moment, and a message sent a minute later.
func TestColdStart(t *testing.T) {
	var worst time.Duration
	for seed := int64(1); seed <= 40; seed++ {
		b := region0(t, seed, time.Minute)
		it := b.send("QK4YOU", "QK7PAL", "Is anyone there yet?")
		d, ok := b.until(90*time.Minute, func() bool { return it.Status == core.Delivered })
		if !ok {
			t.Errorf("seed %d: %s", seed, steps(it))
		}
		worst = max(worst, d)
	}
	t.Log("slowest receipt after a cold start: ", worst)
}
