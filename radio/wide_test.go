package radio

import (
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"meshmail/core"
	"meshmail/radio/airtest"
)

// TestWideSteps sends long messages between two stations that both have the
// wide layout, over two real modems on a wire, and checks which wide step
// each full-size frame used. The first message goes at the sturdiest wide
// step, because nothing has yet said how wide frames arrive. Its answer
// carries the far end's measurement, and later messages use the step that
// measurement allows. WIDE_NEEDS (three numbers) sets what each step asks.
func TestWideSteps(t *testing.T) {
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
	keep := wideNeeds
	defer func() { wideNeeds = keep }()
	for _, c := range []struct {
		name  string
		needs []float64
		want  int // the step later messages should use
		noise float64
	}{
		{"strong enough for the fastest wide step", []float64{0, 5, 10}, 3, 150},
		{"only the middle wide step", []float64{0, 5, 99}, 2, 150},
		{"only the sturdiest wide step", []float64{0, 99, 99}, 1, 150},
		// A signal on which the fastest wide step fails, and a table that
		// wrongly allows it: the link must find its own way down. The noise
		// goes up to that once the first message has brought a good report:
		// with it from the start the report was 15.8 dB and wide frames are
		// tried from 16, so it was luck whether any were.
		{"a step that fails is left", []float64{0, 0, 0}, -1, 2500},
	} {
		t.Run(c.name, func(t *testing.T) {
			wideNeeds = c.needs
			t.Setenv("TEST_WIDE6", "all")
			if c.want < 0 {
				t.Setenv("FAST_AT", "15")
			}
			w := airtest.New(t, c.noise)
			// TEST_DRIFT sets the wire's clock difference in parts per million. Beware: the
			// wire resamples by straight-line interpolation, which itself damages audio above
			// about 4 kHz, so wide frames fail with it whatever the modem does. It misled once.
			fmt.Sscanf(os.Getenv("TEST_DRIFT"), "%f", &w.Drift)
			a := newStation(t, w, "QK1AAA", bin)
			b := newStation(t, w, "QK2BBB-1", bin)
			stop := make(chan struct{})
			defer close(stop)
			var all []string
			var mu sync.Mutex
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
					mu.Lock()
					all = append(all, lines[k:]...)
					mu.Unlock()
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
			time.Sleep(25 * time.Second)
			body := strings.Repeat("The quick brown fox jumps over the lazy dog. 0123456789\n", 135)
			var steps [][]int
			for i := 0; i < 3; i++ {
				if c.want < 0 && i == 1 {
					w.SetNoise(wideTestNoise())
				}
				mu.Lock()
				from := len(all)
				mu.Unlock()
				var it *core.Item
				a.loop.Do(func() { it, err = a.node.Compose(b.node.Cfg.Call, fmt.Sprint("wide ", i), body) })
				if err != nil {
					t.Fatal(err)
				}
				d := waitFor(t, "the message", 4*time.Minute, func() bool {
					ok := false
					a.loop.Do(func() { ok = it.Status == core.Delivered })
					return ok
				})
				time.Sleep(time.Second)
				mu.Lock()
				var used []int
				for j := from; j+1 < len(all); j++ {
					var n int
					var secs float64
					if _, e := fmt.Sscanf(all[j], "TX: %d bytes", &n); e != nil || n < 2000 {
						continue
					}
					f := strings.Fields(all[j+1])
					if len(f) < 4 || f[0] != "TX:" {
						continue
					}
					fmt.Sscanf(f[3], "%f", &secs)
					step := 0 // the standard layout: about 3.6 s
					for s, m := range wideModes {
						if x := m.fixed.Seconds(); secs > x-0.1 && secs < x+0.1 {
							step = s + 1
						}
					}
					used = append(used, step)
				}
				mu.Unlock()
				var their6 float64
				a.loop.Do(func() {
					for _, n := range a.node.Snapshot().Neighbors {
						their6 = n.Their6
					}
				})
				t.Logf("message %d: 7,560 characters with receipt in %v; wide step of each full-size frame %v; far end measures our wide frames at %.0f dB",
					i+1, d.Round(100*time.Millisecond), used, their6)
				steps = append(steps, used)
				time.Sleep(3 * time.Second)
			}
			if os.Getenv("WIDE_LOG") != "" {
				t.Log("\n" + traceDump())
			}
			if c.want < 0 {
				var logs []string
				a.loop.Do(func() {
					for _, l := range a.node.Snapshot().Log {
						logs = append(logs, l.Text)
					}
				})
				t.Log(strings.Join(logs, "\n"))
				if !strings.Contains(strings.Join(logs, "\n"), "failing") {
					t.Error("no wide step was given up")
				}
				return
			}
			for _, s := range steps[0] {
				if s != 1 {
					t.Errorf("the first message should go at wide step 1, went %v", steps[0])
					break
				}
			}
			for _, s := range steps[2] {
				if s == 0 && c.want == 1 {
					continue // a piece lost to the other station's own call sends wide's lowest step back to the standard layout
				}
				if s != c.want {
					t.Errorf("the third message should go at wide step %d, went %v", c.want, steps[2])
					break
				}
			}
			if len(steps[2]) == 0 {
				t.Error("no full-size frames seen")
			}
		})
	}
}

func wideTestNoise() float64 {
	n := 2950.0
	fmt.Sscanf(os.Getenv("WIDE_NOISE"), "%f", &n)
	return n
}

// TestRecord has the modem write its receive audio to a file.
func TestRecord(t *testing.T) {
	if !HasBuiltin() {
		t.Skip("no modem73 for this computer in this build; run modem/build.sh")
	}
	bin, err := Unpack(t.TempDir())
	if err != nil || bin == "" {
		t.Fatal(err)
	}
	w := airtest.New(t, 150)
	a := newStation(t, w, "QK1AAA", bin)
	waitFor(t, "modem start", 30*time.Second, func() bool { _, ok := a.link.Status(); return ok })
	time.Sleep(3 * time.Second)
	path, err := a.link.Record()
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(path)
	if err != nil || len(b) < 44+48000 || string(b[:4]) != "RIFF" || string(b[8:12]) != "WAVE" {
		t.Fatalf("not a recording: %d bytes, %v", len(b), err)
	}
	t.Logf("recording of %.1f s written", float64(len(b)-44)/96000)
}
