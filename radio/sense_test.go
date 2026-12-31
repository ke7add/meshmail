package radio

import (
	"testing"
	"time"

	"meshmail/core"
	"meshmail/radio/airtest"
)

// TestHowSoonBusy measures how long after one station starts to send the
// other can tell that the channel is in use.
func TestHowSoonBusy(t *testing.T) {
	if !HasBuiltin() {
		t.Skip("no modem73 for this computer in this build; run modem/build.sh")
	}
	if testing.Short() {
		t.Skip("takes a minute")
	}
	bin, err := Unpack(t.TempDir())
	if err != nil || bin == "" {
		t.Fatal(err)
	}
	w := airtest.NewParty(t, 150)
	a := newStation(t, w, "QK1AAA", bin)
	b := newStation(t, w, "QK2BBB-1", bin)
	waitFor(t, "hearing each other", 5*time.Minute, func() bool {
		n := 0
		a.loop.Do(func() { n = len(a.node.Snapshot().Neighbors) })
		return n > 0
	})
	time.Sleep(20 * time.Second)
	for i := 0; i < 4; i++ {
		for b.link.Busy() || a.link.Busy() {
			time.Sleep(50 * time.Millisecond)
		}
		time.Sleep(3 * time.Second)
		if b.link.Busy() || a.link.Busy() {
			i--
			continue
		}
		start := time.Now()
		a.loop.Do(func() { a.node.Compose(b.node.Cfg.Call, "x", "A short message to time.") })
		var keyed, busy time.Duration
		for time.Since(start) < 6*time.Second && busy == 0 {
			if _, _, on := a.link.Detail(); on && keyed == 0 {
				keyed = time.Since(start)
			}
			if b.link.Busy() {
				busy = time.Since(start)
			}
			time.Sleep(5 * time.Millisecond)
		}
		t.Logf("sender keyed %v after the message was written; the other station knew %v after that", keyed.Round(10*time.Millisecond), (busy - keyed).Round(10*time.Millisecond))
		time.Sleep(12 * time.Second)
	}
	_ = core.Delivered
}
