package core

import (
	"crypto/ed25519"
	"fmt"
	"testing"
	"time"
)

func twinBench(t *testing.T) (*Node, *port) {
	l := NewLoop(time.Unix(1800000000, 0))
	st, err := OpenStore("")
	if err != nil {
		t.Fatal(err)
	}
	n := NewNode(l, Config{Call: MustAddr("QR1AAA"), Role: Backbone, Mailbox: true}, st, []Port{{Name: "radio", Modem: &plain{l: l}}}, 1)
	return n, n.ports[0]
}

// The same answer asked for many times over waits once, at the place of the
// first, and says what the last one said. Another's, or about another message,
// is not touched.
func TestOneAnswerWaits(t *testing.T) {
	n, p := twinBench(t)
	a, b, far := MustAddr("QR3CCC"), MustAddr("QK3AAA"), MustAddr("QR2BBB")
	failed := map[string]int{}
	put := func(src Addr, id, code byte) {
		pay := append([]byte{id, 0, 0, 0, 0, 0, 0, 0, code}, make([]byte, 8)...)
		f := &Frame{Type: TStatus, Hops: 5, Next: far, Prev: src, Src: src, Dst: far, ID: n.newID(), Payload: pay}
		k := fmt.Sprint(src, id, code)
		p.enqueue(&txItem{f: f, prio: prioFor(f), done: func(ok bool) { failed[k]++ }})
	}
	put(a, 1, stPartial)
	put(a, 2, stPartial)
	put(b, 1, stAccepted)
	last := uint32(0)
	for range 50 {
		put(a, 1, stAccepted)
		last = n.nextID
	}
	put(a, 1, stPartial) // overtaken: it has the whole since
	if len(p.q) != 3 {
		t.Fatalf("%d answers wait, not 3", len(p.q))
	}
	if f := p.q[0].f; f.Payload[0] != 1 || f.Payload[8] != stAccepted || f.ID != last || f.Src != a {
		t.Errorf("first in the queue is %v about %d, code %d, number %d, not %d", f.Src, f.Payload[0], f.Payload[8], f.ID, last)
	}
	p.txOff = true
	p.drop()
	if len(failed) != 3 || failed[fmt.Sprint(a, 1, stAccepted)] != 1 {
		t.Errorf("not seen to after they failed: %v", failed)
	}
}

// A piece of mail sent again while the first still waits goes once. One with
// other contents, or in a run, is another piece.
func TestOnePieceWaits(t *testing.T) {
	n, p := twinBench(t)
	far, done := MustAddr("QR2BBB"), 0
	put := func(src Addr, i byte, run bool) {
		f := &Frame{Type: TData, Hops: 5, Next: far, Src: src, Dst: far, ID: n.newID(), NoAck: run, Payload: append(make([]byte, 8), i, 4, 'x')}
		p.enqueue(&txItem{f: f, prio: prioFor(f), done: func(bool) { done++ }})
	}
	for range 5 {
		put(MustAddr("QR3CCC"), 3, false)
		put(MustAddr("QR3CCC"), 2, false)
		put(n.Cfg.Call, 3, false)
	}
	if len(p.q) != 3 {
		t.Errorf("%d pieces wait, not 3", len(p.q))
	}
	put(n.Cfg.Call, 3, true)
	put(n.Cfg.Call, 3, true)
	if len(p.q) != 5 {
		t.Errorf("%d with two of a run, not 5", len(p.q))
	}
	p.txOff = true
	p.drop()
	if done != 2+5+2 { // each of our own, and one for each that is passed on
		t.Errorf("%d were told of the end, not 9", done)
	}
}

