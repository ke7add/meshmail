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

// How a chat goes among people who behave like people, on simulated radios
// that take a while to notice each other. Run it by hand, for figures rather
// than a verdict: VIRTUAL=10 (seeds) go test ./radio -run Virtual -v
type talk struct {
	calls  []string
	writer string // "all", "cloud" or "clients"
	pace   string // "spaced": a line every 40 s; "live": each answers the last line; "free": nobody waits for anyone
	lines  int
	loss   float64 // the share of all frames each listener misses
	mail   int     // characters in messages that the first two stations keep sending each other
	gone   bool    // the last station goes off without a word a third of the way through
	hops   int
	deaf   map[[2]int]bool
	old    []int         // stations on an older version
	quits  int           // who goes, if gone: counted from 1, 0 is the last
	settle time.Duration // how long they have been on the air before the chat starts
	quiet  bool          // the clouds' owners are not in the chat
	before bool          // everyone chats as before 0.3.28
}

type said struct {
	num   uint32
	from  int
	text  string
	at    time.Duration
	seen  map[int]time.Duration
	told  time.Duration
	sends int
	lied  bool
}

func (s talk) name() string {
	n := fmt.Sprintf("%s, %s write, %s", strings.Join(s.calls, " "), s.writer, s.pace)
	if s.loss > 0 {
		n += fmt.Sprintf(", %.0f%% lost", s.loss*100)
	}
	if s.mail > 0 {
		n += fmt.Sprintf(", mail of %d both ways", s.mail)
	}
	if s.gone {
		n += ", one drops out"
	}
	if s.hops > 0 {
		n += fmt.Sprintf(", hops %d", s.hops)
	}
	if s.deaf != nil {
		n += fmt.Sprintf(", %d pairs deaf", len(s.deaf))
	}
	if s.old != nil {
		n += fmt.Sprintf(", old %v", s.old)
	}
	if s.quits > 0 {
		n += fmt.Sprintf(", %s is the one", s.calls[s.quits-1])
	}
	if s.quiet {
		n += ", owner not in the chat"
	}
	return n
}

func TestVirtual(t *testing.T) {
	seeds, _ := strconv.Atoi(os.Getenv("VIRTUAL"))
	if seeds == 0 {
		t.Skip("set VIRTUAL to the number of seeds")
	}
	c, a, b, d, e, f := "QR1AAA-1", "QK1BBB", "QK2CCC", "QK3DDD", "QK4EEE", "QK5FFF"
	c2 := "QR2ZZZ-2"
	all := []talk{
		{calls: []string{c, a}, writer: "cloud", pace: "spaced"},
		{calls: []string{c, a}, writer: "clients", pace: "spaced"},
		{calls: []string{c, a}, writer: "all", pace: "live"},
		{calls: []string{c, a}, writer: "all", pace: "free"},
		{calls: []string{c, a, b}, writer: "cloud", pace: "spaced"},
		{calls: []string{c, a, b}, writer: "all", pace: "spaced"},
		{calls: []string{c, a, b}, writer: "all", pace: "live"},
		{calls: []string{c, a, b}, writer: "all", pace: "free"},
		{calls: []string{c, a, b}, writer: "clients", pace: "live"},
		{calls: []string{c, a, b, d}, writer: "all", pace: "live"},
		{calls: []string{c, a, b, d}, writer: "all", pace: "free"},
		{calls: []string{c, a, b, d, e}, writer: "all", pace: "live"},
		{calls: []string{c, a, b, d, e}, writer: "all", pace: "free"},
		{calls: []string{a, b}, writer: "all", pace: "live"},
		{calls: []string{a, b, d}, writer: "all", pace: "live"},
		{calls: []string{a, b, d}, writer: "all", pace: "free"},
		{calls: []string{a, b, d, e, f}, writer: "all", pace: "live"},
		{calls: []string{c, a}, writer: "all", pace: "live", hops: 1},
		{calls: []string{c, a}, writer: "all", pace: "live", loss: 0.15},
		{calls: []string{c, a, b, d}, writer: "all", pace: "live", loss: 0.15},
		{calls: []string{c, a}, writer: "all", pace: "live", mail: 7500},
		{calls: []string{c, a, b}, writer: "all", pace: "live", mail: 7500},
		{calls: []string{c, a, b, d}, writer: "all", pace: "live", gone: true},
		{calls: []string{c, a, b, d}, writer: "all", pace: "spaced"},
		{calls: []string{c, a, c2, b}, writer: "clients", pace: "spaced"},
		{calls: []string{c, a, c2, b}, writer: "cloud", pace: "spaced"},
		{calls: []string{c, a, c2, b}, writer: "clients", pace: "live"},
		{calls: []string{c, a, c2, b}, writer: "all", pace: "live"},
		{calls: []string{c, a, c2, b}, writer: "all", pace: "free"},
	}
	only := os.Getenv("VIRTUAL_ONLY")
	csv := "scenario,lines,missed_someone,seconds_median,seconds_90th,sent_once,sent_twice,sent_more,writer_told_all,told_median,frames_hit,frames,mail_sent,mail_arrived,refused\n"
	for _, s := range all {
		if only != "" && !strings.Contains(s.name(), only) {
			continue
		}
		if s.lines == 0 {
			s.lines = 12
		}
		csv += s.run(t, seeds).row
	}
	if p := os.Getenv("VIRTUAL_CSV"); p != "" {
		os.WriteFile(p, []byte(csv), 0644)
	}
}

