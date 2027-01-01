package sim

import (
	"math/rand"
	"slices"
	"testing"
	"time"

	"meshmail/core"
)

// rig is a simulated radio on one of a station's bands. Its antenna can be
// taken off (dead), and it can lose a share of what it sends and hears.
type rig struct {
	*Radio
	l    *core.Loop
	hf   bool
	dead bool
	loss float64
	rng  *rand.Rand
	sent map[core.Type]int
}

func (r *rig) LongRange() bool { return r.hf }
func (r *rig) Slack() time.Duration {
	if r.hf {
		return time.Second
	}
	return 0
}
func (r *rig) Airtime(n int, wide bool) time.Duration {
	if r.hf {
		return 3 * core.Airtime(n, wide)
	}
	return core.Airtime(n, wide)
}
func (r *rig) Send(b []byte, wide bool, done func()) {
	if f, err := core.Decode(b); err == nil {
		r.sent[f.Type]++
	}
	if r.dead || r.rng.Float64() < r.loss {
		r.l.After(r.Airtime(len(b), wide), done)
		return
	}
	if !r.hf {
		r.Radio.Send(b, wide, done)
		return
	}
	r.l.After(2*core.Airtime(len(b), wide), func() { r.Radio.Send(b, wide, done) })
}
func (r *rig) SetReceiver(f func(core.Rx)) {
	r.Radio.SetReceiver(func(rx core.Rx) {
		if !r.dead && r.rng.Float64() >= r.loss {
			f(rx)
		}
	})
}

type on struct {
	band string
	at   Site
}

var groups = map[string]core.Band{"U": core.BandUHF, "V": core.BandHigh, "L": core.BandLow, "H": core.BandHF}

func (b *bench) multi(call string, role core.Role, ons ...on) (*core.Node, map[string]*rig) {
	st, err := core.OpenStore("")
	if err != nil {
		b.t.Fatal(err)
	}
	b.st[call] = st
	rs := map[string]*rig{}
	var ps []core.Port
	for i, o := range ons {
		r := &rig{Radio: b.a.Radio(o.band, o.at, true), l: b.l, hf: o.band == "H", rng: rand.New(rand.NewSource(b.seed*31 + int64(i) + int64(len(b.st))*7)), sent: map[core.Type]int{}}
		rs[o.band] = r
		ps = append(ps, core.Port{Name: o.band, Modem: r, Band: groups[o.band]})
	}
	n := core.NewNode(b.l, core.Config{Call: core.MustAddr(call), Role: role, Mailbox: role != core.Client, Wide: true, HopLimit: 8}, st, ps, b.seed*977+7)
	b.n[call] = n
	n.Start()
	return n, rs
}

// mail sends a message and says which radios of the sender carried it, and
// how long it took.
func (b *bench) mail(from, to string, rs map[string]*rig, max time.Duration) (used []string, took time.Duration, ok bool, it *core.Item) {
	was := map[string]int{}
	for k, r := range rs {
		was[k] = r.sent[core.TData]
	}
	it = b.send(from, to, "hello")
	took, ok = b.until(max, func() bool { return it.Status == core.Delivered })
	for k, r := range rs {
		if r.sent[core.TData] > was[k] {
			used = append(used, k)
		}
	}
	slices.Sort(used)
	return
}

// Mail takes the highest band that works, whatever order the radios are
// listed in. It moves down as bands fail, and back up as they recover.
func TestBandOrder(t *testing.T) {
	for seed := int64(1); seed <= 20; seed++ {
		b := newBench(t, seed)
		var all []on
		for _, k := range []string{"H", "L", "V", "U"} {
			all = append(all, on{k, Site{X: 0}})
		}
		_, a := b.multi("QK1AAA", core.Client, all...)
		for i := range all {
			all[i].at.X = 2
		}
		b.multi("QK2BBB", core.Client, all...)
		b.run(3 * time.Minute)
		order := []string{"U", "V", "L", "H"}
		for i, k := range order {
			// The first message finds out, the next goes straight there.
			_, took, ok, it := b.mail("QK1AAA", "QK2BBB", a, 10*time.Minute)
			if !ok || took > 4*time.Minute {
				t.Errorf("seed %d, %s: delivered %v after %v: %s", seed, k, ok, took, steps(it))
			}
			used, took, ok, it := b.mail("QK1AAA", "QK2BBB", a, 5*time.Minute)
			if !ok || !slices.Equal(used, []string{k}) {
				t.Errorf("seed %d, %s should be next, used %v, delivered %v after %v: %s", seed, k, used, ok, took, steps(it))
			}
			if i < 3 {
				a[k].dead = true
			}
		}
		for _, k := range []string{"L", "V", "U"} {
			a[k].dead = false
			b.run(40 * time.Minute)
			if used, _, ok, it := b.mail("QK1AAA", "QK2BBB", a, 5*time.Minute); !ok || !slices.Equal(used, []string{k}) {
				t.Errorf("seed %d, back on %s, used %v: %s", seed, k, used, steps(it))
			}
		}
	}
}

