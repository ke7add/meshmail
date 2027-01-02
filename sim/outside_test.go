package sim

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"meshmail/core"
)

// network stands in for APRS-IS: a phone, KE7ADD-4, and any number of iGates.
type network struct {
	b     *bench
	down  bool
	gates map[string]*core.Node
	said  []string // messages to the phone, as "FROM: text"
	acks  []string // and confirmations to it
	mute  bool     // the phone does not confirm
}

const phone = "KE7ADD-4"

func (w *network) gate(call string, block ...string) {
	n := w.b.n[call]
	w.gates[call] = n
	n.SetOutside(core.OutsideConfig{On: true, Block: block,
		Send: func(from core.Addr, to, text, no string) bool {
			if w.down {
				return false
			}
			w.said = append(w.said, from.String()+": "+text)
			if !w.mute && to == phone {
				w.b.l.After(2*time.Second, func() {
					for _, g := range w.gates {
						g.OutsideAck(to, from.String(), no, false)
					}
				})
			}
			return true
		},
		Ack: func(by core.Addr, to, no string) bool {
			if w.down {
				return false
			}
			w.acks = append(w.acks, by.String()+" "+no)
			for c, g := range w.gates {
				if c != call {
					g.OutsideAck(by.String(), to, no, false)
				}
			}
			return true
		}})
}

// send is the phone writing, as every iGate hears it.
func (w *network) send(to, text, no string) {
	for _, g := range w.gates {
		g.FromOutside(phone, to, text, no)
	}
}

// house is Chip's own layout: the office is a cloud with internet, and the
// house a station in its reach.
func house(t *testing.T, seed int64) (*bench, *network) {
	b := newBench(t, seed)
	b.add("KE7ADD-3", core.Area, 0, 0, Local)
	b.add("KE7ADD-2", core.Client, 10, 0, Local)
	b.run(12 * time.Minute)
	return b, &network{b: b, gates: map[string]*core.Node{}}
}

func inbox(b *bench, call string) []*core.Item { return b.st[call].List(core.Inbox) }

func TestOutsideBothWays(t *testing.T) {
	b, w := house(t, 1)
	w.gate("KE7ADD-3")
	w.send("KE7ADD-2", "Home yet?", "01")
	if len(w.acks) != 0 {
		t.Fatal("confirmed before the station had it")
	}
	b.run(time.Minute)
	in := inbox(b, "KE7ADD-2")
	if len(in) != 1 {
		t.Fatalf("%d messages arrived", len(in))
	}
	o, ok := core.ParseOutside(in[0].Mail.Body)
	if !ok || o.What != "from" || o.Call != phone || o.Text != "Home yet?" || in[0].Mail.From.String() != "KE7ADD-3" || !strings.Contains(in[0].Mail.Subject, "not verified") {
		t.Errorf("%+v %+v", o, in[0].Mail)
	}
	if fmt.Sprint(w.acks) != "[KE7ADD-2 01]" {
		t.Error("confirmed to the phone: ", w.acks)
	}
	// Its program did not hear that, and tries again.
	w.send("KE7ADD-2", "Home yet?", "01")
	b.run(time.Minute)
	if len(inbox(b, "KE7ADD-2")) != 1 || len(w.acks) != 2 {
		t.Error("a repeat: ", len(inbox(b, "KE7ADD-2")), w.acks)
	}

	it, err := b.n["KE7ADD-2"].ComposeOutside(core.MustAddr("KE7ADD-3"), "ke7add-4", "Yes, just now")
	if err != nil {
		t.Fatal(err)
	}
	b.run(2 * time.Minute)
	if fmt.Sprint(w.said) != "[KE7ADD-2: Yes, just now]" {
		t.Error("the phone got ", w.said)
	}
	if it.Outside.State != core.OutConfirmed {
		t.Errorf("the writer was not told: %+v", it.Outside)
	}
	if len(inbox(b, "KE7ADD-2")) != 1 || len(inbox(b, "KE7ADD-3")) != 0 {
		t.Error("the iGate's own business is in an inbox")
	}
	for _, x := range b.st["KE7ADD-3"].List(core.Sent) {
		if x.OutNotice() {
			t.Error("a notice was kept after it arrived")
		}
	}
	v := b.n["KE7ADD-3"].Outside()
	if v.In != 1 || v.Out != 1 || len(v.Log) != 2 {
		t.Errorf("%+v", v)
	}
}

