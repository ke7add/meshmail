package radio

import (
	"fmt"
	"math"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"meshmail/core"
	"meshmail/radio/airtest"
)

func TestMorseText(t *testing.T) {
	for call, want := range map[string]string{"KE7ADD-1": "-.- . --... .- -.. -..", "KE7ADD-4": "-.- . --... .- -.. -..", "n0aa": "-. ----- .- .-", "": "", "K/1": ""} {
		if got := idMorse(call); got != want {
			t.Errorf("%q: %q, want %q", call, got, want)
		}
	}
	// PARIS with the seven dots of space after it is 50 dots long, by definition.
	word := morseTime(idMorse("PARIS")) - 6*morseUnit + 7*morseUnit
	if word != 50*morseUnit || time.Minute/word > 20 || word < 3*time.Second {
		t.Errorf("a word takes %v, and FCC 97.119 allows no less than 3 s", word)
	}
	for _, c := range []Config{{Call: "QK1AAA"}, {Call: "QK1AAA", CWID: true, Kind: "kiss"}} {
		if New(nil, c, "").HasID() {
			t.Errorf("%+v sends Morse", c)
		}
	}
}

// SendID for the pretend channel. The far end's modem finds no frame in it,
// so that station does not know that the channel is taken.
func (k *airLink) SendID(done func()) {
	a, now := k.air, k.air.l.Now()
	k.from, k.until = now, now.Add(k.IDAirtime())
	a.ids = append(a.ids, airFrame{at: now.Sub(a.start), until: k.until.Sub(a.start), from: k.i})
	a.l.After(k.IDAirtime(), done)
}

// TestWhenMorse runs two stations with the Morse identification on for hours
// of calls and mail, and looks at when it goes out and what it costs.
func TestWhenMorse(t *testing.T) {
	const seeds, hours = 30, 4
	var with, without []time.Duration
	ids, met, late := 0, 0, time.Duration(0)
	for seed := int64(1); seed <= seeds; seed++ {
		for _, on := range []bool{false, true} {
			p := newPair(t, seed, 27.5)
			p.on(0)
			p.on(1)
			p.ends[0].cfg.CWID, p.ends[1].cfg.CWID = on, on
			type span struct{ from, to time.Duration }
			var mails []span
			for p.l.Now().Sub(p.start) < hours*time.Hour {
				p.run(time.Duration(60+p.rng.Intn(900)) * time.Second)
				from := p.l.Now().Sub(p.start)
				d := p.mail(p.rng.Intn(2), 30+p.rng.Intn(12000))
				mails = append(mails, span{from, from + d})
				if on {
					with = append(with, d)
				} else {
					without = append(without, d)
				}
			}
			p.run(time.Minute)
			if !on {
				if len(p.ids) > 0 {
					t.Fatal("Morse was sent with the setting off")
				}
				continue
			}
			last := [2]time.Duration{-time.Hour, -time.Hour}
			for _, x := range p.ids {
				ids++
				if gap := x.at - last[x.from]; gap < 9*time.Minute {
					t.Errorf("seed %d: %v after the last one", seed, gap)
				}
				last[x.from] = x.at
				for _, y := range p.log {
					if y.at < x.until && x.at < y.until {
						met++
						// In the first second or so nobody can tell that another has keyed up.
						if y.at < x.at-1300*time.Millisecond {
							t.Errorf("seed %d: Morse at %v was sent over %v", seed, x.at, y)
						}
					}
				}
				for _, m := range mails {
					if x.at > m.from+5*time.Second && x.at < m.to {
						t.Errorf("seed %d: Morse at %v, in the middle of mail from %v to %v", seed, x.at, m.from, m.to)
					}
				}
			}
			// Every transmission has a Morse identification after it before long.
			for _, y := range p.log {
				next := time.Duration(-1)
				for _, x := range p.ids {
					if x.from == y.from && x.at >= y.at {
						next = x.at - y.at
						break
					}
				}
				if next < 0 && p.l.Now().Sub(p.start)-y.at > 12*time.Minute {
					t.Errorf("seed %d: no Morse after %v", seed, y)
				}
				late = max(late, next)
			}
		}
	}
	t.Logf("%d identifications, %.1f an hour from each station, %d frames of the other station met one; the longest from a frame to the next one %v",
		ids, float64(ids)/seeds/hours/2, met, late.Round(time.Second))
	t.Logf("mail without: %s", spread(without))
	t.Logf("mail with:    %s", spread(with))
	if late > 12*time.Minute {
		t.Errorf("a frame had no Morse after it for %v", late)
	}
}

