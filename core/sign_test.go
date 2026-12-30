package core

import (
	"testing"
	"time"
)

func signNode(t *testing.T, call string) *Node {
	t.Helper()
	st, err := OpenStore("")
	if err != nil {
		t.Fatal(err)
	}
	return NewNode(NewLoop(time.Unix(1800000000, 0)), Config{Call: MustAddr(call), Role: Area, Mailbox: true}, st, nil, 1)
}

func TestSignedFrames(t *testing.T) {
	a, b, evil := signNode(t, "QK1AAA"), signNode(t, "QK2BBB"), signNode(t, "QK1AAA")
	mk := func(n *Node, t Type, dst Addr, body string) *Frame {
		f := &Frame{Type: t, Hops: 3, Prev: n.Cfg.Call, Src: n.Cfg.Call, Dst: dst, ID: n.newID(), Payload: []byte(body)}
		n.seal(f)
		g, err := Decode(f.Encode()) // over the air and back
		if err != nil {
			panic(err.Error())
		}
		return g
	}
	// An unsigned routing frame is refused. Mail and questions are not routing frames.
	if b.proven(&Frame{Type: TUnreach, Src: a.Cfg.Call, Dst: b.Cfg.Call, Payload: []byte("x")}) {
		t.Error("an unsigned notice was believed")
	}
	if !b.proven(&Frame{Type: TData, Src: a.Cfg.Call}) || !b.proven(&Frame{Type: TFind, Src: a.Cfg.Call}) {
		t.Error("mail or a search was held back")
	}
	// A frame to a station that never met us carries the key, and is believed the first time.
	f := mk(a, TUnreach, b.Cfg.Call, "no route")
	if !f.Signed || !b.proven(f) || string(f.Payload) != "no route" {
		t.Fatalf("a good first frame was refused, or not unwrapped: %q", f.Payload)
	}
	// The same frame again later is an old one once newer ones have been heard.
	old := mk(a, TFound, b.Cfg.Call, "1234567")
	a.L.RunUntil(a.L.Now().Add(10 * time.Minute))
	if !b.proven(mk(a, TFound, b.Cfg.Call, "1234567")) {
		t.Error("a later good frame was refused")
	}
	if b.proven(old) {
		t.Error("an old frame sent again was believed")
	}
	// Changed in flight.
	f = mk(a, TUnreach, b.Cfg.Call, "no route")
	f.Payload[0] ^= 1
	if b.proven(f) {
		t.Error("a changed frame was believed")
	}
	f = mk(a, TUnreach, b.Cfg.Call, "no route")
	f.Dst = MustAddr("QK9ZZZ")
	if b.proven(f) {
		t.Error("a frame readdressed to someone else was believed")
	}
	// Someone else using the callsign, with a key of their own.
	evil.lastStamp = a.lastStamp + 5000
	if b.proven(mk(evil, TUnreach, b.Cfg.Call, "no route")) {
		t.Error("a frame under a known callsign with another key was believed")
	}
	// Without the key in it, a frame is believed only from a station already known.
	c := signNode(t, "QK3CCC")
	a.nb[b.Cfg.Call] = &Neighbor{Addr: b.Cfg.Call, introduced: true}
	a.nb[c.Cfg.Call] = &Neighbor{Addr: c.Cfg.Call, introduced: true}
	if short, long := mk(a, TDir, b.Cfg.Call, "rec"), mk(evil, TDir, b.Cfg.Call, "rec"); len(short.Payload) != 3+sigPlain || len(long.Payload) != 3+sigWithKey {
		t.Errorf("signed sizes %d and %d", len(short.Payload), len(long.Payload))
	}
	if !b.proven(mk(a, TDir, b.Cfg.Call, "rec")) {
		t.Error("a frame without the key from a known station was refused")
	}
	if c.proven(mk(a, TDir, c.Cfg.Call, "rec")) {
		t.Error("a frame without the key from an unknown station was believed")
	}
}

func TestSignedHello(t *testing.T) {
	a, b, evil := signNode(t, "QK1AAA"), signNode(t, "QK2BBB"), signNode(t, "QK1AAA")
	body := []byte("what a hello says")
	split := func(n *Node) ([]byte, []byte) {
		h := n.intro(append([]byte(nil), body...))
		return h[:len(body)], h[len(body):]
	}
	if proven, drop := b.checkIntro(a.Cfg.Call, body, nil); proven || drop {
		t.Error("an unsigned hello must be heard but not believed")
	}
	bd, in := split(a)
	if proven, drop := b.checkIntro(a.Cfg.Call, bd, in); !proven || drop {
		t.Fatal("a good signed hello was not believed")
	}
	if proven, drop := b.checkIntro(a.Cfg.Call, bd, in); proven || drop {
		t.Error("the same signed hello twice must count as unsigned the second time")
	}
	if proven, drop := b.checkIntro(a.Cfg.Call, []byte("what a hello SAYS"), in); proven || !drop {
		t.Error("a changed hello was not dropped")
	}
	if proven, drop := b.checkIntro(MustAddr("QK9ZZZ"), bd, in); proven || !drop {
		t.Error("a hello under another callsign was not dropped")
	}
	evil.lastStamp = a.lastStamp + 5000
	bd, in = split(evil)
	if proven, drop := b.checkIntro(a.Cfg.Call, bd, in); proven || !drop || b.KeyChanged[a.Cfg.Call].IsZero() {
		t.Error("a hello with another key was not dropped and flagged")
	}
	// The operator accepts the new key: the next hello with it is believed.
	b.AcceptKey(a.Cfg.Call)
	bd, in = split(evil)
	if proven, drop := b.checkIntro(a.Cfg.Call, bd, in); !proven || drop {
		t.Error("the accepted new key was not believed")
	}
}
