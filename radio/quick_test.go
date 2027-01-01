package radio

import (
	"fmt"
	"os"
	"slices"
	"strconv"
	"testing"
	"time"

	"meshmail/core"
	"meshmail/radio/airtest"
)

// How long a chat line and a message take through real modems joined in
// software, and how soon after one station's last sound another starts. A
// station keyed directly stays keyed for 150 ms after its last data, so nobody
// may start sooner than that; one that keys from its audio needs longer.
// QUICK=6 sends six lines each way and as many messages.
func TestQuick(t *testing.T) {
	rounds := 1
	if v, _ := strconv.Atoi(os.Getenv("QUICK")); v > 0 {
		rounds = v
	}
	if !HasBuiltin() || testing.Short() {
		t.Skip("needs modem73, and takes two minutes")
	}
	bin, err := Unpack(t.TempDir())
	if err != nil || bin == "" {
		t.Fatal(err)
	}
	t.Setenv("TEST_TXDELAY", "100")
	t.Setenv("TEST_VOX", "250,150")
	t.Setenv("FAST_AT", "15")
	english, err := os.ReadFile("../README.md") // real text, which squeezes as real text does
	if err != nil {
		t.Fatal(err)
	}
	kinds := []string{"QK2BBB", "QK2BBB-1"}
	if v := os.Getenv("QUICK_ONLY"); v != "" {
		kinds = []string{v}
	}
	for _, c := range kinds { // keyed directly, and by VOX
		w := airtest.NewParty(t, 150)
		a := newStation(t, w, "QK1AAA", bin)
		waitFor(t, "modem start", 30*time.Second, func() bool { _, ok := a.link.Status(); return ok })
		b := newStation(t, w, c, bin)
		waitFor(t, "hearing each other", 3*time.Minute, func() bool {
			n := 0
			for _, s := range []*station{a, b} {
				s.loop.Do(func() { n += min(1, len(s.node.Snapshot().Neighbors)) })
			}
			return n == 2
		})
		time.Sleep(50 * time.Second) // two that start at once have much to say at first
		for _, s := range []*station{a, b} {
			s.loop.Do(func() { s.node.OnChat = func(core.Addr, string) {}; s.node.ChatJoin(false) })
			time.Sleep(6 * time.Second)
		}
		settled := time.Now()
		traceReset()
		var came, knew, mail []time.Duration
		for i := 0; i < 2*rounds; i++ {
			from, to := a, b
			if i%2 == 1 {
				from, to = b, a
			}
			text := fmt.Sprintf("%d, and a line of about sixty characters, as people write", i)
			began := time.Now()
			from.loop.Do(func() {
				if err := from.node.ChatSend(text); err != nil {
					t.Error(err)
				}
			})
			has := func(s *station, f func(*core.ChatLine) bool) bool {
				var v core.ChatView
				s.loop.Do(func() { v = s.node.Chat() })
				return slices.ContainsFunc(v.Lines, func(l *core.ChatLine) bool { return l.Text == text && f(l) })
			}
			got, told := false, false
			for time.Since(began) < 40*time.Second && !told {
				if !got && has(to, func(*core.ChatLine) bool { return true }) {
					got, came = true, append(came, time.Since(began))
				}
				if has(from, func(l *core.ChatLine) bool { return len(l.Heard) > 0 }) {
					told, knew = true, append(knew, time.Since(began))
				}
				time.Sleep(20 * time.Millisecond)
			}
			time.Sleep(4 * time.Second) // until nothing has been on the channel for 3 s, which is when a line goes at once
		}
		body := string(english[len(english)-7500:])
		if os.Getenv("QUICK_LOG") == "chat" {
			body = "short"
		}
		for i := 0; i < rounds; i++ {
			var it *core.Item
			began := time.Now()
			a.loop.Do(func() { it, _ = a.node.Compose(b.node.Cfg.Call, "x", body) })
			waitFor(t, "the message", 3*time.Minute, func() (ok bool) {
				a.loop.Do(func() { ok = it.Status == core.Delivered })
				return
			})
			mail = append(mail, time.Since(began))
			time.Sleep(2 * time.Second)
		}
		if os.Getenv("QUICK_LOG") != "" {
			t.Logf("\n%s", traceDump())
		}
		gaps := map[int][]time.Duration{}
		runs, spoilt := w.Runs(), false
		for i := 1; i < len(runs); i++ {
			if runs[i].Start.Before(settled) {
				continue
			}
			g := runs[i].Start.Sub(runs[i-1].End)
			// What is sent after two met is no answer: nobody heard what came before.
			was := spoilt
			spoilt = g < 0
			if runs[i].From == runs[i-1].From || g > 1500*time.Millisecond || was && g >= 0 {
				continue
			}
			gaps[runs[i-1].From] = append(gaps[runs[i-1].From], g)
			if g < 0 {
				t.Logf("two at once: %v, at %v", g, runs[i].Start.Sub(settled))
				continue
			}
			lead := 100 * time.Millisecond // it is keyed this long before its first sound
			if runs[i].From == 1 && c != "QK2BBB" {
				lead = 0
			}
			if g-lead < 150*time.Millisecond {
				t.Errorf("%s: station %d was keyed %v after the last sound of the other, at %v\n%s", c, runs[i].From, g-lead, runs[i].Start.Sub(settled), traceDump())
			}
		}
		for _, l := range [][]time.Duration{came, knew, mail, gaps[0], gaps[1]} {
			slices.Sort(l)
		}
		r := func(l []time.Duration) string {
			if len(l) == 0 {
				return "none"
			}
			return fmt.Sprintf("%.2f / %.2f / %.2f s (%d)", l[0].Seconds(), l[len(l)/2].Seconds(), l[len(l)-1].Seconds(), len(l))
		}
		t.Logf("%s, least / middle / most: the line came after %s; its writer knew after %s; a message of %d characters %s; first sound after %s at a station keyed directly; after the other %s",
			c, r(came), r(knew), len(body), r(mail), r(gaps[0]), r(gaps[1]))
		a.stop()
		b.stop()
	}
}
