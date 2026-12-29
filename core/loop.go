package core

import (
	"container/heap"
	"sync"
	"time"
)

// Loop runs every event of a set of stations one at a time, so mesh code needs
// no locks. Its clock can run at real speed, faster, or flat out for tests.
type Loop struct {
	mu       sync.Mutex
	q        timerHeap
	n        uint64
	now      time.Time
	speed    float64
	baseReal time.Time
	baseVirt time.Time
	slept    time.Duration // time the computer was asleep, which now leaves out
	running  bool
	stopped  bool
	wake     chan struct{}
	done     chan struct{}
}

type Timer struct {
	at   time.Time
	seq  uint64
	f    func()
	dead bool
}

func (t *Timer) Stop() {
	if t != nil {
		t.dead = true
	}
}

type timerHeap []*Timer

func (h timerHeap) Len() int { return len(h) }
func (h timerHeap) Less(i, j int) bool {
	if h[i].at.Equal(h[j].at) {
		return h[i].seq < h[j].seq
	}
	return h[i].at.Before(h[j].at)
}
func (h timerHeap) Swap(i, j int) { h[i], h[j] = h[j], h[i] }
func (h *timerHeap) Push(x any)   { *h = append(*h, x.(*Timer)) }
func (h *timerHeap) Pop() any {
	o := *h
	t := o[len(o)-1]
	o[len(o)-1] = nil
	*h = o[:len(o)-1]
	return t
}

func NewLoop(start time.Time) *Loop {
	return &Loop{now: start, speed: 1, wake: make(chan struct{}, 1), done: make(chan struct{})}
}

func (l *Loop) Now() time.Time {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.now
}

// Stamp is the time to show people. Now stands still while the computer sleeps,
// so that links do not all look dead on waking; Stamp does not.
func (l *Loop) Stamp() time.Time {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.now.Add(l.slept)
}

func (l *Loop) at(t time.Time, f func()) *Timer {
	l.n++
	tm := &Timer{at: t, seq: l.n, f: f}
	heap.Push(&l.q, tm)
	return tm
}

// After runs f on the loop once d of loop time has passed.
func (l *Loop) After(d time.Duration, f func()) *Timer {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.at(l.now.Add(d), f)
}

// wall is the computer's clock. The part Go keeps for measuring is dropped,
// because on Linux that part stands still while the computer sleeps.
var wall = func() time.Time { return time.Now().Round(0) }

func (l *Loop) virtual() time.Time {
	return l.baseVirt.Add(time.Duration(float64(wall().Sub(l.baseReal)) * l.speed))
}

// catchUp notices that the computer has slept or its clock was set. The loop
// then carries on from where it was instead of racing through the gap.
func (l *Loop) catchUp() {
	v, to := l.virtual(), l.now
	switch {
	case len(l.q) > 0 && v.Sub(l.q[0].at) > time.Duration(5*l.speed*float64(time.Second)):
		if l.q[0].at.After(to) {
			to = l.q[0].at
		}
	case l.now.Sub(v) > time.Duration(l.speed*float64(time.Second)):
	default:
		return
	}
	l.slept += time.Duration(float64(v.Sub(to)) / l.speed)
	l.baseReal, l.baseVirt = wall(), to
}

// Post queues f from any goroutine.
func (l *Loop) Post(f func()) {
	l.mu.Lock()
	t := l.now
	if l.running {
		l.catchUp()
		if v := l.virtual(); v.After(t) {
			t = v
		}
	}
	l.at(t, f)
	l.mu.Unlock()
	select {
	case l.wake <- struct{}{}:
	default:
	}
}

// Do runs f on the loop and waits. It returns false if the loop has stopped.
func (l *Loop) Do(f func()) bool {
	ch := make(chan struct{})
	l.Post(func() { f(); close(ch) })
	select {
	case <-ch:
		return true
	case <-l.done:
		return false
	}
}

// RunUntil runs events flat out up to t. Only for use before Run starts.
func (l *Loop) RunUntil(t time.Time) {
	for {
		l.mu.Lock()
		if len(l.q) == 0 || l.q[0].at.After(t) {
			l.now = t
			l.mu.Unlock()
			return
		}
		tm := heap.Pop(&l.q).(*Timer)
		if tm.at.After(l.now) {
			l.now = tm.at
		}
		l.mu.Unlock()
		if !tm.dead {
			tm.f()
		}
	}
}

func (l *Loop) Speed() float64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.speed
}

func (l *Loop) SetSpeed(s float64) {
	l.mu.Lock()
	if l.running {
		l.catchUp()
		l.baseVirt, l.baseReal = l.virtual(), wall()
	}
	l.speed = s
	l.mu.Unlock()
	select {
	case l.wake <- struct{}{}:
	default:
	}
}

// Run keeps the loop in step with the real clock until Stop.
func (l *Loop) Run() {
	l.mu.Lock()
	l.running, l.baseReal, l.baseVirt = true, wall(), l.now
	l.mu.Unlock()
	defer close(l.done)
	for {
		l.mu.Lock()
		if l.stopped {
			l.mu.Unlock()
			return
		}
		l.catchUp()
		v := l.virtual()
		var tm *Timer
		wait := time.Second
		if len(l.q) > 0 {
			if !l.q[0].at.After(v) {
				tm = heap.Pop(&l.q).(*Timer)
				if tm.at.After(l.now) {
					l.now = tm.at
				}
			} else if w := time.Duration(float64(l.q[0].at.Sub(v)) / l.speed); w < wait {
				wait = w
			}
		}
		l.mu.Unlock()
		if tm != nil {
			if !tm.dead {
				tm.f()
			}
			continue
		}
		t := time.NewTimer(wait)
		select {
		case <-t.C:
		case <-l.wake:
		}
		t.Stop()
	}
}

func (l *Loop) Stop() {
	l.mu.Lock()
	l.stopped = true
	l.mu.Unlock()
	select {
	case l.wake <- struct{}{}:
	default:
	}
}

// Wait returns once Run has ended.
func (l *Loop) Wait() { <-l.done }
