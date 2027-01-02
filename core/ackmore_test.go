package core

import (
	"encoding/hex"
	"testing"
)

// The same bytes are what this version sends, and what it reads in them.
func TestAckMore(t *testing.T) {
	n, a := ackNode("KB1BBB"), MustAddr("KA1AAA")
	n.ct.in, n.ct.looked = true, n.L.Now()
	n.ct.who = map[Addr]*chatter{a: {acks: true}}
	n.ct.owed = map[chatRef]chatOwed{{a, 9}: {at: n.L.Now()}}
	n.ports[0].ack(&Frame{Type: TData, Prev: a, Src: a, Next: n.Cfg.Call, Dst: n.Cfg.Call, ID: 7})
	var sent *Frame
	for _, x := range n.ports[0].q {
		if x.f.Type == TAck {
			sent = x.f
		}
	}
	t.Logf("%x", sent.Payload)
	if hex.EncodeToString(sent.Payload) != ackWithAll {
		t.Errorf("sends %x", sent.Payload)
	}
	r := ackNode("KA1AAA")
	r.noteGroups(readAckWithAll(t, r))
	if ok, known := r.readsGroups(MustAddr("KB1BBB")); !ok || !known {
		t.Error("it is not known to read messages for several stations")
	}
	// And without the list of chat.
	f := &Frame{Type: TAck, Prev: MustAddr("KC1CCC"), Payload: []byte{0, 0, 0, 7, 0, 0, ackMore, ackGroups}}
	r.noteGroups(f)
	if ok, _ := r.readsGroups(MustAddr("KC1CCC")); !ok {
		t.Error("the byte was not read without a list")
	}
}
