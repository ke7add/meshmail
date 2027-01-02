package sim

import (
	"os"
	"strings"
	"testing"
	"time"

	"meshmail/core"
)

// talkers is a cloud with stations around it: the first two are out of each
// other's reach, and all are in the chat.
func talkers(t *testing.T, seed int64, calls ...string) *bench {
	b := newBench(t, seed)
	b.add("QA1RPT", core.Area, 0, 0, Local)
	at := [][2]float64{{-15, 0}, {15, 0}, {0, 15}, {0, -15}, {-14, 3}, {14, 3}}
	for i, c := range calls {
		b.add(c, core.Client, at[i][0], at[i][1], Local)
	}
	b.run(12 * time.Minute)
	for _, c := range calls {
		b.attend(c)
		b.n[c].ChatJoin(false)
		b.run(20 * time.Second)
	}
	b.run(time.Minute)
	return b
}

// attend has someone reading at a station for good.
func (b *bench) attend(c string) { b.n[c].OnChat = func(core.Addr, string) {} }

func (b *bench) says(c, text string) *core.ChatLine {
	b.t.Helper()
	b.must(b.n[c].ChatSend(text))
	return b.line(c, c, text)
}

func (b *bench) line(at, from, text string) *core.ChatLine {
	var l *core.ChatLine
	for _, x := range b.n[at].Chat().Lines {
		if x.From.String() == from && x.Text == text {
			if l != nil {
				b.t.Errorf("%s has %q from %s twice", at, text, from)
			}
			l = x
		}
	}
	return l
}

func TestChat(t *testing.T) {
	var slowest time.Duration
	again, unseen, untold := 0, 0, 0
	for seed := int64(1); seed <= 30; seed++ {
		b := talkers(t, seed, "QK1AAA", "QK2BBB")
		if w := b.n["QK1AAA"].Chat().Who; len(w) != 1 || w[0].Call.String() != "QK2BBB" {
			unseen++ // nobody answers a word of greeting, so now and then one is lost
		}
		for i, text := range []string{"Good evening all", strings.Repeat("é", 150), "  two\r\nlines\x07 \u202eand more "} {
			from, to := "QK1AAA", "QK2BBB"
			if i == 1 {
				from, to = to, from
			}
			b.says(from, text)
			want := core.CleanChat(text)
			if i == 2 && want != "two  lines and more" {
				t.Fatalf("cleaned to %q", want)
			}
			d, ok := b.until(90*time.Second, func() bool { return b.line(to, from, want) != nil })
			slowest = max(slowest, d)
			if !ok {
				t.Errorf("seed %d: line %d did not arrive: %+v", seed, i, b.line(from, from, want))
				continue
			}
			if l := b.line(to, from, want); l.Key != "" || l.Mine {
				t.Errorf("%+v", l)
			}
			b.run(70 * time.Second)
			l := b.line(from, from, want)
			if len(l.Heard) == 0 && l.Passed.String() == "QA1RPT" {
				untold++ // the receipt met a call, as happens in 1 to 6 of 300 depending on the minute
			} else if len(l.Heard) != 1 || l.Heard[0].String() != to || l.Passed.String() != "QA1RPT" {
				t.Errorf("seed %d: the writer of line %d is told %+v", seed, i, l)
			}
			if l.Status == "again" {
				again++
			}
		}
		if n := len(b.n["QA1RPT"].Chat().Lines); n != 3 {
			t.Errorf("the cloud has %d lines", n)
		}
	}
	t.Logf("slowest line %v, %d of 90 went twice; %d of 30 did not see the other come; %d receipts lost", slowest.Round(100*time.Millisecond), again, unseen, untold)
	if unseen > 3 || untold > 5 || again > 9 {
		t.Error("too many")
	}
}

func TestChatLoss(t *testing.T) {
	sent, got, told := 0, 0, 0
	for seed := int64(1); seed <= 30; seed++ {
		b := talkers(t, seed, "QK1AAA", "QK2BBB")
		b.a.Loss = 0.2
		for i := 0; i < 4; i++ {
			text := "line " + string(rune('a'+i))
			b.says("QK1AAA", text)
			b.run(80 * time.Second)
			sent++
			if b.line("QK2BBB", "QK1AAA", text) != nil {
				got++
			}
			if l := b.line("QK1AAA", "QK1AAA", text); len(l.Heard) > 0 {
				told++
				if b.line("QK2BBB", "QK1AAA", text) == nil {
					t.Error("told of a line that did not arrive")
				}
			}
		}
	}
	// One try alone gets 64 of 100 over two hops.
	t.Logf("a fifth of all frames lost: %d of %d lines arrived, %d receipts", got, sent, told)
	if got < sent*78/100 {
		t.Error("too few")
	}
}

