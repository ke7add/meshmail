package radio

import (
	"os"
	"strings"
	"testing"
	"time"

	"meshmail/core"
	"meshmail/radio/airtest"
)

// TestSharing has three stations on one channel. While one sends a very
// long message, another sends a short one: the short one must get through
// long before the long one has finished. Then two send very long messages
// at once, and both must arrive, taking turns.
func TestSharing(t *testing.T) {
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
	// As at stations whose squelch is closed on an empty channel and that hold
	// off on any sound: they know within a quarter of a second that another
	// has keyed up. Without that it takes a second, and two stations sending
	// long messages at once then meet so often that each takes seven to nine
	// minutes over what takes one minute alone (SHARE_DEAF=1 to see).
	if os.Getenv("SHARE_DEAF") == "" {
		os.Setenv("TEST_SENSE", "1")
		defer os.Unsetenv("TEST_SENSE")
	}
	w := airtest.NewParty(t, 150)
	a := newStation(t, w, "QK1AAA", bin)
	b := newStation(t, w, "QK2BBB-1", bin)
	c := newStation(t, w, "QK3CCC", bin)
	knows := func(s *station, k int) bool {
		n := 0
		s.loop.Do(func() { n = len(s.node.Snapshot().Neighbors) })
		return n >= k
	}
	defer func() {
		if t.Failed() {
			t.Log(traceDump())
		}
	}()
	waitFor(t, "hearing each other", 6*time.Minute, func() bool { return knows(a, 2) && knows(b, 2) && knows(c, 2) })
	time.Sleep(30 * time.Second)
	long := strings.Repeat("The quick brown fox jumps over the lazy dog. 0123456789\n", 1000) // 56,000 characters
	post := func(s *station, to *station, name, body string) *core.Item {
		var it *core.Item
		s.loop.Do(func() { it, err = s.node.Compose(to.node.Cfg.Call, name, body) })
		if err != nil {
			t.Fatal(err)
		}
		return it
	}
	done := func(s *station, it *core.Item) bool {
		ok := false
		s.loop.Do(func() { ok = it.Status == core.Delivered })
		return ok
	}
	// Warm the links up, so the long ones go fast.
	w1, w2 := post(a, b, "warm", long[:7500]), post(c, b, "warm", long[:7500])
	waitFor(t, "the first messages", 4*time.Minute, func() bool { return done(a, w1) && done(c, w2) })
	time.Sleep(15 * time.Second)

	start := time.Now()
	big := post(a, b, "a very long one", long)
	time.Sleep(8 * time.Second)
	small := post(c, b, "a short one", "Are you there?")
	var smallAt, bigAt time.Duration
	waitFor(t, "both messages", 8*time.Minute, func() bool {
		if smallAt == 0 && done(c, small) {
			smallAt = time.Since(start)
		}
		if bigAt == 0 && done(a, big) {
			bigAt = time.Since(start)
		}
		return smallAt > 0 && bigAt > 0
	})
	t.Logf("56,000 characters took %v; a short message from a third station, sent 8 s after it began, was through at %v",
		bigAt.Round(100*time.Millisecond), smallAt.Round(100*time.Millisecond))
	if smallAt > bigAt-10*time.Second {
		t.Errorf("the short message waited for the long one")
	}
	time.Sleep(20 * time.Second)

	start = time.Now()
	one, two := post(a, b, "long from A", long), post(c, b, "long from C", long)
	var oneAt, twoAt time.Duration
	waitFor(t, "two long messages", 10*time.Minute, func() bool {
		if oneAt == 0 && done(a, one) {
			oneAt = time.Since(start)
		}
		if twoAt == 0 && done(c, two) {
			twoAt = time.Since(start)
		}
		return oneAt > 0 && twoAt > 0
	})
	t.Logf("two stations sending 56,000 characters each at once: one through at %v, the other at %v; one alone took %v\n%s",
		oneAt.Round(100*time.Millisecond), twoAt.Round(100*time.Millisecond), bigAt.Round(100*time.Millisecond), traceDump())
	if d := oneAt - twoAt; d > bigAt/2+20*time.Second || -d > bigAt/2+20*time.Second {
		t.Errorf("one station had the channel to itself: %v and %v", oneAt.Round(time.Second), twoAt.Round(time.Second))
	}
}
