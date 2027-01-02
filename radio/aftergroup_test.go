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

// TestChatAfterGroup has four write to each other while a long message goes to
// three of them. All who have a line waiting see its end at the same moment.
// With the real modem two of them then started together three times running, and
// lines were lost, or stayed "waiting" while others took their turns.
func TestChatAfterGroup(t *testing.T) {
	seeds := int64(30)
	if os.Getenv("MEET_SEEDS") != "" {
		seeds = 150
	}
	type line struct {
		text     string
		at, came time.Duration
	}
	lines, lost, frames, hit, twice := 0, 0, 0, 0, 0
	var took []time.Duration
	for seed := int64(1); seed <= seeds; seed++ {
		a := newPartyOff(t, seed, 1200*time.Millisecond, nil, "QE1AAA", "QE2BBB", "QE3CCC", "QE4DDD")
		for _, n := range a.node {
			n.Cfg.Plain = false
			n.Start()
			a.run(300 * time.Millisecond)
		}
		a.run(time.Duration(3+a.rng.Intn(5)) * time.Minute)
		for _, n := range a.node {
			n.OnChat = func(core.Addr, string) {}
			n.ChatJoin(false)
			a.run(8 * time.Second)
		}
		a.run(20 * time.Second)
		var to []core.Addr
		for _, n := range a.node[1:] {
			to = append(to, n.Cfg.Call)
		}
		var body strings.Builder
		for body.Len() < 40000 {
			fmt.Fprintf(&body, "%x ", a.rng.Uint32()&0xFFFF)
		}
		first, start := len(a.log), a.l.Now()
		items, err := a.node[0].ComposeGroup(to, "Net", body.String())
		if err != nil {
			t.Fatal(err)
		}
		var said []*line
		end := time.Duration(0) // when the last of them has the message
		for end == 0 || a.l.Now().Sub(start) < end+time.Minute {
			now := a.l.Now().Sub(start)
			if end == 0 && (now > 6*time.Minute || !slices.ContainsFunc(items, func(it *core.Item) bool { return it.Status != core.Delivered })) {
				end = now
			}
			if end == 0 && now > time.Duration(6+9*len(said))*time.Second {
				l := &line{text: strings.TrimSpace(fmt.Sprintf("line %d %s", len(said), strings.Repeat("x", 20*(len(said)%8)))), at: now}
				a.node[len(said)%4].ChatSend(l.text)
				said = append(said, l)
			}
			for _, l := range said {
				lacks := func(n *core.Node) bool {
					return !slices.ContainsFunc(n.Chat().Lines, func(x *core.ChatLine) bool { return x.Text == l.text })
				}
				if l.came == 0 && !slices.ContainsFunc(a.node, lacks) {
					l.came = now
				}
			}
			a.run(200 * time.Millisecond)
		}
		for _, l := range said {
			if lines++; l.came == 0 {
				lost++
				t.Logf("seed %d: %q, written at %v, was not read by all", seed, l.text, l.at)
			} else {
				took = append(took, l.came-l.at)
			}
		}
		pair, again := "", false
		for i := first + 1; i < len(a.log); i++ {
			x, y := a.log[i-1], a.log[i]
			if y.at-start.Sub(a.start) > end {
				if frames++; y.lost {
					hit++
				}
			}
			if x.f.Type == core.TChat && y.f.Type == core.TChat && y.at < x.until {
				p := fmt.Sprint(min(x.from, y.from), max(x.from, y.from))
				again = again || p == pair
				pair = p
			}
		}
		if again {
			twice++
		}
	}
	slices.Sort(took)
	t.Logf("%d of %d lines not read by all within a minute of the message; %d of %d frames after it met another, the same two again in %d of %d runs; half the lines took %v, nine in ten %v",
		lost, lines, hit, frames, twice, seeds, took[len(took)/2], took[len(took)*9/10])
	if lost*100 > lines || hit*4 > frames || twice*6 > int(seeds) {
		t.Error("too many")
	}
}
