package radio

import (
	"strings"
	"testing"
	"time"

	"meshmail/core"
	"meshmail/radio/airtest"
)

// bare is a station on real modems, one for each configuration given.
func bare(t *testing.T, call, bin string, role core.Role, cfgs ...Config) (*core.Loop, *core.Node, []*Link) {
	loop := core.NewLoop(time.Now())
	var links []*Link
	var ports []core.Port
	for i, c := range cfgs {
		c.Call, c.Slot = call, i
		c.Defaults()
		k := New(loop, c, bin)
		links = append(links, k)
		ports = append(ports, core.Port{Name: c.Name, Modem: k, Turns: c.Turns, TxOff: c.Mute})
	}
	st, err := core.OpenStore("")
	if err != nil {
		t.Fatal(err)
	}
	t0 := time.Now()
	trace := func(radio, step string, f *core.Frame, n int) {
		if step != "queued" {
			t.Logf("%6.1f %s %-10s %-9s %-4s %s>%s %d", time.Since(t0).Seconds(), call, step, f.Type, radio, f.Prev, f.Next, n)
		}
	}
	node := core.NewNode(loop, core.Config{TraceOn: trace, Call: core.MustAddr(call), Role: role, Mailbox: role != core.Client, Wide: true, HopLimit: 8, Plain: true}, st, ports, time.Now().UnixNano())
	up := false
	for i, k := range links {
		go k.Run(func() {
			if !up {
				up = true
				node.Start()
			} else {
				node.PortUp(i)
			}
		})
	}
	go loop.Run()
	t.Cleanup(func() {
		for _, k := range links {
			k.Stop()
		}
		loop.Do(node.Stop)
		loop.Stop()
	})
	return loop, node, links
}

func modem(t *testing.T) string {
	if !HasBuiltin() {
		t.Skip("no modem73 for this computer in this build; run modem/build.sh")
	}
	if testing.Short() {
		t.Skip("takes minutes")
	}
	t.Parallel()
	bin, err := Unpack(t.TempDir())
	if err != nil || bin == "" {
		t.Fatal(err)
	}
	return bin
}

func soon(t *testing.T, what string, d time.Duration, l *core.Loop, f func() bool) time.Duration {
	t.Helper()
	start := time.Now()
	for time.Since(start) < d {
		ok := false
		l.Do(func() { ok = f() })
		if ok {
			return time.Since(start)
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("%s: not within %v", what, d)
	return 0
}

// A message comes in on VHF and goes on by HF, through a cloud with both
// radios, whose two transmitters never run together.
func TestVHFtoHF(t *testing.T) {
	bin := modem(t)
	v, h := airtest.New(t, 150), airtest.New(t, 150)
	al, a, _ := bare(t, "QK1AAA", bin, core.Client, Config{Name: "radio", Audio: v.Addr()})
	bl, b, bk := bare(t, "QK2BBB", bin, core.Area, Config{Name: "VHF", Audio: v.Addr(), Turns: true}, Config{Name: "HF", Band: "hf", Audio: h.Addr(), Turns: true})
	cl, c, _ := bare(t, "QK3CCC", bin, core.Client, Config{Name: "HF", Band: "hf", Audio: h.Addr()})
	quit := make(chan struct{})
	both := make(chan int, 1)
	go func() {
		n := 0
		for {
			select {
			case <-quit:
				both <- n
				return
			case <-time.After(20 * time.Millisecond):
			}
			_, _, one := bk[0].Detail()
			_, _, two := bk[1].Detail()
			if one && two {
				n++
			}
		}
	}()
	took := soon(t, "both clients find the cloud", 90*time.Second, al, func() bool {
		home := core.None
		cl.Do(func() { home = c.Home() })
		return a.Home().String() == "QK2BBB" && home.String() == "QK2BBB"
	})
	t.Logf("met in %.0f s", took.Seconds())
	var it *core.Item
	var err error
	al.Do(func() { it, err = a.Compose(core.MustAddr("QK3CCC"), "Hello", strings.Repeat("by two radios. ", 60)) })
	if err != nil {
		t.Fatal(err)
	}
	took = soon(t, "the message is delivered", 200*time.Second, al, func() bool { return it.Status == core.Delivered })
	t.Logf("delivered in %.0f s", took.Seconds())
	close(quit)
	if n := <-both; n > 3 {
		t.Errorf("both transmitters keyed at once, %d times looked at", n)
	}
	for _, s := range bl2(bl, b) {
		t.Log(s)
	}
}

func bl2(l *core.Loop, n *core.Node) (out []string) {
	l.Do(func() {
		for _, x := range n.Snapshot().Neighbors {
			out = append(out, x.Call.String()+" on "+x.Band+" "+x.Mode)
		}
	})
	return
}
