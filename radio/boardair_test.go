package radio

import (
	"fmt"
	"math/rand"
	"slices"
	"strings"
	"testing"
	"time"

	"meshmail/core"
)

// boardRun is a round of reading a cloud's board: the titles, a short
// bulletin picked at once, three more in a row.
type boardRun struct {
	titles, first, three []time.Duration
	air                  time.Duration
	met                  int
	failed               int
}

func middle(l []time.Duration) time.Duration {
	s := slices.Clone(l)
	slices.Sort(s)
	return s[len(s)/2]
}

func (b *boardRun) String() string {
	worst := func(l []time.Duration) float64 { return slices.Max(l).Seconds() }
	return fmt.Sprintf("titles %.1f s (most %.1f), the first bulletin %.1f (%.1f), three more %.1f (%.1f); %.0f s on the air, %d frames lost, %d failed",
		middle(b.titles).Seconds(), worst(b.titles), middle(b.first).Seconds(), worst(b.first), middle(b.three).Seconds(), worst(b.three), b.air.Seconds(), b.met, b.failed)
}

// prose is text that does not squeeze to nothing.
func prose(r *rand.Rand, n int) string {
	w := strings.Fields("the net meets on Tuesday evening at seven and everyone is welcome to check in from home or on the road with any radio they have")
	s := ""
	for len(s) < n {
		s += w[r.Intn(len(w))] + fmt.Sprint(r.Intn(100)) + " "
	}
	return s[:n]
}

func (b *boardRun) run(t *testing.T, seed int64, blind time.Duration, chars int, loss float64, asBefore []int, calls ...string) {
	a := newTrio(t, seed, blind, calls...)
	for _, i := range asBefore {
		a.node[i].BoardAsBefore()
	}
	r, k, cloud := a.node[0], a.node[1], a.node[0].Cfg.Call
	c := core.DefaultBoard()
	c.On, c.Approve = true, false
	if err := r.SetBoard(c); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 5; i++ {
		if err := r.BoardPost(cloud, 1, 7, fmt.Sprintf("Bulletin number %d", i), prose(a.rng, chars)); err != nil {
			t.Fatal(err)
		}
	}
	a.run(time.Minute)
	if loss > 0 {
		a.lose = func(*core.Frame) bool { return a.rng.Float64() < loss }
	}
	from := len(a.log)
	until := func(f func() bool) time.Duration {
		start := a.l.Now()
		for !f() && a.l.Now().Sub(start) < 15*time.Minute {
			a.run(50 * time.Millisecond)
		}
		return a.l.Now().Sub(start)
	}
	idle := func() bool { return k.Boards().Asking == core.None }
	if err := k.BoardGet(cloud); err != nil {
		t.Fatal(err)
	}
	b.titles = append(b.titles, until(idle))
	if len(k.Boards().Boards) == 0 || len(k.Boards().Boards[0].Posts) != 5 {
		b.failed++
		return
	}
	a.run(time.Duration(a.rng.Intn(3000)) * time.Millisecond) // the reader picks one
	posts := k.Boards().Boards[0].Posts
	k.BoardRead(cloud, posts[0].N)
	b.first = append(b.first, until(idle))
	a.run(time.Duration(a.rng.Intn(20000)) * time.Millisecond)
	for _, p := range posts[1:4] {
		k.BoardRead(cloud, p.N)
	}
	b.three = append(b.three, until(idle))
	for _, p := range k.Boards().Boards[0].Posts[:4] {
		if !p.Have {
			b.failed++
		}
	}
	a.run(20 * time.Second)
	for _, x := range a.log[from:] {
		b.air += x.until - x.at
		if x.lost {
			b.met++
		}
	}
}