// Hop limits, and no frame passed on twice by one cloud.
func TestChatHops(t *testing.T) {
	for hops := 1; hops <= 4; hops++ {
		b, names := chain(t, 4, map[string]int{})
		frames := map[string]int{}
		b.a.Tap = func(_ string, d []byte) {
			if f, err := core.Decode(d); err == nil && f.Type == core.TChat {
				frames[f.Prev.String()]++
			}
		}
		n := b.n["QK1AAA"]
		n.SetChat(core.ChatConfig{Hops: hops})
		for i := 0; i < 3; i++ {
			b.says("QK1AAA", "hello "+string(rune('1'+i)))
			b.run(2 * time.Minute)
		}
		for i, c := range names[1:] {
			if got, want := len(b.n[c].Chat().Lines) > 0, i < hops; got != want {
				t.Errorf("hop limit %d: %s, %d hops away, has it: %v", hops, c, i+1, got)
			}
			if frames[c] > 2*3 {
				t.Errorf("%s passed on %d frames of 3 lines", c, frames[c])
			}
		}
	}
}

// Six people on one cloud: the channel carries lines and not receipts.
func TestChatNet(t *testing.T) {
	calls := []string{"QK1AAA", "QK2BBB", "QK3CCC", "QK4DDD", "QK5EEE", "QK6FFF"}
	got, want, frames, lines := 0, 0, 0, 0
	for seed := int64(1); seed <= 10; seed++ {
		b := talkers(t, seed, calls...)
		b.a.Tap = func(_ string, d []byte) {
			if f, err := core.Decode(d); err == nil && f.Type == core.TChat {
				frames++
			}
		}
		for i := 0; i < 12; i++ {
			c := calls[i%6]
			b.says(c, "round "+string(rune('a'+i)))
			lines++
			b.run(15 * time.Second)
		}
		b.run(2 * time.Minute)
		for i := 0; i < 12; i++ {
			for _, c := range calls {
				if c != calls[i%6] {
					want++
					if b.line(c, calls[i%6], "round "+string(rune('a'+i))) != nil {
						got++
					}
				}
			}
		}
	}
	t.Logf("%d of %d copies arrived, %.1f frames a line", got, want, float64(frames)/float64(lines))
	if got < want*95/100 || frames > lines*3 {
		t.Error("too few arrived or too much was sent")
	}
}

func TestChatTransmitOff(t *testing.T) {
	b := talkers(t, 3, "QK1AAA", "QK2BBB")
	n := b.n["QK1AAA"]
	n.SetTx(false)
	sent := n.Sent
	if n.ChatSend("anyone?") == nil {
		t.Error("took a line with transmit off")
	}
	b.says("QK2BBB", "still there?")
	b.run(3 * time.Minute)
	if n.Sent != sent || b.line("QK1AAA", "QK2BBB", "still there?") == nil {
		t.Error("with transmit off a station reads and says nothing")
	}
	n.SetTx(true)
	b.run(3 * time.Minute)
	if n.ChatSend("  \n ") == nil || n.ChatSend(strings.Repeat("x", core.MaxChat+1)) == nil {
		t.Error("took an empty or an endless line")
	}
	// One who is not in the chat reads along and sends no receipt.
	b.n["QK2BBB"].ChatLeave()
	b.run(time.Minute)
	if w := n.Chat().Who; len(w) != 0 {
		t.Error("still there after leaving: ", w)
	}
	b.says("QK1AAA", "gone?")
	b.run(2 * time.Minute)
	if l := b.line("QK1AAA", "QK1AAA", "gone?"); len(l.Heard) != 0 || b.line("QK2BBB", "QK1AAA", "gone?") == nil {
		t.Errorf("%+v", l)
	}
}

