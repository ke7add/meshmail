package radio

import (
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"meshmail/core"
)

// TestNet compares chat in a group as it was before 0.3.28 ("-") with how it
// is now ("net"). NET=10 (seeds) go test ./radio -run TestNet$ -v; NET_ONLY
// picks scenarios by name, NET_MODES the modes, NET_CSV a file.
func TestNet(t *testing.T) {
	seeds, _ := strconv.Atoi(os.Getenv("NET"))
	if seeds == 0 {
		t.Skip("set NET to the number of seeds")
	}
	c, a, b, d, e, f, c2 := "QR1AAA-1", "QK1BBB", "QK2CCC", "QK3DDD", "QK4EEE", "QK5FFF", "QR2ZZZ-2"
	pairs := func(l ...[2]int) map[[2]int]bool {
		m := map[[2]int]bool{}
		for _, p := range l {
			m[p] = true
		}
		return m
	}
	settle := 30 * time.Minute
	if d, err := time.ParseDuration(os.Getenv("NET_SETTLE")); err == nil {
		settle = d
	}
	var all []talk
	for _, pace := range []string{"free", "live", "spaced"} {
		all = append(all,
			talk{calls: []string{c, a}, writer: "all", pace: pace},
			talk{calls: []string{c, a, b}, writer: "all", pace: pace},
			talk{calls: []string{c, a, b}, writer: "all", pace: pace, quiet: true},
			talk{calls: []string{c, a, b, d}, writer: "all", pace: pace},
			talk{calls: []string{c, a, b, d, e}, writer: "all", pace: pace},
			talk{calls: []string{a, b, d}, writer: "all", pace: pace},
			talk{calls: []string{a, b, d, e, f}, writer: "all", pace: pace},
			talk{calls: []string{c, a, c2, b}, writer: "all", pace: pace},
			// The clients hear only the cloud.
			talk{calls: []string{c, a, b, d}, writer: "all", pace: pace, deaf: pairs([2]int{1, 2}, [2]int{1, 3}, [2]int{2, 3})},
			// No cloud, and the two outer stations hear only the middle one.
			talk{calls: []string{a, b, d}, writer: "all", pace: pace, deaf: pairs([2]int{1, 2})},
		)
	}
	all = append(all,
		talk{calls: []string{c, a, b, d}, writer: "all", pace: "free", loss: 0.15},
		talk{calls: []string{c, a, b, d}, writer: "all", pace: "live", loss: 0.15},
		talk{calls: []string{c, a, b, d}, writer: "all", pace: "free", gone: true},
		talk{calls: []string{c, a, b, d}, writer: "all", pace: "free", gone: true, quits: 1},
		talk{calls: []string{c, a, b, d}, writer: "all", pace: "live", gone: true, quits: 1},
		talk{calls: []string{a, b, d, e}, writer: "all", pace: "free", gone: true, quits: 1},
		talk{calls: []string{c, a, b, d}, writer: "all", pace: "free", old: []int{2}},
		talk{calls: []string{c, a, b, d}, writer: "all", pace: "live", old: []int{2}},
		talk{calls: []string{c, a, b, d}, writer: "all", pace: "free", old: []int{0}},
		talk{calls: []string{c, a, b}, writer: "all", pace: "live", mail: 7500},
		talk{calls: []string{c, a, b}, writer: "all", pace: "free", mail: 7500},
	)
	for _, pace := range []string{"free", "live", "spaced"} {
		// Two clouds with two stations each, which hear nobody else. A line
		// goes two hops as a rule, so many miss it, before and after.
		all = append(all, talk{calls: []string{c, a, b, c2, d, e}, writer: "all", pace: pace,
			deaf: pairs([2]int{0, 4}, [2]int{0, 5}, [2]int{1, 3}, [2]int{2, 3}, [2]int{1, 4}, [2]int{1, 5}, [2]int{2, 4}, [2]int{2, 5})})
	}
	modes := []string{"-", "net"}
	if m := os.Getenv("NET_MODES"); m != "" {
		modes = strings.Split(m, ",")
	}
	rows := make([]string, len(all)*len(modes))
	t.Run("all", func(t *testing.T) {
		for i, s := range all {
			if o := os.Getenv("NET_ONLY"); !strings.Contains(s.name()+"$", o) {
				continue
			}
			for j, m := range modes {
				s := s
				s.before, s.lines, s.settle = m == "-", 12, settle
				t.Run(m, func(t *testing.T) {
					t.Parallel()
					rows[i*len(modes)+j] = m + "," + s.run(t, seeds).row
				})
			}
		}
	})
	if p := os.Getenv("NET_CSV"); p != "" {
		os.WriteFile(p, []byte("mode,scenario,lines,missed_someone,seconds_median,seconds_90th,sent_once,sent_twice,sent_more,writer_told_all,told_median,frames_hit,frames,mail_sent,mail_arrived,refused\n"+strings.Join(rows, "")), 0644)
	}
}

