package sim

import (
	"math/rand"
	"strings"
	"testing"
	"time"

	"meshmail/core"
)

// robust is an HF radio with the frames that modem73's RDM-600 has: up to 170
// bytes, or up to 510 in twice the time.
type robust struct{ *rig }

func (r robust) Airtime(n int, _ bool) time.Duration {
	if n <= 170 {
		return 4 * time.Second
	}
	return 7200 * time.Millisecond
}

type hfChat struct {
	*bench
	brief, full int // lines of chat on HF, by their header
	vhf         int // and brief ones where they must not be
}

func (b *hfChat) station(call string, role core.Role, bands ...string) *core.Node {
	st, _ := core.OpenStore("")
	b.st[call] = st
	var ps []core.Port
	for i, k := range bands {
		r := &rig{Radio: b.a.Radio(k, Site{X: float64(len(b.st))}, true), l: b.l, hf: k == "H", rng: rand.New(rand.NewSource(b.seed*31 + int64(i) + int64(len(b.st))*7)), sent: map[core.Type]int{}}
		p := core.Port{Name: k, Modem: r, Band: groups[k]}
		if r.hf {
			p.Modem = robust{r}
		}
		ps = append(ps, p)
	}
	n := core.NewNode(b.l, core.Config{Call: core.MustAddr(call), Role: role, Mailbox: role != core.Client, Wide: true, HopLimit: 8}, st, ps, b.seed*977+int64(len(b.st))*7)
	b.n[call] = n
	n.SetChat(core.ChatConfig{Hops: 2, HF: true})
	n.Start()
	b.attend(call)
	return n
}

// talk has the stations say one line each, and wants every one of them at all
// the others, with a signature that holds.
func (b *hfChat) talk(what string, calls ...string) {
	b.t.Helper()
	b.brief, b.full = 0, 0
	for _, c := range calls {
		text := (what + " from " + c + strings.Repeat("-and-so-on", 6))[:60]
		b.says(c, text)
		b.run(3 * time.Minute)
		for _, o := range calls {
			if o == c {
				continue
			}
			if l := b.line(o, c, text); l == nil {
				b.t.Errorf("seed %d, %s: %s has not got the line of %s", b.seed, what, o, c)
			} else if l.Key != "" {
				b.t.Errorf("seed %d, %s: %s shows the line of %s as %q", b.seed, what, o, c, l.Key)
			}
		}
	}
}

// Chat lines go with the brief header on HF once everyone there reads it. A
// cloud passes them on to VHF with the full one. One older station on HF puts
// everyone back to the full header, and when it has left they return.
func TestBriefHeader(t *testing.T) {
	for seed := int64(1); seed <= 6; seed++ {
		b := &hfChat{bench: newBench(t, seed)}
		b.a.Tap = func(band string, d []byte) {
			f, err := core.Decode(d)
			if err != nil {
				t.Fatal(err)
			}
			if f.Type != core.TChat || f.Payload[0] != 1 || f.Src == core.MustAddr("QK1AAA") && d[0] == 1 {
				return // a line from VHF has its writer's key with it, which costs nothing there, and is too long for the short frame on HF
			}
			switch {
			case band != "H" && d[0] != 1:
				b.vhf++
			case band == "H" && d[0] == 2:
				b.brief++
			case band == "H":
				b.full++
			}
		}
		b.station("QA1RPT", core.Area, "V", "H")
		b.station("QK1AAA", core.Client, "V")
		b.station("QK2BBB", core.Client, "H")
		b.station("QK3CCC", core.Client, "H")
		b.run(12 * time.Minute)
		b.talk("hello", "QA1RPT", "QK1AAA", "QK2BBB", "QK3CCC") // now they know of each other
		b.talk("new", "QK2BBB", "QK3CCC", "QK1AAA")
		if b.brief != 4 || b.full > 0 {
			t.Errorf("seed %d: among new stations %d lines went brief on HF and %d full", seed, b.brief, b.full)
		}
		old := b.station("QK4DDD", core.Client, "H")
		old.ChatAsBefore()
		b.run(12 * time.Minute)
		b.says("QK4DDD", "good evening all")
		b.run(3 * time.Minute)
		b.talk("old", "QK2BBB", "QK3CCC", "QK1AAA", "QK4DDD")
		if b.brief > 0 {
			t.Errorf("seed %d: %d lines went brief with an older station about", seed, b.brief)
		}
		if b.vhf > 0 {
			t.Errorf("seed %d: %d brief lines on VHF", seed, b.vhf)
		}
	}
}
