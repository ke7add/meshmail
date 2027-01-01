package gps

import (
	"math"
	"strconv"
	"strings"
	"time"
)

// Fix is one place from a receiver.
type Fix struct {
	Lat, Lon float64   // degrees, WGS 84, north and east positive
	Speed    float64   // metres a second; below 0 if not known
	Course   float64   // degrees from true north; below 0 if not known
	Alt      float64   // metres above sea level; NaN if not known
	Sats     int       // satellites used; 0 if not known
	HDOP     float64   // how well they are spread, 1 is good; 0 if not known
	At       time.Time // when this computer had it, by its own clock
}

// maxHDOP is the worst spread of satellites taken. Above it a place can be
// tens of metres off.
const maxHDOP = 5

// decoder makes fixes out of NMEA 0183, what nearly every receiver speaks. RMC
// has the place, speed and course; GGA has the height and how good it all is.
// The receiver's own date is not used: in old ones it is 1,024 weeks off.
type decoder struct {
	gga    Fix
	ggaAt  time.Time
	ggaOK  bool
	rmcAt  time.Time
	inView map[string]int // by constellation
}

// fields takes a line apart if it is whole. Anything else gives nil: cut
// lines, noise, and what comes in at the wrong speed.
func fields(line string) []string {
	line = strings.TrimRight(line, "\r\n")
	if i := strings.LastIndexByte(line, '$'); i < 0 {
		return nil
	} else {
		line = line[i+1:]
	}
	body, sum, ok := strings.Cut(line, "*")
	if !ok || len(body) < 6 || len(sum) != 2 {
		return nil
	}
	want, err := strconv.ParseUint(sum, 16, 8)
	got := byte(0)
	for i := 0; i < len(body); i++ {
		got ^= body[i]
	}
	if err != nil || got != byte(want) {
		return nil
	}
	return strings.Split(body, ",")
}

// line takes one line. whole tells that it was NMEA at all. fix is set when it
// completes a place worth using, and lost when the receiver says it has none.
func (d *decoder) line(s string, now time.Time) (fix *Fix, whole, lost bool) {
	f := fields(s)
	if f == nil {
		return nil, false, false
	}
	if len(f[0]) != 5 {
		return nil, true, false // a maker's own sentence
	}
	switch f[0][2:] {
	case "GSV":
		if len(f) > 3 {
			if n, err := strconv.Atoi(f[3]); err == nil {
				if d.inView == nil {
					d.inView = map[string]int{}
				}
				d.inView[f[0][:2]] = n
			}
		}
	case "GGA":
		if len(f) < 10 {
			break
		}
		g := Fix{Speed: -1, Course: -1, Alt: math.NaN(), At: now}
		g.Sats, _ = strconv.Atoi(f[7])
		g.HDOP = number(f[8], 0)
		// 1 to 5 are satellite fixes. 6 is guessed from the last one, 7 typed
		// in, 8 made up.
		d.ggaAt, d.ggaOK = now, len(f[6]) == 1 && f[6] >= "1" && f[6] <= "5" && g.HDOP <= maxHDOP
		if d.ggaOK {
			g.Alt = number(f[9], math.NaN())
			d.ggaOK = place(&g, f[2:6])
		}
		d.gga = g
		if !d.ggaOK {
			return nil, true, true
		}
		if now.Sub(d.rmcAt) > 5*time.Second { // a receiver that sends no RMC
			return &g, true, false
		}
	case "RMC":
		if len(f) < 9 {
			break
		}
		d.rmcAt = now
		r := Fix{Alt: math.NaN(), At: now}
		mode := "A" // missing in old receivers
		if len(f) > 12 && f[12] != "" {
			mode = f[12]
		}
		if f[2] != "A" || !strings.Contains("ADFRP", mode) || !place(&r, f[3:7]) {
			return nil, true, true
		}
		if now.Sub(d.ggaAt) < 3*time.Second {
			if !d.ggaOK {
				return nil, true, true
			}
			r.Alt, r.Sats, r.HDOP = d.gga.Alt, d.gga.Sats, d.gga.HDOP
		}
		r.Speed, r.Course = -1, number(f[8], -1)
		if v := number(f[7], -1); v >= 0 {
			r.Speed = v * 1852 / 3600
		}
		if r.Course > 360 {
			r.Course = -1
		}
		return &r, true, false
	}
	return nil, true, false
}

func (d *decoder) satellites() (n int) {
	for _, k := range d.inView {
		n += k
	}
	return n
}

func number(s string, none float64) float64 {
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsInf(v, 0) || math.IsNaN(v) {
		return none
	}
	return v
}

// place reads latitude, N or S, longitude, E or W. Degrees and minutes are run
// together: 4403.4938 is 44 degrees and 3.4938 minutes.
func place(x *Fix, f []string) bool {
	one := func(s, end, plus, minus string, most float64) (float64, bool) {
		v := number(s, -1)
		deg := math.Floor(v / 100)
		min := v - deg*100
		v = deg + min/60
		if deg < 0 || min >= 60 || v > most || end != plus && end != minus {
			return 0, false
		}
		if end == minus {
			v = -v
		}
		return v, true
	}
	var a, b bool
	x.Lat, a = one(f[0], f[1], "N", "S", 90)
	x.Lon, b = one(f[2], f[3], "E", "W", 180)
	return a && b && (x.Lat != 0 || x.Lon != 0)
}
