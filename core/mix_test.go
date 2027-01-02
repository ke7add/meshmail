package core

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"math/rand"
	"os"
	"strings"
	"testing"
)

// TestMix: what comes out is what went in, for every kind of mail and every
// way of leaving out what the far end knows, and it is smaller than before.
func TestMix(t *testing.T) {
	a, key := signNode(t, "QK1AAA"), []byte(nil)
	rng := rand.New(rand.NewSource(1))
	junk := make([]byte, 9000)
	for i := range junk {
		junk[i] = byte(' ' + rng.Intn(95))
	}
	long := letter
	for i := 0; i < 20; i++ {
		long += letter[i*9:] + letter[:i*7] + string(junk[i*20:i*20+20])
	}
	for _, body := range []string{"", "Hi", "On my way.", letter, long, strings.Repeat("x", 50000), string(junk), "Füße, naïve, 東京, 73"} {
		m := mailTo(t, a, MustAddr("QK2BBB"), "x"+body).Mail
		m.Body = body
		m.Sign(a.Store.Key())
		key = m.Key
		for _, kind := range []byte{KindMail, KindReceipt} {
			m.Kind = kind
			m.Ref = MailID{}
			if kind != KindMail {
				m.Ref = MailID{1, 2, 3}
			}
			m.Sign(a.Store.Key())
			plain := m.Encode()
			for _, by := range []sentBy{{m.ID, m.From, m.To, key}, {m.ID, m.From, MustAddr("QK3CCC"), key}, {m.ID, MustAddr("QK3CCC"), m.To, nil}} {
				for _, noKey := range []bool{false, true} {
					s := mixedMail(m, by, noKey)
					if s == nil {
						if len(body) < 50000 {
							t.Error("not squeezed")
						}
						continue
					}
					if kind == KindMail && by.to == m.To && by.from == m.From {
						t.Logf("%d characters: %d bytes, first method %d, second %d, without the key %v", len(body), len(plain), len(squeezed(plain)), len(s), noKey)
						if len(s) >= len(squeezed(plain)) && body != string(junk) {
							t.Error("no smaller than by the first method")
						}
					}
					_, got, err := openMail(append([]byte{0}, s...), by)
					if err != nil || !bytes.Equal(got.Encode(), plain) {
						t.Fatalf("%d characters did not come back whole: %v", len(body), err)
					}
				}
			}
		}
	}
}

// TestMixHostile: whatever a stranger sends is refused or is the author's own
// message, and is not worked on for longer than its size allows.
func TestMixHostile(t *testing.T) {
	a := signNode(t, "QK1AAA")
	m := mailTo(t, a, MustAddr("QK2BBB"), letter[:60]).Mail
	by := sentBy{m.ID, m.From, m.To, m.Key}
	good := mixedMail(m, by, true)
	for i := range good {
		if _, got, err := openMail(append([]byte{0}, good[:i]...), by); err == nil && got.Body != m.Body {
			t.Fatalf("taken when cut short at %d", i)
		}
		bad := bytes.Clone(good)
		bad[i] ^= 1 << (i % 8)
		if _, got, err := openMail(append([]byte{0}, bad...), by); err == nil && got.Body != m.Body {
			t.Fatalf("taken, changed, with byte %d wrong", i)
		}
	}
	by.key = make([]byte, 32)
	if _, _, err := openMail(append([]byte{0}, good...), by); err == nil {
		t.Error("taken with another key on file")
	}
	by.key = nil
	if _, _, err := openMail(append([]byte{0}, good...), by); err != errNoKey {
		t.Errorf("with no key on file: %v", err)
	}
	if _, err := unmixedText(make([]byte, 100), 65790); err == nil {
		t.Error("100 bytes were unpacked to 65,790")
	}
	if _, err := unmixedText(append(mixedText([]byte(letter)), 1, 2, 3, 4, 5), len(letter)); err == nil {
		t.Error("taken with something after its end")
	}
	by.key = m.Key
	rng := rand.New(rand.NewSource(2))
	for i := 0; i < 300; i++ {
		b := make([]byte, 3+rng.Intn(300))
		rng.Read(b)
		b[0], b[1], b[2] = 0, squeezeMark, mixedKind
		openMail(b, by)
	}
}

