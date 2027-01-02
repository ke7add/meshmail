package radio

import (
	"fmt"
	"math/rand"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"meshmail/core"
)

// cold is a chat through clouds that have only just started.
type cold struct {
	name        string
	clouds, per int
	hide        float64 // the share of pairs of one cloud that do not hear each other
	all         bool    // everybody starts now, and not only the clouds
	rate        float64 // lines a minute in all
	hops        int
	settle      time.Duration // talk begins this long after the start
	quiet       bool          // the clouds were in the chat before they were restarted, so they do not ask who is there
}

type coldLine struct {
	from int
	text string
	at   time.Duration
	took time.Duration // until all had it, 0 if never
	n    int           // how many had it in the end, its writer too
}

func (c cold) calls() (calls []string, of []int) {
	for i := 0; i < c.clouds; i++ {
		calls, of = append(calls, fmt.Sprintf("QR%dAAA-1", i+1)), append(of, -1)
	}
	for i := 0; i < c.clouds; i++ {
		for k := 0; k < c.per; k++ {
			calls, of = append(calls, fmt.Sprintf("QK%dBB%c", k+1, 'A'+i)), append(of, i)
		}
	}
	return
}

func (c cold) run(t *testing.T, seed int64, mins int) (ls []*coldLine, a *trio) {
	rng := rand.New(rand.NewSource(seed * 77))
	calls, of := c.calls()
	deaf := map[[2]int]bool{}
	for i := range calls {
		for j := i + 1; j < len(calls); j++ {
			if of[i] < 0 && of[j] >= 0 && of[j] != i || of[i] >= 0 && (of[i] != of[j] || rng.Float64() < c.hide) {
				deaf[[2]int{i, j}] = true
			}
		}
	}
	a = newPartyOff(t, seed, 1200*time.Millisecond, deaf, calls...)
	on := func(i int) {
		n := a.node[i]
		n.Start()
		n.OnChat = func(core.Addr, string) {}
		if c.hops > 0 {
			n.SetChat(core.ChatConfig{Hops: c.hops})
		}
		n.ChatJoin(c.quiet && of[i] < 0)
	}
	if !c.all {
		for i := range calls {
			if of[i] >= 0 {
				on(i)
			}
		}
		a.run(10 * time.Minute)
	}
	begin := a.l.Now()
	first := len(a.log)
	for i := range calls {
		if c.all || of[i] < 0 {
			a.l.After(time.Duration(rng.Intn(20000))*time.Millisecond, func() { on(i) })
		}
	}
	a.run(20*time.Second + c.settle)
	say := a.l.Now()
	for a.l.Now().Sub(begin) < time.Duration(mins+5)*time.Minute {
		now := a.l.Now()
		if !now.Before(say) && now.Sub(begin) < time.Duration(mins)*time.Minute {
			say = say.Add(time.Duration(rng.ExpFloat64() * 60 / c.rate * 1e9))
			i := rng.Intn(len(calls))
			l := &coldLine{from: i, at: now.Sub(begin), text: strings.TrimSpace(fmt.Sprintf("%d %s", len(ls), strings.Repeat("words ", 2+rng.Intn(10))))}
			if a.node[i].ChatSend(l.text) == nil {
				ls = append(ls, l)
			}
		}
		a.run(200 * time.Millisecond)
		for _, l := range ls {
			if l.took > 0 || a.l.Now().Sub(begin)-l.at > 5*time.Minute {
				continue
			}
			l.n = 0
			for i, n := range a.node {
				if i == l.from || slices.ContainsFunc(n.Chat().Lines, func(x *core.ChatLine) bool { return x.Text == l.text }) {
					l.n++
				}
			}
			if l.n == len(calls) {
				l.took = a.l.Now().Sub(begin) - l.at
			}
		}
	}
	a.log = a.log[first:]
	return
}