// A band that loses most frames is left for the next, without the mail
// stopping, and is not tried over and over.
func TestPoorBandIsLeft(t *testing.T) {
	lost, tries := 0, 0
	for seed := int64(1); seed <= 20; seed++ {
		b := newBench(t, seed)
		_, a := b.multi("QK1AAA", core.Client, on{"U", Site{}}, on{"V", Site{}})
		b.multi("QK2BBB", core.Client, on{"U", Site{X: 2}}, on{"V", Site{X: 2}})
		b.run(3 * time.Minute)
		a["U"].loss = 0.6
		for i := 0; i < 6; i++ {
			if _, _, ok, it := b.mail("QK1AAA", "QK2BBB", a, 10*time.Minute); !ok {
				t.Errorf("seed %d: %s", seed, steps(it))
			}
		}
		for i := 0; i < 10; i++ {
			used, _, _, _ := b.mail("QK1AAA", "QK2BBB", a, 10*time.Minute)
			if tries++; slices.Contains(used, "U") {
				lost++
			}
			b.run(3 * time.Minute)
		}
	}
	t.Logf("%d of %d later messages went by the poor band", lost, tries)
	if lost > tries/4 {
		t.Errorf("%d of %d later messages still went by the poor band", lost, tries)
	}
}

// Two stations that reach each other only on HF, with a cloud between them on
// 2 m: mail goes by the cloud. When the cloud loses one of them, it goes by HF.
func TestCloudBeforeHF(t *testing.T) {
	for seed := int64(1); seed <= 20; seed++ {
		b := newBench(t, seed)
		b.multi("QK9CLD", core.Area, on{"V", Site{}})
		_, x := b.multi("QK1AAA", core.Client, on{"H", Site{}}, on{"V", Site{X: -5}})
		_, y := b.multi("QK2BBB", core.Client, on{"H", Site{X: 2}}, on{"V", Site{X: 5}})
		b.run(25 * time.Minute) // two calls: each then knows the other's cloud
		used, took, ok, it := b.mail("QK1AAA", "QK2BBB", x, 10*time.Minute)
		if !ok || !slices.Equal(used, []string{"V"}) || y["H"].sent[core.TStatus] > 0 {
			t.Errorf("seed %d: used %v, delivered %v after %v: %s", seed, used, ok, took, steps(it))
		}
		y["V"].dead = true
		used, took, ok, it = b.mail("QK1AAA", "QK2BBB", x, 20*time.Minute)
		if !ok || !slices.Contains(used, "H") {
			t.Errorf("seed %d, one cut off from the cloud: used %v, delivered %v after %v: %s", seed, used, ok, took, steps(it))
		}
	}
}

// A cloud on a higher band is home, even if one on HF is stronger.
func TestHomeByBand(t *testing.T) {
	for seed := int64(1); seed <= 20; seed++ {
		b := newBench(t, seed)
		b.multi("QK8HFC", core.Area, on{"H", Site{X: 0.5}})
		_, v := b.multi("QK9VHF", core.Area, on{"V", Site{X: 5}})
		n, _ := b.multi("QK1AAA", core.Client, on{"H", Site{}}, on{"V", Site{}})
		b.run(8 * time.Minute)
		if n.Home().String() != "QK9VHF" {
			t.Errorf("seed %d: home is %s", seed, n.Home())
		}
		v["V"].dead = true
		b.run(50 * time.Minute)
		if n.Home().String() != "QK8HFC" {
			t.Errorf("seed %d: with the VHF cloud gone home is %s", seed, n.Home())
		}
	}
}

// Clouds that reach each other on HF pass mail by way of a third on VHF.
func TestCloudsBeforeHF(t *testing.T) {
	for seed := int64(1); seed <= 10; seed++ {
		b := newBench(t, seed)
		_, x := b.multi("QK1AAA", core.Backbone, on{"H", Site{}}, on{"V", Site{X: -5}})
		b.multi("QK2BBB", core.Backbone, on{"V", Site{}})
		b.multi("QK3CCC", core.Backbone, on{"H", Site{X: 2}}, on{"V", Site{X: 5}})
		b.run(90 * time.Minute)
		used, took, ok, it := b.mail("QK1AAA", "QK3CCC", x, 10*time.Minute)
		if !ok || !slices.Equal(used, []string{"V"}) {
			t.Errorf("seed %d: used %v, delivered %v after %v: %s", seed, used, ok, took, steps(it))
		}
	}
}
