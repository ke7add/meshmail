package radio

import (
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"meshmail/core"
	"meshmail/radio/airtest"
)

// One message for stations that are there and some that are not, with a line of
// chat just after it: nobody waits for those that are missing.
func TestMissingModem(t *testing.T) {
	if os.Getenv("GROUP") == "" {
		t.Skip("set GROUP")
	}
	bin := modem(t)
	w := airtest.NewParty(t, 150)
	calls := []string{"QM1AAA", "QM2BBB", "QM3CCC"}
	var st []*station
	for i, c := range calls {
		whole[c] = true
		st = append(st, newStation(t, w, c, bin))
		waitFor(t, c+" connecting", time.Minute, func() bool { return w.Here() > i })
	}
	traceReset()
	waitFor(t, "meeting", 6*time.Minute, func() (ok bool) {
		ok = true
		for _, s := range st {
			s.loop.Do(func() { ok = ok && len(s.node.Snapshot().Neighbors) == len(st)-1 })
		}
		return ok
	})
	time.Sleep(time.Minute)
	for _, s := range st {
		s.loop.Do(func() {
			s.node.OnChat = func(core.Addr, string) {}
			s.node.ChatJoin(false)
		})
		time.Sleep(12 * time.Second)
	}
	time.Sleep(20 * time.Second)
	words := func(n int, tag string) string {
		s := tag
		for i := 0; len(s) < n; i++ {
			s += " " + strings.Fields("net meets seven hill repeater bring water batteries map north road closed snow noon cedar generator")[(i*i+i/3)%16]
		}
		return s
	}
	first, _ := strconv.Atoi(os.Getenv("MISSING_FROM")) // leaves out the cases before that one
	for i, k := range []struct {
		name  string
		to    []string
		here  []int
		size  int
		limit time.Duration // for the message to be with those who are there
	}{
		{"one there, one unknown", []string{"QX1XXX", calls[1]}, []int{1}, 300, 12 * time.Second},
		{"one there, one unknown, long", []string{"QX2XXX", calls[1]}, []int{1}, 7500, 25 * time.Second},
		{"two there, two unknown", []string{"QX3XXX", "QX4XXX", calls[1], calls[2]}, []int{1, 2}, 300, 12 * time.Second},
		{"two there, two unknown, long", []string{"QX5XXX", "QX6XXX", calls[1], calls[2]}, []int{1, 2}, 7500, 35 * time.Second},
		{"one there, one just gone", []string{calls[2], calls[1]}, []int{1}, 300, 15 * time.Second},
		{"one there, one just gone, long", []string{calls[2], calls[1]}, []int{1}, 7500, 40 * time.Second},
	} {
		if i < first {
			continue
		}
		if strings.Contains(k.name, "just gone") && !strings.Contains(k.name, "long") {
			st[2].loop.Do(func() { st[2].node.SetTx(false) }) // as good as off
			time.Sleep(5 * time.Second)
		}
		traceReset()
		text, line := words(k.size, "case "+string(rune('A'+i))), "anyone there? "+string(rune('A'+i))
		var to []core.Addr
		for _, c := range k.to {
			to = append(to, core.MustAddr(c))
		}
		start := time.Now()
		st[0].loop.Do(func() {
			if _, err := st[0].node.ComposeGroup(to, "", text); err != nil {
				t.Error(err)
			}
		})
		var mail, chat, wrote time.Duration
		for time.Since(start) < 90*time.Second && (mail == 0 || chat == 0) {
			if wrote == 0 && time.Since(start) > 2*time.Second {
				wrote = time.Since(start)
				st[0].loop.Do(func() {
					if err := st[0].node.ChatSend(line); err != nil {
						t.Error(err)
					}
				})
			}
			n := 0
			for _, h := range k.here {
				st[h].loop.Do(func() {
					if slices.ContainsFunc(st[h].node.Store.List(core.Inbox), func(it *core.Item) bool { return strings.HasSuffix(it.Mail.Body, text) }) {
						n++
					}
				})
			}
			if n == len(k.here) && mail == 0 {
				mail = time.Since(start)
			}
			st[1].loop.Do(func() {
				if chat == 0 && slices.ContainsFunc(st[1].node.Chat().Lines, func(c *core.ChatLine) bool { return c.Text == line }) {
					chat = time.Since(start) - wrote
				}
			})
			time.Sleep(100 * time.Millisecond)
		}
		t.Logf("RESULT %s, %d characters: with all who are there after %.1f s, chat line after %.1f s", k.name, k.size, mail.Seconds(), chat.Seconds())
		if mail == 0 || mail > k.limit || chat == 0 {
			t.Errorf("%s: too slow\n%s", k.name, traceDump())
		}
		if os.Getenv("GROUP_LOG") != "" {
			t.Log("\n" + traceDump())
		}
		time.Sleep(75 * time.Second) // until the looking and trying is over
	}
}
