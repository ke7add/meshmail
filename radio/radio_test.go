package radio

import (
	"bytes"
	"fmt"
	"math/rand"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"meshmail/core"
	"meshmail/radio/airtest"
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
		{511, false, modeSureL}, {1024, false, modeSureL}, {256, true, modeFastS}, {339, true, modeFastS}, {340, true, modeFast}, {510, true, modeFast}, {340, false, modeSure}, {511, true, modeFast}, {1363, true, modeFast}, {1364, true, modeFastN}, {2728, true, modeFastN}, {1363, false, modeSureL}} {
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
	if len(got) != 1 || got[0].Name != "CM119A [USB PnP Sound Device]" || got[0].ID != "x" {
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

type station struct {
	loop *core.Loop
	link *Link
	node *core.Node
	stop func()
}

// storeDir gives a station a folder to keep its mailbox and key in, so a
// test can stop it and start it again as the same station.
var storeDir = map[string]string{}

// How a station differs from the others, by its callsign: it takes part in all
// that is new, or is on HF. Set before any test of the kind runs beside others.
var whole, onHF = map[string]bool{}, map[string]bool{}

func newStation(t *testing.T, w interface{ Addr() string }, call string, bin string) *station {
	s := &station{loop: core.NewLoop(time.Now())}
	rc := Config{Call: call, Audio: w.Addr(), TxDelay: 250}
	// TEST_VOX=lead,tail makes the station whose call ends in -1 a VOX
	// station with that tone before and after each frame, like an interface
	// that keys from the audio. FAST_AT sets the fastest step's threshold.
	if v := os.Getenv("TEST_VOX"); v != "" && strings.HasSuffix(call, "-1") {
		rc.PTT = "vox"
		fmt.Sscanf(v, "%d,%d", &rc.VoxLead, &rc.VoxTail)
	}
	if onHF[call] {
		rc.Band = "hf"
	}
	rc.FastAt, _ = strconv.Atoi(os.Getenv("FAST_AT"))
	// TEST_SENSE=1 holds off on any sound from the receiver; TEST_TXDELAY sets the key-up delay.
	rc.Sense = os.Getenv("TEST_SENSE") != ""
	// TEST_WIDE6: "all" gives every station the wide layout, "notlast" all but the one whose call ends in -1.
	if w := os.Getenv("TEST_WIDE6"); w == "all" || w == "notlast" && !strings.HasSuffix(call, "-1") {
		rc.Wide6 = true
	}
	// TEST_STEP6 holds the wide layout to its step 1 or 2, as a weaker signal would.
	switch os.Getenv("TEST_STEP6") {
	case "1":
		wideNeeds = []float64{0, 99, 99}
	case "2":
		wideNeeds = []float64{0, 0, 99}
	}
	rc.Center, _ = strconv.Atoi(os.Getenv("TEST_CENTER")) // where the signal sits in the audio
	if d, _ := strconv.Atoi(os.Getenv("TEST_TXDELAY")); d > 0 {
		rc.TxDelay = d
	}
	rc.CWID = os.Getenv("TEST_CWID") != "" // the callsign in Morse too
	s.link = New(s.loop, rc, bin)
	st, err := core.OpenStore(storeDir[call])
	if err != nil {
		t.Fatal(err)
	}
	cfg := core.Config{Call: core.MustAddr(call), Role: core.Client, Wide: true, HopLimit: 8}
	if roles[call] != core.Client {
		cfg.Role, cfg.Mailbox = roles[call], true
	}
	cfg.Wide = os.Getenv("TEST_STURDY") == ""                   // TEST_STURDY=1 keeps every piece at the sturdy size, as a weak link does
	cfg.Plain = os.Getenv("TEST_SQUEEZE") == "" && !whole[call] // these tests are about long messages, and most of their text squeezes to nothing
	cfg.Trace = func(step string, f *core.Frame, n int) { traced(call, step, f, n) }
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
	s.stop = func() {
		if s.stop == nil {
			return
		}
		s.stop = nil
		s.link.Stop()
		s.loop.Do(func() { s.node.Stop() })
		s.loop.Stop()
		s.loop.Wait()
	}
	t.Cleanup(func() {
		if s.stop != nil {
			s.stop()
		}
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
	w := airtest.New(t, 150)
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
			// Up to 0.3.28 the modem handed a frame over 0.55 s late. See Lag.
			if late := g.at.Sub(end); late > 250*time.Millisecond {
				t.Errorf("%d bytes in %s: heard only %v after the sender had let go; is radio/bin/modem73 older than modem/early_apply.py?", c.n, m.name, late)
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
	w := airtest.New(t, 150)
	a := newStation(t, w, "QK1AAA", bin)
	b := newStation(t, w, "QK2BBB-1", bin)
	if dump := watch(a, b); os.Getenv("MAIL_LOG") != "" {
		defer func() { t.Log("\n" + dump()) }()
	}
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
	w.SetCut(true)
	late := send(a, b, "Sent while you could not hear me.")
	time.Sleep(25 * time.Second)
	if st, txt := status(a, late); st == core.Delivered {
		t.Errorf("delivered through a dead link: %s", txt)
	}
	w.SetCut(false)
	d = waitFor(t, "message after the outage", 10*time.Minute, func() bool { st, _ := status(a, late); return st == core.Delivered })
	_, txt = status(a, late)
	t.Logf("message sent into a 25 s outage delivered %v after the link came back: %s", d.Round(time.Second), txt)
}

// The steps every frame took at every test station, with times, for tests
// that want to see where an exchange spends its time.
var (
	traceMu    sync.Mutex
	traceStart time.Time
	traceLines []string
)

func traceReset() {
	traceMu.Lock()
	traceStart, traceLines = time.Now(), nil
	traceMu.Unlock()
}

func traceDump() string {
	traceMu.Lock()
	defer traceMu.Unlock()
	return strings.Join(traceLines, "\n")
}

func traced(call, step string, f *core.Frame, n int) {
	traceMu.Lock()
	defer traceMu.Unlock()
	if traceStart.IsZero() {
		traceStart = time.Now()
	}
	what := f.Type.String()
	if f.Type == core.THello && len(f.Payload) > 1 && f.Payload[1]&4 != 0 {
		what += " asking"
	}
	to := "all"
	if f.Next != core.Everyone {
		to = f.Next.String()
	}
	from := ""
	if step == "heard" {
		from, to = " from "+f.Prev.String(), "for "+to
	} else {
		to = "to " + to
	}
	traceLines = append(traceLines, fmt.Sprintf("%6.2fs %-9s %-10s %s%s %s (%d)", time.Since(traceStart).Seconds(), call, step, what, from, to, n))
}
