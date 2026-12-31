package sim

import (
	"strings"
	"testing"
	"time"

	"meshmail/core"
)

func testBoard(approve bool) core.BoardConfig {
	c := core.DefaultBoard()
	c.On, c.Approve = true, approve
	c.Threads[1] = core.BoardThread{Name: "For sale", On: true}
	return c
}

func (b *bench) boardOf(at, cloud string) *core.BoardView {
	for _, v := range b.n[at].Boards().Boards {
		if v.Cloud.String() == cloud {
			return &v
		}
	}
	return nil
}

func (b *bench) must(err error) {
	b.t.Helper()
	if err != nil {
		b.t.Fatal(err)
	}
}

// get fetches the titles of a cloud's board and gives the time it took.
func (b *bench) get(at, cloud string) time.Duration {
	b.t.Helper()
	b.must(b.n[at].BoardGet(core.MustAddr(cloud)))
	return b.asked(at, cloud)
}

func (b *bench) asked(at, cloud string) time.Duration {
	b.t.Helper()
	d, ok := b.until(20*time.Minute, func() bool { return b.n[at].Boards().Asking == core.None })
	if v := b.n[at].Boards().Notes[cloud]; !ok || v.Bad {
		b.dump(at, cloud)
		b.t.Fatalf("%s asking %s: ended %v, %q", at, cloud, ok, v.Text)
	}
	return d
}

func titles(v *core.BoardView) string {
	var s []string
	if v != nil {
		for _, p := range v.Posts {
			s = append(s, p.Title)
		}
	}
	return strings.Join(s, ", ")
}

func TestBoardAcrossRegion(t *testing.T) {
	for seed := int64(1); seed <= 8; seed++ {
		b := region(t, seed)
		const far = "QR3BAY"
		b.must(b.n[far].SetBoard(testBoard(true)))
		b.must(b.n[far].BoardPost(core.MustAddr(far), 1, 30, "Welcome", strings.Repeat("A long bulletin. ", 100)))
		b.must(b.n[far].BoardPost(core.MustAddr(far), 2, 30, "A radio", "Not on a regular basis."))
		d1 := b.get("QK4YOU", far)
		v := b.boardOf("QK4YOU", far)
		if titles(v) != "A radio, Welcome" || len(v.Threads) != 2 || v.Posts[1].Have {
			t.Fatalf("seed %d: %+v", seed, v)
		}
		b.must(b.n["QK4YOU"].BoardRead(core.MustAddr(far), v.Posts[1].N))
		d2 := b.asked("QK4YOU", far)
		if p := b.boardOf("QK4YOU", far).Posts[1]; !p.Have || p.Body != strings.Repeat("A long bulletin. ", 100) || p.Key != "new" {
			t.Fatalf("seed %d: %+v", seed, p)
		}
		d3 := b.get("QK4YOU", far)
		if s := b.n["QK4YOU"].Boards().Notes[far].Text; s != "Nothing new." {
			t.Fatalf("seed %d: %q", seed, s)
		}
		// A new station's first bulletin waits for the owner.
		b.must(b.n["QK4YOU"].BoardPost(core.MustAddr(far), 1, 3, "Hello", "From the other side."))
		_, ok := b.until(15*time.Minute, func() bool { return b.n["QK4YOU"].Boards().Mine[0].Status == core.Delivered })
		w := b.n[far].Boards()
		if !ok || len(w.Waiting) != 1 || w.Waiting[0].Why != "first" || len(w.Boards[0].Posts) != 2 {
			b.dump("QK4YOU", far)
			t.Fatalf("seed %d: %v %+v", seed, ok, w)
		}
		b.must(b.n[far].BoardOwner("approve", 0, w.Waiting[0].ID, core.None))
		b.get("QK4YOU", far)
		if v := b.boardOf("QK4YOU", far); titles(v) != "Hello, A radio, Welcome" || !v.Posts[0].Have || v.Posts[0].Days != 3 {
			t.Fatalf("seed %d: %+v", seed, v)
		}
		// The next is not held, and its author can take it back.
		b.must(b.n["QK4YOU"].BoardPost(core.MustAddr(far), 1, 3, "Again", "Once more."))
		_, ok = b.until(15*time.Minute, func() bool { return len(b.n[far].Boards().Boards[0].Posts) == 4 })
		b.run(2 * time.Minute)
		if !ok {
			t.Fatalf("seed %d: the second did not arrive", seed)
		}
		b.must(b.n["QK4YOU"].BoardWithdraw(b.n["QK4YOU"].Boards().Mine[0].ID))
		_, ok = b.until(15*time.Minute, func() bool { return len(b.n["QK4YOU"].Boards().Mine) == 1 })
		if s := titles(b.boardOf(far, far)); !ok || s != "Hello, A radio, Welcome" {
			t.Fatalf("seed %d: withdrawn %v, left %s", seed, ok, s)
		}
		b.get("QK4YOU", far)
		if s := titles(b.boardOf("QK4YOU", far)); s != "Hello, A radio, Welcome" {
			t.Fatalf("seed %d: %s", seed, s)
		}
		if held := len(b.st[far].List(core.Held)) + len(b.st[far].List(core.Sent)) + len(b.st["QK4YOU"].List(core.Held)); held != 0 {
			t.Fatalf("seed %d: %d messages left behind", seed, held)
		}
		t.Logf("seed %d: titles %v, a long bulletin %v, nothing new %v", seed, d1, d2, d3)
	}
}

