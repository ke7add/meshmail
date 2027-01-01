package radio

import (
	"fmt"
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
			soon(t, "the higher band is in use", 150*time.Second, al, func() bool { return use() == "top" }) // its first calls may have met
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

// Both ends are chatting while the message goes, and the band dies. The chat
// that was to go along with the mail there must not hold anything up, and the lines
// come, on the other band if need be.
func TestBandDiesInChat(t *testing.T) {
	bin := modem(t)
	hi, lo := airtest.New(t, 150), airtest.New(t, 150)
	top := Config{Name: "top", Audio: hi.Addr()}
	under := Config{Name: "VHF", Audio: lo.Addr()}
	al, a, ak := bare(t, "QK1AAA", bin, core.Client, top, under)
	bl, b, _ := bare(t, "QK2BBB", bin, core.Client, top, under)
	for l, n := range map[*core.Loop]*core.Node{al: a, bl: b} {
		l.Do(func() {
			n.SetPortBand(0, core.BandUHF)
			n.OnChat = func(core.Addr, string) {}
			n.ChatJoin(false)
		})
	}
	use := func() (s string) {
		for _, x := range a.Snapshot().Neighbors {
			if x.Use && !x.Down {
				s = x.Band
			}
		}
		return
	}
	soon(t, "both bands are known", 150*time.Second, al, func() bool { return len(a.Snapshot().Neighbors) == 2 && use() == "top" })
	time.Sleep(15 * time.Second)
	soon(t, "the higher band is in use", 150*time.Second, al, func() bool { return use() == "top" })
	var it *core.Item
	al.Do(func() { it, _ = a.Compose(core.MustAddr("QK2BBB"), "Long", strings.Repeat("0123456789 ", 2200)) })
	soon(t, "the message is moving", 60*time.Second, al, func() bool { _, _, on := ak[0].Detail(); return on })
	type end struct {
		l    *core.Loop
		n    *core.Node
		name string
	}
	ends := []end{{al, a, "A"}, {bl, b, "B"}}
	wrote := map[string]time.Time{}
	came := map[string]time.Duration{}
	look := func() {
		for _, e := range ends {
			e.l.Do(func() {
				for _, l := range e.n.Chat().Lines {
					if at, ok := wrote[l.Text]; ok && came[l.Text] == 0 && !strings.HasPrefix(l.Text, e.name) {
						came[l.Text] = time.Since(at)
						t.Logf("%s after %.0f s", l.Text, time.Since(at).Seconds())
					}
				}
			})
		}
	}
	wait := func(d time.Duration) {
		for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(200 * time.Millisecond) {
			look()
		}
	}
	for i := range 10 {
		if i == 3 {
			hi.SetCut(true)
			t.Log("cut")
		}
		e := ends[i%2]
		text := fmt.Sprintf("%s line %d", e.name, i)
		e.l.Do(func() {
			if err := e.n.ChatSend(text); err != nil {
				t.Logf("%s: %v", text, err) // its writer is told
				return
			}
			wrote[text] = time.Now()
		})
		wait(7 * time.Second)
	}
	start, done := time.Now(), false
	for !done && time.Since(start) < 240*time.Second {
		wait(time.Second)
		al.Do(func() { done = it.Status == core.Delivered })
	}
	if !done {
		t.Fatal("the message is not delivered")
	}
	t.Logf("delivered %.0f s after the last line", time.Since(start).Seconds())
	for end := time.Now().Add(100 * time.Second); len(came) < len(wrote) && time.Now().Before(end); {
		wait(time.Second)
	}
	lost := 0
	for text := range wrote {
		if came[text] == 0 {
			t.Logf("%s never came", text)
			lost++
		}
	}
	if lost > 3 { // chat promises no line, and here both ends fill the channel with it just as the band changes
		t.Errorf("%d of %d lines never came", lost, len(wrote))
	}
	if s := use(); s != "VHF" {
		t.Errorf("mail goes by %q", s)
	}
}
