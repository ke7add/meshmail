package sim

import (
	"os"
	"slices"
	"testing"
	"time"

	"meshmail/core"
)

// Everybody writes to everybody, over the mountains too, some with an older
// version, on a channel that loses frames. All of it arrives, and sooner than
// as one message for each.
func TestGroupRegion(t *testing.T) {
	runs, ways := 4, 1
	if os.Getenv("GAIN") != "" {
		runs, ways = 12, 2
	}
	for way := range ways {
		for _, loss := range []float64{0, 0.1} {
			var took []time.Duration
			for seed := range runs {
				b := region(t, int64(seed+1))
				for i, p := range []int{3, 3, 1, 0} {
					b.old = i == 1 || i == 3
					b.add([]string{"W7NEA", "W7OLA", "W7NEB", "W7OLB"}[i], core.Client, Places[p].X+float64(i), Places[p].Y, Local)
				}
				b.old = false
				b.run(10 * time.Minute)
				b.a.Loss = loss
				all := []string{"QK4YOU", "W7NEA", "W7OLA", "W7NEB", "W7OLB"}
				var its []*core.Item
				text := words([]int{60, 3000}[seed%2])
				o := b.tap()
				for i, c := range all {
					var to []string
					for _, x := range append(all, "QK7ANN") {
						if x != c {
							to = append(to, x)
						}
					}
					if way == 0 && i != 2 && i != 4 {
						its = append(its, b.group(c, "", text, to...)...)
					} else {
						for _, x := range to {
							its = append(its, b.send(c, x, text))
						}
					}
					b.run(10 * time.Second)
				}
				at := b.l.Now()
				_, ok := b.until(6*time.Hour, func() bool {
					return !slices.ContainsFunc(its, func(it *core.Item) bool { return it.Status != core.Delivered })
				})
				var of []time.Duration
				for _, it := range its {
					took = append(took, it.Steps[len(it.Steps)-1].At.Sub(at))
					of = append(of, took[len(took)-1])
					if it.Status != core.Delivered {
						t.Errorf("seed %d: %s to %s: %s", seed, it.Mail.From, it.Mail.To, steps(it))
					}
					if it.Group != nil && testing.Verbose() && took[len(took)-1] > 15*time.Minute {
						t.Logf("seed %d: %s to %s: %s", seed, it.Mail.From, it.Mail.To, steps(it))
					}
				}
				slices.Sort(of)
				t.Logf("seed %d, %v: half %v, all %v; %d shared, %d ordinary", seed, ok, of[len(of)/2].Round(time.Second), of[len(of)-1].Round(time.Second), o.shared, o.mail)
			}
			slices.Sort(took)
			k := len(took)
			t.Logf("way %d, loss %v: half %v, nine in ten %v, all %v", way, loss, took[k/2].Round(time.Second), took[k*9/10].Round(time.Second), took[k-1].Round(time.Second))
		}
	}
}