// The owner of the iGate uses APRS without anything going on the air.
func TestOutsideOwn(t *testing.T) {
	b, w := house(t, 2)
	w.gate("KE7ADD-3")
	g := b.n["KE7ADD-3"]
	g.SetTx(false)
	sent := g.Sent
	w.send("KE7ADD-3", "Hello office", "7")
	it, err := g.ComposeOutside(core.MustAddr("KE7ADD-3"), phone, "Hello phone")
	if err != nil {
		t.Fatal(err)
	}
	b.run(time.Minute)
	if len(inbox(b, "KE7ADD-3")) != 1 || fmt.Sprint(w.acks) != "[KE7ADD-3 7]" || fmt.Sprint(w.said) != "[KE7ADD-3: Hello phone]" || it.Outside.State != core.OutConfirmed {
		t.Error(w.acks, w.said, it.Outside)
	}
	if g.Sent != sent {
		t.Error("something went on the air")
	}
}

// With transmit off a message waits, and its sender is not told it arrived.
func TestOutsideNeedsTransmit(t *testing.T) {
	b, w := house(t, 3)
	w.gate("KE7ADD-3")
	g := b.n["KE7ADD-3"]
	g.SetTx(false)
	sent := g.Sent
	w.send("KE7ADD-2", "Hello", "1")
	b.run(20 * time.Minute)
	if g.Sent != sent || len(w.acks) != 0 || len(inbox(b, "KE7ADD-2")) != 0 {
		t.Fatal("sent with transmit off")
	}
	g.SetTx(true)
	b.run(5 * time.Minute)
	if len(w.acks) != 1 || len(inbox(b, "KE7ADD-2")) != 1 {
		t.Error("not sent after transmit came on")
	}
}

// What may not go on the air does not.
func TestOutsideRefuses(t *testing.T) {
	b, w := house(t, 4)
	w.gate("KE7ADD-3", "W7BAD", "W7SEL-2")
	g := b.n["KE7ADD-3"]
	held := func() int { return len(b.st["KE7ADD-3"].List(core.Sent)) }
	g.FromOutside("W7BAD-5", "KE7ADD-2", "blocked with all its numbers", "1")
	g.FromOutside("W7SEL-2", "KE7ADD-2", "blocked", "1")
	g.FromOutside(phone, "W7FAR-1", "not a station here", "1")
	g.FromOutside(phone, "BLN1", "a bulletin", "")
	g.FromOutside("KE7ADD-2", "KE7ADD-2", "to itself", "1")
	g.FromOutside("SERVER", "KE7ADD-2", "no callsign", "1")
	g.FromOutside(phone, "KE7ADD-2", "?APRSP", "")
	g.FromOutside(phone, "KE7ADD-2", strings.Repeat("x", 300), "1")
	if held() != 0 || g.Outside().Refused != 2 {
		t.Fatal(held(), " taken, and refused ", g.Outside().Refused)
	}
	g.FromOutside("W7SEL-3", "KE7ADD-2", "another number of its owner's", "1")
	if held() != 1 {
		t.Error("refused one that is not blocked")
	}
	g.FromOutside(phone, "KE7ADD-2", "too soon after the last", "1")
	if held() != 1 {
		t.Error("two within a minute")
	}
	// A flood: from one sender, and then from many.
	for i := 0; i < 180; i++ {
		g.FromOutside(phone, "KE7ADD-2", fmt.Sprint("number ", i), fmt.Sprint(i))
		b.run(20 * time.Second)
	}
	if k := held(); k > 11 {
		t.Errorf("%d let in from a flood in an hour", k)
	}
	b.run(time.Hour)
	before := held()
	for i := 0; i < 180; i++ {
		g.FromOutside(fmt.Sprint("W7X", string(rune('A'+i%26)), "-", i%9+1), "KE7ADD-2", fmt.Sprint("number ", i), fmt.Sprint(i))
		b.run(20 * time.Second)
	}
	if k := held() - before; k > 10 {
		t.Errorf("%d let in for one station in an hour", k)
	}
	// Off again: nothing comes in.
	g.SetOutside(core.OutsideConfig{})
	before = held()
	b.run(2 * time.Hour)
	g.FromOutside(phone, "KE7ADD-2", "late", "9")
	if held() != before {
		t.Error("taken while switched off")
	}
}

// Switching it off, or blocking someone, stops what is still waiting.
func TestOutsideStop(t *testing.T) {
	for _, block := range []bool{true, false} {
		b, w := house(t, 5)
		w.gate("KE7ADD-3")
		b.off("KE7ADD-2")
		w.send("KE7ADD-2", "Hello", "1")
		b.run(10 * time.Minute)
		if block {
			w.gate("KE7ADD-3", "KE7ADD")
		} else {
			b.n["KE7ADD-3"].SetOutside(core.OutsideConfig{})
		}
		b.on("KE7ADD-2")
		b.run(time.Hour)
		if len(inbox(b, "KE7ADD-2")) != 0 || len(w.acks) != 0 {
			t.Error("delivered after it was stopped")
		}
	}
}

