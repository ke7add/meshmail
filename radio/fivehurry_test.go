package radio

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"meshmail/core"
)

// Five people type whenever they like, a line every 8 seconds between them,
// while two of them exchange long mail. All who waited started in the same gap
// and nobody read any of them: 35 to 40 lines in 100 were lost for good.
func TestFiveHurriedBesideMail(t *testing.T) {
	for _, calls := range [][]string{
		{"QR1AAA-1", "QK1BBB", "QK2CCC", "QK3DDD", "QK4EEE"},
		{"QK1AAA", "QK2BBB", "QK3CCC", "QK4DDD", "QK5EEE"},
	} {
		lost, lines, mails := 0, 0, 0
		for seed := int64(1); seed <= 12; seed++ {
			a := newParty(t, seed, 1200*time.Millisecond, nil, calls...)
			for _, n := range a.node {
				n.OnChat = func(core.Addr, string) {}
				n.ChatJoin(false)
				a.run(7 * time.Second)
			}
			a.run(2 * time.Minute)
			var it *core.Item
			var all []string
			next := a.l.Now()
			for end := next.Add(8 * time.Minute); a.l.Now().Before(end); a.run(200 * time.Millisecond) {
				if it == nil || it.Status == core.Delivered {
					if it != nil {
						mails++
					}
					it, _ = a.node[1].Compose(a.node[0].Cfg.Call, "long", strings.Repeat("The quick brown fox jumps over the lazy dog. 0123456789\n", 700))
				}
				if a.l.Now().Before(next) {
					continue
				}
				text := strings.TrimSpace(fmt.Sprintf("%d: %s", len(all), strings.Repeat("words ", 1+a.rng.Intn(15))))
				if a.node[a.rng.Intn(5)].ChatSend(text) == nil {
					all = append(all, text)
				}
				next = a.l.Now().Add(time.Duration(a.rng.ExpFloat64() * 8e9))
			}
			a.run(4 * time.Minute)
			for _, text := range all {
				lines++
				for _, n := range a.node {
					if !slices.ContainsFunc(n.Chat().Lines, func(l *core.ChatLine) bool { return l.Text == text }) {
						lost++
						break
					}
				}
			}
		}
		t.Logf("%s and four others: %d of %d lines lost, %d long messages arrived", calls[0], lost, lines, mails)
		if lost*100 > 15*lines || mails < 12 {
			t.Error("not as it should be")
		}
	}
}
