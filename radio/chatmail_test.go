package radio

import (
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"meshmail/core"
	"meshmail/radio/airtest"
)

// chatDuringMail has one station write a line of chat every so often while a
// long message goes from one station to another, and the same with nobody
// writing. Both ends and, if there is one, the third station are in the chat.
type chatDuringMail struct {
	came         []time.Duration // from writing a line until everyone had it
	told         []time.Duration // until its writer knew that
	lines, lost  int
	again        int
	mail, quiet  []time.Duration // the message with chat, and without
	frames, met  int
	pieces, more int // pieces of mail on the air, with chat and without
}

func (r *chatDuringMail) run(t *testing.T, seed int64, blind time.Duration, noise float64, calls []string, from, to, writer int) {
	var took [2]time.Duration
	for round, chat := range []bool{false, true} {
		a := newTrio(t, seed, blind, calls...)
		for i := range calls {
			a.node[i].OnChat = func(core.Addr, string) {}
			a.node[i].ChatJoin(false)
			a.run(time.Duration(8000+a.rng.Intn(8000)) * time.Millisecond)
		}
		a.mail(t, to, 7500, from)
		a.run(40 * time.Second)
		a.noise = noise
		start, first := a.l.Now(), len(a.log)
		it, err := a.node[from].Compose(a.node[to].Cfg.Call, "long", strings.Repeat("The quick brown fox jumps over the lazy dog. 0123456789\n", 1000))
		if err != nil {
			t.Fatal(err)
		}
		type said struct {
			text string
			at   time.Time
		}
		var all []said
		next := start.Add(time.Duration(6000+a.rng.Intn(12000)) * time.Millisecond)
		came, told := map[string]time.Duration{}, map[string]time.Duration{}
		look := func() {
			for _, s := range all {
				n := 0
				for i := range calls {
					for _, l := range a.node[i].Chat().Lines {
						if l.Text != s.text {
							continue
						}
						n++
						if i == writer && told[s.text] == 0 && len(l.Heard) == len(calls)-1 {
							told[s.text] = a.l.Now().Sub(s.at)
						}
					}
				}
				if n == len(calls) && came[s.text] == 0 {
					came[s.text] = a.l.Now().Sub(s.at)
				}
			}
		}
		for it.Status != core.Delivered {
			if a.l.Now().Sub(start) > 20*time.Minute {
				t.Fatalf("seed %d: the message is not through", seed)
			}
			if now := a.l.Now(); chat && !now.Before(next) {
				text := fmt.Sprintf("line %d %s", len(all), strings.Repeat("x", []int{5, 40, 110}[len(all)%3]))
				if a.node[writer].ChatSend(text) == nil {
					all = append(all, said{text, now})
				}
				next = now.Add(time.Duration(14000+a.rng.Intn(6000)) * time.Millisecond)
			}
			a.run(100 * time.Millisecond)
			look()
		}
		took[round] = a.l.Now().Sub(start)
		k := 0
		for _, x := range a.log[first:] {
			if x.f.Type == core.TData {
				k++
			}
		}
		if !chat {
			r.more += k
			continue
		}
		r.pieces += k
		for range 900 {
			a.run(100 * time.Millisecond)
			look()
		}
		for _, s := range all {
			r.lines++
			if d := came[s.text]; d > 0 {
				r.came = append(r.came, d)
			} else {
				r.lost++
			}
			if d := told[s.text]; d > 0 {
				r.told = append(r.told, d)
			}
			for _, l := range a.node[writer].Chat().Lines {
				if l.Text == s.text && l.Status == "again" {
					r.again++
				}
			}
		}
		for _, x := range a.log[first:] {
			if r.frames++; x.lost {
				r.met++
			}
		}
	}
	r.quiet, r.mail = append(r.quiet, took[0]), append(r.mail, took[1])
}

