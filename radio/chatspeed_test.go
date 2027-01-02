package radio

import (
	"fmt"
	"os"
	"slices"
	"strconv"
	"testing"
	"time"

	"meshmail/core"
)

// TestChatSpeed has stations chat of which one hears the others badly, in the
// ways that happen. A line must reach as many as it did when all of them went
// the sturdy way, and where everyone hears well most should go the quick one.
func TestChatSpeed(t *testing.T) {
	seeds := 12
	if s, err := strconv.Atoi(os.Getenv("SEEDS")); err == nil {
		seeds = s
	}
	calls := []string{"QR1AAA-1", "QK1BBB", "QK2CCC"}
	weak := func(a *trio, hears, heard float64) {
		a.path = map[[2]int]float64{{0, 2}: hears, {1, 2}: hears, {2, 0}: heard, {2, 1}: heard}
	}
	none := func(*trio, int) {}
	for _, c := range []struct {
		name       string
		at         func(a *trio, line int)
		quiet      int // a station that reads and never writes
		late       int // one that joins after a third of the lines
		least, max int // share of frames in the quick modes
	}{
		{"all strong", none, -1, -1, 15, 100},
		{"all strong, the third only reads", none, 2, -1, 15, 100},
		{"the third is weak both ways", func(a *trio, line int) { weak(a, 6, 6) }, -1, -1, 0, 1},
		{"the third is heard well and hears badly", func(a *trio, line int) { weak(a, 6, 27) }, -1, -1, 0, 12},
		{"the same, and it only reads", func(a *trio, line int) { weak(a, 6, 27) }, 2, -1, 0, 12},
		{"the third fades after a while", func(a *trio, line int) {
			if line > 10 {
				weak(a, 6, 6)
			}
		}, -1, -1, 0, 60},
		{"it fades one way", func(a *trio, line int) {
			if line > 10 {
				weak(a, 6, 27)
			}
		}, -1, -1, 0, 60},
		{"a weak one comes later", func(a *trio, line int) { weak(a, 6, 12) }, -1, 2, 0, 60},
		{"one that hears badly comes later, and only reads", func(a *trio, line int) { weak(a, 6, 27) }, 2, 2, 0, 60},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			var came []time.Duration
			lines, lost, twice, quick, frames := 0, 0, 0, 0, 0
			for seed := int64(1); seed <= int64(seeds); seed++ {
				a := newTrio(t, seed, 1200*time.Millisecond, calls...)
				c.at(a, 0)
				a.run(3 * time.Minute)
				join := func(i int) {
					a.node[i].OnChat = func(core.Addr, string) {}
					a.node[i].ChatJoin(false)
					a.run(9 * time.Second)
				}
				for i := range calls {
					if i != c.late {
						join(i)
					}
				}
				a.quick = 0
				first, texts := len(a.log), []string(nil)
				for m := 0; m < 30; m++ {
					if m == 10 && c.late >= 0 {
						join(c.late)
					}
					c.at(a, m)
					w := (m + int(seed)) % len(calls)
					for w == c.quiet || w == c.late && m < 10 {
						w = (w + 1) % len(calls)
					}
					text := fmt.Sprintf("line %d of about the length that people write to each other", m)
					a.node[w].ChatSend(text)
					start, all := a.l.Now(), false
					for a.l.Now().Sub(start) < 45*time.Second {
						a.run(200 * time.Millisecond)
						if n := a.haveLine(text); !all && (n == len(calls) || n == len(calls)-1 && c.late >= 0 && m < 10) {
							came, all = append(came, a.l.Now().Sub(start)), true
						}
						if all && a.l.Now().Sub(start) > time.Duration(12+a.rng.Intn(20))*time.Second {
							break
						}
					}
					lines++
					texts = append(texts, text)
				}
				a.run(time.Minute)
				for m, text := range texts {
					if n := a.haveLine(text); n < len(calls) && !(n == len(calls)-1 && c.late >= 0 && m < 10) {
						lost++
					}
				}
				for i := range calls {
					for _, l := range a.node[i].Chat().Lines {
						if l.Mine && l.Status == "again" {
							twice++
						}
					}
				}
				quick, frames = quick+a.quick, frames+len(a.log)-first
			}
			slices.Sort(came)
			share := 100 * quick / frames
			t.Logf("%d lines, %d did not reach everyone, %d went twice; came after %.1f s, the slowest tenth %.1f; %d%% of %d frames quick",
				lines, lost, twice, came[len(came)/2].Seconds(), came[len(came)*9/10].Seconds(), share, frames)
			if share < c.least || share > c.max || lost*50 > lines {
				t.Error("not as it should be")
			}
		})
	}
}

func (a *trio) haveLine(text string) (n int) {
	for _, x := range a.node {
		for _, l := range x.Chat().Lines {
			if l.Text == text {
				n++
				break
			}
		}
	}
	return n
}

// Between two, a line that has to go again most likely met a frame of the other
// one, so its second try may be quick as well. A third goes the sturdy way, and
// after two such lines all do.
func TestChatRepeatSturdy(t *testing.T) {
	a := newTrio(t, 3, 1200*time.Millisecond, "QK1AAA", "QK2BBB")
	for _, n := range a.node {
		n.OnChat = func(core.Addr, string) {}
		n.ChatJoin(false)
		a.run(9 * time.Second)
	}
	say := func(i, m int) (quick int, all bool) {
		text := fmt.Sprintf("line %d of about the length that people write to each other", m)
		was := a.quick
		a.node[i].ChatSend(text)
		a.run(50 * time.Second)
		return a.quick - was, a.haveLine(text) == 2
	}
	for m := 0; m < 6; m++ {
		say(m%2, m)
	}
	if q, all := say(0, 6); q == 0 || !all {
		t.Fatalf("%d quick frames where all is well, arrived %v", q, all)
	}
	for m := 7; m < 9; m++ {
		sent := 0
		a.lose = func(f *core.Frame) bool {
			if f.Type != core.TChat || f.Src != a.node[0].Cfg.Call || f.Payload[0] != 1 {
				return false
			}
			sent++
			return sent <= 2
		}
		if q, all := say(0, m); q > 2 || !all || sent < 3 {
			t.Errorf("line %d: sent %d times, %d of them quick, arrived %v", m, sent, q, all)
		}
	}
	a.lose = nil
	if q, all := say(0, 9); q != 0 || !all {
		t.Errorf("%d quick frames after two that were missed, arrived %v", q, all)
	}
}
