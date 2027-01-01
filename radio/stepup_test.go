package radio

import (
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"meshmail/core"
	"meshmail/radio/airtest"
)

// TestStepUp starts a strong link low, with the "fastest step" setting far
// above what the far station reports, and sends long messages one after
// another. Every third that goes through clean should take the link one speed step
// up, whatever the table says.
func TestStepUp(t *testing.T) {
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
	t.Setenv("FAST_AT", "40")
	w := airtest.New(t, 150)
	a := newStation(t, w, "QK1AAA", bin)
	b := newStation(t, w, "QK2BBB-1", bin)
	waitFor(t, "hearing each other", 5*time.Minute, func() bool {
		ok := false
		a.loop.Do(func() {
			for _, n := range a.node.Snapshot().Neighbors {
				ok = ok || n.Call.String() == "QK2BBB-1"
			}
		})
		return ok
	})
	time.Sleep(25 * time.Second)
	body := strings.Repeat("The quick brown fox jumps over the lazy dog. 0123456789\n", 135)
	var steps []int
	count := 10
	fmt.Sscanf(os.Getenv("STEP_COUNT"), "%d", &count)
	// A step takes three messages with nothing lost, and one piece lost to the
	// noise on trial starts the three over. So ten are not always enough.
	for i := 0; i < count || count == 10 && i < 16 && slices.Max(steps) < steps[0]+2; i++ {
		var it *core.Item
		a.loop.Do(func() { it, err = a.node.Compose(b.node.Cfg.Call, fmt.Sprint("climb ", i), body) })
		if err != nil {
			t.Fatal(err)
		}
		d := waitFor(t, "the message", 4*time.Minute, func() bool {
			ok := false
			a.loop.Do(func() { ok = it.Status == core.Delivered })
			return ok
		})
		var step int
		var mode string
		a.loop.Do(func() {
			for _, n := range a.node.Snapshot().Neighbors {
				step, mode = n.Rate, n.Mode
			}
		})
		t.Logf("message %d: 7,560 characters with receipt in %v; the next goes at speed step %d (%s)", i+1, d.Round(100*time.Millisecond), step, mode)
		steps = append(steps, step)
		time.Sleep(3 * time.Second)
	}
	if os.Getenv("STEP_LOG") != "" {
		a.loop.Do(func() {
			for _, l := range a.node.Snapshot().Log {
				t.Log(l.Text)
			}
		})
		t.Log("\n" + traceDump())
	}
	if len(steps) < 10 {
		return
	}
	if slices.Max(steps) < steps[0]+2 {
		t.Errorf("the link did not climb: steps after each message %v", steps)
	}
}
