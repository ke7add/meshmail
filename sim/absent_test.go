package sim

import (
	"fmt"
	"os"
	"slices"
	"testing"
	"time"

	"meshmail/core"
)

type absentRun struct {
	mail, all, chat time.Duration
	shared, plain   int
}

// absent sends one message to the stations that are there and to some that are
// not, with a line of chat just after it. gone: a station heard until a moment
// ago. It gives when the last of those present had the message, when the author
// knew of all, and when the line came.
func absent(t *testing.T, seed int64, loss float64, me, other core.Role, present, unknown int, gone bool, size int, say bool) (r absentRun) {
	b := newBench(t, seed)
	b.a.Loss = loss
	names := []string{"KB1BBB", "KC1CCC", "KD1DDD", "KE1EEE"}[:present]
	b.add("KA1AAA", me, 0, 0, Local)
	for i, c := range names {
		role := core.Client
		if i == 0 {
			role = other
		}
		b.add(c, role, float64(i+1), 1, Local)
	}
	if gone {
		b.add("KG1GGG", core.Client, 2, 2, Local)
	}
	b.run(20 * time.Minute)
	for _, c := range append([]string{"KA1AAA"}, names...) {
		b.attend(c)
		b.n[c].ChatJoin(false)
		b.run(20 * time.Second)
	}
	b.run(2 * time.Minute)
	to := []string{"KX1XXX", "KX2XXX", "KX3XXX"}[:unknown]
	if gone {
		b.off("KG1GGG")
		to = append(to, "KG1GGG")
	}
	to = append(to, names...) // those who are there come last
	o := b.tap()
	its := b.group("KA1AAA", "Net", words(size), to...)
	at := b.l.Now()
	b.run(2 * time.Second)
	if say {
		b.says("KA1AAA", "anyone there?")
	}
	done := map[string]bool{}
	for b.l.Now().Sub(at) < 10*time.Minute && (r.mail == 0 || r.all == 0 || say && r.chat == 0) {
		b.run(100 * time.Millisecond)
		d := b.l.Now().Sub(at)
		for _, c := range names {
			done[c] = b.inbox(c) == 1
		}
		if r.mail == 0 && !slices.ContainsFunc(names, func(c string) bool { return !done[c] }) {
			r.mail = d
		}
		if r.all == 0 && !slices.ContainsFunc(its[len(its)-present:], func(it *core.Item) bool { return it.Status != core.Delivered }) {
			r.all = d
		}
		if say && r.chat == 0 && b.line(names[0], "KA1AAA", "anyone there?") != nil {
			r.chat = d - 2*time.Second
		}
	}
	r.shared, r.plain = o.shared, o.mail
	return r
}

// Nobody waits for a station that is not there: not those who are, and not a
// line of chat said meanwhile.
func TestMissingDoNotDelay(t *testing.T) {
	for seed := range int64(5) {
		for _, size := range []int{300, 7500} {
			for _, unknown := range []int{1, 3} {
				r := absent(t, seed+1, 0, core.Client, core.Client, 1, unknown, false, size, true)
				if r.mail == 0 || r.mail > 5*time.Second || r.chat == 0 || r.chat > 6*time.Second {
					t.Errorf("seed %d, %d characters, %d missing: mail after %v, chat after %v", seed+1, size, unknown, r.mail, r.chat)
				}
			}
			if r := absent(t, seed+1, 0, core.Client, core.Client, 3, 2, false, size, false); r.mail == 0 || r.mail > 20*time.Second || r.plain > 0 {
				t.Errorf("seed %d, %d characters, three there: mail after %v, %d ordinary pieces", seed+1, size, r.mail, r.plain)
			}
		}
	}
}

// Stations that come on while they are looked for get theirs soon, in one copy,
// and a message stopped meanwhile is not sent.
func TestMissingComeOn(t *testing.T) {
	for seed := range int64(6) {
		b := newBench(t, seed+1)
		late := []string{"KX1XXX", "KX2XXX", "KX3XXX"}
		b.add("KA1AAA", core.Client, 0, 0, Local)
		to := late
		if seed%2 == 0 {
			b.add("KB1BBB", core.Client, 1, 1, Local)
			to = append([]string{"KB1BBB"}, late...)
		}
		b.run(20 * time.Minute)
		o := b.tap()
		its := b.group("KA1AAA", "", "Net at seven.", to...)
		b.run(time.Second)
		stopped := its[len(its)-1]
		b.must(b.n["KA1AAA"].Delete(stopped.Mail.ID))
		b.run(7 * time.Second)
		for i, c := range late {
			b.add(c, core.Client, float64(i), 2, Local)
		}
		its = its[:len(its)-1]
		_, ok := b.until(2*time.Minute, func() bool {
			return !slices.ContainsFunc(its, func(it *core.Item) bool { return it.Status != core.Delivered })
		})
		if !ok || b.inbox("KX3XXX") != 0 {
			t.Errorf("seed %d: not all have it, or one has what was stopped", seed+1)
		}
		t.Logf("seed %d: %d shared, %d ordinary: %s", seed+1, o.shared, o.mail, steps(its[len(its)-1]))
		b.run(10 * time.Minute)
		b.check(its, "Net at seven.", o)
		if b.n["KA1AAA"].Sending() {
			t.Error("it still says that it is sending")
		}
	}
}

// How long each waits, in many runs. Set GAIN to see it.
func TestMissingTable(t *testing.T) {
	if os.Getenv("GAIN") == "" {
		t.Skip("set GAIN")
	}
	type c struct {
		name             string
		me, other        core.Role
		present, unknown int
		gone             bool
	}
	for _, c := range []c{
		{"1 there, 1 unknown, both clients", core.Client, core.Client, 1, 1, false},
		{"1 there, 1 unknown, author cloud", core.Area, core.Client, 1, 1, false},
		{"1 there, 1 unknown, other cloud", core.Client, core.Area, 1, 1, false},
		{"2 there, 1 unknown, clients", core.Client, core.Client, 2, 1, false},
		{"4 there, 3 unknown, clients", core.Client, core.Client, 4, 3, false},
		{"1 there, 1 just gone, clients", core.Client, core.Client, 1, 0, true},
		{"3 there, 1 just gone, clients", core.Client, core.Client, 3, 0, true},
		{"3 there, 1 just gone, author cloud", core.Area, core.Client, 3, 0, true},
		{"3 there, all there", core.Client, core.Client, 3, 0, false},
	} {
		for _, size := range []int{300, 7500} {
			t.Run(fmt.Sprint(c.name, size), func(t *testing.T) {
				t.Parallel()
				var mail, all, chat []time.Duration
				sh, pl := 0, 0
				for seed := range int64(100) {
					r := absent(t, seed+1, []float64{0, 0.1}[seed%2], c.me, c.other, c.present, c.unknown, c.gone, size, true)
					if r.mail == 0 || r.all == 0 || r.chat == 0 {
						t.Logf("seed %d: %+v", seed+1, r)
					}
					mail, all, chat = append(mail, r.mail), append(all, r.all), append(chat, r.chat)
					sh, pl = sh+r.shared, pl+r.plain
				}
				m := func(x []time.Duration) string {
					slices.Sort(x)
					return fmt.Sprintf("%5.1f %5.1f %5.1f", x[len(x)/2].Seconds(), x[len(x)*9/10].Seconds(), x[len(x)-1].Seconds())
				}
				t.Logf("%-36s %5d | mail %s | known %s | chat %s | shared %d plain %d", c.name, size, m(mail), m(all), m(chat), sh, pl)
			})
		}
	}
}
