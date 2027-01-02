package core

import (
	"encoding/binary"
	"testing"
	"time"
)

// plain is a modem with a clear channel and nobody listening.
type plain struct {
	l    *Loop
	sent int
}

func (m *plain) Busy() bool             { return false }
func (m *plain) CanWide() bool          { return true }
func (m *plain) SetReceiver(f func(Rx)) {}
func (m *plain) Send(b []byte, wide bool, done func()) {
	m.sent++
	m.l.After(time.Second, done)
}

// TestFullQueue: a frame goes unanswered while the queue is full, so there is
// no room to put it back. The rest must still go out. They did not, ever: the
// station went on receiving and never sent again on that radio.
func TestFullQueue(t *testing.T) {
	l := NewLoop(time.Unix(1800000000, 0))
	st, err := OpenStore("")
	if err != nil {
		t.Fatal(err)
	}
	m := &plain{l: l}
	n := NewNode(l, Config{Call: MustAddr("QK1AAA"), Role: Area}, st, []Port{{Name: "radio", Modem: m}}, 1)
	p, to := n.ports[0], MustAddr("QK2BBB")
	put := func() {
		id := n.newID() // each about another message
		p.enqueue(&txItem{f: &Frame{Type: TStatus, Hops: 1, Next: to, Src: n.Cfg.Call, Dst: to, ID: id, Payload: binary.BigEndian.AppendUint32(make([]byte, 4, 9), id)[:9]}, prio: prioShort})
	}
	put()
	for p.waiting == nil {
		l.RunUntil(l.Now().Add(100 * time.Millisecond))
	}
	for range 400 {
		put()
	}
	l.RunUntil(l.Now().Add(time.Hour))
	if m.sent < 300 {
		t.Errorf("only %d frames went out, and %d still wait", m.sent, len(p.q))
	}
}
