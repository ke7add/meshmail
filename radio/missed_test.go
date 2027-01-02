package radio

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"meshmail/core"
)

// missedFirst has two people join a chat at a cloud, and the second miss all
// that comes for a while from the moment the first writes, as it does when it
// sends itself. It says how long the line took to come, or 0.
func missedFirst(t *testing.T, seed int64, settle time.Duration) time.Duration {
	a := newParty(t, seed, 1200*time.Millisecond, map[[2]int]bool{{8, 9}: true}, "QR1AAA-1", "QK1BBB", "QK2CCC")
	for i, n := range a.node {
		n.OnChat = func(core.Addr, string) {}
		n.ChatJoin(false)
		if i > 0 {
			a.run(12 * time.Second)
		}
	}
	a.run(settle)
	from := a.l.Now()
	rx := a.ends[2].rx
	a.ends[2].rx = func(r core.Rx) {
		if a.l.Now().Sub(from) > 9*time.Second {
			rx(r)
		}
	}
	text := fmt.Sprintf("first line %d, is anyone there tonight", seed)
	if err := a.node[1].ChatSend(text); err != nil {
		t.Fatal(err)
	}
	for a.l.Now().Sub(from) < 4*time.Minute {
		a.run(200 * time.Millisecond)
		if slices.ContainsFunc(a.node[2].Chat().Lines, func(x *core.ChatLine) bool { return x.Text == text }) {
			return a.l.Now().Sub(from)
		}
	}
	return 0
}

// A line that one of the others missed comes again. The cloud had passed it
// on, and that was all its writer waited for.
func TestMissedFirst(t *testing.T) {
	never, slow, runs := 0, 0, 40
	for s := range runs {
		switch d := missedFirst(t, int64(s+1), time.Duration(s%5)*7*time.Second); {
		case d == 0:
			never++
		case d > time.Minute:
			slow++
		}
	}
	t.Logf("of %d, %d never came and %d took over a minute", runs, never, slow)
	if never > runs/20 || slow > runs/5 {
		t.Fail()
	}
}
