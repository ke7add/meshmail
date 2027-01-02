package sim

import (
	"math/rand"
	"testing"
	"time"

	"meshmail/core"
)

// hfPair is two clouds that reach each other on HF only, each with another
// cloud on 2 m out of reach of the rest.
func hfPair(t *testing.T, seed int64) (b *bench, x, y map[string]*rig, far map[string]*rig) {
	b = newBench(t, seed)
	_, x = b.multi("QR1AAA", core.Backbone, on{"H", Site{}}, on{"V", Site{X: -30}})
	_, y = b.multi("QR2BBB", core.Backbone, on{"H", Site{X: 2}}, on{"V", Site{X: 30}})
	b.multi("QR3CCC", core.Backbone, on{"V", Site{X: -34}})
	_, far = b.multi("QR4DDD", core.Backbone, on{"V", Site{X: 34}})
	return
}

func route(n *core.Node, to string) (via string, ok bool) {
	for _, r := range n.Snapshot().Routes {
		if r.To.String() == to && !r.Lost {
			return r.Via.String(), true
		}
	}
	return "", false
}

// Route tables go over HF about once an hour, and still every cloud knows the
// way to every other, hears soon when one is gone, and when it is back.
func TestTablesRareOnHF(t *testing.T) {
	var tables, others int
	var gone, back, most time.Duration
	const seeds = 20
	for seed := int64(1); seed <= seeds; seed++ {
		b, x, y, far := hfPair(t, seed)
		c := b.n["QR3CCC"]
		if d, ok := b.until(40*time.Minute, func() bool { _, ok := route(c, "QR4DDD"); return ok }); !ok {
			t.Fatalf("seed %d: no route after %v", seed, d)
		}
		b.run(time.Hour)
		count := func() (r, o int) {
			for _, m := range []map[string]*rig{x, y} {
				for k, v := range m["H"].sent {
					if k == core.TRoute || k == core.TSeqReq || k == core.TDir {
						r += v
					} else {
						o += v
					}
				}
			}
			return
		}
		r0, o0 := count()
		b.run(10 * time.Hour)
		r1, o1 := count()
		tables, others = tables+r1-r0, others+o1-o0
		if _, ok := route(c, "QR4DDD"); !ok {
			t.Errorf("seed %d: route lost for no reason", seed)
		}
		far["V"].dead = true
		d, ok := b.until(2*time.Hour, func() bool { _, ok := route(c, "QR4DDD"); return !ok })
		if !ok || d > 50*time.Minute {
			t.Errorf("seed %d: loss known after %v", seed, d)
		}
		gone += d
		far["V"].dead = false
		d, ok = b.until(2*time.Hour, func() bool { _, ok := route(c, "QR4DDD"); return ok })
		if !ok || d > 30*time.Minute {
			t.Errorf("seed %d: back after %v", seed, d)
		}
		back, most = back+d, max(most, d)
	}
	t.Logf("on HF, two clouds together: %.1f routing frames and %.1f others an hour; loss known after %v, return after %v on average, %v at most",
		float64(tables)/10/seeds, float64(others)/10/seeds, (gone / seeds).Round(time.Second), (back / seeds).Round(time.Second), most.Round(time.Second))
}

// Clouds that reach each other on UHF send no tables on 2 m or HF.
func TestTablesByBand(t *testing.T) {
	b := newBench(t, 3)
	_, x := b.multi("QR1AAA", core.Backbone, on{"H", Site{}}, on{"V", Site{}}, on{"U", Site{}})
	_, y := b.multi("QR2BBB", core.Backbone, on{"H", Site{X: 2}}, on{"V", Site{X: 2}}, on{"U", Site{X: 2}})
	b.run(20 * time.Minute)
	n := func(k string) int { return x[k].sent[core.TRoute] + y[k].sent[core.TRoute] }
	u, v, h := n("U"), n("V"), n("H")
	b.run(3 * time.Hour)
	if n("U")-u < 20 || n("V") != v || n("H") != h {
		t.Errorf("tables: %d on UHF, %d on 2 m, %d on HF", n("U")-u, n("V")-v, n("H")-h)
	}
	x["U"].dead = true
	b.run(3 * time.Hour)
	if n("V") == v || n("H") != h {
		t.Errorf("with UHF gone: %d on 2 m, %d on HF", n("V")-v, n("H")-h)
	}
}

