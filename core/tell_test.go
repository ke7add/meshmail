package core

import (
	"testing"
	"time"
)

// What a station has got is told even if a longer frame was in the way when it
// was to go.
func TestReceiptWaitsOutACall(t *testing.T) {
	n, m := callBench(t, 0, TAck)
	p, k := n.ports[0], &n.ct.net
	n.L.RunUntil(n.L.Now().Add(20 * time.Second))
	p.lastMail = time.Time{}
	n.OnChat = func(Addr, string) {}
	n.ChatJoin(false)
	n.L.RunUntil(n.L.Now().Add(time.Minute))
	a := MustAddr("QK1ZZZ")
	n.ct.who[a] = &chatter{at: n.L.Now()}
	k.host, k.hostAt, k.owe, k.lacks = a, n.L.Now(), true, true
	was := m.n["chat>everyone"]
	n.netTellIn(0)
	p.sending = true // something else has the channel
	n.L.RunUntil(n.L.Now().Add(6 * time.Second))
	if m.n["chat>everyone"] != was {
		t.Fatal("it went out over another frame")
	}
	p.sending = false
	p.kick()
	n.L.RunUntil(n.L.Now().Add(15 * time.Second))
	if got := m.n["chat>everyone"] - was; got != 1 || k.owe {
		t.Errorf("%d receipts went, and one is owed: %v", got, k.owe)
	}
}
