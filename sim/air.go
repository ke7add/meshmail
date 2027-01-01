// Package sim is a pretend radio channel. It copies what matters about FM
// data: airtime, one talker at a time, collisions, range and lost frames.
package sim

import (
	"math"
	"math/rand"
	"time"

	"meshmail/core"
)

// Site describes where an antenna is. Height decides how far it reaches.
type Site struct {
	X, Y   float64 // km
	Height int     // 0 ground, 1 hill, 2 mountain top
}

// How far two antennas reach each other, in km, by their heights added up.
var reach = [5]float64{8, 25, 30, 45, 80}

func SNR(a, b Site) (float64, bool) {
	r := reach[a.Height+b.Height]
	if a.Height+b.Height == 2 && a.Height != b.Height {
		r = 45 // ground station to mountain top
	}
	d := math.Hypot(a.X-b.X, a.Y-b.Y)
	if d > r {
		return 0, false
	}
	return 11 + 25*(1-d/r), true
}

type Air struct {
	L     *core.Loop
	Loss  float64 // extra share of frames lost everywhere, 0 to 1
	rng   *rand.Rand
	bands map[string][]*Radio
	Tap   func(band string, data []byte) // sees every transmission
	// Totals
	Frames, Collisions int
	Airtime            time.Duration
}

func NewAir(l *core.Loop, seed int64) *Air {
	return &Air{L: l, rng: rand.New(rand.NewSource(seed)), bands: map[string][]*Radio{}}
}

type sending struct {
	near []*Radio
	from *Radio
	hit  map[*Radio]float64 // strongest other signal at each listener
	deaf map[*Radio]bool    // listeners that were transmitting
}

// Radio is a simulated radio and modem in one. It implements core.Modem.
type Radio struct {
	air    *Air
	band   string
	site   Site
	wide   bool
	rx     func(core.Rx)
	cur    *sending
	hears  int // transmissions in range right now
	off    bool
	OnBusy func(bool)
	Slow   int // its frames take this many times as long, as on HF
}

func (a *Air) Radio(band string, s Site, wide bool) *Radio {
	r := &Radio{air: a, band: band, site: s, wide: wide}
	for _, o := range a.bands[band] {
		if o.cur != nil && r.inRange(o) {
			// It hears a transmission already under way, but too late to read it.
			r.hears++
			o.cur.near = append(o.cur.near, r)
			o.cur.deaf[r] = true
		}
	}
	a.bands[band] = append(a.bands[band], r)
	return r
}

func (r *Radio) inRange(o *Radio) bool { _, ok := SNR(r.site, o.site); return ok }

// Close takes the radio off the air.
func (r *Radio) Close() {
	r.off = true
	l := r.air.bands[r.band]
	for i, o := range l {
		if o == r {
			r.air.bands[r.band] = append(append([]*Radio(nil), l[:i]...), l[i+1:]...)
		}
	}
}

func (r *Radio) CanWide() bool               { return r.wide }
func (r *Radio) SetReceiver(f func(core.Rx)) { r.rx = f }
func (r *Radio) Busy() bool                  { return r.cur != nil || r.hears > 0 }
func (r *Radio) change(d int) {
	was := r.Busy()
	r.hears += d
	if r.OnBusy != nil && r.Busy() != was {
		r.OnBusy(r.Busy())
	}
}

func (r *Radio) Send(data []byte, wide bool, done func()) {
	a := r.air
	if r.off || r.cur != nil {
		a.L.After(time.Second, done)
		return
	}
	wide = wide && r.wide
	d := core.Airtime(len(data), wide) * time.Duration(max(1, r.Slow))
	s := &sending{from: r, hit: map[*Radio]float64{}, deaf: map[*Radio]bool{}}
	r.cur = s
	a.Frames++
	if a.Tap != nil {
		a.Tap(r.band, data)
	}
	a.Airtime += d
	for _, o := range a.bands[r.band] {
		if o == r {
			continue
		}
		mine, ok := SNR(r.site, o.site)
		if !ok {
			// Too far to hear each other, but listeners between may hear both.
			continue
		}
		s.near = append(s.near, o)
		if o.cur != nil {
			s.deaf[o] = true
			if o.inRange(r) {
				o.cur.deaf[r] = true
			}
		}
		for _, p := range a.bands[r.band] {
			if p != r && p != o && p.cur != nil {
				if theirs, ok := SNR(p.site, o.site); ok {
					s.hit[o] = max(s.hit[o], theirs)
					p.cur.hit[o] = max(p.cur.hit[o], mine)
				}
			}
		}
		o.change(1)
	}
	buf := append([]byte(nil), data...)
	a.L.After(d, func() {
		r.cur = nil
		for _, o := range s.near {
			o.change(-1)
			if o.off || o.rx == nil || s.deaf[o] || r.off {
				continue
			}
			snr, _ := SNR(r.site, o.site)
			if h := s.hit[o]; h > 0 && snr < h+10 {
				a.Collisions++
				continue
			}
			need := 8.0
			if wide {
				if !o.wide {
					continue
				}
				need = 13
			}
			p := 1 / (1 + math.Exp(-(snr-need)/1.2)) * (1 - a.Loss)
			if a.rng.Float64() < p {
				rx := core.Rx{Data: buf, SNR: snr + a.rng.NormFloat64(), Wide: wide}
				o := o
				a.L.After(0, func() {
					if !o.off {
						o.rx(rx)
					}
				})
			}
		}
		done()
	})
}
