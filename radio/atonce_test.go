package radio

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"meshmail/core"
	"meshmail/radio/airtest"
)

// TestMailAtOnce switches two stations on together and sends a short message
// the moment the sender knows the other. Calls and answers are still going
// on then, so this is the hardest time for mail. Set ATONCE=n for n pairs.
func TestMailAtOnce(t *testing.T) {
	if !HasBuiltin() {
		t.Skip("no modem73 for this computer in this build; run modem/build.sh")
	}
	pairs, _ := strconv.Atoi(os.Getenv("ATONCE"))
	if pairs == 0 {
		if testing.Short() {
			t.Skip("takes a minute")
		}
		pairs = 1
	}
	bin, _ := Unpack(t.TempDir())
	for i := 0; i < pairs; i++ {
		t.Run("pair", func(t *testing.T) {
			w := airtest.New(t, 150)
			a := newStation(t, w, "QK1AAA", bin)
			b := newStation(t, w, "QK2BBB-1", bin)
			traceReset()
			dump := traceDump
			met := waitFor(t, "the sender knowing the other station", 6*time.Minute, func() bool {
				ok := false
				a.loop.Do(func() { ok = len(a.node.Snapshot().Neighbors) > 0 })
				return ok
			})
			var it *core.Item
			var err error
			a.loop.Do(func() { it, err = a.node.Compose(b.node.Cfg.Call, "hello", "A short message sent at once.") })
			if err != nil {
				t.Fatal(err)
			}
			d := waitFor(t, "the message", 6*time.Minute, func() bool {
				ok := false
				a.loop.Do(func() { ok = it.Status == core.Delivered })
				return ok
			})
			t.Logf("met after %v; short message then delivered with receipt in %v", met.Round(100*time.Millisecond), d.Round(100*time.Millisecond))
			if d > 30*time.Second || os.Getenv("ATONCE_LOG") != "" {
				t.Log("\n" + dump())
			}
			if d > 45*time.Second {
				t.Errorf("the message took %v", d)
			}
		})
	}
}

// watch notes what each of two stations' modems sends and hears, with times,
// until the test ends. The returned function gives the record so far.
func watch(a, b *station) func() string {
	start := time.Now()
	var mu sync.Mutex
	var all []string
	go func() {
		prev := [2][]string{}
		for {
			time.Sleep(200 * time.Millisecond)
			for i, s := range []*station{a, b} {
				lines, _, _ := s.link.Detail()
				if _, ok := s.link.Status(); !ok && time.Since(start) > time.Minute {
					return
				}
				k := 0
				for o := min(len(prev[i]), len(lines)); o > 0; o-- {
					if strings.Join(prev[i][len(prev[i])-o:], "\n") == strings.Join(lines[:o], "\n") {
						k = o
						break
					}
				}
				for _, l := range lines[k:] {
					if strings.HasPrefix(l, "TX: ") && strings.Contains(l, "bytes") || strings.HasPrefix(l, "RX:") {
						mu.Lock()
						all = append(all, fmt.Sprintf("%5.1fs %s %s", time.Since(start).Seconds(), "AB"[i:i+1], strings.TrimSuffix(l, " (mode override)")))
						mu.Unlock()
					}
				}
				prev[i] = lines
			}
		}
	}()
	return func() string {
		mu.Lock()
		defer mu.Unlock()
		return strings.Join(all, "\n")
	}
}
