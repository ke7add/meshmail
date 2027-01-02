package radio

import (
	"fmt"
	"testing"
	"time"

	"meshmail/core"
	"meshmail/radio/airtest"
)

// More mail than HF carries at once, both ways between two clouds that only HF
// joins. No radio may fill up with answers to questions asked again, and all of
// it arrives.
func TestHFCrowd(t *testing.T) {
	bin := modem(t)
	v, h, w := airtest.New(t, 150), airtest.New(t, 150), airtest.New(t, 150)
	al, a, _ := bare(t, "QK1AAA", bin, core.Client, Config{Name: "VHF", Audio: v.Addr()})
	xl, x, _ := bare(t, "QR1AAA", bin, core.Backbone, Config{Name: "VHF", Audio: v.Addr()}, Config{Name: "HF", Band: "hf", Audio: h.Addr()})
	yl, y, _ := bare(t, "QR2BBB", bin, core.Backbone, Config{Name: "VHF", Audio: w.Addr()}, Config{Name: "HF", Band: "hf", Audio: h.Addr()})
	bl, b, _ := bare(t, "QK2BBB", bin, core.Client, Config{Name: "VHF", Audio: w.Addr()})
	answers, pieces := make(chan string, 10000), make(chan string, 10000)
	for _, s := range []struct {
		l *core.Loop
		n *core.Node
	}{{xl, x}, {yl, y}} {
		s.l.Do(func() {
			was := s.n.Cfg.TraceOn
			s.n.Cfg.TraceOn = func(radio, step string, f *core.Frame, n int) {
				was(radio, step, f, n)
				if radio == "HF" && step == "sent" && len(f.Payload) > 8 {
					switch f.Type {
					case core.TStatus:
						answers <- fmt.Sprintf("%x", f.Payload[:8])
					case core.TData:
						pieces <- fmt.Sprintf("%x", f.Payload[:8])
					}
				}
			}
		})
	}
	soon(t, "the clouds and their stations meet", 4*time.Minute, al, func() bool {
		ok := false
		bl.Do(func() { ok = b.Home().String() == "QR2BBB" })
		if !ok || a.Home().String() != "QR1AAA" {
			return false
		}
		for _, s := range []struct {
			l  *core.Loop
			n  *core.Node
			to string
		}{{xl, x, "QR2BBB"}, {yl, y, "QR1AAA"}} {
			s.l.Do(func() {
				ok = false
				for _, r := range s.n.Snapshot().Routes {
					ok = ok || r.To.String() == s.to && !r.Lost
				}
			})
			if !ok {
				return false
			}
		}
		return true
	})
	type one struct {
		l  *core.Loop
		it *core.Item
	}
	var its []one
	put := func(l *core.Loop, n *core.Node, to string) {
		l.Do(func() {
			it, err := n.Compose(core.MustAddr(to), "Crowd", fmt.Sprint("number ", len(its), " of many by HF"))
			if err != nil {
				t.Error(err)
				return
			}
			its = append(its, one{l, it})
		})
	}
	for range 3 {
		put(al, a, "QK2BBB")
		put(xl, x, "QK2BBB")
		put(bl, b, "QK1AAA")
		put(yl, y, "QK1AAA")
	}
	start := time.Now()
	left := 0
	for time.Since(start) < 20*time.Minute {
		left = 0
		for _, o := range its {
			o.l.Do(func() {
				if o.it.Status != core.Delivered {
					left++
				}
			})
		}
		if left == 0 {
			break
		}
		time.Sleep(time.Second)
	}
	most, each := 0, map[string]int{}
	k := len(answers)
	for range k {
		id := <-answers
		each[id]++
		most = max(most, each[id])
	}
	t.Logf("%d messages, %d not known to have arrived after %v; on HF %d pieces of mail and %d answers, %d about one message at most", len(its), left, time.Since(start).Round(time.Second), len(pieces), k, most)
	for _, o := range its {
		o.l.Do(func() {
			if o.it.Status != core.Delivered {
				t.Logf("%s to %s: %v", o.it.Mail.From, o.it.Mail.To, o.it.Steps)
			}
		})
	}
	if left > 0 {
		t.Errorf("%d of %d messages are not known to have arrived", left, len(its))
	}
}