// Chat during a long message: both must get through, and the message must not
// take much longer for it.
func TestChatBesideMail(t *testing.T) {
	var plain, with, line time.Duration
	lost := 0
	const rounds = 30
	for seed := int64(1); seed <= rounds; seed++ {
		for _, chat := range []bool{false, true} {
			b := talkers(t, seed, "QK1AAA", "QK2BBB", "QK3CCC", "QK4DDD")
			it := b.send("QK1AAA", "QK2BBB", string(make([]byte, 12000)))
			if os.Getenv("SHORT") != "" && chat { // how a short message fares in the same place
				b.run(10 * time.Second)
				m := b.send("QK3CCC", "QK4DDD", "is the channel busy")
				d, _ := b.until(20*time.Minute, func() bool { return m.Status == core.Delivered })
				line += d
			} else if chat {
				b.run(10 * time.Second)
				b.says("QK3CCC", "is the channel busy")
				d, ok := b.until(3*time.Minute, func() bool { return b.line("QK4DDD", "QK3CCC", "is the channel busy") != nil })
				line += d
				if !ok {
					lost++
					l := b.line("QK3CCC", "QK3CCC", "is the channel busy")
					t.Logf("seed %d: line lost, its writer told %s, passed %s", seed, l.Status, l.Passed)
				}
			}
			d, ok := b.until(30*time.Minute, func() bool { return it.Status == core.Delivered })
			if !ok {
				t.Fatalf("seed %d: %s", seed, steps(it))
			}
			d = it.Steps[len(it.Steps)-1].At.Sub(it.Steps[0].At)
			if chat {
				with += d
			} else {
				plain += d
			}
		}
	}
	t.Logf("mail %v, with chat %v; the line %v; %d lines lost", plain/rounds, with/rounds, line/rounds, lost)
	if lost > 3 || with > plain*13/10 {
		t.Error("they get in each other's way")
	}
}

// A line is shown to one who has no key for its writer, marked, and a forged
// one is not shown at all.
func TestChatForged(t *testing.T) {
	b := talkers(t, 2, "QK1AAA", "QK2BBB")
	var frame []byte
	b.a.Tap = func(_ string, d []byte) {
		if f, err := core.Decode(d); err == nil && f.Type == core.TChat && f.Prev == f.Src && f.Payload[0] == 1 {
			frame = append([]byte(nil), d...)
		}
	}
	b.says("QK1AAA", "the real one")
	b.run(time.Minute)
	f, _ := core.Decode(frame)
	rx := b.a.Radio(Local, Site{1, 1, 1}, true)
	send := func(change func(*core.Frame)) {
		g := *f
		g.Payload = append([]byte(nil), f.Payload...)
		g.Prev = core.MustAddr("QK8XXX")
		g.ID += 1000
		change(&g)
		rx.Send(g.Encode(), false, func() {})
		b.run(20 * time.Second)
	}
	n := len(b.n["QK2BBB"].Chat().Lines)
	send(func(g *core.Frame) { g.Payload[7] = 'T' })
	send(func(g *core.Frame) { g.Signed = false })
	send(func(g *core.Frame) { g.Src = core.MustAddr("QK3CCC") })
	if k := len(b.n["QK2BBB"].Chat().Lines); k != n {
		t.Errorf("%d forged lines shown", k-n)
	}
	// Its key is not known any more, and its next line brings it along.
	b.n["QK2BBB"].AcceptKey(core.MustAddr("QK1AAA"))
	b.says("QK1AAA", "once more")
	b.run(2 * time.Minute)
	if l := b.line("QK2BBB", "QK1AAA", "once more"); l == nil {
		t.Error("the line of a stranger was dropped")
	}
}

// A cloud with VHF and HF keeps chat off HF until its owner says otherwise. A
// station with HF alone uses it.
func TestChatHF(t *testing.T) {
	b := newBench(t, 4)
	hf := 0
	b.a.Tap = func(band string, d []byte) {
		if f, err := core.Decode(d); err == nil && f.Type == core.TChat && band == "H" {
			hf++
		}
	}
	shop := b.two("QA1RPT", core.Area, 0, false)
	b.add("QK1AAA", core.Client, 5, 0, "V")
	st, _ := core.OpenStore("")
	b.n["QK9HFX"] = core.NewNode(b.l, core.Config{Call: core.MustAddr("QK9HFX"), Wide: true, HopLimit: 8}, st,
		[]core.Port{{Name: "H", Modem: &far{Radio: b.a.Radio("H", Site{X: 7}, true), l: b.l}}}, 99)
	b.n["QK9HFX"].Start()
	b.run(12 * time.Minute)
	b.says("QK1AAA", "stays on VHF")
	b.run(2 * time.Minute)
	if hf != 0 || b.line("QA1RPT", "QK1AAA", "stays on VHF") == nil {
		t.Error("chat went to HF unasked: ", hf)
	}
	b.says("QK9HFX", "from HF")
	b.run(2 * time.Minute)
	if b.line("QK1AAA", "QK9HFX", "from HF") == nil {
		t.Error("a line from HF was not passed on to VHF")
	}
	shop.n.SetChat(core.ChatConfig{Hops: 2, HF: true})
	b.says("QK1AAA", "to HF too")
	b.run(2 * time.Minute)
	if b.line("QK9HFX", "QK1AAA", "to HF too") == nil {
		t.Error("not passed on to HF though switched on")
	}
}