// TestMorseBusy has a third station's traffic on the channel all the time but
// for short pauses. The Morse takes one of them, and never starts over it.
func TestMorseBusy(t *testing.T) {
	p := newPair(t, 3, 27.5)
	p.on(0)
	p.on(1)
	p.ends[0].cfg.CWID = true
	p.run(time.Second)
	p.node[1].Stop()
	// Eight seconds of sound, then six without, again and again.
	var turn func()
	taken := time.Time{}
	turn = func() {
		taken = p.l.Now().Add(8 * time.Second)
		p.ends[0].sync, p.ends[0].heard = p.l.Now(), taken
		p.l.After(14*time.Second, turn)
	}
	p.l.After(0, turn)
	p.run(10 * time.Minute)
	if len(p.ids) != 1 {
		t.Fatalf("%d identifications in 10 minutes", len(p.ids))
	}
	if phase := (p.ids[0].at - time.Second) % (14 * time.Second); phase < 8*time.Second {
		t.Errorf("sent %v into the other station's transmission", phase)
	}
	t.Logf("sent after %v", p.ids[0].at)
}

// A sound card in software that keeps what the modem plays.
type recorder struct {
	ln net.Listener
	mu sync.Mutex
	s  []float64
}

func record(t *testing.T) *recorder {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	r := &recorder{ln: ln}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() { // silence to hear, at a sound card's pace
				for next := time.Now(); ; next = next.Add(10 * time.Millisecond) {
					time.Sleep(time.Until(next))
					if _, err := c.Write(make([]byte, 960)); err != nil {
						return
					}
				}
			}()
			go func() {
				b := make([]byte, 4096)
				k := 0
				for {
					n, err := c.Read(b[k:])
					if err != nil {
						return
					}
					n += k
					r.mu.Lock()
					for i := 0; i+1 < n; i += 2 {
						r.s = append(r.s, float64(int16(uint16(b[i])|uint16(b[i+1])<<8))/32768)
					}
					r.mu.Unlock()
					if k = n % 2; k == 1 {
						b[0] = b[n-1]
					}
				}
			}()
		}
	}()
	return r
}

func (r *recorder) Addr() string { return "tcp:" + r.ln.Addr().String() }
func (r *recorder) take() []float64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	s := r.s
	r.s = nil
	return s
}

// tone is the amplitude of one frequency in a stretch of sound.
func tone(s []float64, hz float64) float64 {
	var a, b float64
	for i, v := range s {
		a += v * math.Cos(2*math.Pi*hz*float64(i)/48000)
		b += v * math.Sin(2*math.Pi*hz*float64(i)/48000)
	}
	return 2 * math.Hypot(a, b) / float64(len(s))
}

func rms(s []float64) float64 {
	sum := 0.0
	for _, v := range s {
		sum += v * v
	}
	return math.Sqrt(sum / float64(max(1, len(s))))
}

// copyMorse reads Morse by ear: dots and dashes by length, against a dot of 62.5 ms.
func copyMorse(s []float64) (text string, shortest time.Duration) {
	const win = 480 // 10 ms
	on, n := false, 0
	shortest = time.Hour
	for i := 0; i+2*win <= len(s); i += win {
		now := tone(s[i:i+2*win], 750) > 0.15
		if now == on {
			n++
			continue
		}
		d := time.Duration(n) * 10 * time.Millisecond
		if on {
			shortest = min(shortest, d)
			if d > 125*time.Millisecond {
				text += "-"
			} else {
				text += "."
			}
		} else if text != "" && d > 125*time.Millisecond {
			text += " "
		}
		on, n = now, 1
	}
	return
}

