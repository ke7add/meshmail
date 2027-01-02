package sim

import (
	"fmt"
	"testing"
	"time"

	"meshmail/core"
)

// A station whose transmit switch is turned off while three or more chat by
// turns goes on reading. In 0.3.29 and 0.3.30 the next line stopped the program.
func TestChatSwitchedOffAmongSeveral(t *testing.T) {
	for seed := range int64(6) {
		calls := []string{"QK1AAA", "QK2BBB", "QK5EEE"}
		b := newBench(t, seed+1)
		for i, c := range calls {
			b.add(c, core.Client, float64(i), 0, Local)
		}
		b.run(12 * time.Minute)
		for _, c := range calls {
			b.attend(c)
			b.n[c].ChatJoin(false)
			b.run(20 * time.Second)
		}
		for i := range 12 {
			if i == 6 {
				b.n[calls[2]].SetTx(false)
			}
			b.says(calls[i%2], fmt.Sprint("line ", i))
			b.run(time.Duration(2+i%3*6) * time.Second)
		}
		b.run(time.Minute)
		for i := range 12 {
			if b.line(calls[2], calls[i%2], fmt.Sprint("line ", i)) == nil && i < 6 {
				t.Errorf("seed %d: line %d was not read", seed+1, i)
			}
		}
	}
}
