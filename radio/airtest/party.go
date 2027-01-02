package airtest

import (
	"math/rand"
	"net"
	"sync"
	"testing"
	"time"
)

// Party stands in for any number of radios on one channel: each station
// hears the sum of what all the others are sending, so two that transmit at
// once spoil each other's frames for everyone else, as on the air.
type Party struct {
	ln    net.Listener
	mu    sync.Mutex
	conn  []net.Conn
	sent  [][]byte // audio each station has sent that has not been played yet
	noise float64
	hiss  float64 // above 0, the receivers' squelch is open: the noise of an empty channel
	keyed []int   // for how many more steps each station still counts as transmitting
	stop  chan struct{}
	runs  []Run
	quiet []int // for how many steps each station has sent no sound
	deaf  map[[2]int]bool
	worse map[int]float64
}

// Hide makes two stations, by the order they connected, out of each other's
// reach. Both still spoil what a third hears if they transmit at once.
func (w *Party) Hide(a, b int) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.deaf == nil {
		w.deaf = map[[2]int]bool{}
	}
	w.deaf[[2]int{a, b}], w.deaf[[2]int{b, a}] = true, true
}

// SetNoiseAt gives one station a noise of its own.
func (w *Party) SetNoiseAt(s int, noise float64) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.worse == nil {
		w.worse = map[int]float64{}
	}
	w.worse[s] = noise
}

// Here says how many stations have connected.
func (w *Party) Here() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return len(w.conn)
}

// Run is one stretch of sound from one station, in the order they connected.
type Run struct {
	From       int
	Start, End time.Time
}

// Runs gives every stretch of sound so far. A pause under 0.3 s does not end one.
func (w *Party) Runs() []Run {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]Run(nil), w.runs...)
}

// note keeps the record that Runs gives (under mu).
func (w *Party) note(s int, sound bool, at time.Time) {
	if !sound {
		w.quiet[s]++
		return
	}
	if w.quiet[s] > 30 {
		w.runs = append(w.runs, Run{From: s, Start: at})
	}
	w.quiet[s] = 0
	for i := len(w.runs) - 1; i >= 0; i-- {
		if w.runs[i].From == s {
			w.runs[i].End = at.Add(10 * time.Millisecond)
			return
		}
	}
}

// SetHiss opens the squelch of every receiver: with nobody transmitting it
// hears noise this loud, and a carrier silences it.
func (w *Party) SetHiss(rms float64) {
	w.mu.Lock()
	w.hiss = rms
	w.mu.Unlock()
}

func NewParty(t testing.TB, noise float64) *Party {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	w := &Party{ln: ln, noise: noise, stop: make(chan struct{})}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			w.mu.Lock()
			slot := len(w.conn)
			w.conn = append(w.conn, c)
			w.sent = append(w.sent, nil)
			w.keyed = append(w.keyed, 0)
			w.quiet = append(w.quiet, 1000)
			w.mu.Unlock()
			go func() {
				b := make([]byte, 4096)
				for {
					n, err := c.Read(b)
					if err != nil {
						w.mu.Lock()
						w.conn[slot] = nil
						w.mu.Unlock()
						return
					}
					w.mu.Lock()
					if len(w.sent[slot]) < 1<<20 {
						w.sent[slot] = append(w.sent[slot], b[:n]...)
					}
					w.mu.Unlock()
				}
			}()
		}
	}()
	go func() {
		rng := rand.New(rand.NewSource(1))
		tick := time.NewTicker(10 * time.Millisecond)
		defer tick.Stop()
		next := time.Now()
		for {
			select {
			case <-w.stop:
				return
			case <-tick.C:
			}
			for time.Now().After(next) {
				next = next.Add(10 * time.Millisecond)
				w.mu.Lock()
				chunk := make([][480]int, len(w.conn))
				for s := range w.conn {
					n := min(960, len(w.sent[s])) &^ 1
					for j := 0; j < n; j += 2 {
						chunk[s][j/2] = int(int16(uint16(w.sent[s][j]) | uint16(w.sent[s][j+1])<<8))
					}
					w.sent[s] = w.sent[s][n:]
					// The modem gives audio all the time, zeros while it does not
					// transmit, so its transmitter counts as keyed from the first
					// sound to a little after the last.
					w.keyed[s]--
					sound := false
					for _, v := range chunk[s] {
						if v != 0 {
							w.keyed[s], sound = 10, true
							break
						}
					}
					w.note(s, sound, next)
				}
				for i, c := range w.conn {
					if c == nil {
						continue
					}
					out := make([]byte, 960)
					noise := w.noise
					if w.hiss > 0 {
						noise = w.hiss
						for s := range w.keyed {
							if s != i && w.keyed[s] > 0 && !w.deaf[[2]int{s, i}] {
								noise = w.noise
							}
						}
					}
					if v, ok := w.worse[i]; ok {
						noise = v
					}
					for j := 0; j < 480; j++ {
						v := int(rng.NormFloat64() * noise)
						for s := range chunk {
							if s != i && !w.deaf[[2]int{s, i}] {
								v += chunk[s][j]
							}
						}
						v = max(-32768, min(32767, v))
						out[2*j], out[2*j+1] = byte(v), byte(v>>8)
					}
					c.SetWriteDeadline(time.Now().Add(time.Second))
					c.Write(out)
				}
				w.mu.Unlock()
			}
		}
	}()
	t.Cleanup(func() { close(w.stop); ln.Close() })
	return w
}

// Addr is what a modem is given in place of a sound card.
func (w *Party) Addr() string { return "tcp:" + w.ln.Addr().String() }
