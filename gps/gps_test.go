package gps

import (
	"bufio"
	"fmt"
	"math"
	"net"
	"strings"
	"testing"
	"time"
)

// say adds the checksum.
func say(body string) string {
	x := byte(0)
	for i := 0; i < len(body); i++ {
		x ^= body[i]
	}
	return fmt.Sprintf("$%s*%02X\r\n", body, x)
}

func near(a, b, by float64) bool { return math.Abs(a-b) <= by }

func TestNMEA(t *testing.T) {
	now := time.Now()
	gga := say("GNGGA,123519.00,4403.49380,N,12118.91860,W,1,12,0.8,1105.4,M,-20.1,M,,")
	rmc := say("GNRMC,123519.00,A,4403.49380,N,12118.91860,W,022.4,084.4,010127,,,A,V")
	var d decoder
	if f, whole, lost := d.line(rmc, now); f == nil || !whole || lost || !math.IsNaN(f.Alt) {
		t.Fatal("RMC alone is enough for a place")
	}
	d.line(gga, now)
	f, _, _ := d.line(rmc, now)
	if f == nil || !near(f.Lat, 44.05823, 1e-6) || !near(f.Lon, -121.31531, 1e-6) || f.Sats != 12 || f.Alt != 1105.4 || !near(f.Speed, 11.52, .01) || f.Course != 84.4 {
		t.Fatalf("%+v", f)
	}
	// A receiver without RMC.
	d = decoder{}
	if f, _, _ := d.line(gga, now); f == nil || f.Speed >= 0 {
		t.Errorf("%+v", f)
	}
	// South and east.
	d = decoder{}
	if f, _, _ := d.line(say("GPRMC,000000,A,3352.000,S,15112.600,E,,,010127,,"), now); f == nil || !near(f.Lat, -33.866667, 1e-6) || !near(f.Lon, 151.21, 1e-6) || f.Speed >= 0 || f.Course >= 0 {
		t.Errorf("%+v", f)
	}
	for _, c := range []struct {
		what, line  string
		whole, lost bool
	}{
		{"no fix", say("GPRMC,123519,V,,,,,,,010127,,,N"), true, true},
		{"no satellites", say("GPGGA,123519,,,,,0,00,99.9,,,,,,"), true, true},
		{"poor spread", say("GPGGA,123519,4403.4938,N,12118.9186,W,1,04,9.5,1105,M,,M,,"), true, true},
		{"guessed", say("GPGGA,123519,4403.4938,N,12118.9186,W,6,04,1.5,1105,M,,M,,"), true, true},
		{"made up", say("GPRMC,123519,A,4403.4938,N,12118.9186,W,0,0,010127,,,S"), true, true},
		{"sixty minutes", say("GPRMC,123519,A,4460.0000,N,12118.9186,W,0,0,010127,,,A"), true, true},
		{"nought and nought", say("GPRMC,123519,A,0000.0000,N,00000.0000,E,0,0,010127,,,A"), true, true},
		{"cut short", "$GPRMC,123519,A,4403.4938,N,12118", false, false},
		{"one digit wrong", strings.Replace(rmc, "4403", "4503", 1), false, false},
		{"noise", "\x00\xff\x80$$*", false, false},
		{"few fields", say("GPRMC,1"), true, false},
		{"a maker's own", say("PUBX,00,1,2"), true, false},
	} {
		d := decoder{}
		if f, whole, lost := d.line(c.line, now); f != nil || whole != c.whole || lost != c.lost {
			t.Errorf("%s: %+v %v %v", c.what, f, whole, lost)
		}
	}
}

func TestSteady(t *testing.T) {
	var s steady
	// Standing still with a few metres of wander, it settles on the middle.
	var f Fix
	for i := 0; i < 120; i++ {
		a := float64(i) * 2.4
		f = Fix{Lat: 44 + 3e-5*math.Sin(a), Lon: -121 + 3e-5*math.Cos(a), Speed: .1}
		s.add(&f)
	}
	if m := Metres(f.Lat, f.Lon, 44, -121); m > .5 {
		t.Errorf("%.1f metres off", m)
	}
	// Under way it does not lag.
	g := Fix{Lat: 44.00005, Lon: -121, Speed: 10}
	s.add(&g)
	if g.Lat != 44.00005 {
		t.Error("it lags behind a moving station")
	}
}

func TestNames(t *testing.T) {
	for _, c := range []struct {
		v, p, name string
		want       bool
	}{
		{"1546", "01A8", "", true}, {"1546", "01a7", "u-blox 7", true}, {"1546", "1146", "", false},
		{"067b", "2303", "Prolific Technology Inc. USB-Serial Controller", false}, {"10c4", "ea60", "Silicon Labs CP2102", false},
		{"1199", "90a3", "Sierra Wireless NMEA Port (COM7)", true}, {"0403", "6001", "FTDI FT232R", false},
	} {
		if isGPS(c.v, c.p, c.name) != c.want {
			t.Error(c)
		}
	}
}

// wait looks at the view until it is as wanted.
func wait(t *testing.T, r *Receiver, what string, ok func(View) bool) View {
	t.Helper()
	for end := time.Now().Add(8 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		if v := r.View(); ok(v) {
			return v
		}
	}
	t.Fatalf("not %s: %+v", what, r.View())
	return View{}
}

func quick(t *testing.T) {
	l, a, g := listen, again, gpsdAddr
	listen, again, gpsdAddr = 400*time.Millisecond, 50*time.Millisecond, "127.0.0.1:1"
	t.Cleanup(func() { listen, again, gpsdAddr = l, a, g })
}

func TestGpsd(t *testing.T) {
	quick(t)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	gpsdAddr = ln.Addr().String()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				fmt.Fprintln(c, `{"class":"VERSION","release":"3.25"}`)
				if s, err := bufio.NewReader(c).ReadString('\n'); err != nil || !strings.HasPrefix(s, "?WATCH") {
					return
				}
				fmt.Fprintln(c, `{"class":"DEVICES","devices":[{"path":"/dev/ttyACM0"}]}`)
				fmt.Fprintln(c, `{"class":"TPV","mode":1}`)
				for {
					_, err := fmt.Fprintln(c, `{"class":"SKY","hdop":0.9,"uSat":11}`+"\n"+`{"class":"TPV","mode":3,"lat":44.05823,"lon":-121.31531,"altMSL":1105.2,"speed":13.4,"track":91.5,"eph":4.1}`)
					if err != nil {
						return
					}
					time.Sleep(20 * time.Millisecond)
				}
			}()
		}
	}()
	r := Start(Auto, "")
	v := wait(t, r, "placed", func(v View) bool { return v.OK })
	if v.Lat != 44.05823 || v.Sats != 11 || v.Speed != 13.4 || v.Course != 91.5 {
		t.Errorf("%+v", v)
	}
	if c := Choices(""); len(c) == 0 || c[0].ID != GPSD {
		t.Error(c)
	}
	at := time.Now()
	r.Stop()
	if time.Since(at) > time.Second {
		t.Error("slow to stop")
	}
}