// A station that is away gets its message when it is back, within a day, and
// the phone hears of it then. The iGate may have been restarted meanwhile.
func TestOutsideAway(t *testing.T) {
	b, w := house(t, 6)
	w.gate("KE7ADD-3")
	b.off("KE7ADD-2")
	w.send("KE7ADD-2", "Hello", "1")
	b.run(20 * time.Minute)
	b.off("KE7ADD-3")
	b.run(time.Minute)
	b.on("KE7ADD-3")
	w.gate("KE7ADD-3")
	w.down = true
	b.on("KE7ADD-2")
	b.run(30 * time.Minute)
	if len(inbox(b, "KE7ADD-2")) != 1 || len(w.acks) != 0 {
		t.Fatal(len(inbox(b, "KE7ADD-2")), w.acks)
	}
	w.down = false
	b.run(time.Minute)
	if fmt.Sprint(w.acks) != "[KE7ADD-2 1]" {
		t.Error("confirmed: ", w.acks)
	}

	b.off("KE7ADD-2")
	w.send("KE7ADD-2", "Stale", "2")
	b.run(25 * time.Hour)
	b.on("KE7ADD-2")
	b.run(time.Hour)
	if len(inbox(b, "KE7ADD-2")) != 1 {
		t.Error("delivered a day late")
	}
}

// Nobody answers: the iGate tries six times in all and says so. A late answer
// still counts.
func TestOutsideNoAnswer(t *testing.T) {
	b, w := house(t, 7)
	w.gate("KE7ADD-3")
	w.mute = true
	it, err := b.n["KE7ADD-2"].ComposeOutside(core.MustAddr("KE7ADD-3"), phone, "Anyone?")
	if err != nil {
		t.Fatal(err)
	}
	b.run(40 * time.Minute)
	if len(w.said) != 6 || it.Outside.State != core.OutFailed || !strings.Contains(it.Outside.Note, "may have arrived") {
		t.Fatal(len(w.said), it.Outside)
	}
	w.mute = false
	no := ""
	w.gates["KE7ADD-3"].SetOutside(core.OutsideConfig{On: true, Send: func(_ core.Addr, _, _, n string) bool { no = n; return true }, Ack: func(core.Addr, string, string) bool { return true }})
	b.n["KE7ADD-2"].ComposeOutside(core.MustAddr("KE7ADD-3"), phone, "Again")
	b.run(40 * time.Minute)
	b.n["KE7ADD-3"].OutsideAck("W7XXX", "KE7ADD-2", no, false) // not the one it was for
	b.run(2 * time.Minute)
	last := b.st["KE7ADD-2"].List(core.Sent)[0]
	if last.Outside.State != core.OutFailed {
		t.Error("confirmed by somebody else")
	}
	b.n["KE7ADD-3"].OutsideAck(phone, "KE7ADD-2", no, false)
	b.run(2 * time.Minute)
	if last.Outside.State != core.OutConfirmed {
		t.Error("a late answer was lost")
	}
}

// A cloud that is no iGate says so.
func TestOutsideNoGate(t *testing.T) {
	b, _ := house(t, 8)
	it, err := b.n["KE7ADD-2"].ComposeOutside(core.MustAddr("KE7ADD-3"), phone, "Hello")
	if err != nil {
		t.Fatal(err)
	}
	b.run(3 * time.Minute)
	if it.Outside.State != core.OutFailed || !strings.Contains(it.Outside.Note, "does not pass messages") {
		t.Errorf("%+v", it.Outside)
	}
}

