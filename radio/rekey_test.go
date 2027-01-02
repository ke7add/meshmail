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

// again puts a station in the place of one that was set up again: the same
// callsign, and nothing else kept, so that it signs with a new key. With
// fresh false it is only restarted.
func (a *trio) again(t *testing.T, i int, fresh bool, seed int64) {
	o := a.node[i]
	o.Stop()
	st := o.Store
	if fresh {
		st, _ = core.OpenStore(t.TempDir())
	}
	a.node[i] = core.NewNode(a.l, o.Cfg, st, []core.Port{{Name: "radio", Modem: a.ends[i]}}, seed*91+int64(i))
	a.node[i].Start()
}

type rekeyed struct {
	ds            []time.Duration
	lines, missed int
	marked, plain int // times a line of the one set up again was shown with the warning, and without
	air           time.Duration
	got, untrue   int // marks that a line has come, and those of them that are wrong
}

// rekeyTalk is 8 minutes of chat after station i was set up again.
func rekeyTalk(t *testing.T, calls []string, i int, fresh, talk bool, seed int64, deaf map[[2]int]bool) (r rekeyed) {
	a := newParty(t, seed, 1200*time.Millisecond, deaf, calls...)
	a.again(t, i, fresh, seed)
	if os.Getenv("REKEY_ACCEPT") != "" {
		for j, n := range a.node {
			if j != i {
				n.AcceptKey(a.node[i].Cfg.Call)
			}
		}
	}
	a.run(12 * time.Minute)
	for _, n := range a.node {
		n.OnChat = func(core.Addr, string) {}
		n.ChatJoin(false)
		a.run(time.Duration(4000+a.rng.Intn(8000)) * time.Millisecond)
	}
	a.run(2 * time.Minute)
	if loss, _ := strconv.ParseFloat(os.Getenv("REKEY_LOSS"), 64); loss > 0 {
		for _, e := range a.ends { // each misses frames of its own
			rx := e.rx
			e.rx = func(x core.Rx) {
				if a.rng.Float64() >= loss {
					rx(x)
				}
			}
		}
	}
	type said struct {
		by   int
		at   time.Time
		text string
		done bool
	}
	var all []*said
	first, begin := len(a.log), a.l.Now()
	next := begin.Add(5 * time.Second)
	for a.l.Now().Before(begin.Add(11 * time.Minute)) {
		if now := a.l.Now(); now.After(next) && now.Before(begin.Add(8*time.Minute)) {
			s := &said{by: a.rng.Intn(len(calls)), at: now, text: strings.TrimSpace(fmt.Sprintf("%d: the net on Tuesday went well, I think we had nine stations", len(all))[:8+a.rng.Intn(50)])}
			if a.node[s.by].ChatSend(s.text) == nil {
				all = append(all, s)
			}
			next = now.Add(time.Duration(a.rng.ExpFloat64() * 25e9))
			if talk {
				next = now.Add(30 * time.Second)
			}
		}
		a.run(200 * time.Millisecond)
		for k := max(0, len(all)-20); k < len(all); k++ {
			s := all[k]
			if s.done {
				continue
			}
			s.done = true
			for j, n := range a.node {
				s.done = s.done && (j == s.by || slices.ContainsFunc(n.Chat().Lines, func(l *core.ChatLine) bool { return l.Text == s.text }))
			}
			if s.done {
				r.ds = append(r.ds, a.l.Now().Sub(s.at))
				if talk && k == len(all)-1 {
					next = a.l.Now().Add(time.Duration(3000+a.rng.Intn(6000)) * time.Millisecond)
				}
			}
		}
	}
	r.lines = len(all)
	r.missed = len(all) - len(r.ds)
	for j, n := range a.node {
		for _, l := range n.Chat().Lines {
			if j != i && l.From == a.node[i].Cfg.Call {
				if l.Key == "changed" {
					r.marked++
				} else {
					r.plain++
				}
			}
		}
	}
	for _, n := range a.node {
		for _, l := range n.Chat().Lines {
			if !l.Mine {
				continue
			}
			for _, by := range l.Heard {
				j := slices.IndexFunc(a.node, func(o *core.Node) bool { return o.Cfg.Call == by })
				r.got++
				if !slices.ContainsFunc(a.node[j].Chat().Lines, func(o *core.ChatLine) bool { return o.From == l.From && o.Num == l.Num }) {
					r.untrue++
				}
			}
		}
	}
	for _, x := range a.log[first:] {
		if x.f != nil && x.f.Type == core.TChat {
			r.air += x.until - x.at
		}
	}
	return
}

