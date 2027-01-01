package gps

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"time"
)

// Garmin's USB receivers, such as the GPS 18x USB, do not act as a serial port
// and do not send NMEA. They speak Garmin's own protocol, from the "Garmin
// Device Interface Specification" and the "GPS 18x Technical Specifications".
// Unlike other receivers they say nothing until they are asked.

// garminLink carries packets to and from one. Next waits a few seconds at
// most, and then gives errQuiet.
type garminLink interface {
	Send(layer byte, id uint16, data []byte) error
	Next() (layer byte, id uint16, data []byte, err error)
	Close()
}

// Trace, if set before Start, is told each step of talking to a Garmin
// receiver. Places are not in it. It is for finding faults.
var Trace func(string)

func trace(f string, a ...any) {
	if Trace != nil {
		Trace(fmt.Sprintf(f, a...))
	}
}

var errQuiet = errors.New("nothing came")

const (
	garminUSB = 0  // layers: the USB connection itself,
	garminApp = 20 // and what goes over it

	garminReady   = 2 // ids: read the other pipe now
	garminStart   = 5 // start a session
	garminStarted = 6
	garminCommand = 10
	garminPVT     = 51 // place, speed and time, once a second
	garminSats    = 114

	garminSendPVT = 49 // a command
	garminHead    = 12
	garminMost    = 4096

	retry = 2500 * time.Millisecond // before asking again

	garminExact = 40 // metres: the worst error taken, as the receiver sees it
)

// garmin talks to a receiver until it fails or falls silent. session tells
// that the link is a bare one, where a session has to be started first.
func (r *Receiver) garmin(l garminLink, session bool) error {
	r.begin("your Garmin GPS")
	r.lost("Waiting for it to answer.")
	ask := func() error {
		if session {
			return l.Send(garminUSB, garminStart, nil)
		}
		return l.Send(garminApp, garminCommand, []byte{garminSendPVT, 0})
	}
	gone := errors.New("The Garmin GPS was unplugged, or stopped working. Looking for it again.")
	if ask() != nil {
		return gone
	}
	heard, asked := time.Now(), time.Now()
	sats, seen := 0, 0
	for !r.stopped() {
		layer, id, data, err := l.Next()
		if err == nil {
			trace("Packet: layer %d, number %d, %d bytes", layer, id, len(data))
		}
		switch {
		case err == errQuiet:
			if time.Since(heard) > silent {
				return errors.New("The Garmin GPS is plugged in but does not answer. Unplug it and plug it in again. Another program may be using it.")
			}
			if time.Since(asked) > retry {
				asked = time.Now()
				if ask() != nil {
					return gone
				}
			}
			continue
		case r.stopped():
			return nil
		case err != nil:
			return gone
		case layer == garminUSB && id == garminStarted:
			session = false
			if ask() != nil {
				return gone
			}
			heard = time.Now()
		case layer == garminApp && id == garminSats:
			sats, seen = garminSatellites(data)
		case layer == garminApp && id == garminPVT:
			heard = time.Now()
			f, exact, ok := garminFix(data)
			f.Sats, f.At = sats, heard
			switch {
			case !ok:
				s := "It is looking for satellites. That can take some minutes, and it needs a clear view of the sky."
				if seen > 0 {
					s += fmt.Sprintf(" It sees %d so far.", seen)
				}
				r.lost(s)
			case !exact:
				r.lost("Its place is not exact enough yet. It needs a clear view of the sky.")
			default:
				r.got(f, settle)
			}
		}
	}
	return nil
}

// garminFix reads a D800 record: height, three errors, the kind of fix, time
// of week, latitude and longitude in radians, speeds east, north and up, and
// what to add to the height to have it above sea level.
func garminFix(b []byte) (f Fix, exact, ok bool) {
	if len(b) < 64 {
		return f, false, false
	}
	f32 := func(i int) float64 { return float64(math.Float32frombits(binary.LittleEndian.Uint32(b[i:]))) }
	f64 := func(i int) float64 { return math.Float64frombits(binary.LittleEndian.Uint64(b[i:])) }
	if kind := binary.LittleEndian.Uint16(b[16:]); kind < 2 || kind > 5 {
		return f, false, false
	}
	f = Fix{Lat: f64(26) * 180 / math.Pi, Lon: f64(34) * 180 / math.Pi, Speed: -1, Course: -1, Alt: f32(0) + f32(54)}
	if !(math.Abs(f.Lat) <= 90 && math.Abs(f.Lon) <= 180) || f.Lat == 0 && f.Lon == 0 {
		return f, false, false
	}
	east, north := f32(42), f32(46)
	if v := math.Hypot(east, north); v < 1000 {
		f.Speed = v
		if v > .3 {
			f.Course = math.Mod(math.Atan2(east, north)*180/math.Pi+360, 360)
		}
	}
	if !(math.Abs(f.Alt) < 1e5) {
		f.Alt = math.NaN()
	}
	return f, f32(8) <= garminExact, true // not true of NaN either
}

