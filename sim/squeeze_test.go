package sim

import (
	"strings"
	"testing"
	"time"

	"meshmail/core"
)

const longLetter = "Good morning. Thank you for the report about the repeater. I will be on the mountain on Saturday and can look at the antenna then. Please let me know if you would like to come along. 73, and talk to you on the net tonight.\n"

// forms counts the first pieces of mail on the air that are squeezed and
// plain, by the station they are for, and the bytes of all pieces.
type forms struct {
	squeezed, plain map[core.Addr]int
	bytes           int
}

func (b *bench) forms() *forms {
	c := &forms{map[core.Addr]int{}, map[core.Addr]int{}, 0}
	b.a.Tap = func(_ string, data []byte) {
		f, err := core.Decode(data)
		if err != nil || f.Type != core.TData || len(f.Payload) < 12 {
			return
		}
		c.bytes += len(data)
		at := 10 + 1 + 7*int(f.Payload[10]) // after the message's number, the piece's, and the mailboxes that kept it
		if f.Payload[8] != 0 || at >= len(f.Payload) {
			return
		}
		if f.Payload[at] == 'Z' {
			c.squeezed[f.Dst]++
		} else {
			c.plain[f.Dst]++
		}
	}
	return c
}

// TestSqueezedMail: two stations find out from each other's answers that both
// read squeezed mail, and remember it over a restart.
func TestSqueezedMail(t *testing.T) {
	b := newBench(t, 1)
	b.add("QK1AAA", core.Client, 0, 0, Local)
	b.add("QK2BBB", core.Client, 1, 0, Local)
	b.run(15 * time.Minute)
	send := func(from, to, body string) time.Duration {
		it := b.send(from, to, body)
		d, ok := b.until(10*time.Minute, func() bool { return it.Status == core.Delivered })
		if !ok {
			t.Fatalf("%s to %s: %s", from, to, steps(it))
		}
		if got := b.st[to].Items[it.Mail.ID]; got == nil || got.Mail.Body != body {
			t.Fatal("the message is not the one sent")
		}
		b.run(20 * time.Second)
		return d
	}
	send("QK1AAA", "QK2BBB", "Hello")
	send("QK2BBB", "QK1AAA", "Hello to you")
	long := longLetter
	for i := 0; i < 8; i++ { // not the same text over and over, which would squeeze to nothing
		long += strings.ToUpper(longLetter[i*20:i*20+20]) + strings.Repeat(string(rune('a'+i)), i) + " is what was said. "
	}
	c := b.forms()
	d := send("QK1AAA", "QK2BBB", long)
	t.Logf("%d characters in %d bytes of frames, %v", len(long), c.bytes, d)
	send("QK2BBB", "QK1AAA", long)
	if c.squeezed[core.MustAddr("QK1AAA")] == 0 || c.squeezed[core.MustAddr("QK2BBB")] == 0 || c.bytes > len(long)*2 {
		t.Errorf("not squeezed: %v", c)
	}
	b.off("QK1AAA")
	b.on("QK1AAA")
	b.run(2 * time.Minute)
	c = b.forms()
	send("QK1AAA", "QK2BBB", long)
	if c.squeezed[core.MustAddr("QK2BBB")] == 0 || c.plain[core.MustAddr("QK2BBB")] > 0 {
		t.Errorf("after a restart: %v", c)
	}
}

// TestSqueezedFarMail: across the practice region, through clouds and the
// backbone, and through a mailbox while the addressee is switched off.
func TestSqueezedFarMail(t *testing.T) {
	squeezed := 0
	for seed := int64(1); seed <= 8; seed++ {
		b, first := firstUse(t, seed, 0, 40*time.Minute, time.Minute)
		if _, ok := b.until(20*time.Minute, func() bool { return first.Status == core.Delivered }); !ok {
			t.Fatal(steps(first))
		}
		c := b.forms()
		for i, to := range []string{"QK7PAL", "QK7PAL", "QK4YOU"} {
			from := "QK4YOU"
			if to == from {
				from = "QK7PAL"
			}
			body := strings.Repeat(longLetter, 3+i)
			it := b.send(from, to, body)
			if _, ok := b.until(30*time.Minute, func() bool { return it.Status == core.Delivered }); !ok {
				t.Fatalf("seed %d: %s", seed, steps(it))
			}
			if b.st[to].Items[it.Mail.ID].Mail.Body != body {
				t.Fatal("the message is not the one sent")
			}
		}
		off := b.send("QK4YOU", "QK7SAM", strings.Repeat(longLetter, 4)) // kept in a mailbox
		b.run(5 * time.Minute)
		b.add("QK7SAM", core.Client, -12, 22, Local)
		if _, ok := b.until(30*time.Minute, func() bool { return off.Status == core.Delivered }); !ok {
			t.Fatalf("seed %d: %s", seed, steps(off))
		}
		for _, k := range c.squeezed {
			squeezed += k
		}
		t.Logf("seed %d: squeezed %v, plain %v", seed, c.squeezed, c.plain)
	}
	if squeezed < 16 {
		t.Errorf("only %d messages went squeezed", squeezed)
	}
}

// TestSqueezeOneWay: mail that only ever goes one way, each message in one
// piece. Its receipts stand in for the acknowledgements that say how a station
// reads mail, so in 0.3.29 the sender could go on for ever without knowing.
func TestSqueezeOneWay(t *testing.T) {
	b := newBench(t, 1)
	b.add("QK1AAA", core.Client, 0, 0, Local)
	b.add("QK2BBB", core.Client, 1, 0, Local)
	b.run(15 * time.Minute)
	b.st["QK1AAA"].State.Squeeze, b.st["QK1AAA"].State.Mixed = nil, nil // whatever calls have told it
	c := b.forms()
	for i := 0; i < 5; i++ {
		it := b.send("QK1AAA", "QK2BBB", longLetter)
		if _, ok := b.until(10*time.Minute, func() bool { return it.Status == core.Delivered }); !ok {
			t.Fatal(steps(it))
		}
		b.run(5 * time.Second)
	}
	if to := core.MustAddr("QK2BBB"); c.plain[to] > 2 || c.squeezed[to] < 3 {
		t.Errorf("still plain: %v", c)
	}
}