// TestChatAfterSetUpAgain compares chat beside a station that was only
// restarted with chat beside one that was set up again and has a new key. In
// 0.3.29 its receipts did not count, and a line to three took 10 s and more.
// REKEY=seeds runs every case, REKEY_ACCEPT=1 with the new key accepted, and
// REKEY_LOSS=0.1 with a tenth of the frames missed by each.
func TestChatAfterSetUpAgain(t *testing.T) {
	seeds, _ := strconv.Atoi(os.Getenv("REKEY"))
	from, _ := strconv.Atoi(os.Getenv("REKEY_FROM"))
	few := seeds == 0
	if few {
		seeds = 6
	}
	cl, no := []string{"QR1AAA-1", "QK1BBB", "QK2CCC", "QK3DDD", "QK4EEE"}, []string{"QK1BBB", "QK2CCC", "QK3DDD", "QK4EEE", "QK5FFF"}
	star := map[[2]int]bool{{1, 2}: true, {1, 3}: true, {2, 3}: true}
	for _, c := range []struct {
		name  string
		calls []string
		i     int
		deaf  map[[2]int]bool
		most  float64 // seconds that the middle line of a live talk may take
	}{
		{"2", no[:2], 1, nil, 2.5}, {"2 cloud, the other", cl[:2], 1, nil, 0}, {"2 cloud, the cloud", cl[:2], 0, nil, 0},
		{"3", no[:3], 2, nil, 0}, {"4, the last", no[:4], 3, nil, 5}, {"4, the leader", no[:4], 0, nil, 0},
		{"4 cloud, another", cl[:4], 2, nil, 5}, {"4 cloud, the cloud", cl[:4], 0, nil, 0},
		{"5, the last", no[:5], 4, nil, 0}, {"hidden 4 cloud, another", cl[:4], 2, star, 0},
	} {
		for _, talk := range []bool{false, true} {
			if few && (c.most == 0 || !talk) {
				continue
			}
			t.Run(fmt.Sprintf("%s talk=%v", c.name, talk), func(t *testing.T) {
				t.Parallel()
				for _, fresh := range []bool{false, true} {
					var ds []time.Duration
					var s rekeyed
					for seed := int64(from + 1); seed <= int64(from+seeds); seed++ {
						r := rekeyTalk(t, c.calls, c.i, fresh, talk, seed, c.deaf)
						ds = append(ds, r.ds...)
						s.lines, s.missed, s.marked, s.plain, s.air = s.lines+r.lines, s.missed+r.missed, s.marked+r.marked, s.plain+r.plain, s.air+r.air
					}
					slices.Sort(ds)
					q := func(p int) float64 {
						if len(ds) == 0 {
							return -1
						}
						return ds[min(len(ds)-1, len(ds)*p/100)].Seconds()
					}
					t.Logf("ROW %-26s talk %-5v new key %-5v lines %3d  middle %5.1f  tenth %5.1f  missed %3d  air %4.1f  marked %d plain %d", c.name, talk, fresh, s.lines, q(50), q(90), s.missed, s.air.Seconds()/float64(max(1, s.lines)), s.marked, s.plain)
					if few && q(50) > c.most {
						t.Errorf("the middle line took %.1f s, new key %v", q(50), fresh)
					}
				}
			})
		}
	}
}

// rekeyTrio is three in a chat, and a fourth place on the air that is not yet
// taken. join gives it, or any other, to a station with a new key.
func rekeyTrio(t *testing.T) (a *trio, join func(i int, call string)) {
	a = newParty(t, 1, 1200*time.Millisecond, nil, "QK1BBB", "QK2CCC", "QK3DDD", "QK9ZZZ")
	in := func(n *core.Node) {
		n.OnChat = func(core.Addr, string) {}
		n.ChatJoin(false)
	}
	a.node[3].Stop()
	a.ends[3].rx = func(core.Rx) {}
	for i, n := range a.node[:3] {
		in(n)
		a.run(7 * time.Second)
		for range 2 {
			n.ChatSend(fmt.Sprintf("good evening from %d", i))
			a.run(15 * time.Second)
		}
	}
	return a, func(i int, call string) {
		a.node[i].Stop()
		a.node[i].Cfg.Call = core.MustAddr(call)
		a.again(t, i, true, 5)
		in(a.node[i])
	}
}

func chatLineOf(n *core.Node, text string) *core.ChatLine {
	for _, l := range n.Chat().Lines {
		if l.Text == text {
			return l
		}
	}
	return nil
}

func chatKeyOf(n *core.Node, call core.Addr) string {
	for _, w := range n.Chat().Who {
		if w.Call == call {
			return w.Key
		}
	}
	return "not here"
}