// garminSatellites counts those used and those heard. Each of the 12 takes 7
// bytes: number, strength, height, direction and status.
func garminSatellites(b []byte) (used, heard int) {
	for ; len(b) >= 7; b = b[7:] {
		if s := binary.LittleEndian.Uint16(b[1:]); b[0] == 0 || b[0] > 200 || s == 0 || s == 0xFFFF {
			continue
		}
		heard++
		if b[6]&4 != 0 {
			used++
		}
	}
	return used, heard
}

// pipes are the bare USB pipes. A receiver sends on the interrupt one, until
// it says that there is more on the bulk one, which ends with an empty read.
type pipes interface {
	Write([]byte) error
	Interrupt([]byte) (int, error)
	Bulk([]byte) (int, error)
	Most() int // bytes to a USB packet going out
	Close()
}

type usbLink struct {
	pipes
	bulk bool
	in   []byte
}

func (l *usbLink) Send(layer byte, id uint16, data []byte) error {
	b := make([]byte, garminHead, garminHead+len(data))
	b[0] = layer
	binary.LittleEndian.PutUint16(b[4:], id)
	binary.LittleEndian.PutUint32(b[8:], uint32(len(data)))
	b = append(b, data...)
	if err := l.Write(b); err != nil {
		return err
	}
	if m := l.Most(); m > 0 && len(b)%m == 0 {
		return l.Write(nil) // or the receiver waits for the rest
	}
	return nil
}

func (l *usbLink) Next() (byte, uint16, []byte, error) {
	buf := make([]byte, garminMost)
	for {
		if len(l.in) >= garminHead {
			size := int(binary.LittleEndian.Uint32(l.in[8:]))
			if size > garminMost || size < 0 {
				l.in = nil // not a packet: start afresh with the next
			} else if n := garminHead + size; len(l.in) >= n {
				p := l.in[:n]
				l.in = l.in[n:]
				layer, id := p[0], binary.LittleEndian.Uint16(p[4:])
				if layer == garminUSB && id == garminReady {
					l.bulk = true
					continue
				}
				return layer, id, p[garminHead:], nil
			}
		}
		read := l.Interrupt
		if l.bulk {
			read = l.Bulk
		}
		n, err := read(buf)
		if err != nil {
			l.in, l.bulk = nil, false // what was cut short will not be finished
			return 0, 0, nil, err
		}
		if n == 0 {
			if l.bulk {
				l.bulk = false
				continue
			}
			time.Sleep(50 * time.Millisecond)
			return 0, 0, nil, errQuiet
		}
		l.in = append(l.in, buf[:n]...)
	}
}

// ttyLink is what Linux makes of one: its garmin_gps module starts the session
// and wraps every packet as on Garmin's serial cables.
type ttyLink struct {
	p   rwPort
	in  []byte
	dle bool
}

type rwPort interface {
	serialPort
	Write([]byte) (int, error)
}

const (
	etx = 3
	ack = 6
	dle = 16
)

// garminWrap puts a packet between DLE and DLE ETX, with its checksum. A DLE
// inside is doubled.
func garminWrap(id byte, data []byte) []byte {
	in := append([]byte{id, byte(len(data))}, data...)
	sum := byte(0)
	for _, c := range in {
		sum -= c
	}
	in = append(in, sum)
	out := []byte{dle, id}
	for _, c := range in[1:] {
		out = append(out, c)
		if c == dle {
			out = append(out, dle)
		}
	}
	return append(out, dle, etx)
}

func (l *ttyLink) Send(_ byte, id uint16, data []byte) error {
	_, err := l.p.Write(garminWrap(byte(id), data))
	return err
}

func (l *ttyLink) Close() { l.p.Close() }

func (l *ttyLink) Next() (byte, uint16, []byte, error) {
	buf := make([]byte, 1)
	for end := time.Now().Add(retry); time.Now().Before(end); {
		n, err := l.p.Read(buf)
		if err != nil {
			return 0, 0, nil, err
		}
		if n == 0 {
			continue
		}
		c := buf[0]
		if !l.dle {
			if c == dle {
				l.dle = true
			} else if len(l.in) < 300 {
				l.in = append(l.in, c)
			}
			continue
		}
		l.dle = false
		switch c {
		case dle:
			l.in = append(l.in, c)
			continue
		default: // the start of a packet
			l.in = append(l.in[:0], c)
			continue
		case etx:
		}
		p := l.in
		l.in = nil
		sum := byte(0)
		for _, c := range p {
			sum += c
		}
		if len(p) < 3 || sum != 0 || int(p[1]) != len(p)-3 {
			continue
		}
		if p[0] == ack {
			continue
		}
		// The module holds the next one back until this one is acknowledged.
		if err := l.Send(0, ack, []byte{p[0], 0}); err != nil {
			return 0, 0, nil, err
		}
		return garminApp, uint16(p[0]), p[2 : len(p)-1], nil
	}
	return 0, 0, nil, errQuiet
}
