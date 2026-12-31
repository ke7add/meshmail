package radio

import (
	"math/rand"
	"testing"
	"time"

	"meshmail/core"
	"meshmail/radio/airtest"
)

// hissTape feeds a hiss readings as the modem's status gives them, one every
// 60 ms, and counts those at which it said the channel was taken.
type hissTape struct {
	h   hiss
	now time.Time
	rng *rand.Rand
}

func newTape() *hissTape {
	return &hissTape{now: time.Unix(1e9, 0), rng: rand.New(rand.NewSource(1))}
}

func (p *hissTape) play(d time.Duration, db, wobble float64, frame, sending bool) (share float64) {
	n, taken := 0, 0
	for end := p.now.Add(d); p.now.Before(end); p.now = p.now.Add(60 * time.Millisecond) {
		p.h.hear(p.now, db+p.rng.NormFloat64()*wobble, frame, sending)
		n++
		if p.h.taken {
			taken++
		}
	}
	return float64(taken) / float64(n)
}

// frame is a transmission of another station: a carrier, then a frame in it.
func (p *hissTape) frame(db float64) (before float64) {
	before = p.play(1100*time.Millisecond, db, 0.5, false, false)
	p.play(2*time.Second, db, 0.5, true, false)
	p.play(200*time.Millisecond, db, 0.5, false, false)
	return before
}

func TestHissOpenSquelch(t *testing.T) {
	for _, c := range []struct{ idle, carrier float64 }{
		{-32, -55}, {-58, -83}, // the laptop and the office on 31 December 2026
		{-45, -63}, {-50, -59},
	} {
		p := newTape()
		p.play(10*time.Second, c.idle, 0.5, false, false)
		if p.frame(c.carrier) > 0 {
			t.Errorf("%v: believed a drop before a frame had shown what it means", c)
		}
		for i := 0; i < 20; i++ {
			if s := p.play(5*time.Second, c.idle, 0.5, false, false); s > 0.02 {
				t.Errorf("%v: an empty channel counted as taken for %.0f%% of the time", c, s*100)
			}
			if s := p.frame(c.carrier); s < 0.9 {
				t.Errorf("%v: a carrier with no frame in it yet was noticed only %.0f%% of the time", c, s*100)
			}
			p.play(1500*time.Millisecond, -95, 0.5, false, true) // our own answer
			if s := p.play(400*time.Millisecond, -95, 0.5, false, false); s > 0 {
				t.Errorf("%v: taken by our own transmission", c)
			}
			// The laptop's receiver hisses louder for a while after it.
			if s := p.play(time.Duration(1000+i*200)*time.Millisecond, c.idle+7, 0.5, false, false); s > 0 {
				t.Errorf("%v: louder hiss counted as a carrier", c)
			}
		}
	}
}

// The first frame comes before the empty channel is known, or right behind
// this station's own transmission. It must be enough to learn from.
func TestHissFirstFrame(t *testing.T) {
	for _, own := range []bool{false, true} {
		p := newTape()
		if own {
			p.play(10*time.Second, -58, 0.5, false, false)
			p.play(8*time.Second, -95, 0.5, false, true)
			p.play(500*time.Millisecond, -58, 0.5, false, false)
		}
		p.frame(-83)
		p.play(5*time.Second, -58, 0.5, false, false)
		if s := p.frame(-83); s < 0.9 {
			t.Errorf("after our own transmission %v: the second carrier was noticed only %.0f%% of the time", own, s*100)
		}
	}
}

// With the squelch closed the receiver is silent until something comes, and
// lets out a burst of hiss as it closes again.
func TestHissClosedSquelch(t *testing.T) {
	p := newTape()
	for i := 0; i < 60; i++ {
		taken := p.play(time.Duration(2+i%6)*time.Second, -92, 0.5, false, false)
		taken += p.frame(-70)
		taken += p.play(180*time.Millisecond, -30, 1, false, false)
		if i%5 == 4 {
			taken += p.play(8*time.Second, -60, 1, false, false) // a voice, or packet
		}
		if taken > 0 {
			t.Fatalf("round %d: a closed squelch was taken for a carrier", i)
		}
	}
}

