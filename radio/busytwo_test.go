package radio

import (
	"fmt"
	"math/rand"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"meshmail/core"
	"meshmail/radio/airtest"
)

// busyTwo is half an hour of two stations that send each other mail and chat,
// as in the air test of 2 January 2027. together has both start at the same
// moment now and then, which is where the slow lines came from.
type busyTwo struct {
	took       []time.Duration
	lines      int
	lost       int
	sends, met int
	told       []time.Duration
	mail       []time.Duration
	mails      int
}

func (r *busyTwo) run(t *testing.T, seed int64, blind time.Duration, together bool, slow time.Duration) {
	a := newTrio(t, seed, blind, "QR1AAA-1", "QK1BBB")
	for i, n := range a.node {
		if os.Getenv("OLD") == fmt.Sprint(i) || os.Getenv("OLD") == "both" {
			n.BesideAsBefore()
		}
		n.Cfg.Plain = false
		n.OnChat = func(core.Addr, string) {}
		n.ChatJoin(false)
		a.run(5 * time.Second)
	}
	a.run(time.Minute)
	words := strings.Fields("the radio is on and we hear you well from here to the hill station antenna power battery weather tonight meeting check please send report road river bridge open closed water north south message answer signal repeater")
	body := func(size int) string {
		s := ""
		for len(s) < size {
			s += words[a.rng.Intn(len(words))] + " "
			if a.rng.Intn(9) == 0 {
				s += strconv.Itoa(a.rng.Intn(9999)) + ". "
			}
		}
		return s[:size]
	}
	type said struct {
		by         int
		text       string
		at         time.Time
		took, told time.Duration
	}
	var all []*said
	var mails []*core.Item
	var mailAt []time.Time
	var done []bool
	sizes := []int{300, 7500, 2000, 15000, 7500}
	start, first := a.l.Now(), len(a.log)
	var say, post [2]time.Time
	count := [2]int{}
	plan := func(mean time.Duration) time.Time {
		return a.l.Now().Add(time.Duration((0.3 + a.rng.ExpFloat64()*0.7) * float64(mean)))
	}
	for i := range say {
		say[i], post[i] = plan(45*time.Second), plan(70*time.Second)
	}
	for a.l.Now().Sub(start) < 33*time.Minute {
		now := a.l.Now()
		for i := range say {
			if now.Sub(start) > 30*time.Minute {
				break
			}
			if !now.Before(say[i]) {
				s := &said{by: i, text: fmt.Sprintf("%d from %d: %s", len(all), i, body(10+a.rng.Intn(70))), at: now}
				s.text = core.CleanChat(s.text)
				if err := a.node[i].ChatSend(s.text); err != nil {
					t.Log(seed, err)
				} else {
					all = append(all, s)
				}
				say[i] = plan(45 * time.Second)
				if together && a.rng.Intn(3) == 0 { // the other does something in the same moment
					d := now.Add(time.Duration(a.rng.Intn(500)) * time.Millisecond)
					if a.rng.Intn(2) == 0 {
						say[1-i] = d
					} else {
						post[1-i] = d
					}
				}
			}
			if !now.Before(post[i]) {
				it, err := a.node[i].Compose(a.node[1-i].Cfg.Call, "busy", body(sizes[count[i]%len(sizes)]))
				if err != nil {
					t.Fatal(err)
				}
				count[i]++
				mails, mailAt, done = append(mails, it), append(mailAt, now), append(done, false)
				post[i] = plan(70 * time.Second)
				if together && a.rng.Intn(3) == 0 {
					post[1-i] = now.Add(time.Duration(a.rng.Intn(500)) * time.Millisecond)
				}
			}
		}
		a.run(50 * time.Millisecond)
		for _, s := range all {
			if s.took == 0 && slices.ContainsFunc(a.node[1-s.by].Chat().Lines, func(l *core.ChatLine) bool { return l.Text == s.text }) {
				s.took = a.l.Now().Sub(s.at)
			}
			if s.told == 0 && slices.ContainsFunc(a.node[s.by].Chat().Lines, func(l *core.ChatLine) bool { return l.Text == s.text && len(l.Heard) > 0 }) {
				s.told = a.l.Now().Sub(s.at)
				if s.took == 0 {
					t.Errorf("seed %d: told of a line that has not come", seed)
				}
			}
		}
		for i, it := range mails {
			if !done[i] && it.Status == core.Delivered {
				done[i] = true
				r.mail = append(r.mail, a.l.Now().Sub(mailAt[i]))
			}
		}
	}
	r.mails += len(mails)
	for _, x := range a.log[first:] {
		if x.lost {
			r.met++
		}
		if x.f != nil && x.f.Type == core.TChat {
			r.sends += len(core.PackLines(x.f))
		}
	}
	for _, s := range all {
		r.lines++
		if s.took == 0 {
			r.lost++
		} else {
			r.took = append(r.took, s.took)
		}
		if s.told > 0 {
			r.told = append(r.told, s.told)
		}
		if slow > 0 && (s.took == 0 || s.took > slow) {
			t.Logf("seed %d: line of %d at %.1f took %.1f", seed, s.by, s.at.Sub(a.start).Seconds(), s.took.Seconds())
			for _, x := range a.log[first:] {
				if d := x.at - s.at.Sub(a.start); d > -8*time.Second && d < s.took+5*time.Second && x.f != nil {
					w := ""
					if x.f.Type == core.TChat {
						w = fmt.Sprint("kind ", x.f.Payload[0], " ")
						for _, l := range core.PackLines(x.f) {
							for _, o := range all {
								for _, q := range a.node[o.by].Chat().Lines {
									if q.Mine && q.Num == l.Num && q.Text == o.text {
										w += fmt.Sprintf("[line of %d at %.1f] ", o.by, o.at.Sub(a.start).Seconds())
									}
								}
							}
						}
					}
					if x.f.Type == core.TData {
						w = fmt.Sprintf("piece %d of %d ", x.f.Payload[8]+1, x.f.Payload[9])
					}
					if x.f.Type == core.TAck && len(x.f.Payload) > 6 && x.f.Payload[6]&8 != 0 {
						w = "names lines"
					}
					t.Logf("   %.2f-%.2f from %d %v id %x %d B noack %v %s lost %v", x.at.Seconds(), x.until.Seconds(), x.from, x.f.Type, x.f.ID&0xfff, x.size, x.f.NoAck, w, x.lost)
				}
			}
		}
	}
}

