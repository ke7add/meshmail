package radio

import (
	"strings"
	"testing"
	"time"

	"meshmail/core"
	"meshmail/radio/airtest"
)

// TestLostPiece cuts the wire during the second of three full-size pieces
// sent in a run, and checks that the message still arrives soon: the
// receiver's list of what is missing comes in place of the acknowledgement of
// the last piece, and only the lost piece is sent again.
func TestLostPiece(t *testing.T) {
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
	body := strings.Repeat("The quick brown fox jumps over the lazy dog. 0123456789\n", 330) // three pieces at the top step
	send := func(name string, lose bool) time.Duration {
		var it *core.Item
		a.loop.Do(func() { it, err = a.node.Compose(b.node.Cfg.Call, name, body) })
		if err != nil {
			t.Fatal(err)
		}
		if lose {
			lines, _, _ := a.link.Detail()
			was := strings.Count(strings.Join(lines, "\n"), "TX: 6808 bytes")
			go func() {
				// The second "TX: 6808 bytes" in the modem's lines is the second piece going out.
				for end := time.Now().Add(time.Minute); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
					lines, _, _ := a.link.Detail()
					if strings.Count(strings.Join(lines, "\n"), "TX: 6808 bytes") >= was+2 {
						time.Sleep(1500 * time.Millisecond)
						w.SetCut(true)
						time.Sleep(1500 * time.Millisecond)
						w.SetCut(false)
						return
					}
				}
			}()
		}
		return waitFor(t, "the message", 4*time.Minute, func() bool {
			ok := false
			a.loop.Do(func() { ok = it.Status == core.Delivered })
			return ok
		})
	}
	clean := send("nothing lost", false)
	time.Sleep(20 * time.Second) // let the modem's last lines scroll away
	for i := 0; i < 45; i++ {
		a.loop.Do(func() {}) // idle
	}
	lost := send("second piece lost", true)
	var step int
	var logs []string
	a.loop.Do(func() {
		for _, n := range a.node.Snapshot().Neighbors {
			step = n.Rate
		}
		for _, l := range a.node.Snapshot().Log {
			logs = append(logs, l.Text)
		}
	})
	t.Logf("18,480 characters with receipt: %v with nothing lost, %v with the second piece lost; speed step afterwards %d\n%s\n%s",
		clean.Round(100*time.Millisecond), lost.Round(100*time.Millisecond), step, strings.Join(logs, "\n"), traceDump())
	if lost > clean+20*time.Second {
		t.Errorf("one lost piece cost %v", (lost - clean).Round(time.Second))
	}
}
