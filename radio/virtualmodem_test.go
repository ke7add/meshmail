package radio

import (
	"fmt"
	"math/rand"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"meshmail/core"
	"meshmail/radio/airtest"
)

// The live conversation of TestVirtual through real modems joined in software.
// VMODEM=number of stations beside the cloud, e.g. VMODEM=2. With VFREE=1 nobody
// waits for anyone; with VBEFORE=1 they chat as before 0.3.28.
func TestVirtualModem(t *testing.T) {
	k, _ := strconv.Atoi(os.Getenv("VMODEM"))
	if k == 0 {
		t.Skip("set VMODEM")
	}
	bin := modem(t)
	w := airtest.NewParty(t, 150)
	roles["QR1AAA"] = core.Area
	defer delete(roles, "QR1AAA")
	var st []*station
	for _, c := range []string{"QR1AAA", "QK1BBB", "QK2CCC", "QK3DDD"}[:k+1] {
		st = append(st, newStation(t, w, c, bin))
	}
	waitFor(t, "finding the cloud", 8*time.Minute, func() bool {
		n := 0
		for _, s := range st[1:] {
			s.loop.Do(func() {
				if s.node.Snapshot().Home == core.MustAddr("QR1AAA") {
					n++
				}
			})
		}
		return n == k
	})
	time.Sleep(time.Minute)
	for _, s := range st {
		s.loop.Do(func() {
			if os.Getenv("VBEFORE") != "" {
				s.node.ChatAsBefore()
			}
			s.node.OnChat = func(core.Addr, string) {}
			s.node.ChatJoin(false)
		})
		time.Sleep(12 * time.Second)
	}
	time.Sleep(20 * time.Second)
	rng := rand.New(rand.NewSource(int64(k)))
	view := func(s *station) (v core.ChatView) { s.loop.Do(func() { v = s.node.Chat() }); return }
	type out struct {
		who  int
		text string
		at   time.Time
		seen map[int]time.Duration
	}
	var all []*out
	look := func() {
		for i, s := range st {
			for _, l := range view(s).Lines {
				for _, o := range all {
					if _, ok := o.seen[i]; !ok && o.who != i && l.Text == o.text {
						o.seen[i] = time.Since(o.at)
					}
				}
			}
		}
	}
	if os.Getenv("VFREE") != "" {
		next := make([]time.Time, k+1)
		gap := func() time.Duration { return time.Duration(rng.ExpFloat64()*20e9) + 2*time.Second }
		for i := range next {
			next[i] = time.Now().Add(gap())
		}
		for n := 0; n < 16; {
			for i, s := range st {
				if n < 16 && time.Now().After(next[i]) {
					o := &out{i, strings.TrimSpace(fmt.Sprintf("%d %s", n, strings.Repeat("words ", 2+rng.Intn(14)))), time.Now(), map[int]time.Duration{}}
					s.loop.Do(func() {
						if err := s.node.ChatSend(o.text); err != nil {
							t.Log(err)
						}
					})
					all = append(all, o)
					next[i] = time.Now().Add(gap())
					n++
				}
			}
			look()
			time.Sleep(100 * time.Millisecond)
		}
	} else {
		turn := 0
		for n := 0; n < 14; n++ {
			o := &out{turn, strings.TrimSpace(fmt.Sprintf("%d %s", n, strings.Repeat("words ", 2+rng.Intn(14)))), time.Now(), map[int]time.Duration{}}
			st[turn].loop.Do(func() {
				if err := st[turn].node.ChatSend(o.text); err != nil {
					t.Log(err)
				}
			})
			all = append(all, o)
			turn = (turn + 1 + rng.Intn(k)) % (k + 1)
			for time.Since(o.at) < 45*time.Second {
				look()
				if _, ok := o.seen[turn]; ok {
					break
				}
				time.Sleep(200 * time.Millisecond)
			}
			for d := time.Now(); time.Since(d) < time.Duration(3000+rng.Intn(5000))*time.Millisecond; {
				look()
				time.Sleep(200 * time.Millisecond)
			}
		}
	}
	for d := time.Now(); time.Since(d) < 100*time.Second; time.Sleep(200 * time.Millisecond) {
		look()
	}
	for _, o := range all {
		for _, l := range view(st[o.who]).Lines {
			if l.Mine && l.Text == o.text {
				t.Logf("RESULT stations %d try %q from %d: %s, seen %v, heard %d of %d", k+1, os.Getenv("TRY"), o.who, l.Status, o.seen, len(l.Heard), k)
			}
		}
	}
}
