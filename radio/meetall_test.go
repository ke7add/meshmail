package radio

import (
	"math/rand"
	"os"
	"slices"
	"testing"
	"time"

	"meshmail/core"
)

// TestMeetAll times how long stations that start within a second or so of each
// other (the power comes back, a net opens) take to find each other. A modem
// takes about a second to tell that someone else has keyed up.
func TestMeetAll(t *testing.T) {
	seeds := int64(40)
	if os.Getenv("MEET_SEEDS") != "" {
		seeds = 300
	}
	for _, c := range []struct {
		name  string
		apart int // ms between starts, at most
		deaf  map[[2]int]bool
		calls []string
		most  time.Duration // for the slowest tenth
	}{
		{"two", 1000, nil, []string{"QK1AAA", "QK2BBB"}, 2 * time.Minute},
		{"cloud and two", 1000, nil, []string{"QR1AAA-1", "QK1BBB", "QK2CCC"}, 3 * time.Minute},
		{"four", 1000, nil, []string{"QA1AAA", "QA2BBB", "QA3CCC", "QA4DDD"}, 5 * time.Minute},
		{"cloud and three that hear only it", 1000, map[[2]int]bool{{1, 2}: true, {2, 1}: true, {1, 3}: true, {3, 1}: true, {2, 3}: true, {3, 2}: true}, []string{"QR1AAA-1", "QK1BBB", "QK2CCC", "QK3DDD"}, 5 * time.Minute},
		// 300 starts give 7 minutes at most, but 40 may give 9.
		{"six", 1000, nil, []string{"QR1AAA-1", "QK1BBB", "QK2CCC", "QK3DDD", "QK4EEE", "QK5FFF"}, 10 * time.Minute},
		{"two, a minute apart", 60000, nil, []string{"QK1AAA", "QK2BBB"}, 2 * time.Minute},
		{"four, minutes apart", 180000, nil, []string{"QR1AAA-1", "QK1BBB", "QK2CCC", "QK3DDD"}, 3 * time.Minute},
	} {
		var ds []time.Duration
		frames, hit := 0, 0
		for seed := int64(1); seed <= seeds; seed++ {
			a, last := newStart(t, seed, c.apart, c.deaf, c.calls...)
			start := a.l.Now()
			known := func() bool {
				for i, n := range a.node {
					want := len(c.calls) - 1
					if c.deaf != nil && i > 0 {
						want = 1
					}
					if len(n.Snapshot().Neighbors) < want {
						return false
					}
				}
				return true
			}
			for (a.l.Now().Sub(start) < last || !known()) && a.l.Now().Sub(start) < 30*time.Minute {
				a.run(200 * time.Millisecond)
			}
			ds = append(ds, a.l.Now().Sub(start)-last)
			a.run(3 * time.Minute)
			for _, x := range a.log {
				if frames++; x.lost {
					hit++
				}
			}
		}
		slices.Sort(ds)
		sec := func(d time.Duration) int { return int(d.Seconds()) }
		t.Logf("MEET %-34s middle %3d s, slowest tenth %3d, worst %4d; %.1f frames each, %d%% hit", c.name, sec(ds[len(ds)/2]), sec(ds[len(ds)*9/10]), sec(ds[len(ds)-1]), float64(frames)/float64(seeds), hit*100/max(frames, 1))
		if d := ds[len(ds)*9/10]; d > c.most {
			t.Errorf("%s: the slowest tenth took %v", c.name, d)
		}
	}
}

// newStart is newParty, but the stations start one after the other and nothing
// has passed yet. It gives when the last starts.
func newStart(t *testing.T, seed int64, apart int, deaf map[[2]int]bool, calls ...string) (*trio, time.Duration) {
	a := newPartyOff(t, seed, 1200*time.Millisecond, deaf, calls...)
	rng, last := rand.New(rand.NewSource(seed)), time.Duration(0)
	for _, n := range a.node {
		d := time.Duration(rng.Intn(apart)) * time.Millisecond
		last = max(last, d)
		a.l.After(d, func(n *core.Node) func() { return n.Start }(n))
	}
	return a, last
}
