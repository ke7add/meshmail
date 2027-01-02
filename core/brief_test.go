package core

import (
	"reflect"
	"testing"
)

func TestBriefFrame(t *testing.T) {
	a, c := MustAddr("KE7ADD-4"), MustAddr("QA1RPT")
	for _, prev := range []Addr{a, c} {
		f := &Frame{Type: TChat, Signed: true, Hops: 2, Prev: prev, Next: Everyone, Src: a, Dst: Everyone, ID: 0x01020304, Payload: []byte("what was signed")}
		b := f.encodeBrief()
		if saved := len(f.Encode()) - len(b); prev == a && saved != 23 || prev == c && saved != 16 {
			t.Errorf("%d bytes saved", saved)
		}
		if string(b[3:10]) != string(prev[:]) {
			t.Error("the station transmitting is not where the full header has it")
		}
		g, err := Decode(b)
		if err != nil {
			t.Fatal(err)
		}
		g.brief = false
		if !reflect.DeepEqual(f, g) {
			t.Errorf("%+v became %+v", f, g)
		}
		for i := range b {
			b[i] ^= 4
			if _, err := Decode(b); err == nil {
				t.Errorf("byte %d changed and nobody noticed", i)
			}
			b[i] ^= 4
			if _, err := Decode(b[:i]); err == nil {
				t.Errorf("taken with %d bytes", i)
			}
		}
	}
}