// The squelch or the volume is changed while the station runs.
func TestHissChanges(t *testing.T) {
	p := newTape()
	p.play(10*time.Second, -30, 0.5, false, false)
	p.frame(-70)
	p.play(5*time.Second, -30, 0.5, false, false)
	p.play(65*time.Second, -92, 0.3, false, false) // squelch closed
	if s := p.play(30*time.Second, -92, 0.3, false, false); s > 0 {
		t.Errorf("closing the squelch blocks the channel for good")
	}
	p.play(5*time.Second, -40, 0.5, false, false) // open again, volume lower
	p.frame(-75)
	p.play(5*time.Second, -40, 0.5, false, false)
	if s := p.frame(-75); s < 0.9 {
		t.Errorf("not in use again after the squelch was opened: %.0f%%", s*100)
	}
}

// TestSquelchOpen is TestHowSoonBusy with receivers that hiss on an empty
// channel, and with one of them closed.
func TestSquelchOpen(t *testing.T) {
	if !HasBuiltin() {
		t.Skip("no modem73 for this computer in this build; run modem/build.sh")
	}
	if testing.Short() {
		t.Skip("takes minutes")
	}
	for _, c := range []struct {
		name string
		open bool
	}{{"open", true}, {"closed", false}} {
		t.Run(c.name, func(t *testing.T) {
			bin, err := Unpack(t.TempDir())
			if err != nil || bin == "" {
				t.Fatal(err)
			}
			w := airtest.NewParty(t, 150)
			if c.open {
				w.SetHiss(4600) // -17 dBFS, as the laptop's receiver gave
			}
			a := newStation(t, w, "QK1AAA", bin)
			b := newStation(t, w, "QK2BBB-1", bin)
			waitFor(t, "hearing each other", 5*time.Minute, func() bool {
				n := 0
				a.loop.Do(func() { n = len(a.node.Snapshot().Neighbors) })
				return n > 0
			})
			// The receiving station learns from the first frame it hears.
			var first *core.Item
			a.loop.Do(func() { first, _ = a.node.Compose(b.node.Cfg.Call, "x", "The first message.") })
			waitFor(t, "the first message", 2*time.Minute, func() bool {
				ok := false
				a.loop.Do(func() { ok = first.Status == core.Delivered })
				return ok
			})
			time.Sleep(10 * time.Second)
			for i := 0; i < 4; i++ {
				free := 0
				for end := time.Now().Add(time.Minute); free < 60 && time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
					if free++; a.link.Busy() || b.link.Busy() {
						free = 0
					}
				}
				if free < 60 {
					t.Fatal("the channel never came free")
				}
				var it *core.Item
				start := time.Now()
				a.loop.Do(func() { it, _ = a.node.Compose(b.node.Cfg.Call, "x", "A short message to time.") })
				var keyed, busy time.Duration
				for time.Since(start) < 6*time.Second && busy == 0 {
					if _, _, on := a.link.Detail(); on && keyed == 0 {
						keyed = time.Since(start)
					}
					if b.link.Busy() {
						busy = time.Since(start)
					}
					time.Sleep(5 * time.Millisecond)
				}
				open, idle, now := b.link.Squelch()
				t.Logf("the other station knew %v after the sender keyed up; squelch open %v, hiss %.0f dB idle, %.0f now",
					(busy - keyed).Round(10*time.Millisecond), open, idle, now)
				if open != c.open {
					t.Errorf("squelch open: %v", open)
				}
				if c.open && busy-keyed > 500*time.Millisecond {
					t.Errorf("it took %v", busy-keyed)
				}
				waitFor(t, "the message", time.Minute, func() bool {
					ok := false
					a.loop.Do(func() { ok = it.Status == core.Delivered })
					return ok
				})
			}
		})
	}
}
