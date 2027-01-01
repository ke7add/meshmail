package radio

import (
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"meshmail/core"
)

// TestThird: two stations exchange long mail, one message after another, and
// all three write. The lines of the one outside the mail must arrive too: up to
// 0.3.27 most were lost when two or more messages were waiting. THIRD=1 runs
// every case, on more channels.
func TestThird(t *testing.T) {
	last := int64(7)
	if os.Getenv("THIRD") != "" {
		last = 13
	}
	for _, c := range []struct {
		name    string
		mails   int
		writers []int
		gap     int // ms between lines, at least
	}{
		{"no mail, all write", 0, []int{0, 1, 2}, 14000},
		{"5 mails, nobody writes", 5, []int{2}, 100000000},
		{"2 mails, third writes", 2, []int{2}, 14000},
		{"1 mail, third writes", 1, []int{2}, 14000},
		{"5 mails, third writes", 5, []int{2}, 14000},
		{"5 mails, third writes each minute", 5, []int{2}, 60000},
		{"1 mail, all write", 1, []int{0, 1, 2}, 14000},
		{"5 mails, all write", 5, []int{0, 1, 2}, 14000},
		{"5 mails, all write, slower", 5, []int{0, 1, 2}, 30000},
	} {
		if last < 13 && c.mails < 2 {
			continue
		}
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			var took [3][]time.Duration
			var lines, lost [3]int
			through := 0
			for seed := int64(2); seed <= last; seed++ {
				a := newTrio(t, seed, 1200*time.Millisecond, "QK1AAA", "QK2BBB-1", "QK3CCC")
				for _, n := range a.node {
					n.OnChat = func(core.Addr, string) {}
					n.ChatJoin(false)
					a.run(time.Duration(8000+a.rng.Intn(8000)) * time.Millisecond)
				}
				a.mail(t, 1, 7500, 0)
				a.run(40 * time.Second)
				start, from := a.l.Now(), int(seed)%2
				var its []*core.Item
				for range c.mails {
					it, _ := a.node[from].Compose(a.node[1-from].Cfg.Call, "long", strings.Repeat("The quick brown fox jumps over the lazy dog. 0123456789\n", 1000))
					its = append(its, it)
				}
				busy := func() bool {
					return c.mails == 0 && a.l.Now().Sub(start) < 4*time.Minute || slices.ContainsFunc(its, func(it *core.Item) bool { return it.Status != core.Delivered }) && a.l.Now().Sub(start) < 15*time.Minute
				}
				type said struct {
					text string
					by   int
					at   time.Time
					came time.Duration
				}
				var all []*said
				next := start.Add(10 * time.Second)
				end := time.Time{}
				for end.IsZero() || a.l.Now().Before(end) {
					if now := a.l.Now(); end.IsZero() && !now.Before(next) {
						s := &said{text: fmt.Sprintf("line %d", len(all)), by: c.writers[a.rng.Intn(len(c.writers))], at: now}
						if a.node[s.by].ChatSend(s.text) == nil {
							all = append(all, s)
						}
						next = now.Add(time.Duration(c.gap+a.rng.Intn(12000)) * time.Millisecond)
					}
					a.run(200 * time.Millisecond)
					if end.IsZero() && !busy() {
						end = a.l.Now().Add(3 * time.Minute)
					}
					for _, s := range all {
						n := 0
						for _, x := range a.node {
							if s.came == 0 && slices.ContainsFunc(x.Chat().Lines, func(l *core.ChatLine) bool { return l.Text == s.text }) {
								n++
							}
						}
						if n == 3 {
							s.came = a.l.Now().Sub(s.at)
						}
					}
				}
				for _, s := range all {
					k := 0
					if s.by == 2 {
						k = 1
					}
					lines[k]++
					if s.came == 0 {
						lost[k]++
					} else {
						took[k] = append(took[k], s.came)
					}
				}
				for _, it := range its {
					if it.Status == core.Delivered {
						through++
					}
				}
			}
			o := ""
			for k, who := range []string{"mail's two ends", "the third"} {
				if lines[k] > 0 {
					o += fmt.Sprintf("; %s: %d of %d lost, ", who, lost[k], lines[k])
					if len(took[k]) > 0 {
						o += spread(took[k])
					}
				}
			}
			t.Logf("%s%s; mails through %d of %d", c.name, o, through, int(last-1)*c.mails)
			if sum := lost[0] + lost[1]; sum*50 > lines[0]+lines[1] || through < int(last-1)*c.mails {
				t.Errorf("%d of %d lines lost, %d messages through", sum, lines[0]+lines[1], through)
			}
		})
	}
}