// TestChatGroup has everyone in a group type whenever they like, so that
// lines often meet on the air. Before 0.3.28 a third to three quarters of
// them missed somebody in companies like these.
func TestChatGroup(t *testing.T) {
	c, a, b, d := "QR1AAA-1", "QK1BBB", "QK2CCC", "QK3DDD"
	hidden := map[[2]int]bool{{1, 2}: true, {1, 3}: true, {2, 3}: true}
	for _, x := range []struct {
		talk
		missed int // at most this many lines in 100 may miss someone
	}{
		{talk{calls: []string{c, a, b, d}, writer: "all"}, 6},
		{talk{calls: []string{a, b, d}, writer: "all"}, 5},
		{talk{calls: []string{c, a, b, d}, writer: "all", deaf: hidden}, 18},
		{talk{calls: []string{a, b, d}, writer: "all", deaf: map[[2]int]bool{{1, 2}: true}}, 18},
		{talk{calls: []string{c, a, b, d}, writer: "all", gone: true, quits: 1}, 15},
		{talk{calls: []string{c, a, b, d}, writer: "all", loss: 0.15}, 22},
	} {
		x := x
		x.pace, x.lines, x.settle = "free", 12, 30*time.Minute
		t.Run(x.name(), func(t *testing.T) {
			t.Parallel()
			if n := x.run(t, 20); n.missed*100 > x.missed*n.lines {
				t.Errorf("%d of %d lines missed someone", n.missed, n.lines)
			}
		})
	}
}

// TestChatGroupQuick has people in a group answer each other as they do in a
// live chat. The middle line must be there in little more than its own time on
// the air and the modem's: turns, which make people wait, are for when lines meet.
func TestChatGroupQuick(t *testing.T) {
	c, a, b, d, e := "QR1AAA-1", "QK1BBB", "QK2CCC", "QK3DDD", "QK4EEE"
	for _, calls := range [][]string{{c, a, b}, {c, a, b, d}, {c, a, b, d, e}, {a, b, d, e}} {
		s := talk{calls: calls, writer: "all", pace: "live", lines: 12, settle: 30 * time.Minute}
		t.Run(s.name(), func(t *testing.T) {
			t.Parallel()
			if n := s.run(t, 20); n.half > 6 || n.missed*100 > 4*n.lines {
				t.Errorf("the middle line took %.1f s, and %d of %d missed someone", n.half, n.missed, n.lines)
			}
		})
	}
}

// TestChatGroupOld has one station on a version that does not read a frame of
// several lines. The chat must be no worse than when
// all are on that version.
func TestChatGroupOld(t *testing.T) {
	for _, old := range []int{0, 2} {
		s := talk{calls: []string{"QR1AAA-1", "QK1BBB", "QK2CCC", "QK3DDD"}, writer: "all", pace: "free", lines: 12, settle: 30 * time.Minute}
		was := s
		was.before = true
		s.old = []int{old}
		t.Run(s.name(), func(t *testing.T) {
			t.Parallel()
			if now, then := s.run(t, 20), was.run(t, 20); (now.missed-then.missed)*100 > 8*now.lines {
				t.Errorf("%d of %d lines missed someone, and %d when all are on the older version", now.missed, now.lines, then.missed)
			}
		})
	}
}