// On the air, 1 Jan 2027, a short bulletin took 23 s to come: 5 until the
// question went, and after it an acknowledgement and a wait for the channel.
// Now the bulletin itself answers. One end of a version before 0.3.30 changes
// nothing for the worse.
func TestBoardOnTheAir(t *testing.T) {
	both := []int{0, 1}
	for _, c := range []struct {
		calls []string
		chars int
		loss  float64
		old   []int
		most  time.Duration // for the middle one of the first bulletins
	}{
		{[]string{"QR1AAA-1", "QK1BBB"}, 130, 0, nil, 7 * time.Second},
		{[]string{"QR1AAA-1", "QK1BBB"}, 130, 0, both, 15 * time.Second},
		{[]string{"QR1AAA-1", "QK1BBB"}, 130, 0, []int{0}, 15 * time.Second},
		{[]string{"QR1AAA-1", "QK1BBB"}, 130, 0, []int{1}, 15 * time.Second},
		{[]string{"QR1AAA-1", "QK1BBB"}, 2000, 0, nil, 9 * time.Second},
		{[]string{"QR1AAA-1", "QK1BBB"}, 2000, 0.15, nil, 18 * time.Second},
		{[]string{"QR1AAA-1", "QK1BBB"}, 2000, 0.15, []int{0}, 24 * time.Second},
		{[]string{"QR1AAA-1", "QK1BBB", "QK2CCC"}, 130, 0, nil, 8 * time.Second},
		{[]string{"QR1AAA-1", "QK1BBB", "QK2CCC"}, 600, 0.15, nil, 14 * time.Second},
		{[]string{"QR1AAA-1", "QK1BBB", "QK2CCC"}, 600, 0.15, []int{1}, 20 * time.Second},
	} {
		t.Run(fmt.Sprintf("%d stations/%d characters/%.0f%% lost/as before %v", len(c.calls), c.chars, c.loss*100, c.old), func(t *testing.T) {
			t.Parallel()
			var b boardRun
			for seed := int64(1); seed <= 20; seed++ {
				b.run(t, seed, 700*time.Millisecond, c.chars, c.loss, c.old, c.calls...)
			}
			t.Log(&b)
			if b.failed > 0 || middle(b.first) > c.most {
				t.Error("not as it should be")
			}
		})
	}
}

// boardAir is a cloud with one bulletin and a station that has the titles.
func boardAir(t *testing.T, seed int64, chars int, calls ...string) (a *trio, num uint32) {
	a = newTrio(t, seed, 700*time.Millisecond, calls...)
	r, k, cloud := a.node[0], a.node[1], a.node[0].Cfg.Call
	c := core.DefaultBoard()
	c.On, c.Approve = true, false
	r.SetBoard(c)
	r.BoardPost(cloud, 1, 7, "The net", prose(a.rng, chars))
	k.BoardGet(cloud)
	a.run(2 * time.Minute)
	if b := k.Boards().Boards; len(b) == 1 && len(b[0].Posts) == 1 {
		return a, b[0].Posts[0].N
	}
	t.Fatalf("seed %d: no titles", seed)
	return
}

func (a *trio) sentBy(i, from int) (s []string) {
	for _, x := range a.log[from:] {
		if x.from == i && x.f != nil && x.f.Type != core.THello {
			s = append(s, x.f.Type.String())
		}
	}
	return
}

// What goes over the air for one bulletin, also when the question or the
// bulletin is lost on the way.
func TestBulletinInPlaceOfAck(t *testing.T) {
	for _, c := range []struct {
		name          string
		lose          core.Type
		cloud, reader string
		old           bool
		most          time.Duration
	}{
		{"all heard", 0, "mail ack", "bulletins mail answer", false, 6 * time.Second},
		{"the question is lost", core.TBoard, "mail ack", "bulletins bulletins mail answer", false, 30 * time.Second},
		{"the bulletin is lost", core.TData, "mail mail ack", "bulletins mail answer", false, 13 * time.Second},
		{"an older reader", 0, "ack mail ack", "bulletins mail answer", true, 9 * time.Second},
	} {
		for seed := int64(1); seed <= 10; seed++ {
			a, num := boardAir(t, seed, 130, "QR1AAA-1", "QK1BBB")
			if c.old {
				a.node[1].BoardAsBefore()
			}
			lost := false
			a.lose = func(f *core.Frame) bool {
				hit := !lost && f != nil && f.Type == c.lose
				lost = lost || hit
				return hit
			}
			from, start := len(a.log), a.l.Now()
			a.node[1].BoardRead(a.node[0].Cfg.Call, num)
			for !a.node[1].Boards().Boards[0].Posts[0].Have && a.l.Now().Sub(start) < 5*time.Minute {
				a.run(50 * time.Millisecond)
			}
			took := a.l.Now().Sub(start)
			a.run(8 * time.Second)
			cloud, reader := strings.Join(a.sentBy(0, from), " "), strings.Join(a.sentBy(1, from), " ")
			bad := took > c.most
			if c.lose == core.TBoard {
				// A call may come between, and then the answer waits for it.
				cloud = strings.TrimPrefix(cloud, "ack ")
			}
			bad = bad || cloud != c.cloud || reader != c.reader
			if seed == 1 || bad {
				if bad {
					for _, x := range a.log[from:] {
						t.Log(x)
					}
				}
				t.Logf("%s, seed %d: %.1f s; the cloud sent %s, the reader %s", c.name, seed, took.Seconds(), cloud, reader)
			}
			if bad {
				t.Errorf("%s, seed %d", c.name, seed)
			}
		}
	}
}