// TestMorseSound has the real modem send a frame and then the callsign, and
// listens to what it plays, with a directly keyed radio and with VOX.
func TestMorseSound(t *testing.T) {
	if !HasBuiltin() {
		t.Skip("no modem73 for this computer in this build; run modem/build.sh")
	}
	bin, err := Unpack(t.TempDir())
	if err != nil || bin == "" {
		t.Fatal(err)
	}
	for _, c := range []Config{{PTT: "none", TxDelay: 100}, {PTT: "vox", TxDelay: 100, VoxLead: 250, VoxTail: 150}} {
		t.Run(c.PTT, func(t *testing.T) {
			t.Parallel()
			r := record(t)
			c.Call, c.Audio, c.CWID, c.TxLevel = "KE7ADD-4", r.Addr(), true, 100
			l := core.NewLoop(time.Now())
			k := New(l, c, bin)
			go k.Run(func() {})
			go l.Run()
			t.Cleanup(func() { k.Stop(); l.Stop(); l.Wait() })
			waitFor(t, "modem start", 30*time.Second, func() bool { _, ok := k.Status(); return ok })
			time.Sleep(300 * time.Millisecond)
			r.take()
			play := func(f func(done func())) ([]float64, time.Duration) {
				ch, at := make(chan bool, 1), time.Now()
				l.Do(func() { f(func() { ch <- true }) })
				select {
				case <-ch:
				case <-time.After(20 * time.Second):
					t.Fatal("never finished")
				}
				return r.take(), time.Since(at)
			}
			data := make([]byte, 510)
			frame, _ := play(func(done func()) { k.Send(data, false, done) })
			frame = frame[len(frame)/3 : len(frame)*2/3]
			weak := 1.0 // the weakest 20 ms of a data frame, which VOX rides over
			for i := 0; i+960 <= len(frame); i += 960 {
				weak = min(weak, rms(frame[i:i+960]))
			}
			s, took := play(k.SendID)
			if d := took - k.IDAirtime(); d > 500*time.Millisecond || d < -500*time.Millisecond {
				t.Errorf("took %v, planned %v", took, k.IDAirtime())
			}
			got, dot := copyMorse(s)
			if got != idMorse("KE7ADD") {
				t.Errorf("heard %q, want %q", got, idMorse("KE7ADD"))
			}
			peak := 0.0
			for _, v := range s {
				peak = max(peak, math.Abs(v))
			}
			// The longest stretch too quiet to hold an interface's VOX,
			// between the first sound and the last.
			quiet, run, heard := 0, 0, false
			for i := 0; i+480 <= len(s); i += 480 {
				if rms(s[i:i+480]) > rms(frame)/2 {
					if heard {
						quiet = max(quiet, run)
					}
					heard, run = true, 0
				} else {
					run++
				}
			}
			t.Logf("%q in %v (planned %v), shortest dot %v, peak %.2f, a data frame's strength %.3f (weakest 20 ms %.3f), longest quiet stretch %d ms",
				got, took.Round(10*time.Millisecond), k.IDAirtime(), dot, peak, rms(frame), weak, quiet*10)
			if c.PTT == "vox" && quiet > 3 {
				t.Errorf("VOX would hear %d ms of quiet and may let go", quiet*10)
			}
			if c.PTT != "vox" && quiet < 15 {
				t.Error("no silence between the characters")
			}
		})
	}
}

// TestMorseStation runs a whole station, on VOX, with nobody else about. Its
// first call must be followed by the callsign in Morse, once.
func TestMorseStation(t *testing.T) {
	if !HasBuiltin() {
		t.Skip("no modem73 for this computer in this build; run modem/build.sh")
	}
	bin, err := Unpack(t.TempDir())
	if err != nil || bin == "" {
		t.Fatal(err)
	}
	t.Setenv("TEST_CWID", "1")
	t.Setenv("TEST_VOX", "250,150")
	r := record(t)
	s := newStation(t, r, "KE7ADD-1", bin)
	said := func() (n int) {
		s.loop.Do(func() {
			for _, x := range s.node.Log {
				if strings.Contains(x.Text, "Morse") {
					n++
				}
			}
		})
		return
	}
	d := waitFor(t, "the callsign in Morse", 90*time.Second, func() bool { return said() > 0 })
	time.Sleep(20 * time.Second)
	got, _ := copyMorse(r.take())
	t.Logf("%q after %v", got, d.Round(time.Second))
	if got != idMorse("KE7ADD") || said() != 1 {
		t.Errorf("heard %q, sent %d times", got, said())
	}
}

// TestMorseHeard has one station send its callsign to another's modem: no
// frame may be found in it, and a frame right after it must still arrive.
func TestMorseHeard(t *testing.T) {
	if !HasBuiltin() {
		t.Skip("no modem73 for this computer in this build; run modem/build.sh")
	}
	bin, err := Unpack(t.TempDir())
	if err != nil || bin == "" {
		t.Fatal(err)
	}
	w := airtest.New(t, 150)
	a, b := newStation(t, w, "QK1AAA", bin), newStation(t, w, "QK2BBB", bin)
	got := make(chan string, 9)
	for _, s := range []*station{a, b} {
		waitFor(t, "modem start", 30*time.Second, func() bool { _, ok := s.link.Status(); return ok })
		s.loop.Do(func() { s.node.Stop() })
	}
	b.loop.Do(func() { b.link.SetReceiver(func(rx core.Rx) { got <- fmt.Sprint(len(rx.Data)) }) })
	time.Sleep(3 * time.Second) // any call already begun
	for len(got) > 0 {
		<-got
	}
	before, _ := b.link.ctl.state()
	for i := 0; i < 3; i++ {
		ch := make(chan bool, 1)
		a.loop.Do(func() { a.link.SendID(func() { ch <- true }) })
		<-ch
		if s, _ := b.link.ctl.state(); s.syncs != before.syncs || len(got) > 0 {
			t.Errorf("the other modem took the Morse for a frame")
		}
		a.loop.Do(func() { a.link.Send(make([]byte, 100), false, func() {}) })
		select {
		case n := <-got:
			if n != "100" {
				t.Errorf("got %s bytes", n)
			}
		case <-time.After(6 * time.Second):
			t.Error("the frame after the Morse did not arrive")
		}
		before, _ = b.link.ctl.state()
	}
}
