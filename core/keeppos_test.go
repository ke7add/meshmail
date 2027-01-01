package core

import (
	"testing"
	"time"
)

// Places heard stay known over a restart, with the time they were heard and
// the number of the report.
func TestPositionsKept(t *testing.T) {
	dir := t.TempDir()
	l := NewLoop(time.Unix(1800000000, 0))
	open := func() *Node {
		st, err := OpenStore(dir)
		if err != nil {
			t.Fatal(err)
		}
		n := NewNode(l, Config{Call: MustAddr("W7BBB"), HopLimit: 8}, st, nil, 1)
		n.Start()
		return n
	}
	a, b := signNode(t, "W7AAA"), open()
	f := posFrame(a, home, 2)
	hear := func(n *Node) { g := *f; g.Payload = append([]byte(nil), f.Payload...); n.handle(nil, &g, 20) }
	hear(b)
	if len(b.pos) != 1 {
		t.Fatal("the report was not taken")
	}
	b.Stop()
	l.RunUntil(l.Now().Add(20 * time.Minute)) // longer than neighbours are remembered
	b = open()
	v := b.Positions()
	if len(v) != 1 || v[0].Call != a.Cfg.Call || v[0].Lat != home.Lat || v[0].Comment != home.Comment || v[0].Ago != 1200 || v[0].Hops != 1 || v[0].Via != a.Cfg.Call {
		t.Fatal("after a restart: ", v)
	}
	told := 0
	b.OnPosition = func(Addr, Position) { told++ }
	hear(b)
	if told != 0 || b.Positions()[0].Ago != 1200 {
		t.Error("took the same report again after a restart")
	}
	b.Stop()
	l.RunUntil(l.Now().Add(posExpiry))
	if b = open(); len(b.Positions()) != 0 {
		t.Error("still shows a place heard more than six hours ago")
	}
	b.Stop()
	b = open() // and the file no longer holds it
	if len(b.pos) != 0 {
		t.Error("an old place came back")
	}
}
