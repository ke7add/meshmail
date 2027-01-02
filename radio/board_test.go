package radio

import (
	"strings"
	"testing"
	"time"

	"meshmail/core"
	"meshmail/radio/airtest"
)

// roles makes a test station something other than a plain station.
var roles = map[string]core.Role{}

// TestBoardOverModem73 fetches titles and a bulletin from a cloud, posts one
// and takes it back, through two real modems joined in software.
func TestBoardOverModem73(t *testing.T) {
	if !HasBuiltin() {
		t.Skip("no modem73 for this computer in this build; run modem/build.sh")
	}
	if testing.Short() {
		t.Skip("takes minutes")
	}
	bin, err := Unpack(t.TempDir())
	if err != nil || bin == "" {
		t.Fatal(err)
	}
	roles["QR1AAA"] = core.Area
	t.Cleanup(func() { delete(roles, "QR1AAA") })
	for _, c := range []struct {
		name          string
		cloud, reader bool // of a version before 0.3.30
	}{{"both new", false, false}, {"an older cloud", true, false}, {"an older reader", false, true}} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			boardOverModem73(t, bin, c.cloud, c.reader)
		})
	}
}

func boardOverModem73(t *testing.T, bin string, oldCloud, oldReader bool) {
	w := airtest.New(t, 150)
	r := newStation(t, w, "QR1AAA", bin)
	k := newStation(t, w, "QK1BBB", bin)
	r.loop.Do(func() {
		if oldCloud {
			r.node.BoardAsBefore()
		}
	})
	k.loop.Do(func() {
		if oldReader {
			k.node.BoardAsBefore()
		}
	})
	dump := watch(r, k)
	defer func() {
		if t.Failed() {
			t.Log("\n" + dump())
		}
	}()
	cloud := core.MustAddr("QR1AAA")
	do := func(s *station, f func() error) {
		t.Helper()
		var err error
		s.loop.Do(func() { err = f() })
		if err != nil {
			t.Fatal(err)
		}
	}
	view := func(s *station) (v core.BoardsView) { s.loop.Do(func() { v = s.node.Boards() }); return }
	text := strings.Repeat("The net meets on Tuesday. ", 60)
	do(r, func() error {
		c := core.DefaultBoard()
		c.On, c.Approve = true, false
		c.Threads[1] = core.BoardThread{Name: "Nets", On: true}
		return r.node.SetBoard(c)
	})
	for _, x := range []string{"One", "Two", "Three", "Four", "Five"} {
		do(r, func() error { return r.node.BoardPost(cloud, 2, 7, x, text) })
	}
	do(r, func() error { return r.node.BoardPost(cloud, 2, 7, "Short", text[:130]) })
	waitFor(t, "finding the cloud", 3*time.Minute, func() bool {
		var h core.Addr
		k.loop.Do(func() { h = k.node.Snapshot().Home })
		return h == cloud
	})
	time.Sleep(20 * time.Second) // the calls that follow are not what is measured
	idle := func() bool { return view(k).Asking == core.None }
	do(k, func() error { return k.node.BoardGet(cloud) })
	d := waitFor(t, "titles", 4*time.Minute, idle)
	v := view(k)
	if len(v.Boards) != 1 || len(v.Boards[0].Posts) != 6 {
		t.Fatalf("%+v", v)
	}
	t.Logf("six titles in %v", d.Round(100*time.Millisecond))
	do(k, func() error { return k.node.BoardRead(cloud, v.Boards[0].Posts[0].N) })
	d = waitFor(t, "short bulletin", 4*time.Minute, idle)
	if p := view(k).Boards[0].Posts[0]; !p.Have || p.Body != text[:130] {
		t.Fatalf("%+v", p)
	}
	t.Logf("a bulletin of 130 characters in %v", d.Round(100*time.Millisecond))
	if !oldCloud && !oldReader && d > 9*time.Second {
		t.Error("that is too long")
	}
	do(k, func() error { return k.node.BoardRead(cloud, v.Boards[0].Posts[1].N) })
	d = waitFor(t, "bulletin", 4*time.Minute, idle)
	if p := view(k).Boards[0].Posts[1]; !p.Have || p.Body != text {
		t.Fatalf("%+v", p)
	}
	t.Logf("a bulletin of %d characters in %v", len(text), d.Round(100*time.Millisecond))
	do(k, func() error { return k.node.BoardPost(cloud, 1, 7, "Mine", "Hello all.") })
	d = waitFor(t, "posting", 4*time.Minute, func() bool { return view(k).Mine[0].Status == core.Delivered })
	if n := len(view(r).Boards[0].Posts); n != 7 {
		t.Fatalf("%d bulletins", n)
	}
	t.Logf("posted in %v", d.Round(100*time.Millisecond))
	do(k, func() error { return k.node.BoardWithdraw(k.node.Boards().Mine[0].ID) })
	d = waitFor(t, "taking it back", 4*time.Minute, func() bool { return len(view(k).Mine) == 0 })
	if n := len(view(r).Boards[0].Posts); n != 6 {
		t.Fatalf("%d bulletins", n)
	}
	t.Logf("taken back in %v", d.Round(100*time.Millisecond))
}
