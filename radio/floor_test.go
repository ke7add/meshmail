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

// hall is a channel with mail, and chat beside it if wanted.
type hall struct {
	name        string
	clouds, per int
	hide, far   float64 // the share of pairs that do not hear each other: of one cloud, and of two
	mail        float64 // messages a minute in all
	chat        float64 // lines a minute in all
	old         string  // "", "all", "some" or "cloud": who has a version without turns
	dies        bool    // the first cloud stops for good after a third of the time
	mins        int
}

type hallSum struct {
	sent, late, lines, missed int
	mails, chats              []float64
	lost, frames              int
}

func (h hall) run(t *testing.T, seed int64) (r hallSum) {
	rng := rand.New(rand.NewSource(seed * 77))
	var calls []string
	var cl []int
	for c := 0; c < h.clouds; c++ {
		calls = append(calls, fmt.Sprintf("QR%dAAA-1", c+1))
		cl = append(cl, -1)
	}
	for c := 0; c < h.clouds; c++ {
		for k := 0; k < h.per; k++ {
			calls = append(calls, fmt.Sprintf("QK%dBB%c", k+1, 'A'+c))
			cl = append(cl, c)
		}
	}
	deaf := map[[2]int]bool{}
	for i := range calls {
		for j := i + 1; j < len(calls); j++ {
			p := 0.0
			switch {
			case cl[i] < 0 && cl[j] < 0:
			case cl[i] < 0:
				if cl[j] != i {
					p = 1
				}
			case cl[i] == cl[j]:
				p = h.hide
			default:
				p = h.far
			}
			if rng.Float64() < p {
				deaf[[2]int{i, j}] = true
			}
		}
	}
	a := newParty(t, seed, 350*time.Millisecond, deaf, calls...)
	for i, n := range a.node {
		if h.old == "all" || h.old == "some" && i%3 == 2 || h.old == "cloud" && cl[i] < 0 {
			n.MailAsBefore()
		}
		if h.chat > 0 {
			n.OnChat = func(core.Addr, string) {}
			n.ChatJoin(false)
			a.run(7 * time.Second)
		}
	}
	a.run(10 * time.Minute)
	a.noise = .03
	begin, first := a.l.Now(), len(a.log)
	type mm struct {
		it *core.Item
		at time.Time
		ok bool
	}
	type ll struct {
		from int
		text string
		at   time.Time
		seen map[int]bool
		ok   bool
	}
	var ms []*mm
	var ls []*ll
	after := func(rate float64) time.Duration { return time.Duration(rng.ExpFloat64() * 60 / rate * 1e9) }
	next, say, dead := begin, begin.Add(5*time.Second), false
	end := time.Duration(h.mins) * time.Minute
	for a.l.Now().Sub(begin) < end+2*time.Minute {
		now := a.l.Now()
		going := now.Sub(begin) < end
		if h.dies && !dead && now.Sub(begin) > end/3 {
			dead = true
			a.node[0].Stop()
			a.ends[0].rx = func(core.Rx) {}
		}
		for going && h.mail > 0 && !now.Before(next) {
			next = next.Add(after(h.mail))
			i := h.clouds + rng.Intn(len(calls)-h.clouds)
			n := 60
			if rng.Intn(2) == 0 {
				n = 7500
			}
			from, to := i, cl[i]
			if rng.Intn(2) == 0 {
				from, to = to, from
			}
			if h.dies { // between the clients, who all hear each other
				from, to = i, h.clouds+(i-h.clouds+1)%h.per
			}
			body := strings.Repeat("The quick brown fox jumps over the lazy dog. 0123456789\n", n/56+1)[:n]
			if it, err := a.node[from].Compose(a.node[to].Cfg.Call, "x", body); err == nil {
				ms = append(ms, &mm{it: it, at: now})
			}
		}
		for going && h.chat > 0 && !now.Before(say) {
			say = say.Add(after(h.chat))
			i := rng.Intn(len(calls))
			if dead && i == 0 {
				continue
			}
			text := fmt.Sprintf("%d %s", len(ls), strings.Repeat("words ", 2+rng.Intn(10)))
			text = strings.TrimSpace(text)
			if a.node[i].ChatSend(text) == nil {
				ls = append(ls, &ll{from: i, text: text, at: now, seen: map[int]bool{}})
			}
		}
		a.run(200 * time.Millisecond)
		for _, m := range ms {
			if !m.ok && m.it.Status == core.Delivered {
				m.ok = true
				r.mails = append(r.mails, a.l.Now().Sub(m.at).Seconds())
			}
		}
		for _, l := range ls {
			if l.ok || a.l.Now().Sub(l.at) > 3*time.Minute {
				continue
			}
			n := 0
			for i := range calls {
				if i == l.from || dead && i == 0 {
					n++
					continue
				}
				if !l.seen[i] {
					for _, x := range a.node[i].Chat().Lines {
						l.seen[i] = l.seen[i] || x.Text == l.text
					}
				}
				if l.seen[i] {
					n++
				}
			}
			if n == len(calls) {
				l.ok = true
				r.chats = append(r.chats, a.l.Now().Sub(l.at).Seconds())
			}
		}
	}
	for _, m := range ms {
		if !m.ok {
			r.late++
		}
	}
	for _, l := range ls {
		if !l.ok {
			r.missed++
		}
	}
	r.sent, r.lines = len(ms), len(ls)
	for _, x := range a.log[first:] {
		r.frames++
		if x.lost {
			r.lost++
		}
	}
	return r
}

