package core

import (
	"crypto/ed25519"
	"math/rand"
	"strings"
	"testing"
	"time"
)

// TestMixedPieces: pieces of two cuts that have equally many arrive in every
// order. The message must come out whole once the sender has sent what is
// listed as missing, and never be refused as damaged.
func TestMixedPieces(t *testing.T) {
	a, b := signNode(t, "QK1AAA"), signNode(t, "QK2BBB")
	rng := rand.New(rand.NewSource(1))
	body := make([]byte, 30000)
	for i := range body {
		body[i] = byte('a' + rng.Intn(26))
	}
	it, err := a.Compose(b.Cfg.Call, "x", string(body))
	if err != nil {
		t.Fatal(err)
	}
	whole := append([]byte{0}, it.Mail.Encode()...)
	per := func(k int) int { return (len(whole) + k - 1) / k }
	mixed := 0
	for try := 0; try < 3000; try++ {
		total := 3 + rng.Intn(4)
		// Two lengths that both cut the message into so many pieces.
		small := per(total)
		large := small + 1 + rng.Intn(per(total-1)-small-1)
		send := func(size, i int) {
			p := append(append([]byte(nil), it.Mail.ID[:]...), byte(i), byte(total))
			b.onData(&Frame{Type: TData, Src: a.Cfg.Call, Prev: a.Cfg.Call, Dst: b.Cfg.Call, Next: b.Cfg.Call,
				Payload: append(p, whole[i*size:min(len(whole), (i+1)*size)]...)})
		}
		k := rxKey{a.Cfg.Call, it.Mail.ID}
		done := func() bool { return b.Store.Items[it.Mail.ID] != nil }
		for _, i := range rng.Perm(total) {
			if rng.Intn(2) == 0 && !done() {
				send(large, i)
			}
		}
		for round := 0; round < 6 && !done(); round++ {
			for _, i := range rng.Perm(total) {
				if m := b.rxs[k]; !done() && (m == nil || m.parts[i] == nil) && rng.Intn(4) > 0 {
					send(small, i)
				}
				if m := b.rxs[k]; m != nil && m.bad > 0 && round == 0 {
					mixed++
					break
				}
			}
		}
		for i := 0; i < 2*total && !done(); i++ {
			if m := b.rxs[k]; m == nil || m.parts[i%total] == nil {
				send(small, i%total)
			}
		}
		if !done() {
			t.Fatalf("try %d, %d pieces of %d and %d bytes: the message did not come out", try, total, large, small)
		}
		if b.Store.Items[it.Mail.ID].Mail.Body != string(body) {
			t.Fatal("the message is not the one sent")
		}
		delete(b.Store.Items, it.Mail.ID)
		delete(b.Store.State.Done, it.Mail.ID.String())
		delete(b.rxs, k)
	}
	if mixed == 0 {
		t.Error("pieces of two cuts never came together, so nothing was tried")
	}
	t.Logf("pieces of two cuts came together %d times", mixed)
}

// TestLateReceipt: the addressee's receipt comes after the sender has closed
// the transfer, as on the air on 31 December 2026, when the message had been
// called damaged and then completed by a piece already on its way.
func TestLateReceipt(t *testing.T) {
	a, b, other := signNode(t, "QK1AAA"), signNode(t, "QK2BBB"), signNode(t, "QK2BBB")
	it, err := a.Compose(b.Cfg.Call, "x", "text")
	if err != nil {
		t.Fatal(err)
	}
	id := it.Mail.ID
	status := func(by *Node, code byte, rest []byte) {
		a.onStatus(&Frame{Type: TStatus, Src: by.Cfg.Call, Prev: by.Cfg.Call, Dst: a.Cfg.Call, Next: a.Cfg.Call,
			Payload: append(append(append([]byte(nil), id[:]...), code), rest...)})
	}
	sign := func(by *Node) []byte {
		k := by.Store.Key()
		return append(append([]byte(nil), k.Public().(ed25519.PublicKey)...), ed25519.Sign(k, receiptText(id, b.Cfg.Call))...)
	}
	a.xfers[id] = &xfer{n: a, it: it, target: b.Cfg.Call}
	status(b, stDamaged, nil)
	last := it.Steps[len(it.Steps)-2:]
	if a.xfers[id] != nil || it.Status != Waiting || !strings.Contains(last[0].Text, "did not fit together") {
		t.Fatalf("after the damaged answer: %v, %v", it.Status, last)
	}
	bad := sign(b)
	bad[40] ^= 1
	status(b, stAccepted, bad)
	status(b, stAccepted, nil)
	if it.Status == Delivered {
		t.Fatal("a receipt with a wrong signature was taken")
	}
	status(b, stAccepted, sign(b))
	if it.Status != Delivered {
		t.Fatal("the late receipt was not taken")
	}
	n := len(it.Steps)
	status(other, stAccepted, sign(other))
	if len(it.Steps) != n {
		t.Error("a second receipt was taken")
	}
}

// TestUnreachBeforePieces: word that a station cannot be reached comes while
// the message is still asking for the way. It has no pieces yet, and the whole
// program stopped when it went to send the last of them again.
func TestUnreachBeforePieces(t *testing.T) {
	a := signNode(t, "QK1AAA")
	to := MustAddr("QK2BBB")
	it, err := a.Compose(to, "x", "text")
	if err != nil {
		t.Fatal(err)
	}
	x := &xfer{n: a, it: it, target: to}
	a.xfers[it.Mail.ID] = x
	a.onUnreach(&Frame{Type: TUnreach, Src: MustAddr("QA1RPT"), Payload: append(append([]byte{whyNoRoute}, to[:]...), None[:]...)})
	a.L.RunUntil(a.L.Now().Add(40 * time.Second))
	if x.over {
		t.Error("the message was given up")
	}
}

// TestDeliveredOnce: a cloud has delivered a message from its mailbox, and the
// station that left it there never heard that the cloud took it. When that
// station offers it again the cloud says yes, and does not deliver it again.
func TestDeliveredOnce(t *testing.T) {
	a, c := signNode(t, "QK1AAA"), signNode(t, "QR1CCC")
	to := MustAddr("QK2BBB")
	it, err := a.Compose(to, "x", "text")
	if err != nil {
		t.Fatal(err)
	}
	id, whole := it.Mail.ID, append([]byte{0}, it.Mail.Encode()...)
	offer := func() {
		c.onData(&Frame{Type: TData, Src: a.Cfg.Call, Prev: a.Cfg.Call, Dst: c.Cfg.Call, Next: c.Cfg.Call,
			Payload: append(append(append([]byte(nil), id[:]...), 0, 1), whole...)})
	}
	offer()
	held := c.Store.Items[id]
	if held == nil || held.Box != Held {
		t.Fatal("the cloud did not take it into its mailbox")
	}
	c.xfers[id] = &xfer{n: c, it: held, target: to}
	c.onStatus(&Frame{Type: TStatus, Src: to, Prev: to, Dst: c.Cfg.Call, Next: c.Cfg.Call, Payload: append(append([]byte(nil), id[:]...), stAccepted)})
	if c.Store.Items[id] != nil {
		t.Fatal("it is still there after delivery")
	}
	offer()
	if c.Store.Items[id] != nil {
		t.Error("the cloud took a message again that it has delivered")
	}
}
