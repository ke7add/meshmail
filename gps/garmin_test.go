package gps

import (
	"encoding/binary"
	"errors"
	"math"
	"strings"
	"sync"
	"testing"
	"time"
)

// pvt makes the record a GPS 18x USB sends once a second.
func pvt(kind uint16, lat, lon, alt, msl, east, north, err float64) []byte {
	b := make([]byte, 64)
	f32 := func(i int, v float64) { binary.LittleEndian.PutUint32(b[i:], math.Float32bits(float32(v))) }
	f64 := func(i int, v float64) { binary.LittleEndian.PutUint64(b[i:], math.Float64bits(v)) }
	f32(0, alt)
	f32(8, err)
	binary.LittleEndian.PutUint16(b[16:], kind)
	f64(26, lat*math.Pi/180)
	f64(34, lon*math.Pi/180)
	f32(42, east)
	f32(46, north)
	f32(54, msl)
	return b
}

func sats() []byte {
	var b []byte
	for i := 0; i < 12; i++ {
		s := []byte{byte(i + 1), 0x10, 0x27, 40, 0, 0, 5}
		switch i {
		case 9:
			s[6] = 1 // heard, not used
		case 10:
			s[1], s[2] = 0, 0
		case 11:
			s[0] = 0
		}
		b = append(b, s...)
	}
	return b
}

func usb(layer byte, id uint16, data []byte) []byte {
	b := make([]byte, 12)
	b[0], b[4], b[8] = layer, byte(id), byte(len(data))
	return append(b, data...)
}

func TestGarminFix(t *testing.T) {
	f, exact, ok := garminFix(pvt(5, 44.05823, -121.31531, 1084.9, 20.3, 10, 0, 4.2))
	if !ok || !exact || !near(f.Lat, 44.05823, 1e-9) || !near(f.Lon, -121.31531, 1e-9) || !near(f.Alt, 1105.2, .01) || !near(f.Speed, 10, .001) || !near(f.Course, 90, .001) {
		t.Errorf("%+v %v %v", f, exact, ok)
	}
	if f, _, _ := garminFix(pvt(3, 44, -121, 0, 0, -5, 5, 4)); !near(f.Course, 315, .01) {
		t.Error(f.Course)
	}
	if f, _, _ := garminFix(pvt(3, 44, -121, 0, 0, .1, .1, 4)); f.Course >= 0 {
		t.Error("a course while standing still")
	}
	if _, exact, ok := garminFix(pvt(2, 44, -121, 0, 0, 0, 0, 90)); !ok || exact {
		t.Error("90 metres taken for exact")
	}
	for what, b := range map[string][]byte{"no fix": pvt(1, 44, -121, 0, 0, 0, 0, 4), "failed check": pvt(0, 44, -121, 0, 0, 0, 0, 4),
		"no number": pvt(3, math.NaN(), -121, 0, 0, 0, 0, 4), "off the earth": pvt(3, 120, -121, 0, 0, 0, 0, 4), "short": pvt(3, 44, -121, 0, 0, 0, 0, 4)[:60]} {
		if _, _, ok := garminFix(b); ok {
			t.Error("took ", what)
		}
	}
	if used, heard := garminSatellites(sats()); used != 9 || heard != 10 {
		t.Error(used, heard)
	}
}

// unit is a pretend GPS 18x USB. It says nothing until a session is started
// and its place asked for, loses the first request, hands over packets in
// pieces of 64 bytes, and sends its satellites on the bulk pipe.
type unit struct {
	mu        sync.Mutex
	starts    int
	on        bool
	intr, blk [][]byte
	sent      [][]byte
	gone      bool
}

func (u *unit) Most() int { return 14 } // so that the request for places needs an empty one after it
func (u *unit) Close()    {}

func (u *unit) Write(b []byte) error {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.sent = append(u.sent, append([]byte{}, b...))
	switch {
	case len(b) == 12 && b[0] == 0 && b[4] == 5:
		if u.starts++; u.starts > 1 {
			u.intr = append(u.intr, usb(0, 6, []byte{1, 2, 3, 4}))
		}
	case len(b) == 14 && b[0] == 20 && b[4] == 10 && b[12] == 49:
		u.on = true
	}
	return nil
}

func (u *unit) take(q *[][]byte, b []byte) (int, error) {
	time.Sleep(time.Millisecond)
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.gone {
		return 0, errors.New("unplugged")
	}
	if len(*q) == 0 {
		return 0, errQuiet
	}
	n := copy(b, (*q)[0])
	*q = (*q)[1:]
	return n, nil
}

func (u *unit) Interrupt(b []byte) (int, error) {
	u.mu.Lock()
	if u.on && len(u.intr) == 0 {
		p, s := usb(20, 51, pvt(3, 44.05823, -121.31531, 1000, 105, 0, 0, 3)), usb(20, 114, sats())
		u.intr = append(u.intr, p[:64], p[64:], usb(0, 2, nil))
		u.blk = append(u.blk, s[:64], s[64:], nil)
	}
	u.mu.Unlock()
	return u.take(&u.intr, b)
}

func (u *unit) Bulk(b []byte) (int, error) { return u.take(&u.blk, b) }

func TestGarminTalk(t *testing.T) {
	u := &unit{}
	r := &Receiver{quit: make(chan struct{}), done: make(chan struct{})}
	end := make(chan error, 1)
	go func() { end <- r.garmin(&usbLink{pipes: u}, true) }()
	v := wait(t, r, "placed", func(v View) bool { return v.OK && v.Sats > 0 })
	if !near(v.Lat, 44.05823, 1e-7) || v.Sats != 9 {
		t.Errorf("%+v", v)
	}
	u.mu.Lock()
	if n := len(u.sent); u.starts != 2 || n != 4 || len(u.sent[n-1]) != 0 {
		t.Errorf("%d starts, sent % x", u.starts, u.sent)
	}
	u.gone = true
	u.mu.Unlock()
	if err := <-end; err == nil || !strings.Contains(err.Error(), "unplugged") {
		t.Error(err)
	}
}

func TestGarminSilent(t *testing.T) {
	defer func(d time.Duration) { silent = d }(silent)
	silent = 100 * time.Millisecond
	r := &Receiver{quit: make(chan struct{}), done: make(chan struct{})}
	u := &unit{starts: -1000}
	if err := r.garmin(&usbLink{pipes: u}, true); err == nil || !strings.Contains(err.Error(), "does not answer") {
		t.Error(err)
	}
}