func (r *chatDuringMail) String() string {
	slices.Sort(r.mail)
	slices.Sort(r.quiet)
	sum := func(ds []time.Duration) (s time.Duration) {
		for _, d := range ds {
			s += d
		}
		return s / time.Duration(max(1, len(ds)))
	}
	n := len(r.told)
	return fmt.Sprintf("%d lines, %d lost, %d twice; came %s; told %d, %s; mail mean %.1f with, %.1f without (%.1f lines each), worst %.1f / %.1f; pieces %d / %d; met %d of %d",
		r.lines, r.lost, r.again, spread(r.came), n, spread(append(r.told, 0)), sum(r.mail).Seconds(), sum(r.quiet).Seconds(), float64(r.lines)/float64(len(r.mail)),
		r.mail[len(r.mail)-1].Seconds(), r.quiet[len(r.quiet)-1].Seconds(), r.pieces, r.more, r.met, r.frames)
}

// TestChatDuringMail has lines written at either end of a long message, and at
// a third station. Before chat went along with mail (0.3.27) the middle line
// took 20 to 50 seconds in these cases, the slowest tenth over a minute, and
// most lines went out twice.
func TestChatDuringMail(t *testing.T) {
	two, three := []string{"QK1AAA", "QK2BBB-1"}, []string{"QK1AAA", "QK2BBB-1", "QK3CCC"}
	for _, c := range []struct {
		name             string
		calls            []string
		from, to, writer int
		noise            float64
		median, most     time.Duration // the most the middle line and nine in ten may take
	}{
		{"client sends the mail and writes", two, 0, 1, 0, 0, 14 * time.Second, 20 * time.Second},
		{"client sends the mail, the cloud writes", two, 0, 1, 1, 0, 14 * time.Second, 25 * time.Second},
		{"cloud sends the mail and writes", two, 1, 0, 1, 0, 14 * time.Second, 22 * time.Second},
		{"cloud sends the mail, the client writes", two, 1, 0, 0, 0.15, 16 * time.Second, 30 * time.Second},
		{"three, client sends the mail and writes", three, 0, 1, 0, 0, 20 * time.Second, 32 * time.Second},
		{"three, client sends the mail, the cloud writes", three, 0, 1, 1, 0, 18 * time.Second, 30 * time.Second},
		{"three, client sends the mail, the third writes", three, 0, 1, 2, 0, 33 * time.Second, 70 * time.Second},
		{"three, cloud sends the mail, the third writes", three, 1, 0, 2, 0, 28 * time.Second, 50 * time.Second},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			var r chatDuringMail
			for seed := int64(1); seed <= 20; seed++ {
				r.run(t, seed, 1200*time.Millisecond, c.noise, c.calls, c.from, c.to, c.writer)
			}
			t.Log(&r) // sorts the times
			if m, k := r.came[len(r.came)/2], r.came[len(r.came)*9/10]; m > c.median || k > c.most || r.lost > r.lines/20 {
				t.Errorf("lines took %v, and %v in the slowest tenth; %d of %d were lost", m, k, r.lost, r.lines)
			}
		})
	}
}

// TestChatLostBesideMail loses a line that went along with mail. Its writer must
// notice while the mail is still moving, and not wait for the end of it.
func TestChatLostBesideMail(t *testing.T) {
	for _, writer := range []int{0, 1} {
		var ds []time.Duration
		for seed := int64(1); seed <= 10; seed++ {
			a := newTrio(t, seed, 1200*time.Millisecond, "QK1AAA", "QK2BBB-1")
			for _, n := range a.node {
				n.OnChat = func(core.Addr, string) {}
				n.ChatJoin(false)
				a.run(time.Duration(8000+a.rng.Intn(8000)) * time.Millisecond)
			}
			a.mail(t, 1, 7500, 0)
			a.run(40 * time.Second)
			var its []*core.Item
			for range 4 { // about four minutes of it
				it, err := a.node[0].Compose(a.node[1].Cfg.Call, "long", strings.Repeat("The quick brown fox jumps over the lazy dog. 0123456789\n", 1000))
				if err != nil {
					t.Fatal(err)
				}
				its = append(its, it)
			}
			a.run(time.Duration(6000+a.rng.Intn(12000)) * time.Millisecond)
			lost := false
			a.lose = func(f *core.Frame) bool {
				if lost || f.Type != core.TChat || f.Src != a.node[writer].Cfg.Call {
					return false
				}
				lost = true
				return true
			}
			at := a.l.Now()
			if err := a.node[writer].ChatSend("is this one heard?"); err != nil {
				t.Fatal(err)
			}
			for a.l.Now().Sub(at) < 10*time.Minute && !slices.ContainsFunc(a.node[1-writer].Chat().Lines, func(l *core.ChatLine) bool { return l.Text == "is this one heard?" }) {
				a.run(100 * time.Millisecond)
			}
			if !lost || its[3].Status == core.Delivered {
				t.Fatalf("seed %d: lost %v, last message %s", seed, lost, its[3].Status)
			}
			ds = append(ds, a.l.Now().Sub(at))
		}
		t.Logf("writer %d: a line that was lost came %s", writer, spread(ds))
		if most := ds[len(ds)-1]; most > 100*time.Second {
			t.Errorf("one took %v", most)
		}
	}
}