func (h hall) all(t *testing.T, seeds int) (r hallSum) {
	for s := 1; s <= seeds; s++ {
		o := h.run(t, int64(s))
		r.sent, r.late, r.lines, r.missed, r.lost, r.frames = r.sent+o.sent, r.late+o.late, r.lines+o.lines, r.missed+o.missed, r.lost+o.lost, r.frames+o.frames
		r.mails, r.chats = append(r.mails, o.mails...), append(r.chats, o.chats...)
	}
	slices.Sort(r.mails)
	slices.Sort(r.chats)
	return r
}

func at(l []float64, p int) float64 {
	if len(l) == 0 {
		return 0
	}
	return l[min(len(l)-1, len(l)*p/100)]
}

// TestHall compares mail with and without turns, for figures and not a
// verdict: HALL=6 (seeds) go test ./radio -run TestHall -v
func TestHall(t *testing.T) {
	var seeds int
	fmt.Sscan(os.Getenv("HALL"), &seeds)
	if seeds == 0 {
		t.Skip("set HALL to the number of seeds")
	}
	var all []hall
	for _, h := range []hall{
		{name: "pair", clouds: 1, per: 1}, {name: "cloud+3 hear", clouds: 1, per: 3}, {name: "cloud+6 hear", clouds: 1, per: 6}, {name: "cloud+6 half deaf", clouds: 1, per: 6, hide: .5},
		{name: "cloud+3 only cloud", clouds: 1, per: 3, hide: 1}, {name: "cloud+6 only cloud", clouds: 1, per: 6, hide: 1}, {name: "2 clouds+3", clouds: 2, per: 3, hide: .5, far: .75},
	} {
		for _, l := range [][2]float64{{.5, 3}, {2, 3}, {5, 3}, {1, 0}, {5, 0}} {
			h.mail, h.chat, h.mins = l[0], l[1], 20
			all = append(all, h)
		}
	}
	if x := os.Getenv("HALL_LOAD"); x != "" { // "mail chat" instead
		keep := all[:0]
		for i := 0; i < len(all); i += 5 {
			h := all[i]
			fmt.Sscan(x, &h.mail, &h.chat)
			keep = append(keep, h)
		}
		all = keep
	}
	for i := range all { // who has no turns (some, cloud), or "dies": the cloud stops part way
		if all[i].old = os.Getenv("HALL_OLD"); all[i].old == "dies" {
			all[i].old, all[i].dies = "", true
		}
	}
	only := os.Getenv("HALL_ONLY")
	out := make([]string, len(all))
	var wg sync.WaitGroup
	lim := make(chan bool, 4)
	for i, h := range all {
		if only != "" && !strings.Contains(fmt.Sprintf("%s mail %g chat %g", h.name, h.mail, h.chat), only) {
			continue
		}
		for _, old := range []string{"all", h.old} {
			wg.Add(1)
			lim <- true
			go func() {
				defer func() { <-lim; wg.Done() }()
				h := h
				h.old = old
				r := h.all(t, seeds)
				k := "turns"
				if old == "all" {
					k = "now  "
				}
				s := fmt.Sprintf("%-20s mail %g chat %g %s | chat %5.1f s, 90%% %5.1f, missed %3.0f%% | mail %4.1f/min, %4.0f s, 90%% %4.0f, late %3.0f%% | hit %2.0f%%\n", h.name, h.mail, h.chat, k,
					at(r.chats, 50), at(r.chats, 90), 100*float64(r.missed)/max(1, float64(r.lines)), float64(len(r.mails))/float64(seeds*(h.mins+2)), at(r.mails, 50), at(r.mails, 90), 100*float64(r.late)/max(1, float64(r.sent)), 100*float64(r.lost)/float64(max(1, r.frames)))
				if old == "all" {
					out[i] = s + out[i]
				} else {
					out[i] += s
				}
			}()
		}
	}
	wg.Wait()
	fmt.Print("\n" + strings.Join(out, ""))
}
