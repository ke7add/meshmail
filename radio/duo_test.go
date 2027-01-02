package radio

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"meshmail/core"
)

// Two people write quickly, without waiting for each other. On the air, 1 Jan
// 2027, their lines met each other and the receipts, and so did the repeats:
// one was never read and others took a minute. Here 69 of 1,199 were lost.
func TestTwoQuick(t *testing.T) {
	for _, c := range []struct {
		name         string
		writers      int
		lines, apart int
		mail         int
		most         time.Duration // nine lines in ten have to be there by then
	}{
		{"one writes", 1, 5, 3, 0, 6 * time.Second},
		{"both write", 2, 5, 3, 0, 16 * time.Second},
		{"beside long mail", 2, 3, 12, 30000, 14 * time.Second},
	} {
		for _, blind := range []time.Duration{500 * time.Millisecond, 1200 * time.Millisecond} {
			t.Run(fmt.Sprint(c.name, " ", blind), func(t *testing.T) {
				var took []time.Duration
				lines, lost, sends, order := 0, 0, 0, 0
				for seed := int64(1); seed <= 30; seed++ {
					a := newTrio(t, seed, blind, "QR1AAA-1", "QK1BBB")
					for _, n := range a.node {
						n.OnChat = func(core.Addr, string) {}
						n.ChatJoin(false)
						a.run(5 * time.Second)
					}
					a.run(time.Minute)
					if c.mail > 0 {
						body := ""
						for len(body) < c.mail {
							body += fmt.Sprint(a.rng.Int63(), " ")
						}
						a.node[1].Compose(a.node[0].Cfg.Call, "long", body)
						a.run(8 * time.Second)
					}
					type said struct {
						by   int
						text string
						at   time.Time
						took time.Duration
					}
					var all []*said
					var next [2]time.Time
					for i := range next {
						next[i] = a.l.Now().Add(time.Duration(a.rng.Intn(2000)) * time.Millisecond)
					}
					first, left := len(a.log), [2]int{c.lines, c.lines * (c.writers - 1)}
					for end := a.l.Now().Add(3 * time.Minute); a.l.Now().Before(end); a.run(100 * time.Millisecond) {
						for i := range next {
							if left[i] == 0 || a.l.Now().Before(next[i]) {
								continue
							}
							left[i]--
							next[i] = a.l.Now().Add(time.Duration(c.apart*1000+a.rng.Intn(1000)) * time.Millisecond)
							s := &said{by: i, text: fmt.Sprintf("%d of %d: a line of ordinary length here", left[i], i), at: a.l.Now()}
							if err := a.node[i].ChatSend(s.text); err != nil {
								t.Fatal(err)
							}
							all = append(all, s)
						}
						for _, s := range all {
							if s.took == 0 && slices.ContainsFunc(a.node[1-s.by].Chat().Lines, func(l *core.ChatLine) bool { return l.Text == s.text }) {
								s.took = a.l.Now().Sub(s.at)
							}
						}
					}
					for _, x := range a.log[first:] {
						if x.f != nil && x.f.Type == core.TChat {
							sends += len(core.PackLines(x.f))
						}
					}
					for i := range a.node {
						var got, wrote []string
						for _, l := range a.node[i].Chat().Lines {
							if !l.Mine {
								got = append(got, l.Text)
							}
						}
						for _, s := range all {
							if s.by != i && slices.Contains(got, s.text) {
								wrote = append(wrote, s.text)
							}
						}
						if strings.Join(got, "|") != strings.Join(wrote, "|") {
							order++
						}
					}
					for _, s := range all {
						lines++
						if s.took == 0 {
							lost++
							continue
						}
						took = append(took, s.took)
					}
				}
				slices.Sort(took)
				nine := took[len(took)*9/10]
				t.Logf("%d of %d lines lost, the middle one took %.1f s, nine in ten within %.1f, the slowest %.1f; each went %.2f times; %d times out of order",
					lost, lines, took[len(took)/2].Seconds(), nine.Seconds(), took[len(took)-1].Seconds(), float64(sends)/float64(lines), order)
				if lost > 0 || nine > c.most || sends*2 > lines*3 {
					t.Error("not as it should be")
				}
			})
		}
	}
}

// A station's call to everyone does not run into the answer to its line. On
// the air, 1 Jan 2027, one did, and the chat went the slow way for ten minutes.
func TestCallWaitsForAnswer(t *testing.T) {
	met, calls, lines, slow := 0, 0, 0, 0
	for seed := int64(1); seed <= 20; seed++ {
		a := newTrio(t, seed, 500*time.Millisecond, "QR1AAA-1", "QK1BBB")
		for _, n := range a.node {
			n.OnChat = func(core.Addr, string) {}
			n.ChatJoin(false)
			a.run(5 * time.Second)
		}
		a.run(4 * time.Minute)
		first := len(a.log)
		for i := 0; i < 200; i++ {
			if a.node[i%2].ChatSend(fmt.Sprintf("line %d of ordinary length, nothing more", i)) == nil {
				lines++
			}
			a.run(time.Duration(4000+a.rng.Intn(6000)) * time.Millisecond)
		}
		for i, x := range a.log[first:] {
			if x.f == nil {
				continue
			}
			if x.f.Type == core.TChat && x.until-x.at > 2*time.Second {
				slow++
			}
			if x.f.Type != core.THello {
				continue
			}
			calls++
			// Two may still start by chance at the same moment after a silence.
			// This is about a call just after a line, when the answer is due.
			if w := a.log[first+i-1]; i > 0 && w.f != nil && w.f.Type == core.TChat && w.f.Payload[0] != 2 && x.at > w.until && x.at-w.until < 1500*time.Millisecond {
				met++
			}
		}
	}
	t.Logf("%d lines: %d of %d calls came when an answer was due, %d frames went the slow way", lines, met, calls, slow)
	// How many go the slow way is mostly chance: 11 to 273 in batches of this size.
	if met > 0 || calls == 0 {
		t.Error("calls get in the way of chat")
	}
}
