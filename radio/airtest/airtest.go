// Package airtest stands in for radios and the air between them in tests.
// It is not part of the Meshmail program.
package airtest

import (
	"math"
	"math/rand"
	"net"
	"os"
	"strconv"
	"sync"
	"testing"
	"time"
)

// Wire stands in for two radios and the air between them. Each modem
// connects with "-d tcp:" and must get a steady 48 kHz stream, so every 10 ms
// each side is sent what the other transmitted, or silence, plus a little hiss.
type Wire struct {
	ln    net.Listener
	mu    sync.Mutex
	side  [2]net.Conn
	buf   [2][]byte // audio waiting to be heard by side i
	noise float64
	Drift float64       // parts per million by which the two sound cards' clocks differ
	Over  float64       // above 0, both radios distort loud transmit audio: the level where they limit
	Gain  float64       // the radios' microphone gain ahead of that limit
	MaxTx time.Duration // above 0, a transmission is drowned in noise after this long
	run   [2]int
	quiet [2]int
	cut   bool // nothing gets through, as when a radio is off
	stop  chan struct{}
}

func New(t testing.TB, noise float64) *Wire {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	if v, err := strconv.ParseFloat(os.Getenv("MESHMAIL_TEST_NOISE"), 64); err == nil {
		noise = v // try the same tests on a weak link
	}
	w := &Wire{ln: ln, noise: noise, stop: make(chan struct{})}
	go func() {
		for i := 0; ; i = (i + 1) % 2 {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			w.mu.Lock()
			slot := i
			for j := range w.side {
				if w.side[j] == nil {
					slot = j
				}
			}
			w.side[slot] = c
			w.mu.Unlock()
			go func() {
				b := make([]byte, 4096)
				var odd []byte   // half a sample left over from the last read
				var prev float64 // the last sample, to slide between
				pos := 0.0       // where the next output sample falls, in input samples
				for {
					n, err := c.Read(b)
					if err != nil {
						w.mu.Lock()
						if w.side[slot] == c {
							w.side[slot] = nil
						}
						w.mu.Unlock()
						return
					}
					in := append(odd, b[:n]...)
					odd = append([]byte(nil), in[len(in)&^1:]...)
					in = in[:len(in)&^1]
					out := in
					if w.Drift != 0 {
						// The listener's clock runs fast or slow against the sender's.
						step := 1 + w.Drift*1e-6
						if slot == 1 {
							step = 1 / step
						}
						out = make([]byte, 0, len(in)+8)
						for i := 0; i < len(in); i += 2 {
							cur := float64(int16(uint16(in[i]) | uint16(in[i+1])<<8))
							for pos < 1 {
								v := int(math.Round(prev + (cur-prev)*pos))
								out = append(out, byte(v), byte(v>>8))
								pos += step
							}
							pos--
							prev = cur
						}
					}
					if w.Over > 0 {
						// A transmitter limits its deviation, so loud audio is squashed.
						sq := make([]byte, len(out))
						for i := 0; i+1 < len(out); i += 2 {
							v := float64(int16(uint16(out[i]) | uint16(out[i+1])<<8))
							x := int(math.Round(w.Over * math.Tanh(v*w.Gain/w.Over)))
							sq[i], sq[i+1] = byte(x), byte(x>>8)
						}
						out = sq
					}
					w.mu.Lock()
					if !w.cut && len(w.buf[1-slot]) < 1<<20 {
						w.buf[1-slot] = append(w.buf[1-slot], out...)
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
				for i, c := range w.side {
					out := make([]byte, 960)
					n := copy(out, w.buf[i])
					n -= n % 2
					w.buf[i] = w.buf[i][n:]
					loud := false
					for j := 0; j+1 < n && !loud; j += 2 {
						v := int(int16(uint16(out[j]) | uint16(out[j+1])<<8))
						loud = v > 1500 || v < -1500
					}
					// Audio arrives in bursts, so only a real pause ends a transmission.
					if loud {
						if w.run[i] > 0 {
							w.run[i] += w.quiet[i] // a gap inside one transmission
						}
						w.run[i]++
						w.quiet[i] = 0
					} else if w.quiet[i]++; w.quiet[i] > 15 {
						w.run[i] = 0
					}
					if w.MaxTx > 0 && time.Duration(w.run[i])*10*time.Millisecond > w.MaxTx {
						// The rest of the transmission is lost under a burst of noise.
						for j := 0; j < 960; j += 2 {
							v := int(rng.NormFloat64() * 9000)
							v = max(-32768, min(32767, v))
							out[j], out[j+1] = byte(v), byte(v>>8)
						}
					}
					for j := 0; j < 960; j += 2 {
						v := int(int16(uint16(out[j]) | uint16(out[j+1])<<8))
						v += int(rng.NormFloat64() * w.noise)
						v = max(-32768, min(32767, v))
						out[j], out[j+1] = byte(v), byte(v>>8)
					}
					if c != nil {
						c.SetWriteDeadline(time.Now().Add(time.Second))
						c.Write(out)
					}
				}
				w.mu.Unlock()
			}
		}
	}()
	t.Cleanup(func() { close(w.stop); ln.Close() })
	return w
}

// Addr is what a modem is given in place of a sound card.
func (w *Wire) Addr() string { return "tcp:" + w.ln.Addr().String() }

// SetNoise changes how loud the hiss is from now on.
func (w *Wire) SetNoise(n float64) {
	w.mu.Lock()
	w.noise = n
	w.mu.Unlock()
}

// SetCut stops everything getting through, as when a radio is off.
func (w *Wire) SetCut(on bool) {
	w.mu.Lock()
	w.cut = on
	w.mu.Unlock()
}
