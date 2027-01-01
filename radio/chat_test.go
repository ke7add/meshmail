package radio

import (
	"strings"
	"testing"
	"time"

	"meshmail/core"
	"meshmail/radio/airtest"
)

// TestChatOverModem73 has two stations and a cloud talk through real modems
// joined in software: how long a line takes, and that its writer hears who got it.
func TestChatOverModem73(t *testing.T) {
	bin := modem(t)
	w := airtest.NewParty(t, 150)
	roles["QR1AAA"] = core.Area
	defer delete(roles, "QR1AAA")
	newStation(t, w, "QR1AAA", bin)
	a, b := newStation(t, w, "QK1BBB", bin), newStation(t, w, "QK2CCC", bin)
	dump := watch(a, b)
	defer func() {
		if t.Failed() {
			t.Log("\n" + dump() + traceDump())
		}
	}()
	view := func(s *station) (v core.ChatView) { s.loop.Do(func() { v = s.node.Chat() }); return }
	waitFor(t, "finding the cloud", 6*time.Minute, func() bool {
		n := 0
		for _, s := range []*station{a, b} {
			s.loop.Do(func() {
				if s.node.Snapshot().Home == core.MustAddr("QR1AAA") {
					n++
				}
			})
		}
		return n == 2
	})
	time.Sleep(time.Minute) // three that start at once have much to say at first
	for _, s := range []*station{a, b} {
		s.loop.Do(func() { s.node.OnChat = func(core.Addr, string) {}; s.node.ChatJoin(false) })
		time.Sleep(12 * time.Second)
	}
	told := 0
	for i, text := range []string{"Good evening", strings.Repeat("x", core.MaxChat)} {
		from, to := a, b
		if i == 1 {
			from, to = b, a
		}
		from.loop.Do(func() {
			if err := from.node.ChatSend(text); err != nil {
				t.Error(err)
			}
		})
		d := waitFor(t, "the line", time.Minute, func() bool {
			l := view(to).Lines
			return len(l) == i+1 && l[i].Text == text && l[i].Key == ""
		})
		// The answer is sent once, so now and then a greeting frame spoils it.
		k := time.Now()
		for time.Since(k) < 40*time.Second && len(view(from).Lines[i].Heard) == 0 {
			time.Sleep(100 * time.Millisecond)
		}
		l := view(from).Lines[i]
		told += len(l.Heard)
		t.Logf("%d characters arrived in %v; %v later its writer saw: %s, passed on by %s, got by %v", len(text), d.Round(100*time.Millisecond), time.Since(k).Round(100*time.Millisecond), l.Status, l.Passed, l.Heard)
		time.Sleep(10 * time.Second)
	}
	if told == 0 {
		t.Error("neither writer was told that the line had arrived")
	}
}

// TestChatTurns counts how often frames of a chat meet on the air. A modem
// takes about a second to tell that someone else has keyed up, so two stations
// with something to say at the same moment would spoil each other's line.
func TestChatTurns(t *testing.T) {
	for _, calls := range [][]string{{"QR1AAA-1", "QK1BBB", "QK2CCC"}, {"QR1AAA-1", "QK1BBB", "QK2CCC", "QK3DDD"}, {"QK1BBB", "QK2CCC", "QK3DDD"}, {"QR1AAA-1", "QK1BBB"}} {
		var came, knew []time.Duration
		lines, again, lost, met, frames := 0, 0, 0, 0, 0
		for seed := int64(1); seed <= 30; seed++ {
			a := newTrio(t, seed, 1200*time.Millisecond, calls...)
			var who []int
			for i, c := range calls {
				if !strings.Contains(c, "-") || len(calls) == 2 { // with two, the cloud's owner talks too
					who = append(who, i)
					a.node[i].OnChat = func(core.Addr, string) {}
					a.node[i].ChatJoin(false)
					a.run(time.Duration(a.rng.Intn(15000)) * time.Millisecond)
				}
			}
			a.run(30 * time.Second)
			from := len(a.log)
			for k := 0; k < 6; k++ {
				s := who[k%len(who)]
				text := strings.Repeat(string(rune('a'+k)), []int{12, 60, 200}[k%3])
				if err := a.node[s].ChatSend(text); err != nil {
					t.Fatal(err)
				}
				began := a.l.Now()
				all, told := time.Duration(0), time.Duration(0)
				for a.l.Now().Sub(began) < 40*time.Second || told == 0 && a.l.Now().Sub(began) < 90*time.Second {
					a.run(100 * time.Millisecond)
					n := 0
					for _, i := range who {
						for _, l := range a.node[i].Chat().Lines {
							if l.Text == text {
								n++
								if i == s && told == 0 && len(l.Heard) == len(who)-1 {
									told = a.l.Now().Sub(began)
								}
							}
						}
					}
					if all == 0 && n == len(who) {
						all = a.l.Now().Sub(began)
					}
				}
				lines++
				if all == 0 {
					lost++
				} else {
					came = append(came, all)
				}
				if told > 0 {
					knew = append(knew, told)
				}
				for _, l := range a.node[s].Chat().Lines {
					if l.Text == text && l.Status == "again" {
						again++
					}
				}
			}
			for _, x := range a.log[from:] {
				if x.f != nil && x.f.Type == core.TChat {
					frames++
					if x.lost {
						met++
					}
				}
			}
		}
		n, sp := len(knew), spread(knew)
		t.Logf("%v: %d lines, %d did not reach everyone, %d sent twice; all had it after %s; the writer knew (%d) after %s; %d of %d frames met another",
			calls, lines, lost, again, spread(came), n, sp, met, frames)
		if lost > lines/20 || again > lines/5 || n < lines*17/20 || met > frames/8 {
			t.Error("too many frames met")
		}
	}
}
