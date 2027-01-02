package sim

import (
	"fmt"
	"math/rand"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"meshmail/core"
)

// air counts what each station has sent of mail, by type.
type onAir struct {
	shared, answers, mail, status int
	frames                        []string
}

func (b *bench) tap() *onAir {
	o := &onAir{}
	b.a.Tap = func(band string, data []byte) {
		f, err := core.Decode(data)
		if err != nil {
			return
		}
		switch f.Type {
		case core.TGroup:
			if f.Next == core.Everyone {
				o.shared++
			} else {
				o.answers++
			}
		case core.TData:
			o.mail++
		case core.TStatus:
			o.status++
		case core.TAck, core.TTurn:
		default:
			return
		}
		o.frames = append(o.frames, fmt.Sprintf("%s %s>%s %s %d %d", b.l.Now().Sub(t0).Round(time.Millisecond), f.Prev, f.Next, f.Type, f.Payload[0], len(data)))
	}
	return o
}

func (b *bench) group(from, subject, text string, to ...string) []*core.Item {
	var as []core.Addr
	for _, c := range to {
		as = append(as, core.MustAddr(c))
	}
	its, err := b.n[from].ComposeGroup(as, subject, text)
	if err != nil {
		b.t.Fatal(err)
	}
	return its
}

// check makes sure that each has it once, whole, and that its author knows.
func (b *bench) check(its []*core.Item, text string, o *onAir) {
	b.t.Helper()
	bad := false
	for _, it := range its {
		k := 0
		for _, got := range b.st[it.Mail.To.String()].List(core.Inbox) {
			if strings.HasSuffix(got.Mail.Body, text) && strings.HasPrefix(got.Mail.Body, "To: ") && got.Mail.ID == it.Mail.ID {
				k++
			}
		}
		now := b.st[it.Mail.From.String()].Items[it.Mail.ID]
		if k != 1 || now == nil || now.Status != core.Delivered {
			bad = true
			b.t.Errorf("%s has it %d times, and its author says %v", it.Mail.To, k, now.Status)
			for _, s := range now.Steps {
				b.t.Logf("  %s %s", s.At.Sub(t0), s.Text)
			}
		}
	}
	if bad {
		for _, f := range o.frames {
			b.t.Log(f)
		}
	}
}

func TestGroupDirect(t *testing.T) {
	for _, size := range []int{80, 2000, 30000} {
		b := newBench(t, int64(size))
		for i, c := range []string{"KA1AAA", "KB1BBB", "KC1CCC", "KD1DDD", "KE1EEE"} {
			b.add(c, core.Client, float64(i), 0, Local)
		}
		b.run(20 * time.Minute)
		o := b.tap()
		text := words(size)
		at := b.l.Now()
		its := b.group("KA1AAA", "Net tonight", text, "KB1BBB", "KC1CCC", "KD1DDD", "KE1EEE")
		for b.l.Now().Sub(at) < 20*time.Minute && its[0].Status != core.Delivered || its[3].Status != core.Delivered && b.l.Now().Sub(at) < 20*time.Minute {
			b.run(time.Second)
		}
		t.Logf("%d characters: %v, shared %d, answers %d, ordinary %d", size, b.l.Now().Sub(at), o.shared, o.answers, o.mail)
		b.run(5 * time.Minute)
		b.check(its, text, o)
		if o.mail > 0 {
			t.Errorf("%d ordinary pieces were sent", o.mail)
			for _, f := range o.frames {
				t.Log(f)
			}
		}
	}
}

const seeLog = -1

func words(n int) string {
	w := strings.Fields("the net meets at seven on hill repeater bring water batteries and a map of north road which may be closed by snow until noon Cedar 146.52 generator shelter needs 40 cots please confirm who can drive truck to Elk Creek before dark we have 12 volunteers two are hurt send medical team report back every hour")
	s, r := "", rand.New(rand.NewSource(int64(n)))
	for len(s) < n {
		s += w[r.Intn(len(w))] + []string{" ", " ", " ", ", ", ". "}[r.Intn(5)]
	}
	return s[:n-1] + "."
}