func boardPair(t *testing.T, seed int64) *bench {
	b := newBench(t, seed)
	b.add("QR1AAA", core.Area, 0, 0, Local)
	b.add("QK1AAA", core.Client, 3, 0, Local)
	b.add("QK1BBB", core.Client, 0, 3, Local)
	b.must(b.n["QR1AAA"].SetBoard(testBoard(false)))
	b.run(10 * time.Minute)
	return b
}

func TestBoardThreadsOffAndOn(t *testing.T) {
	b := boardPair(t, 1)
	r, k := b.n["QR1AAA"], b.n["QK1AAA"]
	at := core.MustAddr("QR1AAA")
	for i := 0; i < 12; i++ {
		b.must(r.BoardPost(at, 1, 30, "G"+string(rune('a'+i)), "x"))
	}
	b.must(r.BoardPost(at, 2, 1, "S", "x"))
	b.get("QK1AAA", "QR1AAA")
	if s := titles(b.boardOf("QK1AAA", "QR1AAA")); s != "S, Gl, Gk, Gj, Gi, Gh, Gg, Gf, Ge, Gd, Gc" {
		t.Fatal(s)
	}
	b.must(k.BoardRead(at, b.boardOf("QK1AAA", "QR1AAA").Posts[1].N))
	b.asked("QK1AAA", "QR1AAA")

	c := testBoard(false)
	c.Threads[0].On = false
	c.Threads[1].Name = "Swap"
	b.must(r.SetBoard(c))
	if err := r.BoardPost(at, 1, 1, "no", "no"); err == nil {
		t.Fatal("posted in a thread that is off")
	}
	b.must(k.BoardPost(at, 1, 1, "no", "no")) // it does not know yet
	b.until(5*time.Minute, func() bool { return k.Boards().Mine[0].Status == core.Expired })
	if m := k.Boards().Mine[0]; m.Status != core.Expired || !strings.Contains(m.Step, "did not take") {
		t.Fatalf("%+v", m)
	}
	c.Threads[0].On = true // off and on again before this station looks
	b.must(r.SetBoard(c))
	b.get("QK1AAA", "QR1AAA")
	v := b.boardOf("QK1AAA", "QR1AAA")
	if len(v.Posts) != 11 || v.Threads[1].Name != "Swap" || !v.Posts[0].Have && !v.Posts[1].Have {
		t.Fatalf("%+v", v)
	}
	c.Threads[0].On = false
	b.must(r.SetBoard(c))
	b.get("QK1AAA", "QR1AAA")
	if s := titles(b.boardOf("QK1AAA", "QR1AAA")); s != "S" {
		t.Fatal(s)
	}
	b.must(r.BoardOwner("remove", b.boardOf("QR1AAA", "QR1AAA").Posts[0].N, core.MailID{}, core.None))
	b.get("QK1AAA", "QR1AAA")
	if s := titles(b.boardOf("QK1AAA", "QR1AAA")); s != "" {
		t.Fatal(s)
	}
	c.Threads[0].On = true
	b.must(r.SetBoard(c))
	b.get("QK1AAA", "QR1AAA")
	if v := b.boardOf("QK1AAA", "QR1AAA"); len(v.Posts) != 10 {
		t.Fatalf("the thread did not come back: %+v", v)
	}
	b.run(31 * 24 * time.Hour)
	if v := b.boardOf("QR1AAA", "QR1AAA"); len(v.Posts) != 0 || titles(b.boardOf("QK1AAA", "QR1AAA")) != "" {
		t.Fatal("bulletins did not expire")
	}
	c.On = false
	b.must(r.SetBoard(c))
	b.must(k.BoardGet(at))
	b.until(5*time.Minute, func() bool { return k.Boards().Asking == core.None })
	if n := k.Boards().Notes["QR1AAA"]; !n.Bad || !strings.Contains(n.Text, "no bulletin board") {
		t.Fatalf("%+v", n)
	}
}