// A cloud that is restarted knows its routes and stations at once, also those
// that only an hourly table on HF would bring back.
func TestRoutesKept(t *testing.T) {
	for seed := int64(1); seed <= 10; seed++ {
		b := newBench(t, seed)
		dir := t.TempDir()
		st, err := core.OpenStore(dir)
		if err != nil {
			t.Fatal(err)
		}
		h, v := b.a.Radio("H", Site{}, true), b.a.Radio("V", Site{X: -30}, true)
		start := func() *core.Node {
			r := &rig{Radio: h, l: b.l, hf: true, rng: rand.New(rand.NewSource(seed)), sent: map[core.Type]int{}}
			n := core.NewNode(b.l, core.Config{Call: core.MustAddr("QR1AAA"), Role: core.Backbone, Mailbox: true, Wide: true, HopLimit: 8}, st,
				[]core.Port{{Name: "H", Modem: r}, {Name: "V", Modem: v}}, seed+b.l.Now().Unix())
			b.n["QR1AAA"] = n
			n.Start()
			return n
		}
		n := start()
		b.multi("QR2BBB", core.Backbone, on{"H", Site{X: 2}}, on{"V", Site{X: 30}})
		b.multi("QR4DDD", core.Backbone, on{"V", Site{X: 34}})
		b.multi("QK1AAA", core.Client, on{"V", Site{X: -32}})
		b.multi("QK4DDD", core.Client, on{"V", Site{X: 36}})
		b.run(2 * time.Hour)
		if _, ok := route(n, "QR4DDD"); !ok {
			t.Fatalf("seed %d: no route to begin with", seed)
		}
		n.Stop()
		b.run(2 * time.Minute)
		n = start()
		if via, ok := route(n, "QR4DDD"); !ok || via != "QR2BBB" {
			t.Errorf("seed %d: after a restart the route is by %q", seed, via)
		}
		it := b.send("QK1AAA", "QK4DDD", "after the restart")
		// The mail gets there at once. The receipt may have to wait for the next
		// table over HF, three minutes after the last.
		if d, ok := b.until(8*time.Minute, func() bool { return it.Status == core.Delivered }); !ok {
			t.Errorf("seed %d: not delivered after %v: %s", seed, d, steps(it))
		}
		// After a day it must learn them afresh.
		n.Stop()
		b.run(24 * time.Hour)
		if _, ok := route(start(), "QR4DDD"); ok {
			t.Errorf("seed %d: still trusts a route from yesterday", seed)
		}
	}
}

// Of two ways with the same number of hops, the quicker is taken: mail from
// one end to the other goes by the cloud whose links carry wide frames.
func TestQuickerRoute(t *testing.T) {
	good := 0
	for seed := int64(1); seed <= 20; seed++ {
		b := newBench(t, seed)
		for i, c := range []string{"QR1AAA", "QR2SLO", "QR3QCK", "QR4ZZZ"} {
			st, _ := core.OpenStore("")
			b.st[c] = st
			var ps []core.Port
			for _, band := range [][]string{{"V"}, {"V", "W"}, {"V", "W"}, {"W"}}[i] {
				ps = append(ps, core.Port{Name: band, Modem: b.a.Radio(band, Site{X: float64(i)}, c != "QR2SLO")})
			}
			n := core.NewNode(b.l, core.Config{Call: core.MustAddr(c), Role: core.Backbone, Mailbox: true, Wide: c != "QR2SLO", HopLimit: 8}, st, ps, seed*11+int64(i))
			b.n[c] = n
			n.Start()
		}
		b.run(3 * time.Hour)
		if via, _ := route(b.n["QR1AAA"], "QR4ZZZ"); via == "QR3QCK" {
			good++
		}
	}
	t.Logf("%d of 20 by the quicker cloud", good)
	if good < 18 {
		t.Error("the slower way is taken too often")
	}
}

// However links come and go, and with clouds of 0.3.27 among them or not, no
// two clouds ever send mail for a third round in a circle.
func TestNoLoops(t *testing.T) {
	checks, known := 0, 0
	for seed := int64(1); seed <= 40; seed++ {
		b := newBench(t, seed)
		rng := rand.New(rand.NewSource(seed * 101))
		var calls []string
		var rs []*rig
		for i := 0; i < 7; i++ {
			c := "QR" + string(rune('1'+i)) + "AAA"
			calls = append(calls, c)
			wide := float64(12 + seed%3*6)
			x, y := rng.Float64()*wide, rng.Float64()*wide
			ons := []on{{"V", Site{X: x, Y: y}}}
			if i%2 == 0 {
				ons = append(ons, on{"U", Site{X: x, Y: y}})
			}
			if i%3 == 0 {
				ons = append(ons, on{"H", Site{X: x / 4, Y: y / 4}})
			}
			_, m := b.multi(c, core.Backbone, ons...)
			for _, k := range []string{"V", "U", "H"} {
				if m[k] != nil {
					rs = append(rs, m[k])
				}
			}
		}
		for i := 0; i < 360; i++ {
			b.run(time.Minute)
			if i%7 == 0 {
				r := rs[rng.Intn(len(rs))]
				r.dead, r.loss = rng.Intn(3) == 0, []float64{0, 0, 0.3, 0.5}[rng.Intn(4)]
			}
			next := map[string]map[string]string{}
			for _, c := range calls {
				next[c] = map[string]string{}
				for _, r := range b.n[c].Snapshot().Routes {
					if !r.Lost {
						next[c][r.To.String()] = r.Via.String()
					}
				}
			}
			for _, from := range calls {
				for _, to := range calls {
					at, hops := from, 0
					for at != to && next[at][to] != "" && hops < 9 {
						at, hops = next[at][to], hops+1
					}
					if checks++; at == to && hops > 0 {
						known++
					}
					if hops >= 9 {
						t.Fatalf("seed %d, minute %d: mail from %s to %s goes in circles", seed, i, from, to)
					}
				}
			}
		}
	}
	t.Logf("%d looks, %d with a whole way through", checks, known)
}
