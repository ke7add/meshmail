package radio

import (
	"os"
	"strconv"
	"testing"
	"time"

	"meshmail/radio/airtest"
)

// TestHear starts pairs of stations at the same moment and times how long
// they take to know each other. It measures and does not judge: finding
// each other is known to be slow at times (see HANDOFF.md). Set HEAR=n for n
// pairs; without it the test is skipped.
func TestHear(t *testing.T) {
	if !HasBuiltin() {
		t.Skip("no modem73 for this computer in this build; run modem/build.sh")
	}
	if os.Getenv("HEAR") == "" {
		t.Skip("set HEAR=n to time n pairs of stations")
	}
	bin, _ := Unpack(t.TempDir())
	pairs, _ := strconv.Atoi(os.Getenv("HEAR"))
	for i := 0; i < max(1, pairs); i++ {
		t.Run("pair", func(t *testing.T) {
			w := airtest.New(t, 150)
			a := newStation(t, w, "QK1AAA", bin)
			b := newStation(t, w, "QK2BBB-1", bin)
			d := waitFor(t, "both stations knowing each other", 6*time.Minute, func() bool {
				both := 0
				for _, s := range []*station{a, b} {
					s.loop.Do(func() { both += len(s.node.Snapshot().Neighbors) })
				}
				return both == 2
			})
			t.Logf("both know each other after %v", d.Round(100*time.Millisecond))
		})
	}
}
