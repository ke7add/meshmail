package radio

import (
	"fmt"
	"testing"
	"time"

	"meshmail/core"
)

// A line to a station with nobody at the screen goes once, and its writer is
// told so. On the air, 1 Jan 2027, each went out four times unanswered.
func TestChatIdle(t *testing.T) {
	again := 0
	for seed := int64(1); seed <= 10; seed++ {
		a := newTrio(t, seed, 1200*time.Millisecond, "QR1AAA-1", "QK1BBB")
		a.node[0].OnChat = func(core.Addr, string) {}
		for _, n := range a.node {
			n.ChatJoin(false)
			a.run(9 * time.Second)
		}
		a.run(time.Minute) // until they have met
		say := func(text string) *core.ChatLine {
			a.node[0].ChatSend(text)
			a.run(50 * time.Second)
			ls := a.node[0].Chat().Lines
			return ls[len(ls)-1]
		}
		if l := say("while somebody reads"); len(l.Heard) != 1 || len(l.Idle) != 0 {
			t.Errorf("seed %d: with a reader: heard %v, nobody there %v", seed, l.Heard, l.Idle)
		}
		a.run(11 * time.Minute)
		first := len(a.log)
		for i := range 3 {
			if l := say(fmt.Sprint("nobody reads line ", i)); len(l.Heard) != 1 || len(l.Idle) != 1 {
				t.Errorf("seed %d: line %d with no reader: heard %v, nobody there %v", seed, i, l.Heard, l.Idle)
			}
		}
		sent := 0
		for _, x := range a.log[first:] {
			if x.f != nil && x.f.Type == core.TChat && x.from == 0 && x.f.Payload[0] != 2 {
				sent++
			}
		}
		again += sent - 3
		a.node[1].ChatLook()
		if l := say("somebody is back"); len(l.Heard) != 1 || len(l.Idle) != 0 {
			t.Errorf("seed %d: back again: heard %v, nobody there %v", seed, l.Heard, l.Idle)
		}
	}
	if again > 2 { // now and then one meets another frame
		t.Errorf("30 lines were sent %d times more than needed", again)
	}
}