func TestBoardBlocks(t *testing.T) {
	b := boardPair(t, 2)
	r, k := b.n["QR1AAA"], b.n["QK1AAA"]
	at := core.MustAddr("QR1AAA")
	b.must(r.BoardPost(at, 1, 1, "Welcome", "x"))
	b.get("QK1AAA", "QR1AAA")
	b.must(r.BoardOwner("block", 0, core.MailID{}, core.MustAddr("QK1AAA")))
	b.must(k.BoardPost(at, 1, 1, "Hi", "x"))
	b.run(5 * time.Minute)
	if len(b.boardOf("QR1AAA", "QR1AAA").Posts) != 1 || k.Boards().Mine[0].Status != core.Expired {
		t.Fatal("a blocked station posted")
	}
	// Mail to and from a blocked station goes on as before.
	b.send("QK1AAA", "QR1AAA", "Why?")
	if _, ok := b.until(5*time.Minute, func() bool { return b.inbox("QR1AAA") == 1 }); !ok {
		t.Fatal("mail stopped")
	}
}

// Private mail goes first: while a station reads bulletins one after
// another, a message waits for one of them at most, about twelve seconds.
func TestBoardWaitsForMail(t *testing.T) {
	var with, without, worst time.Duration
	for seed := int64(1); seed <= 30; seed++ {
		for _, busy := range []bool{false, true} {
			b := boardPair(t, seed)
			at := core.MustAddr("QR1AAA")
			for i := 0; i < 10; i++ {
				b.must(b.n["QR1AAA"].BoardPost(at, 1, 30, strings.Repeat("Title ", 9)+string(rune('a'+i)), strings.Repeat("words ", 300)))
			}
			b.get("QK1BBB", "QR1AAA")
			if busy {
				for _, p := range b.boardOf("QK1BBB", "QR1AAA").Posts[:4] {
					b.must(b.n["QK1BBB"].BoardRead(at, p.N))
				}
			}
			b.run(time.Duration(seed) * 1300 * time.Millisecond) // at any point in the reading
			it := b.send("QK1AAA", "QR1AAA", strings.Repeat("private ", 100))
			d, ok := b.until(10*time.Minute, func() bool { return it.Status == core.Delivered })
			if !ok {
				t.Fatalf("seed %d busy %v: %s", seed, busy, steps(it))
			}
			if busy {
				worst = max(worst, d)
			}
			if !busy {
				without += d
				continue
			}
			with += d
			b.asked("QK1BBB", "QR1AAA")
			for _, p := range b.boardOf("QK1BBB", "QR1AAA").Posts[:4] {
				if !p.Have {
					t.Fatalf("seed %d: a bulletin was lost", seed)
				}
			}
		}
	}
	t.Logf("%d messages: %v on a quiet channel, %v beside the board, %v at worst", 30, without, with, worst)
	if with > without+30*8*time.Second || worst > 30*time.Second {
		t.Fatal("the board got in the way of mail")
	}
}

