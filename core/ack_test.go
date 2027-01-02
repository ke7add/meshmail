package core

import (
	"encoding/hex"
	"slices"
	"testing"
	"time"
)

// What an acknowledgement carries at its end: a list of lines of chat that have
// come, then the second byte of flags, then whose turn it is. Version 0.3.29
// does not know the byte between them, and has to read the other two.
const ackWithAll = "000000072900ef01" + "00000643393300" + "00000009" + "03"

func readAckWithAll(t *testing.T, n *Node) *Frame {
	b, _ := hex.DecodeString(ackWithAll)
	n.ct.lines = []*ChatLine{{Num: 9, Mine: true}}
	w := turnWord{gives: true, to: n.Cfg.Call}
	f := &Frame{Type: TAck, Prev: MustAddr("KB1BBB"), Next: n.Cfg.Call, Payload: withTurn(slices.Clone(b), w)}
	if got, ok := n.ports[0].readTurn(f); !ok || got.to != n.Cfg.Call || !got.gives || !slices.Equal(f.Payload, b) {
		t.Errorf("the turn reads %+v %v, and %x is left", got, ok, f.Payload)
	}
	n.readGot(f)
	if h := n.ct.lines[0].Heard; len(h) != 1 || h[0] != f.Prev {
		t.Errorf("the line of chat was heard by %v", h)
	}
	return f
}

func ackNode(call string) *Node {
	l := NewLoop(time.Unix(1800000000, 0))
	st, _ := OpenStore("")
	return NewNode(l, Config{Call: MustAddr(call), Role: Client}, st, []Port{{Name: "radio", Modem: &plain{l: l}}}, 1)
}

func TestAckReads(t *testing.T) { readAckWithAll(t, ackNode("KA1AAA")) }