type tally struct {
	lines, missed, again, told int
	half                       float64 // seconds until everyone had the middle line
	row                        string
}

// TestChatPace has people answer 3 to 8 seconds after reading, as they do in
// a live chat. TestChatTurns leaves 40 seconds for the receipts of each line;
// here the next line comes among them.
func TestChatPace(t *testing.T) {
	for _, c := range []struct {
		talk
		again, told int // at most this share in 100 may go more than once, and at least this be known to have reached everyone
	}{
		{talk{calls: []string{"QR1AAA-1", "QK1BBB"}, writer: "all", pace: "live", lines: 12}, 18, 92},
		{talk{calls: []string{"QR1AAA-1", "QK1BBB", "QK2CCC"}, writer: "clients", pace: "live", lines: 12}, 30, 80},
		{talk{calls: []string{"QK1BBB", "QK2CCC", "QK3DDD"}, writer: "all", pace: "live", lines: 12}, 33, 82},
	} {
		if n := c.run(t, 20); n.again*100 > c.again*n.lines || n.told*100 < c.told*n.lines || n.missed*50 > n.lines {
			t.Errorf("%s: %d of %d lines went more than once, %d missed someone, and %d writers were told", c.name(), n.again, n.lines, n.missed, n.told)
		}
	}
}

func (s talk) run(t *testing.T, seeds int) tally {
	var came, knew []time.Duration
	lines, missed, toldAll, met, frames, mailOut, mailIn, refused := 0, 0, 0, 0, 0, 0, 0, 0
	sends := [3]int{}
	for seed := int64(1); seed <= int64(seeds); seed++ {
		a := newParty(t, seed, 1200*time.Millisecond, s.deaf, s.calls...)
		a.run(s.settle)
		dead := map[int]bool{}
		for i, e := range a.ends {
			i, was := i, e.rx
			e.rx = func(r core.Rx) {
				if !dead[i] && (s.loss == 0 || a.rng.Float64() >= s.loss) {
					was(r)
				}
			}
		}
		var who []int
		for i := range s.calls {
			if s.before || slices.Contains(s.old, i) {
				a.node[i].ChatAsBefore()
			}
			if s.quiet && strings.Contains(s.calls[i], "-") {
				continue
			}
			a.node[i].OnChat = func(core.Addr, string) {}
			if s.hops > 0 {
				a.node[i].SetChat(core.ChatConfig{Hops: s.hops})
			}
			a.node[i].ChatJoin(false)
			a.run(time.Duration(3000+a.rng.Intn(12000)) * time.Millisecond)
			if cloud := strings.Contains(s.calls[i], "-"); s.writer == "all" || cloud == (s.writer == "cloud") {
				who = append(who, i)
			}
		}
		a.run(40 * time.Second)
		start, from := a.l.Now(), len(a.log)
		since := func() time.Duration { return a.l.Now().Sub(start) }
		var all []*said
		say := func(i int) {
			text := fmt.Sprintf("%d %s", len(all), strings.Repeat("words ", 2+a.rng.Intn(14)))
			text = strings.TrimSpace(text)
			if err := a.node[i].ChatSend(text); err != nil {
				refused++
				return
			}
			for _, l := range a.node[i].Chat().Lines {
				if l.Mine && l.Text == text {
					all = append(all, &said{num: l.Num, from: i, text: text, at: since(), seen: map[int]time.Duration{}})
				}
			}
		}
		next := map[int]time.Duration{} // when each sits down to type
		gap := func() time.Duration { return time.Duration(a.rng.ExpFloat64()*20e9) + 2*time.Second }
		for _, i := range who {
			next[i] = gap()
		}
		var mails []*core.Item
		left, settle := s.lines, time.Duration(0)
		turn, due := 0, time.Second
		for settle == 0 || since() < settle {
			a.run(200 * time.Millisecond)
			if s.gone && left < s.lines*2/3 && len(dead) == 0 {
				k := (s.quits + len(s.calls) - 1) % len(s.calls)
				dead[k] = true
				a.node[k].Stop()
				who = slices.DeleteFunc(who, func(i int) bool { return i == k })
				turn = 0
				due = since() + 5*time.Second
			}
			if s.mail > 0 && left > 0 {
				if since() > time.Duration(len(mails)/2)*60*time.Second {
					for i := 0; i < 2; i++ {
						body := strings.Repeat("The quick brown fox jumps over the lazy dog. 0123456789\n", s.mail/56+1)[:s.mail]
						it, err := a.node[i].Compose(core.MustAddr(s.calls[1-i]), "t", body)
						if err != nil {
							t.Fatal(err)
						}
						mails = append(mails, it)
					}
				}
			}
			for _, x := range all {
				for i := range s.calls {
					if _, ok := x.seen[i]; ok || i == x.from || s.absent(i) {
						continue
					}
					for _, l := range a.node[i].Chat().Lines {
						if l.Num == x.num && l.Text == x.text {
							x.seen[i] = since() - x.at
						}
					}
				}
				if x.told == 0 {
					for _, l := range a.node[x.from].Chat().Lines {
						if l.Mine && l.Num == x.num {
							n := 0
							for i, c := range s.calls {
								if i != x.from && !dead[i] && !s.absent(i) && slices.Contains(l.Heard, core.MustAddr(c)) {
									n++
								}
								if slices.Contains(l.Heard, core.MustAddr(c)) {
									if _, ok := x.seen[i]; !ok && i != x.from && !x.lied {
										x.lied = true
										t.Errorf("%s seed %d: told %s has %q, and it has not", s.name(), seed, c, x.text)
									}
								}
							}
							if n == s.present()-1-len(dead) {
								x.told = since() - x.at
							}
						}
					}
				}
			}
			switch {
			case left == 0:
				if settle == 0 {
					settle = since() + 100*time.Second
				}
			case s.pace == "free":
				for _, i := range who {
					if left > 0 && since() > next[i] {
						say(i)
						left--
						next[i] = since() + gap()
					}
				}
			default:
				if due == 0 && s.pace == "live" {
					// The next person answers 3 to 8 s after the last line has come up, or gives up waiting.
					x := all[len(all)-1]
					if _, ok := x.seen[who[turn]]; ok || who[turn] == x.from || since()-x.at > 45*time.Second {
						due = since() + time.Duration(3000+a.rng.Intn(5000))*time.Millisecond
					}
				}
				if due > 0 && since() > due {
					i := who[turn]
					say(i)
					left--
					due = 0
					if s.pace == "spaced" {
						due = since() + 40*time.Second
					}
					if len(who) > 1 {
						turn = (turn + 1 + a.rng.Intn(len(who)-1)) % len(who)
					}
				}
			}
		}
		for _, x := range a.log[from:] {
			if x.f == nil || x.f.Type != core.TChat {
				continue
			}
			frames++
			if x.lost {
				met++
			}
			for _, l := range core.PackLines(x.f) {
				for _, y := range all {
					if y.from == x.from && y.num == l.Num && core.MustAddr(s.calls[y.from]) == l.From {
						y.sends++
					}
				}
			}
		}
		for _, x := range all {
			lines++
			n, last := 0, time.Duration(0)
			for i, d := range x.seen {
				if !dead[i] {
					n++
					last = max(last, d)
				}
			}
			need := s.present() - 1 - len(dead)
			if dead[x.from] {
				need++
			}
			if n < need {
				missed++
			} else {
				came = append(came, last)
			}
			if x.told > 0 {
				toldAll++
				knew = append(knew, x.told)
			}
			if x.sends > 0 {
				sends[min(x.sends, 3)-1]++
			}
			if os.Getenv("VIRTUAL_LINES") != "" {
				t.Logf("seed %d %6.1f %s %q sends %d seen %v told %v", seed, x.at.Seconds(), s.calls[x.from], x.text[:min(8, len(x.text))], x.sends, x.seen, x.told)
			}
		}
		if os.Getenv("VIRTUAL_LINES") != "" {
			for _, x := range a.log[from:] {
				if x.f != nil {
					h := ""
					if x.f.Type == core.TChat {
						h = []string{"?", "line", "GOT", "here", "left", fmt.Sprintf("PACK%v", core.PackLines(x.f))}[min(5, x.f.Payload[0])]
					}
					t.Logf("  air %6.1f-%6.1f %s type %d %s src %s %d B lost %v", (x.at - start.Sub(a.start)).Seconds(), (x.until - start.Sub(a.start)).Seconds(), s.calls[x.from], x.f.Type, h, x.f.Src, x.size, x.lost)
				}
			}
		}
		mailOut += len(mails)
		for _, it := range mails {
			if it.Status == core.Delivered {
				mailIn++
			}
		}
	}
	q := func(l []time.Duration, p int) float64 {
		if len(l) == 0 {
			return 0
		}
		slices.Sort(l)
		return l[min(len(l)-1, len(l)*p/100)].Seconds()
	}
	t.Logf("%-70s %3d lines, %2d missed someone; all had it after %.1f s, 90%% %.1f, worst %.1f; sent once %d, twice %d, more %d; writer told of all %d, after %.1f; %d of %d frames hit; mail %d/%d; refused %d",
		s.name(), lines, missed, q(came, 50), q(came, 90), q(came, 100), sends[0], sends[1], sends[2], toldAll, q(knew, 50), met, frames, mailIn, mailOut, refused)
	return tally{lines, missed, lines - sends[0], toldAll, q(came, 50), fmt.Sprintf("%q,%d,%d,%.1f,%.1f,%d,%d,%d,%d,%.1f,%d,%d,%d,%d,%d\n", s.name(), lines, missed, q(came, 50), q(came, 90), sends[0], sends[1], sends[2], toldAll, q(knew, 50), met, frames, mailOut, mailIn, refused)}
}

func (s talk) absent(i int) bool { return s.quiet && strings.Contains(s.calls[i], "-") }

func (s talk) present() (n int) {
	for i := range s.calls {
		if !s.absent(i) {
			n++
		}
	}
	return
}