// A mailbox takes the word that its message has arrived also when it has
// stopped waiting for it, but only from where the message has been sent, and
// from the addressee only with its signature.
func TestLateAnswerCounts(t *testing.T) {
	to, box, other := MustAddr("QK2AAA"), MustAddr("QR2BBB"), MustAddr("QR3CCC")
	_, key, _ := ed25519.GenerateKey(nil)
	for _, c := range []struct {
		name   string
		from   Addr
		sent   Box
		sign   bool
		status Status // "" if it is gone
	}{
		{"a mailbox has it", box, Held, false, ""},
		{"one that never got it", other, Held, false, Waiting},
		{"the addressee", to, Held, true, ""},
		{"someone in its name", to, Held, false, Waiting},
		{"our own, in a mailbox", box, Sent, false, AtMailbox},
		{"our own, one that never got it", other, Sent, false, Waiting},
	} {
		n, _ := twinBench(t)
		m := &Mail{Kind: KindMail, To: to, Subject: "s", Body: "b"}
		if err := n.sign(m); err != nil {
			t.Fatal(err)
		}
		it := &Item{Mail: m, Box: c.sent, Status: Waiting, Since: n.L.Stamp()}
		n.Store.Save(it)
		it.offeredTo(box)
		it.offeredTo(to)
		pay := append(append([]byte(nil), m.ID[:]...), stAccepted)
		if c.sign {
			pay = append(pay, key.Public().(ed25519.PublicKey)...)
			pay = append(pay, ed25519.Sign(key, receiptText(m.ID, to))...)
		}
		n.onStatus(&Frame{Type: TStatus, Src: c.from, Dst: n.Cfg.Call, Payload: pay})
		got := Status("")
		if x := n.Store.Items[m.ID]; x != nil {
			got = x.Status
		}
		if got != c.status {
			t.Errorf("%s: %q, not %q", c.name, got, c.status)
		}
	}
}

// Two mailboxes hold the same message and offer it to each other. Each tells
// the other that it has it, and in whatever order and however late that
// arrives, one of them keeps it.
func TestOneKeepsIt(t *testing.T) {
	to, a, b := MustAddr("QK2AAA"), MustAddr("QR1AAA"), MustAddr("QR2BBB")
	for late := range 4 { // whether each has given up waiting by then
		for order := range 2 {
			l := NewLoop(time.Unix(1800000000, 0))
			ns := map[Addr]*Node{}
			m := &Mail{Kind: KindMail, To: to, Subject: "s", Body: "b"}
			for i, c := range []Addr{a, b} {
				st, err := OpenStore("")
				if err != nil {
					t.Fatal(err)
				}
				n := NewNode(l, Config{Call: c, Role: Backbone, Mailbox: true}, st, []Port{{Name: "radio", Modem: &plain{l: l}}}, 1)
				ns[c] = n
				if i == 0 {
					if err := n.sign(m); err != nil {
						t.Fatal(err)
					}
				}
				m.From = MustAddr("QK1AAA")
				it := &Item{Mail: m, Box: Held, Status: Sending, Since: n.L.Stamp(), Trail: []Addr{c}}
				n.Store.Save(it)
				o := b
				if c == b {
					o = a
				}
				it.offeredTo(o)
				if late&(1<<i) == 0 {
					n.xfers[m.ID] = &xfer{n: n, it: it, target: o, frags: [][]byte{nil}}
				}
			}
			for _, c := range []Addr{a, b} { // both offers arrive
				o := a
				if c == a {
					o = b
				}
				ns[c].onData(&Frame{Type: TData, Src: o, Dst: c, Payload: append(append([]byte(nil), m.ID[:]...), 0, 1)})
			}
			ends := []Addr{a, b}
			if order == 1 {
				ends = []Addr{b, a}
			}
			for _, c := range ends { // and then both answers
				o := a
				if c == a {
					o = b
				}
				ns[c].onStatus(&Frame{Type: TStatus, Src: o, Dst: c, Payload: append(append([]byte(nil), m.ID[:]...), stAccepted)})
			}
			if ns[a].Store.Items[m.ID] == nil && ns[b].Store.Items[m.ID] == nil {
				t.Errorf("late %d, order %d: nobody has it any more", late, order)
			}
		}
	}
}
