package core

import "testing"

// A later version may put more in its hello than the capability byte has room
// for. This one must take the hello all the same, with the addition under the
// signature.
func TestHelloWithMore(t *testing.T) {
	a := signNode(t, "QK1AAA")
	hello := func(more []byte) *Frame {
		p := a.helloBytes(&port{n: a, name: "x"}, false, false)
		if more != nil {
			p[1] |= capMore
			p = append(p, more...)
		}
		return &Frame{Type: THello, Prev: a.Cfg.Call, Src: a.Cfg.Call, Payload: a.intro(p)}
	}
	for name, more := range map[string][]byte{"none": nil, "empty": {0}, "three bytes": {3, 9, 9, 9}} {
		b := signNode(t, "QK2BBB")
		b.onHello(&port{n: b, name: "x"}, hello(more), 20)
		if nb := b.nb[a.Cfg.Call]; nb == nil || nb.proved == nil || nb.Role != Area {
			t.Errorf("%s: a good signed hello was not believed", name)
		}
	}
	b := signNode(t, "QK2BBB")
	f := hello([]byte{3, 9, 9, 9})
	f.Payload[28] ^= 1 // one of the three
	b.onHello(&port{n: b, name: "x"}, f, 20)
	if b.nb[a.Cfg.Call] != nil {
		t.Error("a hello with its addition changed was believed")
	}
	b.onHello(&port{n: b, name: "x"}, &Frame{Type: THello, Prev: a.Cfg.Call, Payload: append(a.helloBytes(&port{n: a}, false, false)[:1], append([]byte{capMore}, make([]byte, 24)...)...)}, 20)
	b.onHello(&port{n: b, name: "x"}, &Frame{Type: THello, Prev: a.Cfg.Call, Payload: append([]byte{0, capMore}, append(make([]byte, 24), 0, 200, 1)...)}, 20) // says 200 follow, has 1
}

// The example in docs/PROTOCOL.md, for people who read callsigns off the air.
func TestCallsignBytes(t *testing.T) {
	want := Addr{0, 0, 0x19, 0x08, 0x0F, 0x53, 4}
	if a := MustAddr("KE7ADD-4"); a != want || want.String() != "KE7ADD-4" {
		t.Errorf("% X", a[:])
	}
	f := Frame{Type: TAck, Prev: want, Src: want}
	if b := f.Encode(); Addr(b[3:10]) != want {
		t.Errorf("% X", b)
	}
}
