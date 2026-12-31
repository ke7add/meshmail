package core

import (
	"strings"
	"testing"
)

// A sender that changes speed in the middle of a message cuts it again. On
// the air, 31 Dec 2026, both cuts made five pieces: the receiver filled the
// gaps of the first with pieces of the second, and refused what came out as
// damaged. The size of a piece tells the two apart.
func TestCutAgainIntoAsManyPieces(t *testing.T) {
	type piece struct{ size, i int } // of which cut, and which piece of it
	for name, c := range map[string]struct {
		length, pieces int
		sent           []piece
		asked          bool // the two cannot be told apart, so it has to ask again
	}{
		"as on the air, one piece lost": {30000, 5, []piece{{6757, 0}, {6757, 1}, {6757, 2}, {6757, 4}, {6085, 0}, {6085, 1}, {6085, 2}, {6085, 3}, {6085, 4}}, false},
		"the first new piece lost":      {30000, 5, []piece{{6757, 0}, {6757, 1}, {6757, 2}, {6757, 4}, {6085, 1}, {6085, 2}, {6085, 3}, {6085, 4}, {6085, 0}}, false},
		"to bigger pieces":              {30000, 5, []piece{{6085, 0}, {6085, 2}, {6085, 4}, {6757, 0}, {6757, 1}, {6757, 2}, {6757, 3}, {6757, 4}}, false},
		"an old piece comes late":       {30000, 5, []piece{{6757, 0}, {6757, 1}, {6085, 0}, {6085, 1}, {6757, 3}, {6085, 2}, {6085, 3}, {6085, 4}, {6085, 0}, {6085, 1}}, false},
		"the last piece comes first":    {30000, 5, []piece{{6757, 1}, {6085, 4}, {6085, 0}, {6085, 1}, {6085, 2}, {6085, 3}, {6085, 4}}, false},
		"an old last piece comes first": {30000, 5, []piece{{6757, 4}, {6085, 0}, {6085, 1}, {6085, 2}, {6085, 3}, {6085, 0}, {6085, 1}, {6085, 2}, {6085, 4}}, true},
		"only the last piece is new":    {8000, 2, []piece{{6757, 0}, {6085, 1}, {6085, 0}}, true},
	} {
		a, b := signNode(t, "QK1AAA"), signNode(t, "QK2BBB")
		it, err := a.Compose(b.Cfg.Call, "", strings.Repeat("0123456789", c.length/10))
		if err != nil {
			t.Fatal(err)
		}
		blob := append([]byte{0}, it.Mail.Encode()...)
		for k, p := range c.sent {
			if n := (len(blob) + p.size - 1) / p.size; n != c.pieces {
				t.Fatalf("%s: %d pieces of %d", name, n, p.size)
			}
			data := blob[p.i*p.size : min(len(blob), (p.i+1)*p.size)]
			f := &Frame{Type: TData, Src: a.Cfg.Call, Dst: b.Cfg.Call, Prev: a.Cfg.Call, Next: b.Cfg.Call, ID: uint32(k)}
			f.Payload = append(append(append([]byte(nil), it.Mail.ID[:]...), byte(p.i), byte(c.pieces)), data...)
			b.onData(f)
		}
		in := b.Store.List(Inbox)
		if len(in) != 1 || in[0].Mail.Body != it.Mail.Body {
			t.Errorf("%s: not delivered", name)
		}
		refused, again := false, false
		for _, l := range b.Log {
			refused = refused || strings.Contains(l.Text, "Refused")
			again = again || strings.Contains(l.Text, "do not fit together")
		}
		if refused || again != c.asked {
			t.Errorf("%s: refused %v, asked again %v", name, refused, again)
		}
	}
}

// Mail that is really damaged is asked for once more, and then refused.
func TestDamagedAskedForOnce(t *testing.T) {
	a, b := signNode(t, "QK1AAA"), signNode(t, "QK2BBB")
	it, err := a.Compose(b.Cfg.Call, "", strings.Repeat("x", 1000))
	if err != nil {
		t.Fatal(err)
	}
	blob := append([]byte{0}, it.Mail.Encode()...)
	blob[600] ^= 1
	count := func(what string) (k int) {
		for _, l := range b.Log {
			if strings.Contains(l.Text, what) {
				k++
			}
		}
		return
	}
	for round := 1; round <= 2; round++ {
		for i := 0; i < 2; i++ {
			f := &Frame{Type: TData, Src: a.Cfg.Call, Dst: b.Cfg.Call, Prev: a.Cfg.Call}
			f.Payload = append(append(append([]byte(nil), it.Mail.ID[:]...), byte(i), 2), blob[i*700:min(len(blob), (i+1)*700)]...)
			b.onData(f)
		}
	}
	if count("do not fit together") != 1 || count("Refused") != 1 || len(b.Store.List(Inbox)) != 0 {
		t.Errorf("asked again %d times, refused %d", count("do not fit together"), count("Refused"))
	}
}
