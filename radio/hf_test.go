package radio

import (
	"strconv"
	"strings"
	"testing"
	"time"

	"meshmail/core"
	"meshmail/radio/airtest"
)

// Two stations on HF with the real modem. The first lines of chat go with the
// full header and the writer's key. After that each has shown that it reads
// the brief header, and a line of 60 characters goes in the short frame. Mail
// goes in RDM-1200.
func TestHF(t *testing.T) {
	if testing.Short() {
		t.Skip("takes two minutes")
	}
	bin := modem(t)
	w := airtest.New(t, 9500) // heard at about 7 dB
	al, a, _ := bare(t, "QK1AAA", bin, core.Client, Config{Band: "hf", Audio: w.Addr()})
	bl, b, _ := bare(t, "QK2BBB", bin, core.Client, Config{Band: "hf", Audio: w.Addr()})
	soon(t, "they meet", 90*time.Second, al, func() bool { return len(a.Snapshot().Neighbors) > 0 })
	soon(t, "they meet", 90*time.Second, bl, func() bool { return len(b.Snapshot().Neighbors) > 0 })
	time.Sleep(30 * time.Second) // while they introduce themselves
	say := func(l *core.Loop, n *core.Node, ol *core.Loop, o *core.Node, text string) time.Duration {
		l.Do(func() {
			if err := n.ChatSend(text); err != nil {
				t.Error(err)
			}
		})
		took := soon(t, text, 90*time.Second, ol, func() bool {
			for _, x := range o.Chat().Lines {
				if x.Text == text {
					return x.Key == ""
				}
			}
			return false
		})
		time.Sleep(15 * time.Second) // for its receipt
		return took
	}
	for _, l := range []struct {
		l *core.Loop
		n *core.Node
	}{{al, a}, {bl, b}} {
		l.l.Do(func() { l.n.ChatJoin(true) })
	}
	line := func(s string) string { return (s + strings.Repeat("-and-so-on", 6))[:60] }
	var took time.Duration
	for i := 0; i < 6 && (i == 0 || took > 6*time.Second); i++ { // the first to both, and a receipt can be lost
		if i%2 == 0 {
			took = say(al, a, bl, b, line("line "+strconv.Itoa(i)))
		} else {
			took = say(bl, b, al, a, line("line "+strconv.Itoa(i)))
		}
		t.Logf("line %d took %.1f s", i, took.Seconds())
	}
	if took > 6*time.Second {
		t.Errorf("a line of 60 characters still takes %v", took)
	}
	var it *core.Item
	al.Do(func() {
		it, _ = a.Compose(core.MustAddr("QK2BBB"), "Hello", strings.Repeat("by HF and no wire. ", 100))
	})
	took = soon(t, "the message is delivered", 200*time.Second, al, func() bool { return it.Status == core.Delivered })
	var mode string
	var said float64
	al.Do(func() {
		for _, x := range a.Snapshot().Neighbors {
			mode, said = x.Mode, x.Their
		}
	})
	t.Logf("1,900 characters in %.0f s, %s, heard at %.0f dB", took.Seconds(), mode, said)
	if !strings.Contains(mode, "RDM-1200") {
		t.Errorf("mail went in %s", mode)
	}
}