// TestMixForms: which form goes to which station, and what follows when it
// could not be read there.
func TestMixForms(t *testing.T) {
	a, b := signNode(t, "QK1AAA"), MustAddr("QK2BBB")
	form := func() (*xfer, []byte) {
		x := &xfer{n: a, it: mailTo(t, a, b, letter), target: b}
		return x, x.pack()
	}
	a.noteSqueeze(b, ackSqueeze)
	if _, p := form(); p[1] != squeezeKind {
		t.Fatal("a station of 0.3.29 got the second method")
	}
	a.noteSqueeze(b, ackSqueeze|ackMixed)
	if _, p := form(); p[1] != mixedKind || p[2]&mixNoKey != 0 {
		t.Fatal("no key for a station that may not have it")
	}
	a.nb[b] = &Neighbor{Addr: b, introduced: true}
	x, p := form()
	if p[1] != mixedKind || p[2] != mixNoKey|mixFrom|mixTo {
		t.Fatalf("flags %d", p[2])
	}
	if !x.plainAgain() {
		t.Fatal("given up")
	}
	if p := x.pack(); p[1] != mixedKind || p[2] != mixFrom|mixTo {
		t.Fatal("not sent again with the key")
	}
	if _, p := form(); p[2]&mixNoKey != 0 {
		t.Fatal("the next one went without the key again")
	}
	if !x.plainAgain() || !bytes.Equal(x.pack(), plainOf(x.it)) || a.Store.State.Mixed[b.String()] || a.Store.State.Squeeze[b.String()] {
		t.Fatal("not plain in the end")
	}
	if x.plainAgain() {
		t.Fatal("it would be sent for ever")
	}
}

// TestMixOnAir: between two stations, piece by piece, with the key left out.
// One that has another key of the author on file asks for the message again.
func TestMixOnAir(t *testing.T) {
	a := signNode(t, "QK1AAA")
	for _, onFile := range []string{"right", "none", "another"} {
		b := signNode(t, "QK2BBB")
		m := mailTo(t, a, b.Cfg.Call, letter).Mail
		switch onFile {
		case "right":
			b.Store.State.Contacts["QK1AAA"] = m.Key
		case "another":
			k, _, _ := ed25519.GenerateKey(nil)
			b.Store.State.Contacts["QK1AAA"] = k
		}
		for _, noKey := range []bool{true, false} {
			s := append([]byte{0}, mixedMail(m, sentBy{id: m.ID, from: m.From, to: m.To}, noKey)...)
			p := append(append([]byte(nil), m.ID[:]...), 0, 1)
			b.onData(&Frame{Type: TData, Src: m.From, Prev: m.From, Dst: m.To, Next: m.To, Payload: append(p, s...)})
			got := b.Store.Items[m.ID]
			if want := onFile == "right" || !noKey; (got != nil) != want {
				t.Fatalf("key on file: %s, left out %v: arrived %v", onFile, noKey, got != nil)
			}
			if got != nil && (got.Mail.Body != letter || (got.KeyState == "changed") != (onFile == "another")) {
				t.Errorf("key on file: %s: %s", onFile, got.KeyState)
			}
		}
	}
}

// TestOpenOnce: a message is unpacked once, though it is looked at twice, and
// again when the key on file or a piece of it has changed.
func TestOpenOnce(t *testing.T) {
	a, b := signNode(t, "QK1AAA"), signNode(t, "QK2BBB")
	m := mailTo(t, a, b.Cfg.Call, letter).Mail
	blob := append([]byte{0}, mixedMail(m, sentBy{id: m.ID, from: m.From, to: m.To}, true)...)
	if _, _, err := b.open(m.From, m.ID, blob); err != errNoKey {
		t.Fatal(err)
	}
	b.Store.State.Contacts["QK1AAA"] = m.Key
	_, one, err := b.open(m.From, m.ID, blob)
	_, two, _ := b.open(m.From, m.ID, bytes.Clone(blob))
	if err != nil || one != two {
		t.Fatalf("%v, unpacked twice: %v", err, one != two)
	}
	bad := bytes.Clone(blob)
	bad[len(bad)-3] ^= 1
	if _, _, err := b.open(m.From, m.ID, bad); err == nil {
		t.Fatal("damaged, and taken for the one before")
	}
}

// TestMixFixed: the method and the words are part of what goes on the air, so
// they may not change, and the public description must name these words.
func TestMixFixed(t *testing.T) {
	sum := sha256.Sum256([]byte(words2))
	doc, err := os.ReadFile("../docs/PROTOCOL.md")
	if err != nil {
		t.Fatal(err)
	}
	if h := hex.EncodeToString(sum[:]); h != "e0c0366d41db4f33645b1603be6b3108eb4fcfa9414fd582422cd38f9c98192a" || !strings.Contains(string(doc), h) {
		t.Errorf("words2.txt is %s: it may not change, and docs/PROTOCOL.md must say so", h)
	}
	out := sha256.New()
	rng := rand.New(rand.NewSource(3))
	for _, s := range []string{"", "a", letter, strings.Repeat(letter, 20), strings.ToUpper(letter), "Füße, naïve, 東京"} {
		out.Write(mixedText([]byte(s)))
	}
	junk := make([]byte, 20000) // far more contexts than places
	for i := range junk {
		junk[i] = byte(rng.Intn(256))
	}
	out.Write(mixedText(junk))
	if h := hex.EncodeToString(out.Sum(nil)); h != "b26f43d8bc4d0643d05684de779d89924a95616df1a36ff55fd40c7266d6970a" {
		t.Errorf("the method has changed: %s", h)
	}
}
