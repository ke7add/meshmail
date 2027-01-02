package radio

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"meshmail/core"
)

// Five people talk, each answering some seconds after reading, while two of
// them exchange long mail. Nobody says by itself that a line has come in so
// large a company, but the acknowledgements of the mail do, and a line that
// none of them names goes once more. Before, 23 of 131 lines were lost.
func TestFiveBesideMail(t *testing.T) {
	calls := []string{"QK1AAA", "QK2BBB", "QK3CCC", "QK4DDD", "QK5EEE"}
	var took []time.Duration
	lost, lines := 0, 0
	for seed := int64(1); seed <= 6; seed++ {
		a := newParty(t, seed, 1200*time.Millisecond, nil, calls...)
		for _, n := range a.node {
			n.OnChat = func(core.Addr, string) {}
			n.ChatJoin(false)
			a.run(7 * time.Second)
		}
		a.run(2 * time.Minute)
		has := func(text string) bool {
			for _, n := range a.node {
				if !slices.ContainsFunc(n.Chat().Lines, func(l *core.ChatLine) bool { return l.Text == text }) {
					return false
				}
			}
			return true
		}
		var it *core.Item
		for k, end := 0, a.l.Now().Add(10*time.Minute); a.l.Now().Before(end); k++ {
			if it == nil || it.Status == core.Delivered {
				it, _ = a.node[1].Compose(a.node[0].Cfg.Call, "long", strings.Repeat("The quick brown fox jumps over the lazy dog. 0123456789\n", 700))
			}
			text := fmt.Sprintf("%d: %s", k, strings.Repeat("words ", 1+a.rng.Intn(15)))
			text = strings.TrimSpace(text)
			at := a.l.Now()
			if a.node[a.rng.Intn(5)].ChatSend(text) != nil {
				t.Fatal("not taken")
			}
			for !has(text) && a.l.Now().Sub(at) < 90*time.Second {
				a.run(200 * time.Millisecond)
			}
			lines++
			if has(text) {
				took = append(took, a.l.Now().Sub(at))
			} else {
				lost++
			}
			a.run(time.Duration(3000+a.rng.Intn(6000)) * time.Millisecond)
		}
	}
	slices.Sort(took)
	t.Logf("%d of %d lines lost, the others after %s", lost, lines, spread(took))
	if lost*12 > lines || took[len(took)/2] > 10*time.Second {
		t.Errorf("%d of %d lines lost, the middle one took %v", lost, lines, took[len(took)/2])
	}
}
