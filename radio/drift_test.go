package radio

import (
	"crypto/rand"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"meshmail/core"
	"meshmail/radio/airtest"
)

// TestDrift sends each mode over a link whose two sound cards disagree about
// the time, as two USB adapters do, at a middling signal.
func TestDrift(t *testing.T) {
	if !HasBuiltin() || os.Getenv("DRIFT") == "" {
		t.Skip("set DRIFT=ppm,noise")
	}
	parts := strings.Split(os.Getenv("DRIFT"), ",")
	ppm, _ := strconv.ParseFloat(parts[0], 64)
	noise, _ := strconv.ParseFloat(parts[1], 64)
	bin, _ := Unpack(t.TempDir())
	w := airtest.New(t, noise)
	w.Drift = ppm
	a := newStation(t, w, "QK1AAA", bin)
	b := newStation(t, w, "QK2BBB-1", bin)
	for _, s := range []*station{a, b} {
		s := s
		waitFor(t, "modem start", 30*time.Second, func() bool { _, ok := s.link.Status(); return ok })
	}
	a.loop.Do(func() { a.node.Stop() })
	b.loop.Do(func() { b.node.Stop() })
	heard := make(chan core.Rx, 8)
	b.loop.Do(func() { b.link.SetReceiver(func(rx core.Rx) { heard <- rx }) })
	for _, c := range []struct {
		n    int
		fast bool
	}{{100, false}, {300, true}, {510, false}, {1024, false}, {1024, true}} {
		m := pick(c.n, c.fast)
		ok, snr := 0, 0.0
		for i := 0; i < 4; i++ {
			data := make([]byte, c.n)
			rand.Read(data)
			done := make(chan bool, 1)
			a.loop.Do(func() { a.link.Send(data, c.fast, func() { done <- true }) })
			<-done
			select {
			case rx := <-heard:
				ok++
				snr = rx.SNR
			case <-time.After(4 * time.Second):
			}
		}
		t.Logf("%-16s %2d symbols %4d bytes: %d of 4 heard, SNR %.0f", m.name, m.symbols, c.n, ok, snr)
	}
	lines, _, _ := b.link.Detail()
	for _, l := range lines {
		if strings.Contains(l, "SFO") || strings.Contains(l, "Symbol") && strings.Contains(l, "SNR") {
			t.Log(l)
		}
	}
}
