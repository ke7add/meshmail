package radio

import (
	"strings"
	"testing"
	"time"

	"meshmail/core"
	"meshmail/radio/airtest"
)

// The higher band dies in the middle of a long message. The message goes on
// by the lower one, and the next goes by the higher once that is back.
func TestBandDies(t *testing.T) {
	for _, low := range []string{"VHF", "HF"} {
		t.Run(low, func(t *testing.T) {
			bin := modem(t)
			hi, lo := airtest.New(t, 150), airtest.New(t, 150)
			band, size := "", 24000
			if low == "HF" {
				band, size = "hf", 9000
			}
			top := Config{Name: "top", Audio: hi.Addr()}
			under := Config{Name: low, Band: band, Audio: lo.Addr()}
			al, a, ak := bare(t, "QK1AAA", bin, core.Client, top, under)
			bl, b, _ := bare(t, "QK2BBB", bin, core.Client, top, under)
			al.Do(func() { a.SetPortBand(0, core.BandUHF) })
			bl.Do(func() { b.SetPortBand(0, core.BandUHF) })
			use := func() (s string) {
				for _, x := range a.Snapshot().Neighbors {
					if x.Use && !x.Down {
						s = x.Band
					}
				}
				return
			}
			both := func() bool { return len(a.Snapshot().Neighbors) == 2 && use() == "top" }
			t.Logf("both bands known in %.0f s", soon(t, "both bands are known", 150*time.Second, al, both).Seconds())
			time.Sleep(15 * time.Second)
			var it *core.Item
			al.Do(func() { it, _ = a.Compose(core.MustAddr("QK2BBB"), "Long", strings.Repeat("0123456789 ", size/11)) })
			soon(t, "the message is moving", 60*time.Second, al, func() bool { _, _, on := ak[0].Detail(); return on })
			time.Sleep(8 * time.Second)
			hi.SetCut(true)
			t.Logf("moved in %.0f s", soon(t, "mail moves to the lower band", 90*time.Second, al, func() bool { return use() == low }).Seconds())
			t.Logf("delivered %.0f s after that", soon(t, "the message is delivered", 240*time.Second, al, func() bool { return it.Status == core.Delivered }).Seconds())
			hi.SetCut(false)
			t.Logf("back up in %.0f s", soon(t, "mail goes back up", 400*time.Second, al, func() bool { return use() == "top" }).Seconds())
		})
	}
}