// TestChatWithMailOverModem73 is the same through real modems joined in
// software: a line of chat and mail must leave in one transmission there too,
// and the mail's sender must wait for an answer that has chat ahead of it.
func TestChatWithMailOverModem73(t *testing.T) {
	bin := modem(t)
	os.Setenv("TEST_VOX", "250,150")
	defer os.Unsetenv("TEST_VOX")
	w := airtest.NewParty(t, 150)
	roles["QK2BBB-1"] = core.Area
	defer delete(roles, "QK2BBB-1")
	var s [2]*station
	for i, c := range []string{"QK1AAA", "QK2BBB-1"} {
		s[i] = newStation(t, w, c, bin)
	}
	dump := watch(s[0], s[1])
	defer func() {
		if t.Failed() {
			t.Log("\n" + dump() + traceDump())
		}
	}()
	waitFor(t, "hearing each other", 6*time.Minute, func() bool {
		n := 0
		for _, x := range s {
			x.loop.Do(func() { n += len(x.node.Snapshot().Neighbors) })
		}
		return n == 2
	})
	time.Sleep(30 * time.Second)
	for _, x := range s {
		x.loop.Do(func() { x.node.OnChat = func(core.Addr, string) {}; x.node.ChatJoin(false) })
		time.Sleep(10 * time.Second)
	}
	body := strings.Repeat("The quick brown fox jumps over the lazy dog. 0123456789\n", 1000)
	mail := func(from, chars int, chat bool) {
		var it *core.Item
		s[from].loop.Do(func() { it, _ = s[from].node.Compose(s[1-from].node.Cfg.Call, "x", body[:chars]) })
		start := time.Now()
		next, k := start.Add(11*time.Second), 0
		at, came := map[string]time.Time{}, []string{}
		look := func() {
			for text, t0 := range at {
				for _, x := range s {
					x.loop.Do(func() {
						for _, l := range x.node.Chat().Lines {
							if l.Text == text && !l.Mine {
								came = append(came, fmt.Sprintf("%s from %s %.1f s", text, l.From, time.Since(t0).Seconds()))
								delete(at, text)
							}
						}
					})
				}
			}
		}
		for done := false; !done; time.Sleep(50 * time.Millisecond) {
			if time.Since(start) > 6*time.Minute {
				t.Fatal("the message is not through")
			}
			if chat && time.Now().After(next) {
				text := fmt.Sprintf("line %d of %d", k, start.Unix())
				x := s[k%2]
				x.loop.Do(func() {
					if x.node.ChatSend(text) == nil {
						at[text] = time.Now()
					}
				})
				next, k = time.Now().Add(17*time.Second), k+1
			}
			look()
			s[from].loop.Do(func() { done = it.Status == core.Delivered })
		}
		took := time.Since(start)
		for k := 0; k < 600 && len(at) > 0; k++ {
			time.Sleep(100 * time.Millisecond)
			look()
		}
		t.Logf("%d characters from %s took %.1f s; %s", chars, s[from].node.Cfg.Call, took.Seconds(), strings.Join(came, ", "))
		if len(at) > 0 {
			t.Errorf("%d lines did not arrive", len(at))
		}
		time.Sleep(20 * time.Second)
	}
	mail(0, 7500, false)
	mail(1, 7500, false)
	for from := range s {
		mail(from, len(body), true)
	}
}
