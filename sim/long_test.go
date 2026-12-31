package sim

import (
	"strings"
	"testing"
	"time"

	"meshmail/core"
)

// sturdy is a radio that wants mail in the small pieces modem73's sturdy mode
// carries, which makes the most of them.
type sturdy struct{ *Radio }

func (sturdy) Largest() int { return 510 }

// The longest message, about 130 sturdy pieces, is held by a mailbox while its addressee is
// off, lives through a restart of the mailbox's program, and arrives whole.
func TestLongestWaitsInMailbox(t *testing.T) {
	b := newBench(t, 5)
	add := func(call string, role core.Role, x float64) {
		st, dir := (*core.Store)(nil), ""
		if role == core.Area {
			dir = t.TempDir()
		}
		b.cfg[call] = func() *core.Node {
			var err error
			if st == nil || dir != "" {
				if st, err = core.OpenStore(dir); err != nil {
					t.Fatal(err)
				}
			}
			b.st[call] = st
			r := b.a.Radio(Local, Site{x, 0, int(role)}, true)
			b.r[call] = []*Radio{r}
			b.seed++
			n := core.NewNode(b.l, core.Config{Call: core.MustAddr(call), Role: role, Wide: true, Mailbox: role != core.Client, HopLimit: 8}, st, []core.Port{{Name: Local, Modem: sturdy{r}}}, b.seed)
			n.Start()
			return n
		}
		b.on(call)
	}
	add("QK4YOU", core.Client, -10)
	add("QR1VAL", core.Area, 0)
	add("QK7SAM", core.Client, 10) // out of reach of QK4YOU
	b.run(10 * time.Minute)
	b.off("QK7SAM")

	text := strings.Repeat("0123456789", core.MaxBody/10)
	it, err := b.n["QK4YOU"].Compose(core.MustAddr("QK7SAM"), strings.Repeat("s", core.MaxSubject), text)
	if err != nil {
		t.Fatal(err)
	}
	if d, ok := b.until(30*time.Minute, func() bool { return it.Status == core.AtMailbox && b.held("QR1VAL", "QK7SAM") }); !ok {
		b.dump("QK4YOU", "QR1VAL")
		t.Fatalf("not held after %v: %s", d, steps(it))
	}
	b.off("QR1VAL")
	b.on("QR1VAL")
	b.on("QK7SAM")
	if d, ok := b.until(time.Hour, func() bool { return b.inbox("QK7SAM") == 1 && it.Status == core.Delivered }); !ok {
		b.dump("QK4YOU", "QR1VAL", "QK7SAM")
		t.Fatalf("not delivered after %v: %s", d, steps(it))
	}
	if got := b.st["QK7SAM"].List(core.Inbox)[0].Mail.Body; got != text {
		t.Errorf("arrived changed: %d characters of %d", len(got), len(text))
	}
}
