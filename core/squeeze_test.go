package core

import (
	"bytes"
	"compress/flate"
	"math/rand"
	"os"
	"strings"
	"testing"
)

func mailTo(t *testing.T, a *Node, to Addr, body string) *Item {
	t.Helper()
	it, err := a.Compose(to, "Saturday net", body)
	if err != nil {
		t.Fatal(err)
	}
	return it
}

const letter = "Good morning. Thank you for the report about the repeater. I will be on the mountain on Saturday and can look at the antenna then. Please let me know if you would like to come along. 73, and talk to you on the net tonight.\n"

// TestSqueeze: what comes out is byte for byte what went in, so the author's
// signature still holds, for text of every length and for what is not text.
func TestSqueeze(t *testing.T) {
	a := signNode(t, "QK1AAA")
	rng := rand.New(rand.NewSource(1))
	junk := make([]byte, 30000)
	for i := range junk {
		junk[i] = byte(' ' + rng.Intn(95))
	}
	for _, body := range []string{"Hi", "On my way.", letter, strings.Repeat(letter, 30), strings.Repeat("x", MaxBody), string(junk), "Füße, naïve, 東京, 73"} {
		it := mailTo(t, a, MustAddr("QK2BBB"), body)
		plain := it.Mail.Encode()
		s := squeezed(plain)
		t.Logf("%d characters: %d bytes, squeezed %d", len(body), len(plain), len(s))
		if len(s) > len(plain) {
			t.Error("squeezing made it bigger")
		}
		for _, form := range [][]byte{plain, s} {
			trail, m, err := openMail(append([]byte{1, 1, 2, 3, 4, 5, 6, 7}, form...), sentBy{})
			if err != nil || len(trail) != 1 || m.ID != it.Mail.ID || m.Body != body || !bytes.Equal(m.Encode(), plain) {
				t.Errorf("%d characters did not come back whole: %v", len(body), err)
			}
		}
	}
	if n := len(squeezed(mailTo(t, a, MustAddr("QK2BBB"), strings.Repeat(letter, 9)).Mail.Encode())); n > 1000 {
		t.Errorf("2,000 characters of English still take %d bytes", n)
	}
}

// TestSqueezeHostile: nothing that a stranger can send is unpacked beyond the
// size of the longest message, and whatever is not a whole message is refused.
func TestSqueezeHostile(t *testing.T) {
	a := signNode(t, "QK1AAA")
	pack := func(text []byte) []byte {
		b := bytes.NewBuffer(append([]byte{squeezeMark, squeezeKind}, make([]byte, mailSeal)...))
		w, _ := flate.NewWriterDict(b, 9, words)
		w.Write(text)
		w.Close()
		return b.Bytes()
	}
	bomb := pack(make([]byte, 50_000_000))
	t.Logf("50 MB of nothing in %d bytes", len(bomb))
	if got, err := unsqueezed(bomb, sentBy{}); err == nil || got != nil {
		t.Errorf("a bomb gave %d bytes", len(got))
	}
	if n := testing.AllocsPerRun(3, func() { unsqueezed(bomb, sentBy{}) }); n > 200 {
		t.Errorf("%v allocations for a bomb", n)
	}
	good := squeezed(mailTo(t, a, MustAddr("QK2BBB"), letter).Mail.Encode())
	if _, err := unsqueezed(append(bytes.Clone(good), 0), sentBy{}); err == nil {
		t.Error("taken with something after its end")
	}
	for i := range good {
		if _, _, err := openMail(append([]byte{0}, good[:i]...), sentBy{}); err == nil {
			t.Fatalf("taken when cut short at %d", i)
		}
		for bit := 0; bit < 8; bit++ {
			bad := bytes.Clone(good)
			bad[i] ^= 1 << bit
			if _, m, err := openMail(append([]byte{0}, bad...), sentBy{}); err == nil && m.Body != letter {
				t.Fatalf("taken, changed, with bit %d of byte %d wrong", bit, i)
			}
		}
	}
	rng := rand.New(rand.NewSource(2))
	for i := 0; i < 20000; i++ {
		b := make([]byte, 2+rng.Intn(400))
		rng.Read(b)
		b[0] = 0
		b[1] = squeezeMark
		openMail(b, sentBy{})
	}
}

