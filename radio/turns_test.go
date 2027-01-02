package radio

import (
	"slices"
	"strings"
	"testing"
	"time"

	"meshmail/core"
)

// Stations that hear only the cloud begin a message to it at the same moment.
// Without turns each started in the middle of the other's message, over and
// over: two messages of 7500 characters took more than four minutes, and with
// three stations some never got through.
func TestTurnsHidden(t *testing.T) {
	calls := []string{"QK1AAA", "QK2BBB-1", "QK3CCC", "QK4DDD"}
	deaf := map[[2]int]bool{{0, 2}: true, {0, 3}: true, {2, 3}: true}
	for _, c := range []struct {
		senders, chars int
		median, most   time.Duration // the most the middle round and the slowest tenth of 100 may take
	}{
		{2, 60, 40 * time.Second, 80 * time.Second},
		{2, 7500, 65 * time.Second, 110 * time.Second},
		{2, 20000, 110 * time.Second, 180 * time.Second},
		{3, 7500, 120 * time.Second, 240 * time.Second},
	} {
		var ds []time.Duration
		met := 0
		for seed := int64(1); seed <= 100; seed++ {
			a := newParty(t, seed, 350*time.Millisecond, deaf, calls[:c.senders+1]...)
			from := []int{0, 2, 3}[:c.senders]
			for _, k := range from {
				a.mail(t, 1, 7500, k)
				a.run(25 * time.Second)
			}
			d, m := a.mail(t, 1, c.chars, from...)
			ds = append(ds, slices.Max(d))
			met += m
		}
		slices.Sort(ds)
		t.Logf("%d stations, %d characters each: all through %s; frames met %.1f times a round", c.senders, c.chars, spread(ds), float64(met)/100)
		if ds[50] > c.median || ds[90] > c.most {
			t.Errorf("%d characters took %v, and %v in the slowest tenth", c.chars, ds[50], ds[90])
		}
	}
}

// A cloud that hands out turns falls silent in the middle of it. Mail between
// the others goes on as it did without turns (2m17s, and 7m23s in the slowest
// tenth): the two that do not hear each other still have mail for the cloud.
func TestTurnsCloudGone(t *testing.T) {
	deaf := map[[2]int]bool{{0, 2}: true}
	var ds []time.Duration
	for seed := int64(1); seed <= 60; seed++ {
		a := newParty(t, seed, 350*time.Millisecond, deaf, "QK1AAA", "QR2BBB-1", "QK3CCC", "QK4DDD")
		for _, k := range []int{0, 2, 3} {
			a.mail(t, 1, 7500, k)
			a.run(25 * time.Second)
		}
		// Two that do not hear each other, so that there are turns.
		for _, k := range []int{0, 2} {
			if _, err := a.node[k].Compose(a.node[1].Cfg.Call, "x", strings.Repeat("A long one. ", 1500)); err != nil {
				t.Fatal(err)
			}
		}
		a.run(30 * time.Second)
		a.node[1].Stop()
		a.ends[1].rx = func(core.Rx) {}
		d, _ := a.mail(t, 3, 7500, 0)
		ds = append(ds, d[0])
	}
	slices.Sort(ds)
	t.Logf("after the cloud has gone: %s", spread(ds))
	if ds[30] > 4*time.Minute || ds[54] > 8*time.Minute {
		t.Errorf("mail took %v, and %v in the slowest tenth", ds[30], ds[54])
	}
}
