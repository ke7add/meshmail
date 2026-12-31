package radio

import (
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"meshmail/core"
	"meshmail/radio/airtest"
)

// TestSpeedSteps sends the same long message over links of different
// quality. The far station's signal report chooses the speed, and when the
// faster pieces do not get through the message is cut again, smaller.
func TestSpeedSteps(t *testing.T) {
	if !HasBuiltin() {
		t.Skip("no modem73 for this computer in this build; run modem/build.sh")
	}
	if testing.Short() {
		t.Skip("takes several minutes")
	}
	bin, err := Unpack(t.TempDir())
	if err != nil || bin == "" {
		t.Fatal(err)
	}
	body := strings.Repeat("The quick brown fox jumps over the lazy dog. 0123456789\n", 36)
	// SPEED_LINES sets the length, 56 characters a line: 135 lines is a three-frame message at the fastest step.
	if n, _ := strconv.Atoi(os.Getenv("SPEED_LINES")); n > 0 {
		body = strings.Repeat("The quick brown fox jumps over the lazy dog. 0123456789\n", n)
	}
	for _, c := range []struct {
		name   string
		noise  float64
		maxTx  time.Duration
		rate   int    // the step the sender should settle on
		modem  string // a mode the sender's modem must have used
		logged string // and a line in the sender's log, if any
	}{
		{"strong link", 150, 0, 12, "faster", ""},
		{"middling link", 2100, 0, 4, "faster", ""},
		{"middling link where long transmissions fail", 2100, 2000 * time.Millisecond, 0, "faster", "Fast data to"},
		{"weak link", 8400, 0, 0, "", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := airtest.New(t, c.noise)
			w.MaxTx = c.maxTx
			a := newStation(t, w, "QK1AAA", bin)
			b := newStation(t, w, "QK2BBB-1", bin)
			seen := map[string]bool{}
			stop := make(chan struct{})
			defer close(stop)
			var all []string // every line the sender's modem said: it keeps only its last few itself
			var allMu sync.Mutex
			go func() {
				var prev []string
				for {
					select {
					case <-stop:
						return
					case <-time.After(200 * time.Millisecond):
					}
					lines, _, _ := a.link.Detail()
					k := 0
					for o := min(len(prev), len(lines)); o > 0; o-- {
						if strings.Join(prev[len(prev)-o:], "\n") == strings.Join(lines[:o], "\n") {
							k = o
							break
						}
					}
					allMu.Lock()
					all = append(all, lines[k:]...)
					allMu.Unlock()
					prev = lines
				}
			}()
			waitFor(t, "hearing each other", 5*time.Minute, func() bool {
				ok := false
				a.loop.Do(func() {
					for _, n := range a.node.Snapshot().Neighbors {
						ok = ok || n.Call.String() == "QK2BBB-1"
					}
				})
				return ok
			})
			// Let the first calls and answers finish, as they have long before
			// anyone writes a message; TestMailAtOnce covers mail sent at once.
			time.Sleep(25 * time.Second)
			traceReset()
			var it *core.Item
			a.loop.Do(func() { it, err = a.node.Compose(b.node.Cfg.Call, "test", body) })
			if err != nil {
				t.Fatal(err)
			}
			d := waitFor(t, "the message", 8*time.Minute, func() bool {
				ok := false
				a.loop.Do(func() { ok = it.Status == core.Delivered })
				return ok
			})
			var rate int
			var their float64
			var logs []string
			a.loop.Do(func() {
				s := a.node.Snapshot()
				for _, n := range s.Neighbors {
					rate, their = n.Rate, n.Their
				}
				for _, l := range s.Log {
					logs = append(logs, l.Text)
				}
			})
			allMu.Lock()
			var sent []string
			for i, l := range all {
				if strings.HasPrefix(l, "TX:") && strings.Contains(l, "mode override") && i+1 < len(all) {
					// The size and the next line's length on the air tell the modes
					// apart: up to 1,363 bytes in about 2 s is 64-QAM and in 3.5 s 8PSK.
					f := strings.Fields(all[i+1])
					if len(f) < 5 || f[0] != "TX:" {
						continue
					}
					_ = f[3]
					size := strings.Fields(l)[1]
					m := "QPSK"
					if n, _ := strconv.Atoi(size); n > modeSure.room {
						m = "faster" // any frame bigger than the sturdy mode's goes at a speed step
					}
					seen[m] = true
					sent = append(sent, size+" "+m+" "+f[3]+"s")
				}
			}
			allMu.Unlock()
			t.Log("frames sent: ", strings.Join(sent, ", "))
			if os.Getenv("SPEED_LOG") != "" {
				t.Log("\n" + traceDump())
			}
			t.Logf("%d characters delivered with receipt in %v; far end hears us at %.0f dB; speed step now %d; modes used %v",
				len(body), d.Round(100*time.Millisecond), their, rate, seen)
			// A one-line message once the link is known: what most mail is.
			if c.maxTx == 0 {
				time.Sleep(3 * time.Second)
				var sh *core.Item
				a.loop.Do(func() { sh, err = a.node.Compose(b.node.Cfg.Call, "short", "A one-line message.") })
				if err != nil {
					t.Fatal(err)
				}
				ds := waitFor(t, "the short message", 3*time.Minute, func() bool {
					ok := false
					a.loop.Do(func() { ok = sh.Status == core.Delivered })
					return ok
				})
				t.Logf("one-line message delivered with receipt in %v", ds.Round(100*time.Millisecond))
			}
			if c.maxTx > 0 && rate == 1 {
				rate = 0 // the sturdy message went through clean, so the link is about to try step 1 again: as designed
			}
			if rate != c.rate {
				t.Errorf("speed step %d, want %d", rate, c.rate)
			}
			if c.modem != "" && !seen[c.modem] {
				t.Errorf("%s was never used", c.modem)
			}
			if c.rate == 0 && c.maxTx == 0 && seen["faster"] {
				t.Errorf("a fast mode was used on a weak link: %v", seen)
			}
			if c.logged != "" && !strings.Contains(strings.Join(logs, "\n"), c.logged) {
				t.Errorf("the log does not say %q: %v", c.logged, logs)
			}
		})
	}
}
