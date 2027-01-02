package sim

import (
	"fmt"
	"testing"
	"time"

	"meshmail/core"
)

// More mail than HF carries at once comes to two clouds that only HF joins.
// Whoever wrote it hears nothing for many minutes and asks again. The answers
// to all that once filled the HF radios' queues ahead of the mail.
func TestHFCrowd(t *testing.T) {
	mails, answers, frames, most := 0, 0, 0, time.Duration(0)
	for seed := int64(1); seed <= 4; seed++ {
		b, x, y, _ := hfPair(t, seed)
		for i, at := range []float64{-36, -35, 35, 36} {
			b.multi(fmt.Sprintf("QK%dAAA", i+1), core.Client, on{"V", Site{X: at}})
		}
		b.run(time.Hour)
		sent := func(k core.Type) int { return x["H"].sent[k] + y["H"].sent[k] }
		a0, d0 := sent(core.TStatus), sent(core.TData)
		var its []*core.Item
		for i := range 150 {
			from, to := 1+i%2, 3+i/2%2
			if i%3 == 0 {
				from, to = to, from
			}
			its = append(its, b.send(fmt.Sprintf("QK%dAAA", from), fmt.Sprintf("QK%dAAA", to), fmt.Sprint("crowded ", i)))
			b.run(6 * time.Second)
		}
		d, ok := b.until(8*time.Hour, func() bool {
			for _, it := range its {
				if it.Status != core.Delivered {
					return false
				}
			}
			return true
		})
		if !ok {
			t.Errorf("seed %d: not all had arrived after %v", seed, d)
		}
		most = max(most, d)
		mails += len(its)
		answers += sent(core.TStatus) - a0
		frames += sent(core.TData) - d0
	}
	t.Logf("on HF, %d messages: %.1f pieces of mail and %.1f answers for each, the last known to have arrived after %v at most", mails, float64(frames)/float64(mails), float64(answers)/float64(mails), most.Round(time.Second))
}
