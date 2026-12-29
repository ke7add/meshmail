package sim

import (
	"sort"
	"testing"
	"time"

	"meshmail/core"
)

// firstUse does what the program does: the region runs for a while, then a
// new station appears and its owner writes a message soon after.
func firstUse(t *testing.T, seed int64, place int, warm, wait time.Duration) (*bench, *core.Item) {
	b := newBench(t, seed)
	for _, s := range Practice {
		if !s.Off {
			b.add(s.Call, s.Role, s.X, s.Y, Bands(s.Role)...)
		}
	}
	b.run(warm)
	b.add("QK4YOU", core.Client, Places[place].X, Places[place].Y, Local)
	b.run(wait)
	return b, b.send("QK4YOU", "QK7PAL", "My first message.")
}

func TestFirstUse(t *testing.T) {
	for _, place := range []int{0, 1, 2, 3} {
		for _, wait := range []time.Duration{0, 5 * time.Second, 20 * time.Second, time.Minute, 3 * time.Minute} {
			var ds []time.Duration
			held := 0
			for seed := int64(1); seed <= 60; seed++ {
				b, it := firstUse(t, seed, place, 40*time.Minute, wait)
				h := false
				d, ok := b.until(10*time.Minute, func() bool { h = h || it.Status == core.AtMailbox; return it.Status == core.Delivered })
				if !ok {
					t.Errorf("place %d wait %v seed %d: %s", place, wait, seed, steps(it))
				}
				if h {
					held++
				}
				ds = append(ds, d)
			}
			sort.Slice(ds, func(i, j int) bool { return ds[i] < ds[j] })
			t.Logf("place %d wait %v: median %v, 90%% %v, worst %v, held %d of 60", place, wait, ds[30], ds[54], ds[59], held)
			if held > 3 {
				t.Errorf("place %d wait %v: %d of 60 first messages were held", place, wait, held)
			}
		}
	}
}

// A neighbour comes back, collects its mail, and the next message goes out
// while the repeaters are still telling each other about it.
func TestAfterReturn(t *testing.T) {
	var worst time.Duration
	for seed := int64(1); seed <= 100; seed++ {
		b, _ := firstUse(t, seed, 0, 40*time.Minute, 30*time.Second)
		s := b.send("QK4YOU", "QK7SAM", "For when you are back.")
		b.run(100 * time.Second)
		b.add("QK7SAM", core.Client, -12, 22, Local)
		if _, ok := b.until(20*time.Minute, func() bool { return s.Status == core.Delivered }); !ok {
			t.Fatalf("seed %d: %s", seed, steps(s))
		}
		it := b.send("QK4YOU", "QK7PAL", "Second message.")
		d, ok := b.until(10*time.Minute, func() bool { return it.Status == core.Delivered })
		if !ok {
			t.Errorf("seed %d: %s", seed, steps(it))
		}
		worst = max(worst, d)
	}
	t.Log("slowest: ", worst)
}

// A radio switched on in the middle of someone's transmission must not think
// the channel is busy for ever.
func TestJoinMidTransmission(t *testing.T) {
	l := core.NewLoop(t0)
	a := NewAir(l, 1)
	x := a.Radio(Local, Site{0, 0, 0}, true)
	x.Send(make([]byte, 60), false, func() {})
	y := a.Radio(Local, Site{1, 1, 0}, true)
	if !y.Busy() {
		t.Fatal("does not hear the transmission")
	}
	l.RunUntil(t0.Add(time.Minute))
	if y.Busy() {
		t.Fatal("still busy after the transmission ended")
	}
}
