package radio

import (
	"math/rand"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"meshmail/core"
	"meshmail/radio/airtest"
)

// One message for several stations through real modems joined in software: one
// copy goes out, each answers in its own slot, and each has all of it.
// GROUP picks one of the cases by a part of its name.
func TestGroupModem(t *testing.T) {
	if os.Getenv("GROUP") == "" {
		t.Skip("set GROUP to all, or to a part of a case's name")
	}
	bin := modem(t)
	type kase struct {
		name   string
		calls  []string // the first writes
		cloud  int      // which of them is a cloud, and who hears nobody but it
		hidden [][2]int
		old    int // an older station, or 0
		noisy  int
		hf     bool
		sizes  []int
	}
	star := [][2]int{{0, 2}, {0, 3}, {0, 4}, {2, 3}, {2, 4}, {3, 4}}
	for _, k := range []kase{
		{name: "near", calls: []string{"QA1AAA", "QA2BBB", "QA3CCC", "QA4DDD"}, sizes: []int{60, 1500, 12000, 61}},
		{name: "older", calls: []string{"QB1AAA", "QB2BBB", "QB3CCC", "QB4DDD"}, old: 3, noisy: 1, sizes: []int{60, 3000, 61}},
		{name: "cloud", calls: []string{"QC1AAA", "QC2BBB", "QC3CCC", "QC4DDD", "QC5EEE"}, cloud: 1, hidden: star, sizes: []int{60, 3000, 61}},
		{name: "hf", calls: []string{"QD1AAA", "QD2BBB", "QD3CCC"}, hf: true, sizes: []int{60, 700}},
	} {
		if v := os.Getenv("GROUP"); v != "all" && !strings.Contains(k.name, v) {
			continue
		}
		t.Run(k.name, func(t *testing.T) {
			w := airtest.NewParty(t, 150)
			var st []*station
			for i, c := range k.calls {
				whole[c], onHF[c] = i != k.old || i == 0, k.hf
				if k.cloud == i && i > 0 {
					roles[c] = core.Area
				}
				st = append(st, newStation(t, w, c, bin))
				waitFor(t, c+" connecting", time.Minute, func() bool { return w.Here() > i })
			}
			for _, p := range k.hidden {
				w.Hide(p[0], p[1])
			}
			if k.noisy > 0 {
				w.SetNoiseAt(k.noisy, 350)
			}
			traceReset()
			defer func() {
				if t.Failed() {
					t.Log("\n" + traceDump())
				}
			}()
			met := waitFor(t, "meeting", 6*time.Minute, func() bool {
				n := 0 // the writer knows them all, or where there is a cloud, knows that
				st[0].loop.Do(func() { n = len(st[0].node.Snapshot().Neighbors) })
				return n == len(st)-1 || n > 0 && k.cloud > 0
			})
			t.Logf("met after %v", met.Round(time.Second))
			time.Sleep(time.Minute) // until they have said hello to each other
			var to []core.Addr
			for i, c := range k.calls[1:] {
				if i+1 != k.cloud {
					to = append(to, core.MustAddr(c))
				}
			}
			for _, size := range k.sizes {
				rng, text := rand.New(rand.NewSource(int64(size))), ""
				for len(text) < size {
					text += strings.Fields("net meets seven hill repeater bring water batteries map north road closed snow noon cedar generator shelter cots confirm truck creek dark volunteers hurt medical report hour")[rng.Intn(25)] + " "
				}
				traceReset()
				runs := len(w.Runs())
				var its []*core.Item
				st[0].loop.Do(func() {
					var err error
					if its, err = st[0].node.ComposeGroup(to, "Net", text); err != nil {
						t.Error(err)
					}
				})
				start := time.Now()
				for done := false; !done && time.Since(start) < 6*time.Minute; time.Sleep(200 * time.Millisecond) {
					st[0].loop.Do(func() {
						done = !slices.ContainsFunc(its, func(it *core.Item) bool { return it.Status != core.Delivered })
					})
				}
				took := time.Since(start)
				time.Sleep(3 * time.Second)
				st[0].loop.Do(func() {
					for _, it := range its {
						if it.Status != core.Delivered {
							t.Errorf("%s: %s", it.Mail.To, steps(it))
						}
						t.Logf("  %s %s", it.Mail.To, steps(it))
					}
				})
				for i, s := range st[1:] {
					n := 0
					s.loop.Do(func() {
						for _, it := range s.node.Store.List(core.Inbox) {
							if strings.HasSuffix(it.Mail.Body, text) {
								n++
							}
						}
					})
					if want := 1; i+1 != k.cloud && n != want {
						t.Errorf("%s has it %d times", k.calls[i+1], n)
					}
				}
				t.Logf("RESULT %s %d characters: all %d have it after %v, %d transmissions", k.name, size, len(to), took.Round(100*time.Millisecond), len(w.Runs())-runs)
				if t.Failed() || os.Getenv("GROUP_LOG") != "" {
					t.Log("\n" + traceDump())
				}
				time.Sleep(5 * time.Second)
			}
		})
	}
}
