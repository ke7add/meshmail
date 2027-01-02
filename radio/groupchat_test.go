package radio

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"meshmail/core"
)

// One long message after another goes to the whole chat, and all of them write
// meanwhile. Their lines used to start together in the one gap after the
// answers, and half of them were never read by everyone. Now each answer says
// that its station has a line, and they take turns.
func TestChatBesideGroup(t *testing.T) {
	var took []time.Duration
	lines, lost := 0, 0
	for seed := int64(1); seed <= 4; seed++ {
		a := newTrio(t, seed, time.Second, "KA1AAA", "KB1BBB", "KC1CCC", "KD1DDD", "KE1EEE")
		for _, n := range a.node {
			n.Cfg.Plain = false // for these a message to several goes the ordinary way
			n.OnChat = func(core.Addr, string) {}
			n.ChatJoin(false)
			a.run(time.Duration(8000+a.rng.Intn(8000)) * time.Millisecond)
		}
		var to []core.Addr
		for _, n := range a.node[1:] {
			to = append(to, n.Cfg.Call)
		}
		type said struct {
			text string
			at   time.Time
			came bool
		}
		var all []*said
		var its []*core.Item
		start, mails := a.l.Now(), 0
		next := start.Add(40 * time.Second)
		for a.l.Now().Sub(start) < 9*time.Minute {
			now := a.l.Now()
			busy := now.Sub(start) < 7*time.Minute
			if busy && !slices.ContainsFunc(its, func(it *core.Item) bool { return it.Status != core.Delivered }) {
				var b strings.Builder
				for range 300 {
					fmt.Fprintf(&b, "%x ", a.rng.Uint32())
				}
				var err error
				if its, err = a.node[0].ComposeGroup(to, "long", b.String()); err != nil {
					t.Fatal(err)
				}
				mails++
			}
			if busy && !now.Before(next) {
				s := &said{text: fmt.Sprintf("line %d %s", len(all), strings.Repeat("x", []int{5, 40, 110}[len(all)%3])), at: now}
				if a.node[a.rng.Intn(len(a.node))].ChatSend(s.text) == nil {
					all = append(all, s)
				}
				next = now.Add(time.Duration(12000+a.rng.Intn(10000)) * time.Millisecond)
			}
			a.run(200 * time.Millisecond)
			for _, s := range all {
				if !s.came && !slices.ContainsFunc(a.node, func(n *core.Node) bool {
					return !slices.ContainsFunc(n.Chat().Lines, func(l *core.ChatLine) bool { return l.Text == s.text })
				}) {
					s.came = true
					took = append(took, a.l.Now().Sub(s.at))
				}
			}
		}
		for _, s := range all {
			if lines++; !s.came {
				lost++
			}
		}
		if mails < 4 {
			t.Errorf("seed %d: only %d messages set out", seed, mails)
		}
	}
	slices.Sort(took)
	mid := took[len(took)/2]
	t.Logf("%d lines, %d not read by all; the middle one took %.0f s", lines, lost, mid.Seconds())
	if lost*10 > lines || mid > 25*time.Second {
		t.Errorf("%d of %d lines were not read by all, and the middle one took %.0f s", lost, lines, mid.Seconds())
	}
}