// TestSqueezeForms: a message keeps its form while it is tried at a station,
// goes plain to one that has not said it reads the other, and goes plain at
// once when a station that said so can not read it after all.
func TestSqueezeForms(t *testing.T) {
	a, b := signNode(t, "QK1AAA"), MustAddr("QK2BBB")
	it := mailTo(t, a, b, letter)
	x := &xfer{n: a, it: it, target: b}
	plain := it.Mail.Encode()
	if !bytes.Equal(x.pack(), plain) {
		t.Fatal("squeezed for a station that has said nothing")
	}
	a.noteSqueeze(b, ackSqueeze)
	if !bytes.Equal(x.pack(), plain) {
		t.Fatal("the form changed while it was under way")
	}
	it = mailTo(t, a, b, letter)
	x = &xfer{n: a, it: it, target: b}
	if p := x.pack(); p[0] != squeezeMark {
		t.Fatal("not squeezed for a station that reads it")
	}
	if !x.plainAgain() || !bytes.Equal(x.pack(), plainOf(it)) || a.Store.State.Squeeze[b.String()] {
		t.Fatal("not plain after it could not be read")
	}
	if x.plainAgain() {
		t.Fatal("it would be sent for ever")
	}
	a.noteSqueeze(b, ackSqueeze)
	if p := (&xfer{n: a, it: mailTo(t, a, b, "Hi"), target: b}).pack(); len(p) > ShortFrame {
		t.Fatal("a short one grew")
	}
}

// TestSqueezeNotOutside: relays have to see that mail came from the internet.
func TestSqueezeNotOutside(t *testing.T) {
	a, b := signNode(t, "QK1AAA"), MustAddr("QK2BBB")
	a.noteSqueeze(b, ackSqueeze)
	it := mailTo(t, a, b, "@from aprs KE7ADD-4 01\n"+letter)
	it.Box = Held
	p := append(make([]byte, 10), 0)
	if p = append(p, (&xfer{n: a, it: it, target: b}).pack()...); !outsidePiece(p) {
		t.Error("squeezed, so relays would send it over HF")
	}
}

func plainOf(it *Item) []byte { return it.Mail.Encode() }

// TestSqueezeMixed: the sender started again in the other form while the
// receiver held pieces of the first.
func TestSqueezeMixed(t *testing.T) {
	a := signNode(t, "QK1AAA")
	for _, plainFirst := range []bool{true, false} {
		for held := 1; held < 5; held++ {
			b := signNode(t, "QK2BBB")
			it := mailTo(t, a, b.Cfg.Call, strings.Repeat(letter, 20))
			one, two := append([]byte{0}, it.Mail.Encode()...), append([]byte{0}, squeezed(it.Mail.Encode())...)
			if !plainFirst {
				one, two = two, one
			}
			send := func(whole []byte, size, i, total int) {
				p := append(append([]byte(nil), it.Mail.ID[:]...), byte(i), byte(total))
				b.onData(&Frame{Type: TData, Src: a.Cfg.Call, Prev: a.Cfg.Call, Dst: b.Cfg.Call, Next: b.Cfg.Call,
					Payload: append(p, whole[i*size:min(len(whole), (i+1)*size)]...)})
			}
			const total = 5
			size := func(w []byte) int { return (len(w) + total - 1) / total }
			for i := 0; i < held; i++ {
				send(one, size(one), i, total)
			}
			for round := 0; round < 3; round++ {
				for i := 0; i < total; i++ {
					if b.Store.Items[it.Mail.ID] == nil {
						send(two, size(two), i, total)
					}
				}
			}
			if got := b.Store.Items[it.Mail.ID]; got == nil || got.Mail.Body != it.Mail.Body {
				t.Errorf("plain first %v, %d pieces held: it did not come out", plainFirst, held)
			}
		}
	}
}

// TestSqueezeWords: the word list is part of what goes on the air, so it may
// not change, and the public description must hold it whole.
func TestSqueezeWords(t *testing.T) {
	doc, err := os.ReadFile("../docs/PROTOCOL.md")
	if err != nil {
		t.Fatal(err)
	}
	_, rest, ok := strings.Cut(string(doc), "<!-- word list 1 -->\n```\n")
	list, _, ok2 := strings.Cut(rest, "```")
	if !ok || !ok2 || strings.Join(strings.Fields(list), " ")+" " != string(words) {
		t.Error("docs/PROTOCOL.md does not hold core/words.txt")
	}
	if len(words) != 5143 {
		t.Errorf("the word list is %d bytes long: it may not change", len(words))
	}
}