func (r *busyTwo) String() string {
	slices.Sort(r.took)
	slices.Sort(r.told)
	slices.Sort(r.mail)
	over := func(d time.Duration) float64 {
		k := 0
		for _, x := range r.took {
			if x > d {
				k++
			}
		}
		return float64(k) * 100 / float64(len(r.took))
	}
	at := func(l []time.Duration, p int) float64 { return l[min(len(l)-1, len(l)*p/1000)].Seconds() }
	return fmt.Sprintf("%d lines, %d lost; middle %.1f, 90%% %.1f, 95%% %.1f, 99%% %.1f, worst %.1f; over 8 s %.2f%%, over 15 s %.2f%%, over 30 s %.2f%%; told %d, middle %.1f, 90%% %.1f, 99%% %.1f; sent %.3f times; %d frames met; mail %d of %d, middle %.1f, 90%% %.1f, 99%% %.1f",
		r.lines, r.lost, at(r.took, 500), at(r.took, 900), at(r.took, 950), at(r.took, 990), at(r.took, 1000), over(8*time.Second), over(15*time.Second), over(30*time.Second),
		len(r.told), at(r.told, 500), at(r.told, 900), at(r.told, 990), float64(r.sends)/float64(r.lines), r.met, len(r.mail), r.mails, at(r.mail, 500), at(r.mail, 900), at(r.mail, 990))
}

// TestBusyTwo has two stations busy with mail and chat at once. SEEDS and FROM
// say how many half hours and where to begin, SLOW=15s prints what was on the
// air around each slower line, and OLD=0, 1 or both has the cloud, the other or
// both do as versions before 0.3.31.
func TestBusyTwo(t *testing.T) {
	seeds, _ := strconv.Atoi(os.Getenv("SEEDS"))
	from, _ := strconv.Atoi(os.Getenv("FROM"))
	slow, _ := time.ParseDuration(os.Getenv("SLOW"))
	if seeds == 0 {
		seeds = 3
	}
	for _, together := range []bool{false, true} {
		for _, blind := range []time.Duration{500 * time.Millisecond, 1200 * time.Millisecond} {
			t.Run(fmt.Sprint(together, " ", blind), func(t *testing.T) {
				t.Parallel()
				var r busyTwo
				for seed := int64(from + 1); seed <= int64(from+seeds); seed++ {
					r.run(t, seed, blind, together, slow)
				}
				t.Log(&r)
				if os.Getenv("OLD") != "" {
					return
				}
				// Version 0.3.30 has 3 to 35 lines in a hundred over 15 s here, and loses some.
				late := 0
				for _, d := range r.took {
					if d > 15*time.Second {
						late++
					}
				}
				if r.lost > 0 || late*50 > r.lines || r.sends*5 > r.lines*8 || len(r.mail) < r.mails {
					t.Errorf("%d lines lost and %d of %d over 15 s, sent %d times; %d of %d messages came", r.lost, late, r.lines, r.sends, len(r.mail), r.mails)
				}
			})
		}
	}
}