// A station was set up again. Its lines are marked, its word that it has a line
// is taken and marked too, and nothing else about it is believed. Once accepted
// it is as any other.
func TestChatNewKey(t *testing.T) {
	a, join := rekeyTrio(t)
	me, d := a.node[0], a.node[2].Cfg.Call
	file := string(me.Store.State.Contacts[d.String()])
	a.node[2].Stop()
	a.ends[2].rx = func(core.Rx) {}
	a.run(4 * time.Minute)
	join(2, "QK3DDD")
	a.run(time.Minute)
	talk := func(text string, by int) *core.ChatLine {
		a.node[by].ChatSend(text)
		a.run(30 * time.Second)
		for range 60 { // one in fourteen receipts meets something and comes later
			if l := chatLineOf(me, text); by != 0 || l != nil && slices.Contains(l.Heard, d) {
				break
			}
			a.run(time.Second)
		}
		if l := chatLineOf(me, text); l != nil {
			return l
		}
		t.Fatalf("%q never came", text)
		return nil
	}
	for k := range 3 {
		if l := talk(fmt.Sprint("line of the new key ", k), 2); l.Key != "changed" {
			t.Errorf("a line under a new key is marked %q", l.Key)
		}
	}
	l := talk("line to all", 0)
	if !slices.Contains(l.Heard, d) || !slices.Contains(l.NewKey, d) || slices.Contains(l.NewKey, a.node[1].Cfg.Call) {
		t.Errorf("heard by %v, of those with a new key %v", l.Heard, l.NewKey)
	}
	if k := chatKeyOf(me, d); k != "changed" {
		t.Errorf("the screen is told %q", k)
	}
	if string(me.Store.State.Contacts[d.String()]) != file {
		t.Error("the new key was taken without being accepted")
	}
	me.AcceptKey(d)
	if l = talk("accepted now", 2); l.Key != "" || chatKeyOf(me, d) != "" {
		t.Errorf("after accepting: line %q, station %q", l.Key, chatKeyOf(me, d))
	}
	if l = talk("line to all again", 0); !slices.Contains(l.Heard, d) || len(l.NewKey) > 0 {
		t.Errorf("after accepting: heard by %v, with a new key %v", l.Heard, l.NewKey)
	}
}

// Someone else uses the callsign of a station that is in the chat, and misses
// a line. The other's word that it has come counts for nothing.
func TestChatKeyOfAnother(t *testing.T) {
	a, join := rekeyTrio(t)
	me, d := a.node[0], a.node[2].Cfg.Call
	file := string(me.Store.State.Contacts[d.String()])
	join(3, "QK3DDD")
	a.run(time.Minute)
	a.node[3].ChatSend("I am not who I say")
	a.run(20 * time.Second)
	a.node[2].ChatSend("but I am")
	a.run(20 * time.Second)
	rx := a.ends[2].rx
	for k := range 4 {
		a.ends[2].rx = func(core.Rx) {} // the real one hears nothing for a while
		text := fmt.Sprint("who has this ", k)
		me.ChatSend(text)
		a.run(40 * time.Second)
		if l := chatLineOf(me, text); slices.Contains(l.Heard, d) {
			t.Errorf("line %d: the other answered for the real one", k)
		}
		a.ends[2].rx = rx
		a.run(40 * time.Second)
	}
	if l := chatLineOf(me, "I am not who I say"); l == nil || l.Key != "changed" {
		t.Errorf("the other's line: %+v", l)
	}
	if l := chatLineOf(me, "but I am"); l == nil || l.Key != "" {
		t.Errorf("the real one's line: %+v", l)
	}
	if k := chatKeyOf(me, d); k != "two" {
		t.Errorf("the screen is told %q", k)
	}
	if string(me.Store.State.Contacts[d.String()]) != file {
		t.Error("the key on file has changed")
	}
}

// A cloud names a line that came under a new key and does not pass it on. Who
// has only been told of it has not got it, and its writer must not think so.
func TestChatNewKeyMarksTrue(t *testing.T) {
	star := map[[2]int]bool{{1, 2}: true, {1, 3}: true, {2, 3}: true}
	got := 0
	for seed := int64(1); seed <= 12; seed++ {
		r := rekeyTalk(t, []string{"QR1AAA-1", "QK1BBB", "QK2CCC", "QK3DDD"}, 2, true, seed%2 == 0, seed, star)
		got += r.got
		if r.untrue > 0 {
			t.Errorf("seed %d: %d of %d marks are not true", seed, r.untrue, r.got)
		}
	}
	t.Logf("%d marks", got)
}
