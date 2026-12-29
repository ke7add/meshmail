package core

import (
	"sync/atomic"
	"testing"
	"time"
)

// skewClock makes the computer's clock jump, as it seems to after a sleep.
func skewClock(t *testing.T) *atomic.Int64 {
	var skew atomic.Int64
	old := wall
	wall = func() time.Time { return time.Now().Round(0).Add(time.Duration(skew.Load())) }
	t.Cleanup(func() { wall = old })
	return &skew
}

func TestSleepAndClockChanges(t *testing.T) {
	skew := skewClock(t)
	l := NewLoop(wall())
	ticks := 0
	var tick func()
	tick = func() { ticks++; l.After(100*time.Millisecond, tick) }
	l.After(0, tick)
	go l.Run()
	defer func() { l.Stop(); l.Wait() }()
	for _, jump := range []time.Duration{8 * time.Hour, -3 * time.Hour, 30 * time.Hour} {
		time.Sleep(300 * time.Millisecond)
		skew.Add(int64(jump))
		before := 0
		for i := 0; i < 3; i++ {
			ch := make(chan bool, 1)
			go func() { ch <- l.Do(func() { before = ticks }) }()
			select {
			case <-ch:
			case <-time.After(3 * time.Second):
				t.Fatalf("froze after the clock moved by %v", jump)
			}
		}
		time.Sleep(1500 * time.Millisecond)
		l.Do(func() {
			if n := ticks - before; n < 5 || n > 40 {
				t.Errorf("after %v: %d ticks in 1.5 s", jump, n)
			}
			if d := l.Stamp().Sub(wall()); d > time.Second || d < -time.Second {
				t.Errorf("after %v: shown time is off by %v", jump, d)
			}
		})
	}
}

// Messages list in the order they arrived, whatever their clocks say.
func TestOrder(t *testing.T) {
	dir := t.TempDir()
	add := func(s *Store, id byte, at int64) {
		m := &Mail{Kind: KindMail, Time: at}
		m.ID[0] = id
		if err := s.Save(&Item{Mail: m, Box: Inbox, Since: time.Unix(at, 0)}); err != nil {
			t.Fatal(err)
		}
	}
	check := func(s *Store, want ...byte) {
		t.Helper()
		for i, it := range s.List(Inbox) {
			if it.Mail.ID[0] != want[i] {
				t.Fatalf("place %d has message %d, want %d", i, it.Mail.ID[0], want[i])
			}
		}
	}
	s, _ := OpenStore(dir)
	add(s, 1, 5000)
	add(s, 2, 9000) // written while time was sped up
	s, _ = OpenStore(dir)
	add(s, 3, 6000) // after a restart, back on real time
	check(s, 3, 2, 1)
	s, _ = OpenStore(dir)
	check(s, 3, 2, 1)
	// Saved by a version that kept no order: go by time.
	for _, it := range s.Items {
		it.N = 0
		s.write("mail/"+it.Mail.ID.String()+".json", it)
	}
	s, _ = OpenStore(dir)
	check(s, 2, 3, 1)
}