// TestBusyTwoOverModem73 is the same through real modems joined in software,
// in real time: BUSY_MODEM=12 (minutes). OLD as above.
func TestBusyTwoOverModem73(t *testing.T) {
	minutes, _ := strconv.Atoi(os.Getenv("BUSY_MODEM"))
	if minutes == 0 {
		t.Skip("set BUSY_MODEM to the number of minutes")
	}
	bin := modem(t)
	os.Setenv("TEST_VOX", "250,150")
	defer os.Unsetenv("TEST_VOX")
	w := airtest.NewParty(t, 150)
	roles["QR1AAA-1"] = core.Area
	defer delete(roles, "QR1AAA-1")
	var s [2]*station
	for i, c := range []string{"QR1AAA-1", "QK1BBB"} {
		s[i] = newStation(t, w, c, bin)
		if old := os.Getenv("OLD"); old == fmt.Sprint(i) || old == "both" {
			s[i].loop.Do(s[i].node.BesideAsBefore)
		}
	}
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
	type said struct {
		by         int
		text       string
		at         time.Time
		took, told time.Duration
	}
	rng := rand.New(rand.NewSource(1))
	var all []*said
	var mails []*core.Item
	var mailAt []time.Time
	var r busyTwo
	var from []int // who wrote each message
	sent := map[int]bool{}
	plan := func(mean float64) time.Time {
		return time.Now().Add(time.Duration((0.3 + rng.ExpFloat64()*0.7) * mean * float64(time.Second)))
	}
	say, post, count := [2]time.Time{plan(30), plan(30)}, [2]time.Time{plan(50), plan(50)}, 0
	for start, end := time.Now(), time.Duration(minutes)*time.Minute; time.Since(start) < end+90*time.Second; time.Sleep(50 * time.Millisecond) {
		for i := range say {
			if now := time.Now(); now.Sub(start) < end && !now.Before(say[i]) {
				x := &said{by: i, text: fmt.Sprintf("%d from %d: %s", len(all), i, strings.Repeat("we hear you well ", 1+rng.Intn(4))), at: now}
				x.text = core.CleanChat(x.text)
				s[i].loop.Do(func() {
					if s[i].node.ChatSend(x.text) == nil {
						all = append(all, x)
					}
				})
				say[i] = plan(30)
				if rng.Intn(3) == 0 { // the other does something in the same moment
					d := now.Add(time.Duration(rng.Intn(500)) * time.Millisecond)
					if rng.Intn(2) == 0 {
						say[1-i] = d
					} else {
						post[1-i] = d
					}
				}
			} else if now.Sub(start) < end && !now.Before(post[i]) {
				s[i].loop.Do(func() {
					it, err := s[i].node.Compose(s[1-i].node.Cfg.Call, "busy", strings.Repeat("0123456789", []int{30, 750, 200}[count%3]))
					if err == nil {
						mails, mailAt, from = append(mails, it), append(mailAt, now), append(from, i)
					}
				})
				count++
				post[i] = plan(50)
			}
		}
		for i, x := range s {
			x.loop.Do(func() {
				for _, l := range x.node.Chat().Lines {
					for _, y := range all {
						if y.took == 0 && y.by != i && l.Text == y.text {
							y.took = time.Since(y.at)
						}
						if y.told == 0 && y.by == i && l.Text == y.text && len(l.Heard) > 0 {
							y.told = time.Since(y.at)
						}
					}
				}
				for k, it := range mails {
					if !sent[k] && from[k] == i && it.Status == core.Delivered {
						sent[k] = true
						r.mail = append(r.mail, time.Since(mailAt[k]))
					}
				}
			})
		}
	}
	r.lines, r.mails = len(all), len(mails)
	for _, y := range all {
		if y.took == 0 {
			r.lost++
			continue
		}
		r.took = append(r.took, y.took)
		if y.told > 0 {
			r.told = append(r.told, y.told)
		}
		if y.took > 12*time.Second {
			t.Logf("slow: %.1f s, from %d at %s", y.took.Seconds(), y.by, y.at.Format("15:04:05.0"))
		}
	}
	t.Log(&r)
	if os.Getenv("OLD") == "" && r.lost > 0 || len(r.mail) < r.mails {
		t.Errorf("%d lines lost, %d of %d messages came", r.lost, len(r.mail), r.mails)
	}
}