func TestBoardSurvivesRestart(t *testing.T) {
	b := newBench(t, 3)
	b.add("QR1AAA", core.Area, 0, 0, Local)
	b.add("QK1AAA", core.Client, 3, 0, Local)
	for _, c := range []string{"QR1AAA", "QK1AAA"} {
		b.off(c)
		st, err := core.OpenStore(t.TempDir())
		b.must(err)
		b.st[c] = st
		b.n[c].Store = st
		for _, cc := range []string{c} {
			role, x := core.Area, 0.0
			if cc == "QK1AAA" {
				role, x = core.Client, 3
			}
			b.cfg[cc] = func() *core.Node {
				r := b.a.Radio(Local, Site{x, 0, int(role)}, true)
				b.r[cc] = []*Radio{r}
				b.seed++
				n := core.NewNode(b.l, core.Config{Call: core.MustAddr(cc), Role: role, Wide: true, Mailbox: role != core.Client, HopLimit: 8}, b.st[cc], []core.Port{{Name: Local, Modem: r}}, b.seed)
				n.Start()
				return n
			}
		}
		b.on(c)
	}
	at := core.MustAddr("QR1AAA")
	b.must(b.n["QR1AAA"].SetBoard(testBoard(true)))
	b.must(b.n["QR1AAA"].BoardPost(at, 1, 5, "Kept", "x"))
	b.run(10 * time.Minute)
	b.get("QK1AAA", "QR1AAA")
	b.must(b.n["QK1AAA"].BoardPost(at, 1, 5, "Waiting", "x"))
	b.run(3 * time.Minute)
	b.off("QR1AAA")
	b.off("QK1AAA")
	b.on("QR1AAA")
	b.on("QK1AAA")
	b.must(b.n["QR1AAA"].SetBoard(testBoard(true)))
	v := b.n["QR1AAA"].Boards()
	if titles(&v.Boards[0]) != "Kept" || len(v.Waiting) != 1 || titles(b.boardOf("QK1AAA", "QR1AAA")) != "Kept" {
		t.Fatalf("%+v", v)
	}
	b.run(10 * time.Minute)
	b.get("QK1AAA", "QR1AAA")
	if s := b.n["QK1AAA"].Boards().Notes["QR1AAA"].Text; s != "Nothing new." {
		t.Fatal(s)
	}
}

// One frame in five is lost.
func TestBoardOnAPoorChannel(t *testing.T) {
	for seed := int64(1); seed <= 20; seed++ {
		b := boardPair(t, seed)
		b.a.Loss = 0.2
		at := core.MustAddr("QR1AAA")
		b.must(b.n["QR1AAA"].BoardPost(at, 1, 30, "One", strings.Repeat("words ", 300)))
		b.must(b.n["QR1AAA"].BoardPost(at, 2, 30, "Two", "x"))
		b.get("QK1AAA", "QR1AAA")
		for _, p := range b.boardOf("QK1AAA", "QR1AAA").Posts {
			b.must(b.n["QK1AAA"].BoardRead(at, p.N))
		}
		b.must(b.n["QK1BBB"].BoardGet(at))
		d := b.asked("QK1AAA", "QR1AAA")
		b.asked("QK1BBB", "QR1AAA")
		for _, p := range b.boardOf("QK1AAA", "QR1AAA").Posts {
			if !p.Have {
				t.Fatalf("seed %d: %+v", seed, p)
			}
		}
		b.must(b.n["QK1BBB"].BoardPost(at, 1, 1, "Three", "x"))
		if _, ok := b.until(20*time.Minute, func() bool { return b.n["QK1BBB"].Boards().Mine[0].Status == core.Delivered }); !ok || len(b.boardOf("QR1AAA", "QR1AAA").Posts) != 3 {
			t.Fatalf("seed %d: not posted, or twice", seed)
		}
		t.Logf("seed %d: two bulletins in %v", seed, d)
	}
}