// Two iGates hear the phone. The one that is the station's home goes first and
// the other keeps still; if both pass it on, the station takes it once.
func TestOutsideTwoGates(t *testing.T) {
	for seed := int64(0); seed < 10; seed++ {
		b, w := house(t, 20+seed)
		b.add("W7GATE", core.Area, 14, 0, Local)
		b.run(40 * time.Minute)
		w.gate("KE7ADD-3")
		w.gate("W7GATE")
		b.n["KE7ADD-3"].OtherGate("W7GATE")
		b.n["W7GATE"].OtherGate("KE7ADD-3")
		w.send("KE7ADD-2", "Hello", "1")
		b.run(10 * time.Minute)
		passed := len(b.st["KE7ADD-3"].List(core.Sent)) + len(b.st["W7GATE"].List(core.Sent))
		if len(inbox(b, "KE7ADD-2")) != 1 || passed != 1 || len(w.acks) != 1 {
			t.Errorf("seed %d: %d arrived, %d iGates passed it on, confirmed %v", seed, len(inbox(b, "KE7ADD-2")), passed, w.acks)
		}
		// Each believes it is the one: the station has written through both.
		for _, c := range []string{"KE7ADD-3", "W7GATE"} {
			b.n["KE7ADD-2"].ComposeOutside(core.MustAddr(c), phone, "By "+c)
		}
		b.run(5 * time.Minute)
		w.send("KE7ADD-2", "Once only", "2")
		b.run(10 * time.Minute)
		if k := len(inbox(b, "KE7ADD-2")); k != 2 {
			t.Errorf("seed %d: %d messages in the inbox, not 2", seed, k)
		}
	}
}

// A station that is on APRS itself gets its messages there, not by radio. The
// phone has the callsign the office used before, so its old entry may linger.
func TestOutsideOnInternet(t *testing.T) {
	b, w := house(t, 9)
	b.add("KE7ADD-4", core.Client, 5, 5, Local)
	b.run(12 * time.Minute)
	b.off("KE7ADD-4")
	w.gate("KE7ADD-3")
	g := b.n["KE7ADD-3"]
	g.OnInternet(phone)
	g.FromOutside("KE7ADD-2", phone, "for the phone", "1")
	if len(b.st["KE7ADD-3"].List(core.Sent)) != 0 || strings.Contains(fmt.Sprint(g.Served()), phone) {
		t.Error("a message for the phone was put on the air")
	}
}

// Messages from APRS are not sent on by HF. They wait for another way.
func TestOutsideNotByHF(t *testing.T) {
	for _, hf := range []bool{true, false} {
		b := newBench(t, 10)
		b.st["KE7ADD-3"], _ = core.OpenStore("")
		st2, _ := core.OpenStore("")
		b.st["KE7ADD-2"] = st2
		mk := func(call string, role core.Role, x float64) *core.Node {
			var m core.Modem = b.a.Radio(Local, Site{x, 0, 1}, true)
			if hf {
				m = &far{Radio: b.a.Radio("HF", Site{x, 0, 1}, true), l: b.l}
			}
			n := core.NewNode(b.l, core.Config{Call: core.MustAddr(call), Role: role, Wide: true, Mailbox: role != core.Client, HopLimit: 8}, b.st[call], []core.Port{{Name: "one", Modem: m}}, 5)
			n.Start()
			b.n[call] = n
			return n
		}
		mk("KE7ADD-3", core.Area, 0)
		mk("KE7ADD-2", core.Client, 5)
		b.run(12 * time.Minute)
		w := &network{b: b, gates: map[string]*core.Node{}}
		w.gate("KE7ADD-3")
		w.send("KE7ADD-2", "Hello", "1")
		b.run(30 * time.Minute)
		if got := len(inbox(b, "KE7ADD-2")); got != map[bool]int{true: 0, false: 1}[hf] {
			t.Errorf("HF %v: %d arrived", hf, got)
		}
		if hf && len(b.st["KE7ADD-3"].List(core.Sent)) != 1 {
			t.Error("it is not waiting")
		}
	}
}

