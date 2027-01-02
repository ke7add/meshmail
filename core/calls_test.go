package core

import (
	"fmt"
	"testing"
	"time"
)

// notes is a modem with a clear channel that keeps what has gone out.
type notes struct {
	plain
	sent map[string]time.Time // the first time each went
	n    map[string]int
}

func (m *notes) Send(b []byte, wide bool, done func()) {
	f, _ := Decode(b)
	k := fmt.Sprintf("%v>%v", f.Type, f.Next)
	if m.n[k]++; m.n[k] == 1 {
		m.sent[k] = m.l.Now()
	}
	m.plain.Send(b, wide, done)
}

// callBench is a cloud in the middle of mail, with calls to many stations in
// its queue and mail of its own behind them.
func callBench(t *testing.T, calls int, mail Type) (n *Node, m *notes) {
	l := NewLoop(time.Unix(1800000000, 0))
	st, err := OpenStore("")
	if err != nil {
		t.Fatal(err)
	}
	m = &notes{plain: plain{l: l}, sent: map[string]time.Time{}, n: map[string]int{}}
	n = NewNode(l, Config{Call: MustAddr("QR1AAA"), Role: Area}, st, []Port{{Name: "radio", Modem: m}}, 1)
	p := n.ports[0]
	p.lastMail = l.Now()
	for k := range calls {
		n.helloTo(p, MustAddr(fmt.Sprintf("QK%d%c%cA", k%10, 'A'+k/26, 'A'+k%26)), false)
	}
	to := MustAddr("QK1ZZZ")
	if mail == TGroup {
		to = Everyone
	}
	p.enqueue(&txItem{f: &Frame{Type: mail, Hops: 1, Next: to, Src: n.Cfg.Call, Dst: to, ID: n.newID(), Payload: make([]byte, 60)}, prio: prioBulk})
	return n, m
}

// Calls wait for mail to end, and go before it. Many of them once kept the
// mail behind them from ever going, and waited for that mail.
func TestCallsLetMailGo(t *testing.T) {
	for _, calls := range []int{5, 30, 200} {
		n, m := callBench(t, calls, TData)
		p, t0 := n.ports[0], n.L.Now()
		for n.L.Now().Sub(t0) < 2*time.Minute {
			p.lastMail = n.L.Now() // others go on with theirs
			n.L.RunUntil(n.L.Now().Add(2 * time.Second))
		}
		if at, ok := m.sent["mail>QK1ZZZ"]; !ok || at.Sub(t0) > time.Minute {
			t.Errorf("%d calls: the mail behind them went %v, after %v", calls, ok, at.Sub(t0))
		}
	}
}

// The same with a message for several stations, which waits in that queue
// itself. There was no end to that.
func TestCallsLetGroupGo(t *testing.T) {
	n, m := callBench(t, 60, TGroup)
	n.gr.plans = append(n.gr.plans, &groupPlan{n: n})
	n.L.RunUntil(n.L.Now().Add(5 * time.Minute))
	if m.n["mail for several>everyone"] == 0 {
		t.Errorf("the message for several has not gone in 5 minutes, and %d frames wait", len(n.ports[0].q))
	}
}

// Calls keep out of mail, one for each station is left of them when it ends,
// and they do not wait for ever.
func TestCallsKeepOut(t *testing.T) {
	n, m := callBench(t, 20, TData)
	p, t0 := n.ports[0], n.L.Now()
	count := func() (k int) {
		for c, x := range m.n {
			if c[:5] == "hello" && c != "hello>everyone" {
				k += x
			}
		}
		return
	}
	a := MustAddr("QK0AAA")
	for n.L.Now().Sub(t0) < 2*time.Minute {
		p.lastMail = n.L.Now()
		n.helloTo(p, a, false)
		n.L.RunUntil(n.L.Now().Add(2 * time.Second))
	}
	if k := count(); k > 0 {
		t.Errorf("%d calls went out in the middle of mail", k)
	}
	if len(p.q)+len(p.calls) > 22 {
		t.Errorf("%d calls wait for 20 stations", len(p.q)+len(p.calls))
	}
	for n.L.Now().Sub(t0) < 8*time.Minute {
		p.lastMail = n.L.Now()
		n.L.RunUntil(n.L.Now().Add(2 * time.Second))
	}
	if k := count(); k < 20 {
		t.Errorf("after 8 minutes of mail only %d of 20 calls have gone", k)
	}
}