// Stations that hear only the cloud: one copy goes to it and one comes from it.
func TestGroupThroughCloud(t *testing.T) {
	b := newBench(t, 5)
	b.add("KR1AAA", core.Area, 0, 0, Local)
	b.add("KA1AAA", core.Client, -20, 0, Local)
	b.add("KB1BBB", core.Client, 20, 0, Local)
	b.add("KC1CCC", core.Client, 0, 20, Local)
	b.add("KD1DDD", core.Client, 20, 5, Local)
	b.add("KE1EEE", core.Client, -19, 1, Local) // this one hears the author too
	b.run(20 * time.Minute)
	o := b.tap()
	text := words(700)
	its := b.group("KA1AAA", "", text, "KB1BBB", "KC1CCC", "KD1DDD", "KE1EEE", "KR1AAA")
	at := b.l.Now()
	b.run(5 * time.Minute)
	b.check(its, text, o)
	t.Logf("shared %d, answers %d, ordinary %d, other answers %d", o.shared, o.answers, o.mail, o.status)
	for _, f := range o.frames {
		t.Log(f)
	}
	last := time.Duration(0)
	for _, it := range its {
		for _, s := range it.Steps {
			t.Logf("%s %s %s", it.Mail.To, s.At.Sub(at.Add(0)).Round(time.Second), s.Text)
			last = max(last, s.At.Sub(at))
		}
	}
	if o.shared > 4 || o.mail > 2 {
		t.Errorf("more was sent than needed")
	}
}

// Stations of all kinds, lost frames, and stations that go off and come back.
func TestGroupHard(t *testing.T) {
	runs := 40
	if testing.Short() {
		runs = 8
	}
	fell, sharedAll, mailAll := 0, 0, 0
	for seed := range runs {
		b := newBench(t, int64(seed+1000))
		b.a.Loss = []float64{0, 0.1, 0.25}[seed%3]
		b.add("KR1AAA", core.Area, 0, 0, Local)
		at := [][2]float64{{-20, 0}, {20, 0}, {0, 20}, {3, 3}, {-18, 3}, {5, -20}}
		names := []string{"KA1AAA", "KB1BBB", "KC1CCC", "KD1DDD", "KE1EEE", "KF1FFF"}
		for i, c := range names {
			b.old = seed%4 == 1 && i == 2 || seed%4 == 3 && i%2 == 1
			b.add(c, core.Client, at[i][0], at[i][1], Local)
		}
		b.old = false
		b.run(time.Duration(1+seed%5*5) * time.Minute)
		if seed%5 == 2 {
			b.off("KC1CCC")
		}
		o := b.tap()
		text := words([]int{60, 900, 9000}[seed/3%3])
		its := b.group(names[0], "Seed", text, names[1:]...)
		two := b.group(names[1], "", text, names[0], names[3], names[4])
		b.run(time.Duration(5+seed%20) * time.Second)
		switch seed % 7 {
		case 3:
			b.off("KR1AAA")
			b.run(time.Minute)
			b.on("KR1AAA")
		case 4:
			b.off(names[0])
			b.run(time.Minute)
			b.on(names[0])
		case 5:
			b.off(names[3])
			b.run(time.Minute)
			b.on(names[3])
		}
		b.run(20 * time.Minute)
		if seed%5 == 2 {
			b.on("KC1CCC")
		}
		b.run(10 * time.Hour)
		b.check(append(its, two...), text, &onAir{})
		sharedAll, mailAll = sharedAll+o.shared, mailAll+o.mail
		if testing.Verbose() {
			t.Logf("seed %d: loss %v, %d characters, shared %d, ordinary %d", seed, b.a.Loss, len(text), o.shared, o.mail)
		}
		if seed == seeLog {
			b.dump(names...)
			for _, it := range append(its, two...) {
				for _, st := range it.Steps {
					t.Logf("  %s>%s %s %s", it.Mail.From, it.Mail.To, st.At.Sub(t0), st.Text)
				}
			}
			for _, f := range o.frames[:min(len(o.frames), 300)] {
				t.Log(f)
			}
		}
		if t.Failed() {
			fell++
			t.Logf("seed %d", seed)
			if fell == 1 {
				b.dump("KR1AAA", names[0], names[1])
				for i, f := range o.frames {
					if i < 120 {
						t.Log(f)
					}
				}
			}
			t.FailNow()
		}
	}
	t.Logf("%d runs: %d shared frames, %d ordinary pieces", runs, sharedAll, mailAll)
}

