package radio

import (
	"bytes"
	"math"
	"math/rand"
	"net"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"meshmail/core"
)

func TestKISS(t *testing.T) {
	in := []byte{1, 0xC0, 2, 0xDB, 3, 0xDC, 0xDD}
	var got [][]byte
	stream := append(append([]byte{0xC0, 0xC0}, kissFrame(in)...), kissFrame([]byte{9})...)
	stream = append(stream, 0xC0, 0x06, 1, 2, 0xC0) // a command frame, not data
	readKISS(bytes.NewReader(stream), func(b []byte) { got = append(got, b) })
	if len(got) != 2 || !bytes.Equal(got[0], in) || !bytes.Equal(got[1], []byte{9}) {
		t.Fatalf("got %v", got)
	}
}

func TestPick(t *testing.T) {
	for _, c := range []struct {
		n    int
		fast bool
		want mode
	}{{45, false, modeSmall}, {126, true, modeSmall}, {127, false, modeSure}, {256, false, modeSure}, {510, false, modeSure},
		{511, false, modeSureL}, {1024, false, modeSureL}, {256, true, modeFastS}, {339, true, modeFastS}, {340, true, modeSure}, {510, true, modeSure}, {511, true, modeFast}, {1024, true, modeFast}} {
		if got := pick(c.n, c.fast); got != c.want {
			t.Errorf("pick(%d, %v) = %s, want %s", c.n, c.fast, got.name, c.want.name)
		}
		if pick(c.n, c.fast).room < c.n {
			t.Errorf("%d bytes do not fit", c.n)
		}
	}
}

func TestParse(t *testing.T) {
	in, out := parseAudio("MODEM73 build\nInput devices:\n  default - System Default\n  hw:1,0 - USB PnP Sound Device\n\nOutput devices:\n  default - System Default\n")
	if len(in) != 2 || in[0].ID != "default" || len(out) != 1 {
		t.Fatalf("%v %v", in, out)
	}
	got := parseCM108("CM108-compatible devices:\n  CM119A [USB PnP Sound Device]\n    serial: (none)\n    path:   x\n")
	if len(got) != 1 || got[0] != "CM119A [USB PnP Sound Device]" {
		t.Fatalf("%v", got)
	}
	// The Windows modem73 refuses a dash, so none may ever be passed to it.
	for in, want := range map[string]string{"KE7ADD": "KE7ADD", "KE7ADD-4": "KE7ADD/4", "KE7ADD-15": "KE7ADD/15", "TOOLONGCALL": "", "": ""} {
		if got := modemCall(in); got != want {
			t.Errorf("modemCall(%q) = %q, want %q", in, got, want)
		}
	}
	k := New(nil, Config{Call: "KE7ADD-4", PTT: "cm108"}, "x")
	for _, a := range k.args(1, 2) {
		if strings.Contains(a, "KE7ADD-") {
			t.Errorf("a dash reached the modem: %q", a)
		}
	}
}

// wire stands in for two radios and the air between them. Each modem
// connects with "-d tcp:" and must get a steady 48 kHz stream, so every 10 ms
// each side is sent what the other transmitted, or silence, plus a little hiss.
type wire struct {
	ln    net.Listener
	mu    sync.Mutex
	side  [2]net.Conn
	buf   [2][]byte // audio waiting to be heard by side i
	noise float64
	drift float64 // parts per million by which the two sound cards' clocks differ
	cut   bool    // nothing gets through, as when a radio is off
	stop  chan struct{}
}