// TestCold holds how many lines somebody missed to limits well above what they
// are now and well below what they were before clouds called the roll, left
// slots for anyone and took turns with each other. COLD sets the number of
// seeds, for figures to compare; the limits are for 8 and more.
func TestCold(t *testing.T) {
	seeds := 8
	fmt.Sscan(os.Getenv("COLD"), &seeds)
	type goal struct {
		cold
		most [3]float64 // percent missed in the first 2 minutes, from there to 5, and from there on
	}
	var wg sync.WaitGroup
	lim := make(chan bool, 4)
	gs := []goal{
		{cold{name: "3 hear, cloud starts", clouds: 1, per: 3}, [3]float64{20, 10, 5}},
		{cold{name: "3 hear, all start", clouds: 1, per: 3, all: true}, [3]float64{60, 40, 15}},
		{cold{name: "3 hidden, cloud starts", clouds: 1, per: 3, hide: 1}, [3]float64{40, 10, 6}},
		{cold{name: "3 hidden, all start", clouds: 1, per: 3, hide: 1, all: true}, [3]float64{80, 20, 8}},
		{cold{name: "5 half deaf, cloud starts", clouds: 1, per: 5, hide: .5}, [3]float64{30, 20, 10}},
		{cold{name: "5 half deaf, all start", clouds: 1, per: 5, hide: .5, all: true}, [3]float64{85, 70, 35}},
		{cold{name: "5 hidden, cloud starts", clouds: 1, per: 5, hide: 1}, [3]float64{45, 20, 10}},
		{cold{name: "5 hidden, all start", clouds: 1, per: 5, hide: 1, all: true}, [3]float64{70, 45, 25}},
		{cold{name: "2 clouds 2+2, cloud starts", clouds: 2, per: 2, hide: 1}, [3]float64{65, 20, 10}},
		{cold{name: "2 clouds 2+2, all start", clouds: 2, per: 2, hide: 1, all: true}, [3]float64{90, 60, 25}},
		{cold{name: "2 clouds 3+3, cloud starts", clouds: 2, per: 3, hide: .5}, [3]float64{90, 35, 12}},
		{cold{name: "2 clouds 3+3, all start", clouds: 2, per: 3, hide: .5, all: true}, [3]float64{100, 85, 50}},
	}
	out := make([]string, len(gs))
	only := os.Getenv("COLD_ONLY")
	for i, c := range gs {
		c.rate = 3
		if only != "" && !strings.Contains(c.name, only) {
			continue
		}
		wg.Add(1)
		lim <- true
		go func() {
			defer func() { <-lim; wg.Done() }()
			var took [3][]float64
			var miss, n [3]int
			hit, frames := 0, 0
			for s := 1; s <= seeds; s++ {
				ls, a := c.run(t, int64(s), 15)
				for _, l := range ls {
					k := 0
					if l.at > 2*time.Minute {
						k = 1
					}
					if l.at > 5*time.Minute {
						k = 2
					}
					n[k]++
					if l.took == 0 {
						miss[k]++
					} else {
						took[k] = append(took[k], l.took.Seconds())
					}
				}
				for _, x := range a.log {
					frames++
					if x.lost {
						hit++
					}
				}
			}
			o := fmt.Sprintf("%-28s", c.name)
			for k := range took {
				slices.Sort(took[k])
				p := 100 * float64(miss[k]) / float64(max(1, n[k]))
				o += fmt.Sprintf("| %4.1f s, 90%% %5.1f, missed %4.1f%% ", at(took[k], 50), at(took[k], 90), p)
				if p > c.most[k] {
					t.Errorf("%s: %.0f%% missed somebody in part %d, at most %.0f%%", c.name, p, k+1, c.most[k])
				}
			}
			out[i] = o + fmt.Sprintf("| hit %2d%%\n", 100*hit/max(1, frames))
		}()
	}
	wg.Wait()
	t.Log("\n                             first 2 min                      | 2 to 5 min                      | 5 to 15 min\n" + strings.Join(out, ""))
}
