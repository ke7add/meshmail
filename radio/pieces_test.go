package radio

import (
	"os"
	"strings"
	"testing"
	"time"

	"meshmail/core"
	"meshmail/radio/airtest"
)

// TestManyPieces sends a long message over a link held to the sturdy pieces
// a weak signal gets, about 85 of them, and cuts the wire for a moment on the
// way. Versions 0.3.20 and 0.3.21 allowed messages this long but could
// number only 64 pieces: the receiver ignored them, and a sender told which
// were missing stopped with an error.
func TestManyPieces(t *testing.T) {
	if !HasBuiltin() {
		t.Skip("no modem73 for this computer in this build; run modem/build.sh")
	}
	if testing.Short() {
		t.Skip("takes minutes")
	}
	bin, err := Unpack(t.TempDir())
	if err != nil || bin == "" {
		t.Fatal(err)
	}
	os.Setenv("TEST_STURDY", "1")
	defer os.Unsetenv("TEST_STURDY")
	w := airtest.New(t, 150)
	a := newStation(t, w, "QK1AAA", bin)
	b := newStation(t, w, "QK2BBB-1", bin)
	waitFor(t, "hearing each other", 5*time.Minute, func() bool {
		n := 0
		a.loop.Do(func() { n = len(a.node.Snapshot().Neighbors) })
		return n > 0
	})
	time.Sleep(25 * time.Second)
	body := strings.Repeat("The quick brown fox jumps over the lazy dog. 0123456789\n", 715) // 40,000 characters
	var it *core.Item
	a.loop.Do(func() { it, err = a.node.Compose(b.node.Cfg.Call, "many pieces", body) })
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		time.Sleep(40 * time.Second)
		w.SetCut(true)
		time.Sleep(4 * time.Second)
		w.SetCut(false)
	}()
	d := waitFor(t, "the message", 20*time.Minute, func() bool {
		ok := false
		a.loop.Do(func() { ok = it.Status == core.Delivered })
		return ok
	})
	var got string
	b.loop.Do(func() {
		for _, m := range b.node.Store.List(core.Inbox) {
			got = m.Mail.Body
		}
	})
	if got != body {
		t.Fatalf("arrived changed: %d characters of %d", len(got), len(body))
	}
	t.Logf("40,000 characters in sturdy pieces, with a 4 second break on the way: %v", d.Round(time.Second))
}
