package radio

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"meshmail/core"
	"meshmail/radio/airtest"
)

// TestAfterRestart stops a station, starts it again with the same mailbox, and
// sends a long message straight away, as happens after an update. It must not
// crawl at the sturdy speed because the station has forgotten its neighbour.
func TestAfterRestart(t *testing.T) {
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
	storeDir["QK1AAA"] = t.TempDir()
	defer delete(storeDir, "QK1AAA")
	a := newStation(t, w, "QK1AAA", bin)
	b := newStation(t, w, "QK2BBB-1", bin)
	hears := func(s *station) bool {
		ok := false
		s.loop.Do(func() {
			for _, n := range s.node.Snapshot().Neighbors {
				ok = ok || n.Call.String() == "QK2BBB-1"
			}
		})
		return ok
	}
	waitFor(t, "hearing each other", 5*time.Minute, func() bool { return hears(a) })
	time.Sleep(25 * time.Second)
	body := strings.Repeat("The quick brown fox jumps over the lazy dog. 0123456789\n", 134) // 7,500 characters
	send := func(s *station, name string) time.Duration {
		var it *core.Item
		s.loop.Do(func() { it, err = s.node.Compose(b.node.Cfg.Call, name, body) })
		if err != nil {
			t.Fatal(err)
		}
		return waitFor(t, "the message", 4*time.Minute, func() bool {
			ok := false
			s.loop.Do(func() { ok = it.Status == core.Delivered })
			return ok
		})
	}
	before := send(a, "before the restart")
	time.Sleep(10 * time.Second)
	a.stop()
	time.Sleep(3 * time.Second)
	if b, err := os.ReadFile(filepath.Join(storeDir["QK1AAA"], "neighbors.json")); err != nil || testing.Verbose() {
		t.Logf("kept: %v %s", err, b)
	}
	a2 := newStation(t, w, "QK1AAA", bin)
	up := waitFor(t, "the modem to come up again", time.Minute, func() bool { _, ok := a2.link.Status(); return ok })
	time.Sleep(4 * time.Second) // the time it takes to get to the page and press Send
	knew := hears(a2)
	after := send(a2, "after the restart")
	var logs []string
	a2.loop.Do(func() {
		for _, l := range a2.node.Snapshot().Log {
			logs = append(logs, l.Text)
		}
	})
	t.Logf("7,500 characters with receipt: %v before the restart, %v straight after it (modem up in %v, neighbour known at once: %v)\n%s\n%s",
		before.Round(100*time.Millisecond), after.Round(100*time.Millisecond), up.Round(100*time.Millisecond), knew, strings.Join(logs, "\n"), traceDump())
	if after > before+8*time.Second {
		t.Errorf("the first message after a restart took %v longer", (after - before).Round(time.Second))
	}
}