// A cloud between VHF and HF passes other mail on to HF, and keeps what came
// from APRS off it.
func TestOutsideNotByHFElsewhere(t *testing.T) {
	for seed := int64(1); seed <= 5; seed++ {
		b := newBench(t, seed)
		hf := 0
		b.a.Tap = func(band string, d []byte) {
			if f, err := core.Decode(d); err == nil && f.Type == core.TData && band == "H" && strings.Contains(string(d), "@from aprs") {
				hf++
			}
		}
		b.two("QA1RPT", core.Area, 0, false)
		b.add("KE7ADD-3", core.Area, 5, 0, "V")
		b.st["KE7ADD-2"], _ = core.OpenStore("")
		b.cfg["KE7ADD-2"] = func() *core.Node {
			r := b.a.Radio("H", Site{X: 7}, true)
			b.r["KE7ADD-2"] = []*Radio{r}
			n := core.NewNode(b.l, core.Config{Call: core.MustAddr("KE7ADD-2"), Wide: true, HopLimit: 8}, b.st["KE7ADD-2"],
				[]core.Port{{Name: "H", Modem: &far{Radio: r, l: b.l}}}, 99)
			n.Start()
			return n
		}
		b.on("KE7ADD-2")
		b.run(15 * time.Minute)
		w := &network{b: b, gates: map[string]*core.Node{}}
		w.gate("KE7ADD-3")
		b.n["KE7ADD-2"].ComposeOutside(core.MustAddr("KE7ADD-3"), phone, "First")
		b.run(10 * time.Minute)
		if len(w.said) != 1 {
			t.Fatal("seed ", seed, ": mail does not cross from HF: ", w.said)
		}
		w.send("KE7ADD-2", "Not by HF", "1")
		b.run(time.Minute)
		if len(b.st["KE7ADD-3"].List(core.Sent)) != 1 {
			t.Fatal("seed ", seed, ": the iGate did not take it")
		}
		own := b.send("KE7ADD-3", "KE7ADD-2", "ordinary mail")
		b.run(30 * time.Hour)
		if hf != 0 || len(w.acks) != 0 {
			t.Errorf("seed %d: %d pieces went by HF, confirmed %v", seed, hf, w.acks)
		}
		if own.Status != core.Delivered {
			t.Error("seed ", seed, ": ordinary mail did not go by HF: ", own.Status)
		}
		if k := len(b.st["QA1RPT"].List(core.Held)); k != 0 {
			t.Error("seed ", seed, ": still kept after a day: ", k)
		}
		for _, l := range b.n["KE7ADD-3"].Outside().Log {
			if l.FromIt && l.State != core.OutStopped {
				t.Errorf("seed %d: the iGate says %+v", seed, l)
			}
		}
	}
}

// Switching messages off tells those whose messages to APRS still wait.
func TestOutsideOffTellsWriter(t *testing.T) {
	b, w := house(t, 11)
	w.gate("KE7ADD-3")
	w.down = true
	it, _ := b.n["KE7ADD-2"].ComposeOutside(core.MustAddr("KE7ADD-3"), phone, "Hello")
	own, _ := b.n["KE7ADD-3"].ComposeOutside(core.MustAddr("KE7ADD-3"), phone, "Hello too")
	b.run(5 * time.Minute)
	b.n["KE7ADD-3"].SetOutside(core.OutsideConfig{Quiet: true}) // off to the practice channel
	b.run(5 * time.Minute)
	if it.Outside.State != core.OutWaiting {
		t.Fatal(it.Outside)
	}
	b.n["KE7ADD-3"].SetOutside(core.OutsideConfig{})
	b.run(5 * time.Minute)
	for _, x := range []*core.Item{it, own} {
		if x.Outside.State != core.OutFailed || !strings.Contains(x.Outside.Note, "no longer passes") {
			t.Errorf("%+v", x.Outside)
		}
	}
}

// Nor does a cloud send one by HF that it has in its mailbox. The station had
// VHF when the message came for it, and comes back with HF alone.
func TestOutsideNotByHFFromMailbox(t *testing.T) {
	for _, back := range []string{"H", "V"} {
		b := newBench(t, 3)
		b.two("QA1RPT", core.Area, 0, false)
		b.add("KE7ADD-3", core.Client, 5, 0, "V") // an iGate need not be a cloud
		b.add("KE7ADD-2", core.Client, 7, 0, "V")
		b.run(15 * time.Minute)
		w := &network{b: b, gates: map[string]*core.Node{}}
		w.gate("KE7ADD-3")
		b.off("KE7ADD-2")
		w.send("KE7ADD-2", "Hello", "1")
		b.run(40 * time.Minute)
		if len(b.st["QA1RPT"].List(core.Held)) != 1 {
			t.Fatal("it is not in the mailbox")
		}
		b.off("KE7ADD-3") // so that only the mailbox can deliver it
		b.cfg["KE7ADD-2"] = func() *core.Node {
			r := b.a.Radio(back, Site{X: 7}, true)
			var m core.Modem = r
			if back == "H" {
				m = &far{Radio: r, l: b.l}
			}
			n := core.NewNode(b.l, core.Config{Call: core.MustAddr("KE7ADD-2"), Wide: true, HopLimit: 8}, b.st["KE7ADD-2"], []core.Port{{Name: back, Modem: m}}, 99)
			n.Start()
			return n
		}
		b.on("KE7ADD-2")
		b.run(3 * time.Hour)
		if got := len(inbox(b, "KE7ADD-2")); got != map[string]int{"H": 0, "V": 1}[back] {
			t.Errorf("back on %s: %d arrived", back, got)
		}
		b.run(25 * time.Hour)
		for _, it := range b.st["QA1RPT"].List(core.Held) { // a receipt for the iGate may wait here longer
			if it.Mail.To.String() == "KE7ADD-2" {
				t.Error("kept for more than a day")
			}
		}
	}
}