// TestPackForged changes frames of several lines on the way, as noise or
// someone with ill intent would. Nobody may be shown a line that its writer
// did not write.
func TestPackForged(t *testing.T) {
	a := newTrio(t, 1, 1200*time.Millisecond, "QR1AAA-1", "QK1BBB", "QK2CCC", "QK3DDD")
	for _, n := range a.node {
		n.OnChat = func(core.Addr, string) {}
		n.ChatJoin(false)
	}
	a.run(30 * time.Minute)
	wrote := map[string]bool{}
	packs, done := 0, len(a.log)
	for k := 0; k < 40; k++ {
		for _, n := range a.node {
			if text := n.Cfg.Call.String() + " writes " + strconv.Itoa(k); a.rng.Intn(2) == 0 && n.ChatSend(text) == nil {
				wrote[text] = true
			}
		}
		a.run(time.Duration(5+a.rng.Intn(20)) * time.Second)
		for ; done < len(a.log); done++ {
			x := a.log[done]
			if x.f == nil || x.f.Type != core.TChat || x.f.Payload[0] != 5 {
				continue
			}
			packs++
			for range 30 {
				f := *x.f
				f.Payload = append([]byte(nil), f.Payload...)
				if f.ID += uint32(a.rng.Intn(1000)) + 1; a.rng.Intn(4) == 0 {
					f.Payload = f.Payload[:a.rng.Intn(len(f.Payload))+1]
				}
				for range 1 + a.rng.Intn(3) {
					f.Payload[a.rng.Intn(len(f.Payload))] = byte(a.rng.Intn(256))
				}
				a.ends[a.rng.Intn(len(a.ends))].rx(core.Rx{Data: f.Encode(), SNR: 20})
			}
		}
	}
	a.run(3 * time.Minute)
	for _, n := range a.node {
		for _, l := range n.Chat().Lines {
			if !wrote[l.Text] {
				t.Errorf("%s shows a line that nobody wrote: %q from %s", n.Cfg.Call, l.Text, l.From)
			}
		}
	}
	if packs < 20 {
		t.Errorf("only %d frames of several lines", packs)
	}
}

// TestShortLineStaysShort: "ok" takes the short frame, which is half as long on
// the air, whether the one who leads writes it or another.
func TestShortLineStaysShort(t *testing.T) {
	a := newTrio(t, 3, 1200*time.Millisecond, "QK1AAA", "QK2BBB-1", "QK3CCC")
	for _, n := range a.node {
		n.OnChat = func(core.Addr, string) {}
		n.ChatJoin(false)
		a.run(15 * time.Second)
	}
	a.run(3 * time.Minute)
	for round := range 3 {
		for i, n := range a.node {
			from := len(a.log)
			if err := n.ChatSend("ok"); err != nil {
				t.Fatal(err)
			}
			a.run(40 * time.Second)
			for _, x := range a.log[from:] {
				if x.f != nil && x.from == i && x.f.Type == core.TChat && (x.f.Payload[0] == 1 || x.f.Payload[0] == 5) {
					if d := x.until - x.at; round > 0 && d > 2*time.Second {
						t.Errorf("%s, round %d: %v on the air", n.Cfg.Call, round, d)
					}
					break
				}
			}
			for j, o := range a.node {
				if l := o.Chat().Lines; len(l) != round*3+i+1 {
					t.Errorf("%s has %d lines after %d", a.node[j].Cfg.Call, len(l), round*3+i+1)
				}
			}
		}
	}
}

// TestLeaderLine: the one who leads is told that its own line came, and sends
// it again if not. Nobody else speaks after it, so nobody could miss it.
func TestLeaderLine(t *testing.T) {
	lines, lost := 0, 0
	for seed := int64(1); seed <= 50; seed++ {
		a := newTrio(t, seed, 1200*time.Millisecond, "QK1AAA", "QK2BBB-1", "QK3CCC")
		for _, n := range a.node {
			n.OnChat = func(core.Addr, string) {}
			n.ChatJoin(false)
			a.run(15 * time.Second)
		}
		a.run(time.Minute)
		for round := range 6 {
			// The cloud answers while the receipts for a line are on their way.
			a.node[0].ChatSend(fmt.Sprintf("a question from the first station, number %d", round))
			a.run(time.Duration(4000+a.rng.Intn(16000)) * time.Millisecond)
			text := fmt.Sprintf("and the answer of the cloud to that, number %d", round)
			if err := a.node[1].ChatSend(text); err != nil {
				t.Fatal(err)
			}
			a.run(75 * time.Second)
			lines++
			for _, i := range []int{0, 2} {
				if !slices.ContainsFunc(a.node[i].Chat().Lines, func(l *core.ChatLine) bool { return l.Text == text }) {
					lost++
					break
				}
			}
		}
	}
	t.Logf("%d of %d lines of the leader did not reach everyone", lost, lines)
	if lost*100 > lines { // about 2 in 1,000 are still lost when two frames meet twice
		t.Error("too many")
	}
}