// A cloud that has not heard for long how well it comes in does not test the
// link before a long bulletin: the question says it.
func TestLongBulletinNeedsNoLinkTest(t *testing.T) {
	for _, old := range []bool{false, true} {
		a, num := boardAir(t, 1, 2000, "QR1AAA-1", "QK1BBB")
		a.run(40 * time.Minute)
		if old {
			a.node[1].BoardAsBefore()
		}
		from, start := len(a.log), a.l.Now()
		a.node[1].BoardRead(a.node[0].Cfg.Call, num)
		for !a.node[1].Boards().Boards[0].Posts[0].Have && a.l.Now().Sub(start) < 5*time.Minute {
			a.run(50 * time.Millisecond)
		}
		took, sent := a.l.Now().Sub(start), strings.Join(a.sentBy(0, from), " ")
		t.Logf("older reader %v: %.1f s, the cloud sent %s", old, took.Seconds(), sent)
		if !old && (strings.Contains(sent, "link test") || took > 9*time.Second) {
			t.Error("not as it should be")
		}
	}
}

// People chat while one of them reads the board.
func TestBoardBesideChat(t *testing.T) {
	before := 0
	for _, old := range []bool{true, false} {
		lines, late, lost := 0, 0, 0
		var took []time.Duration
		for seed := int64(1); seed <= 20; seed++ {
			a, num := boardAir(t, seed, 600, "QR1AAA-1", "QK1BBB", "QK2CCC")
			for _, n := range a.node {
				if old {
					n.BoardAsBefore()
				}
				n.OnChat = func(core.Addr, string) {}
				n.ChatJoin(false)
				a.run(5 * time.Second)
			}
			a.run(time.Minute)
			start := a.l.Now()
			done := time.Duration(0)
			for i := 0; i < 8; i++ {
				text := fmt.Sprintf("line %d of ordinary length", i)
				if a.node[1+i%2].ChatSend(text) != nil {
					continue
				}
				lines++
				if i == 2 {
					a.node[1].BoardRead(a.node[0].Cfg.Call, num)
					start = a.l.Now()
				}
				for d := 0; d < 100; d++ {
					a.run(100 * time.Millisecond)
					if i >= 2 && done == 0 && a.node[1].Boards().Boards[0].Posts[0].Have {
						done = a.l.Now().Sub(start)
					}
				}
				if !slices.ContainsFunc(a.node[2-i%2].Chat().Lines, func(l *core.ChatLine) bool { return l.Text == text }) {
					late++
				}
			}
			for d := 0; d < 1800 && done == 0; d++ {
				a.run(100 * time.Millisecond)
				if a.node[1].Boards().Boards[0].Posts[0].Have {
					done = a.l.Now().Sub(start)
				}
			}
			if done == 0 {
				lost++
				continue
			}
			took = append(took, done)
		}
		t.Logf("as before %v: a bulletin in %.1f s (most %.1f), %d never came; %d of %d lines not there in 10 s", old, middle(took).Seconds(), slices.Max(took).Seconds(), lost, late, lines)
		if old {
			before = late
		} else if lost > 0 || late > before {
			t.Error("not as it should be")
		}
	}
}