func newWire(t *testing.T, noise float64) *wire {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	if v, err := strconv.ParseFloat(os.Getenv("MESHMAIL_TEST_NOISE"), 64); err == nil {
		noise = v // try the same tests on a weak link
	}
	w := &wire{ln: ln, noise: noise, stop: make(chan struct{})}
	go func() {
		for i := 0; ; i = (i + 1) % 2 {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			w.mu.Lock()
			slot := i
			for j := range w.side {
				if w.side[j] == nil {
					slot = j
				}
			}
			w.side[slot] = c
			w.mu.Unlock()
			go func() {
				b := make([]byte, 4096)
				var odd []byte   // half a sample left over from the last read
				var prev float64 // the last sample, to slide between
				pos := 0.0       // where the next output sample falls, in input samples
				for {
					n, err := c.Read(b)
					if err != nil {
						w.mu.Lock()
						if w.side[slot] == c {
							w.side[slot] = nil
						}
						w.mu.Unlock()
						return
					}
					in := append(odd, b[:n]...)
					odd = append([]byte(nil), in[len(in)&^1:]...)
					in = in[:len(in)&^1]
					out := in
					if w.drift != 0 {
						// The listener's clock runs fast or slow against the sender's.
						step := 1 + w.drift*1e-6
						if slot == 1 {
							step = 1 / step
						}
						out = make([]byte, 0, len(in)+8)
						for i := 0; i < len(in); i += 2 {
							cur := float64(int16(uint16(in[i]) | uint16(in[i+1])<<8))
							for pos < 1 {
								v := int(math.Round(prev + (cur-prev)*pos))
								out = append(out, byte(v), byte(v>>8))
								pos += step
							}
							pos--
							prev = cur
						}
					}
					w.mu.Lock()
					if !w.cut && len(w.buf[1-slot]) < 1<<20 {
						w.buf[1-slot] = append(w.buf[1-slot], out...)
					}
					w.mu.Unlock()
				}
			}()
		}
	}()
	go func() {
		rng := rand.New(rand.NewSource(1))
		tick := time.NewTicker(10 * time.Millisecond)
		defer tick.Stop()
		next := time.Now()
		for {
			select {
			case <-w.stop:
				return
			case <-tick.C:
			}
			for time.Now().After(next) {
				next = next.Add(10 * time.Millisecond)
				w.mu.Lock()
				for i, c := range w.side {
					out := make([]byte, 960)
					n := copy(out, w.buf[i])
					n -= n % 2
					w.buf[i] = w.buf[i][n:]
					for j := 0; j < 960; j += 2 {
						v := int(int16(uint16(out[j]) | uint16(out[j+1])<<8))
						v += int(rng.NormFloat64() * w.noise)
						v = max(-32768, min(32767, v))
						out[j], out[j+1] = byte(v), byte(v>>8)
					}
					if c != nil {
						c.SetWriteDeadline(time.Now().Add(time.Second))
						c.Write(out)
					}
				}
				w.mu.Unlock()
			}
		}
	}()
	t.Cleanup(func() { close(w.stop); ln.Close() })
	return w
}

func (w *wire) addr() string { return "tcp:" + w.ln.Addr().String() }

type station struct {
	loop *core.Loop
	link *Link
	node *core.Node
}

func newStation(t *testing.T, w *wire, call string, bin string) *station {
	s := &station{loop: core.NewLoop(time.Now())}
	s.link = New(s.loop, Config{Call: call, Audio: w.addr(), TxDelay: 250}, bin)
	st, err := core.OpenStore("")
	if err != nil {
		t.Fatal(err)
	}
	cfg := core.Config{Call: core.MustAddr(call), Role: core.Client, Wide: true, HopLimit: 8}
	s.node = core.NewNode(s.loop, cfg, st, []core.Port{{Name: "radio", Modem: s.link}}, time.Now().UnixNano())
	up := false
	go s.link.Run(func() {
		if !up {
			up = true
			s.node.Start()
		} else {
			s.node.Reconnected()
		}
	})
	go s.loop.Run()
	t.Cleanup(func() {
		s.link.Stop()
		s.loop.Do(func() { s.node.Stop() })
		s.loop.Stop()
		s.loop.Wait()
	})
	return s
}

