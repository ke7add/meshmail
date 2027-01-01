package sim

import (
	"testing"
	"time"

	"meshmail/core"
)

// far is a simulated radio that says it is on HF: the same frames, but each
// holds the channel longer. It can be taken away, as when it is unplugged.
type far struct {
	*Radio
	l    *core.Loop
	down bool
	sent int
	on   func(bool)
}

func (f *far) LongRange() bool { return true }
func (f *far) Up() bool        { return !f.down }
func (f *far) Slack() time.Duration {
	return time.Second
}
func (f *far) Airtime(n int, wide bool) time.Duration { return 3 * core.Airtime(n, wide) }
func (f *far) Send(b []byte, wide bool, done func()) {
	f.sent++
	if f.on != nil {
		f.on(true)
	}
	// What is heard is heard at the end, as on a real radio.
	f.l.After(2*core.Airtime(len(b), wide), func() {
		f.Radio.Send(b, wide, func() {
			if f.on != nil {
				f.on(false)
			}
			done()
		})
	})
}

// near is the plain radio beside it.
type near struct {
	*Radio
	down bool
	sent int
	on   func(bool)
}

func (r *near) Up() bool { return !r.down }
func (r *near) Send(b []byte, wide bool, done func()) {
	r.sent++
	if r.on != nil {
		r.on(true)
	}
	r.Radio.Send(b, wide, func() {
		if r.on != nil {
			r.on(false)
		}
		done()
	})
}

type pair struct {
	n *core.Node
	v *near
	h *far
}

func (b *bench) two(call string, role core.Role, x float64, turns bool) *pair {
	p := &pair{v: &near{Radio: b.a.Radio("V", Site{X: x}, true)}, h: &far{Radio: b.a.Radio("H", Site{X: x}, true), l: b.l}}
	st, err := core.OpenStore("")
	if err != nil {
		b.t.Fatal(err)
	}
	b.st[call] = st
	p.n = core.NewNode(b.l, core.Config{Call: core.MustAddr(call), Role: role, Mailbox: role != core.Client, Wide: true, HopLimit: 8}, st,
		[]core.Port{{Name: "V", Modem: p.v, Turns: turns}, {Name: "H", Modem: p.h, Turns: turns}}, b.seed*977+7)
	b.n[call] = p.n
	p.n.Start()
	return p
}

// Where both radios reach, mail goes by the quicker one. When that one is
// taken away, or told to be quiet, it goes by HF.
func TestQuickerRadio(t *testing.T) {
	for _, how := range []string{"down", "muted"} {
		b := newBench(t, 5)
		x, y := b.two("QK1AAA", core.Client, 0, false), b.two("QK2BBB", core.Client, 2, false)
		b.run(3 * time.Minute)
		h := x.h.sent
		it := b.send("QK1AAA", "QK2BBB", "by VHF")
		if _, ok := b.until(3*time.Minute, func() bool { return it.Status == core.Delivered }); !ok {
			t.Fatal("not delivered: ", steps(it))
		}
		if x.h.sent != h {
			t.Errorf("%d frames went by HF though VHF is quicker", x.h.sent-h)
		}
		v := x.v.sent
		if how == "down" {
			x.v.down = true
		} else {
			x.n.SetPortTx(0, false)
			b.run(2 * time.Minute)
			v = x.v.sent
		}
		it = b.send("QK1AAA", "QK2BBB", "by HF")
		if _, ok := b.until(5*time.Minute, func() bool { return it.Status == core.Delivered }); !ok {
			t.Fatal(how+", not delivered: ", steps(it))
		}
		if x.v.sent != v {
			t.Errorf("%s: %d frames sent on that radio", how, x.v.sent-v)
		}
		_ = y
	}
}

// Radios that take turns never send together, and mail still moves both ways.
func TestTakeTurns(t *testing.T) {
	b := newBench(t, 6)
	c := b.two("QK1CLD", core.Area, 0, true)
	busy, clash := 0, 0
	on := func(yes bool) {
		if yes {
			if busy++; busy > 1 {
				clash++
			}
		} else {
			busy--
		}
	}
	c.v.on, c.h.on = on, on
	b.add("QK2VHF", core.Client, 2, 0, "V")
	b.add("QK4VHF", core.Client, 0, 2, "V")
	p := b.two("QK3HFR", core.Client, 2, false)
	p.n.SetPortTx(0, false)
	p.v.down = true
	b.run(5 * time.Minute)
	its := []*core.Item{b.send("QK2VHF", "QK3HFR", "up"), b.send("QK4VHF", "QK2VHF", "across"), b.send("QK3HFR", "QK4VHF", "down")}
	for _, it := range its {
		if _, ok := b.until(20*time.Minute, func() bool { return it.Status == core.Delivered }); !ok {
			t.Error("not delivered: ", steps(it))
		}
	}
	if clash > 0 {
		t.Errorf("both radios sent at once %d times", clash)
	}
}

// Positions stay off HF, and do not pile up because of it.
func TestNoPositionsOnHF(t *testing.T) {
	b := newBench(t, 7)
	x := b.two("QK1AAA", core.Client, 0, false)
	b.run(time.Minute)
	x.n.SharePosition(share(1))
	v, h := x.v.sent, x.h.sent
	b.run(20 * time.Minute)
	if x.v.sent == v {
		t.Error("no position on VHF")
	}
	calls := x.h.sent - h // hellos only: no more than VHF's less its reports
	if calls >= x.v.sent-v {
		t.Errorf("%d frames on HF, %d on VHF", calls, x.v.sent-v)
	}
}

// A muted radio never sends, from the start on.
func TestMutedFromStart(t *testing.T) {
	b := newBench(t, 8)
	v, h := &near{Radio: b.a.Radio("V", Site{}, true)}, &far{Radio: b.a.Radio("H", Site{}, true), l: b.l}
	st, _ := core.OpenStore("")
	n := core.NewNode(b.l, core.Config{Call: core.MustAddr("QK1AAA"), Role: core.Area, Mailbox: true, HopLimit: 8}, st, []core.Port{{Name: "V", Modem: v}, {Name: "H", Modem: h, TxOff: true}}, 1)
	n.Start()
	b.two("QK2BBB", core.Client, 2, false)
	b.run(15 * time.Minute)
	if h.sent != 0 || v.sent == 0 {
		t.Errorf("sent %d muted, %d not", h.sent, v.sent)
	}
	n.SetPortTx(1, true)
	b.run(time.Minute)
	if h.sent == 0 {
		t.Error("stayed quiet after the switch")
	}
}