// How long it takes until the author knows that each has it, beside one
// message for each of them, and how long the channel is in use for it.
func TestGroupGain(t *testing.T) {
	if os.Getenv("GAIN") == "" {
		t.Skip("set GAIN")
	}
	for _, place := range []string{"all near", "round a cloud", "round a cloud, two at once"} {
		for _, loss := range []float64{0, 0.1} {
			for _, size := range []int{80, 1500, 12000} {
				t.Run(fmt.Sprint(place, loss, size), func(t *testing.T) {
					t.Parallel()
					var took [2][]time.Duration
					var air [2]time.Duration
					var late [2]int
					for apart := range 2 {
						for seed := range 8 {
							b := newBench(t, int64(seed+50))
							b.a.Loss = loss
							k := 0.15
							if place != "all near" {
								k = 1
							}
							b.add("KR1AAA", core.Area, 0, 0, Local)
							for i, c := range []string{"KA1AAA", "KB1BBB", "KC1CCC", "KD1DDD", "KE1EEE"} {
								b.add(c, core.Client, k*[]float64{-20, 20, 0, 3, -14}[i], k*[]float64{0, 0, 20, 3, 14}[i], Local)
							}
							b.run(25 * time.Minute)
							text, was := words(size), b.a.Airtime
							to := []string{"KB1BBB", "KC1CCC", "KD1DDD", "KE1EEE"}
							var its []*core.Item
							if apart == 0 {
								its = b.group("KA1AAA", "", text, to...)
							} else {
								for _, c := range to {
									it, _ := b.n["KA1AAA"].Compose(core.MustAddr(c), "", text)
									its = append(its, it)
								}
							}
							if strings.HasSuffix(place, "once") {
								to := []string{"KA1AAA", "KC1CCC", "KD1DDD"}
								if apart == 0 {
									its = append(its, b.group("KB1BBB", "", text, to...)...)
								} else {
									for _, c := range to {
										it, _ := b.n["KB1BBB"].Compose(core.MustAddr(c), "", text)
										its = append(its, it)
									}
								}
							}
							b.run(time.Hour)
							for _, it := range its {
								if it.Status != core.Delivered {
									if apart == 0 {
										t.Errorf("%s: not delivered", it.Mail.To)
									}
									late[apart]++ // not within the hour: counted as that
								}
								took[apart] = append(took[apart], it.Steps[len(it.Steps)-1].At.Sub(it.Steps[0].At))
							}
							air[apart] += b.a.Airtime - was
						}
						slices.Sort(took[apart])
					}
					m := func(i int) string {
						k := len(took[i])
						return fmt.Sprintf("half %v, nine in ten %v, all %v, %d not within the hour, air %v", took[i][k/2].Round(time.Second), took[i][k*9/10].Round(time.Second), took[i][k-1].Round(time.Second), late[i], (air[i] / 8).Round(time.Second))
					}
					t.Logf("%s, loss %v, %d characters\n  one copy: %s\n  apart:    %s", place, loss, size, m(0), m(1))
				})
			}
		}
	}
}