func waitFor(t *testing.T, what string, limit time.Duration, f func() bool) time.Duration {
	t.Helper()
	start := time.Now()
	for time.Since(start) < limit {
		if f() {
			return time.Since(start)
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("%s did not happen in %v", what, limit)
	return 0
}

func steps(it *core.Item) string {
	var s []string
	for _, x := range it.Steps {
		s = append(s, x.Text)
	}
	return strings.Join(s, " / ")
}

// Two Meshmail stations, each running the real modem73, joined by audio in
// software. Everything is real except the two radios and the air.
func TestOverModem73(t *testing.T) {
	if !HasBuiltin() {
		t.Skip("no modem73 for this computer in this build; run modem/build.sh")
	}
	if testing.Short() {
		t.Skip("takes a few minutes")
	}
	bin, err := Unpack(t.TempDir())
	if err != nil || bin == "" {
		t.Fatal(err)
	}
	if d, err := ListDevices(bin); err != nil || len(d.In) == 0 {
		t.Fatalf("devices: %v %v", d, err)
	}
	w := newWire(t, 150)
	a := newStation(t, w, "QK1AAA", bin)
	b := newStation(t, w, "QK2BBB-1", bin)
	for _, s := range []*station{a, b} {
		s := s
		waitFor(t, "modem start", 30*time.Second, func() bool { _, ok := s.link.Status(); return ok })
	}

	// Raw frames in each mode, at the largest sizes the mesh makes, timed
	// against what Airtime promises.
	type got struct {
		rx core.Rx
		at time.Time
	}
	heard := make(chan got, 8)
	b.loop.Do(func() {
		b.node.Stop() // keep the mesh quiet for the raw part
	})
	a.loop.Do(func() { a.node.Stop() })
	b.loop.Do(func() { b.link.SetReceiver(func(rx core.Rx) { heard <- got{rx, time.Now()} }) })
	for _, c := range []struct {
		n    int
		fast bool
	}{{45, false}, {126, false}, {256, false}, {510, false}, {1024, false}, {256, true}, {1024, true}} {
		data := make([]byte, c.n)
		rand.Read(data)
		m := pick(c.n, c.fast)
		start := time.Now()
		done := make(chan time.Time, 1)
		a.loop.Do(func() { a.link.Send(data, c.fast, func() { done <- time.Now() }) })
		var end time.Time
		select {
		case end = <-done:
		case <-time.After(30 * time.Second):
			t.Fatalf("%d bytes in %s: never finished", c.n, m.name)
		}
		select {
		case g := <-heard:
			if !bytes.Equal(g.rx.Data, data) {
				t.Errorf("%d bytes in %s: arrived changed (%d bytes)", c.n, m.name, len(g.rx.Data))
			}
			if g.rx.Wide != (m == modeFast || m == modeFastS) {
				t.Errorf("%d bytes in %s: fast flag %v", c.n, m.name, g.rx.Wide)
			}
			t.Logf("%4d bytes in %-16s sent in %5.2fs (planned %5.2fs), heard %+.2fs after, SNR %.0f dB",
				c.n, m.name, end.Sub(start).Seconds(), a.link.Airtime(c.n, c.fast).Seconds(), g.at.Sub(end).Seconds(), g.rx.SNR)
			if d := end.Sub(start) - a.link.Airtime(c.n, c.fast); d > 700*time.Millisecond || d < -700*time.Millisecond {
				t.Errorf("%d bytes in %s: took %v, planned %v", c.n, m.name, end.Sub(start), a.link.Airtime(c.n, c.fast))
			}
		case <-time.After(10 * time.Second):
			t.Fatalf("%d bytes in %s: not heard", c.n, m.name)
		}
		time.Sleep(500 * time.Millisecond)
	}
	if a.link.Busy() {
		t.Error("channel still busy after the last frame")
	}
}

// The whole thing: two stations find each other and exchange signed mail.
func TestMailOverModem73(t *testing.T) {
	if !HasBuiltin() {
		t.Skip("no modem73 for this computer in this build; run modem/build.sh")
	}
	if testing.Short() {
		t.Skip("takes a few minutes")
	}
	bin, err := Unpack(t.TempDir())
	if err != nil || bin == "" {
		t.Fatal(err)
	}
	w := newWire(t, 150)
	a := newStation(t, w, "QK1AAA", bin)
	b := newStation(t, w, "QK2BBB-1", bin)
	var mu sync.Mutex
	var got *core.Item
	b.loop.Do(func() { b.node.OnMail = func(it *core.Item) { mu.Lock(); got = it; mu.Unlock() } })
	d := waitFor(t, "hearing each other", 3*time.Minute, func() bool {
		ok := false
		a.loop.Do(func() {
			for _, n := range a.node.Snapshot().Neighbors {
				ok = ok || n.Call.String() == "QK2BBB-1"
			}
		})
		return ok
	})
	t.Logf("heard each other after %v", d.Round(time.Second))

	send := func(from, to *station, body string) *core.Item {
		var it *core.Item
		var err error
		from.loop.Do(func() { it, err = from.node.Compose(to.node.Cfg.Call, "test", body) })
		if err != nil {
			t.Fatal(err)
		}
		return it
	}
	status := func(s *station, it *core.Item) (st core.Status, txt string) {
		s.loop.Do(func() { st, txt = it.Status, steps(it) })
		return
	}
	short := send(a, b, "Hello over modem73.")
	d = waitFor(t, "short message", 3*time.Minute, func() bool { st, _ := status(a, short); return st == core.Delivered })
	_, txt := status(a, short)
	t.Logf("short message delivered with receipt in %v: %s", d.Round(100*time.Millisecond), txt)
	mu.Lock()
	if got == nil || got.Mail.Body != "Hello over modem73." {
		t.Errorf("wrong mail at the far end: %+v", got)
	}
	mu.Unlock()

	long := send(b, a, strings.Repeat("The quick brown fox jumps over the lazy dog. 0123456789\n", 40))
	d = waitFor(t, "long message", 6*time.Minute, func() bool { st, _ := status(b, long); return st == core.Delivered })
	_, txt = status(b, long)
	t.Logf("2,240 character message delivered with receipt in %v: %s", d.Round(100*time.Millisecond), txt)

	// A radio goes quiet for a while: the message waits and gets there after.
	w.mu.Lock()
	w.cut = true
	w.mu.Unlock()
	late := send(a, b, "Sent while you could not hear me.")
	time.Sleep(25 * time.Second)
	if st, txt := status(a, late); st == core.Delivered {
		t.Errorf("delivered through a dead link: %s", txt)
	}
	w.mu.Lock()
	w.cut = false
	w.mu.Unlock()
	d = waitFor(t, "message after the outage", 10*time.Minute, func() bool { st, _ := status(a, late); return st == core.Delivered })
	_, txt = status(a, late)
	t.Logf("message sent into a 25 s outage delivered %v after the link came back: %s", d.Round(time.Second), txt)
}
