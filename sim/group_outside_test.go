package sim

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"meshmail/core"
)

// One message for three people on APRS: one copy goes to the iGate, which
// writes to each, and each of their confirmations comes back.
func TestGroupOutside(t *testing.T) {
	for _, far := range []bool{false, true} {
		for _, old := range []bool{false, true} {
			for _, loss := range []float64{0, 0.2} {
				t.Run(fmt.Sprintf("far=%v old=%v loss=%v", far, old, loss), func(t *testing.T) {
					b := newBench(t, 41)
					b.a.Loss = loss
					b.old = old
					b.add("KE7ADD-3", core.Area, 0, 0, Local)
					b.old = false
					writer := 10.0
					if far { // it hears only the cloud between them
						b.add("KR1AAA", core.Area, 21, 0, Local)
						writer = 40
					}
					b.add("KE7ADD-2", core.Client, writer, 0, Local)
					b.run(25 * time.Minute)
					var said []string
					gate := b.n["KE7ADD-3"]
					gate.SetOutside(core.OutsideConfig{On: true,
						Send: func(from core.Addr, to, text, no string) bool {
							said = append(said, from.String()+">"+to+": "+text)
							if to != "W7CCC" {
								b.l.After(2*time.Second, func() { gate.OutsideAck(to, from.String(), no, false) })
							}
							return true
						},
						Ack: func(core.Addr, string, string) bool { return true }})
					o := b.tap()
					its, err := b.n["KE7ADD-2"].ComposeOutsideGroup(core.MustAddr("KE7ADD-3"), []string{"w7aaa-7", "W7BBB", "W7CCC", "w7bbb"}, "Camp is at the lake")
					if err != nil || len(its) != 3 {
						t.Fatal(err, len(its))
					}
					b.run(3 * time.Minute)
					first := fmt.Sprint(o.shared, " shared, ", o.mail, " ordinary")
					b.run(time.Hour)
					slices.Sort(said)
					uniq := slices.Compact(slices.Clone(said))
					if want := []string{"KE7ADD-2>W7AAA-7: Camp is at the lake", "KE7ADD-2>W7BBB: Camp is at the lake", "KE7ADD-2>W7CCC: Camp is at the lake"}; !slices.Equal(uniq, want) {
						t.Error(said)
					}
					for i, want := range []string{core.OutConfirmed, core.OutConfirmed, core.OutFailed} {
						if its[i].Outside.State != want || its[i].Status != core.Delivered {
							t.Errorf("%s: %v %+v", its[i].Mail.Subject, its[i].Status, its[i].Outside)
						}
					}
					for _, c := range []string{"KE7ADD-3", "KR1AAA"} {
						if b.st[c] != nil && len(b.st[c].List(core.Inbox)) > 0 {
							t.Error(c, " shows it as mail of its own")
						}
					}
					if !old && !far && loss == 0 && !strings.HasPrefix(first, "1 shared") {
						t.Error("more than one copy went out: ", first)
					}
					t.Log(first, "; in the whole hour ", o.shared, " shared, ", o.mail, " ordinary, ", o.status, " receipts")
				})
			}
		}
	}
}
