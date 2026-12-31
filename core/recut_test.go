package core

import (
	"math/rand"
	"testing"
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
