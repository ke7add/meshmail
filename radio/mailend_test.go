package radio

import (
	"slices"
	"strings"
	"testing"
	"time"

	"meshmail/core"
)

// TestLineAfterMail has a line written just as a long message has ended. It
// used to wait as if more of the message could follow, and took 12 seconds.
func TestLineAfterMail(t *testing.T) {
	for writer := range 2 {
		var ds []time.Duration
		for seed := int64(1); seed <= 12; seed++ {
			a := newTrio(t, seed, 1200*time.Millisecond, "QK1AAA", "QK2BBB-1")
			for _, n := range a.node {
				n.OnChat = func(core.Addr, string) {}
				n.ChatJoin(false)
				a.run(10 * time.Second)
			}
			a.mail(t, 1, 7500, 0)
			a.run(40 * time.Second)
			it, err := a.node[0].Compose(a.node[1].Cfg.Call, "long", strings.Repeat("The quick brown fox jumps over the lazy dog. 0123456789\n", 400))
			if err != nil {
				t.Fatal(err)
			}
			for start := a.l.Now(); it.Status != core.Delivered; a.run(100 * time.Millisecond) {
				if a.l.Now().Sub(start) > 20*time.Minute {
					t.Fatal("the message is not through")
				}
			}
			a.run(2 * time.Second)
			at := a.l.Now()
			if err := a.node[writer].ChatSend("just after"); err != nil {
				t.Fatal(err)
			}
			for a.l.Now().Sub(at) < 5*time.Minute && !slices.ContainsFunc(a.node[1-writer].Chat().Lines, func(l *core.ChatLine) bool { return l.Text == "just after" }) {
				a.run(100 * time.Millisecond)
			}
			ds = append(ds, a.l.Now().Sub(at))
		}
		t.Logf("station %d writes: %s", writer, spread(ds)) // sorts them
		if m := ds[len(ds)/2]; m > 7*time.Second {
			t.Errorf("the middle line took %v", m)
		}
	}
}
