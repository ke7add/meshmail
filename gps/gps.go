// Package gps gets this station's place from a GPS receiver: one on a USB or
// serial port, one that gpsd looks after, or one built into a Windows
// computer. It only listens: the one thing it sends is Garmin's request to start,
// without which a Garmin USB receiver says nothing.
package gps

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

// What an owner can choose, besides "port:" and a port's name.
const (
	Auto    = "auto"    // whatever is found
	GPSD    = "gpsd"    // the gpsd program on this computer
	Garmin  = "garmin"  // a Garmin USB receiver, which has no port
	Windows = "windows" // the location service of Windows
)

// Port is a serial port, or a USB or Bluetooth one that acts like it.
type Port struct {
	Path  string // COM5 or /dev/serial/by-id/...
	Label string
	GPS   bool // known to be a GPS receiver

	garmin bool // one that speaks Garmin's own protocol
}

// gpsName finds receivers that say what they are.
var gpsName = regexp.MustCompile(`(?i)\b(gps|gnss|nmea|globalsat|u-?blox)`)

// isGPS tells from a USB device's numbers and name that it is a receiver. Many
// receivers have an ordinary USB serial chip, as radio cables do, and nothing
// tells those apart.
func isGPS(vendor, product, name string) bool {
	return strings.EqualFold(vendor, "1546") && (strings.HasPrefix(strings.ToLower(product), "01a") || strings.HasPrefix(product, "05")) || gpsName.MatchString(name)
}

// Choice is one line in the list the owner picks from.
type Choice struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

// Choices lists what this computer has. No port is opened for it: opening one
// can key a radio that hangs on it.
func Choices(avoid ...string) []Choice {
	out := []Choice{}
	if c, err := net.DialTimeout("tcp", gpsdAddr, 300*time.Millisecond); err == nil {
		c.Close()
		out = append(out, Choice{GPSD, "The GPS that gpsd looks after"})
	}
	if hasGarmin() {
		out = append(out, Choice{Garmin, "Garmin USB GPS"})
	}
	var rest []Choice
	for _, p := range ports() {
		if anyPort(p.Path, avoid) {
			continue
		}
		c := Choice{"port:" + p.Path, p.Label}
		if p.GPS {
			out = append(out, c)
		} else {
			rest = append(rest, c)
		}
	}
	if hasLocation {
		out = append(out, Choice{Windows, "The GPS built into this computer (Windows location)"})
	}
	return append(out, rest...)
}

// CheckChoice says whether a saved choice can be one of ours.
func CheckChoice(s string, avoid ...string) error {
	p, isPort := strings.CutPrefix(s, "port:")
	switch {
	case s == "" || s == Auto || s == GPSD || s == Garmin || s == Windows:
		return nil
	case !isPort || !goodPort(p):
		return errors.New("Choose the GPS from the list.")
	case anyPort(p, avoid):
		return errors.New("The GPS cannot be on a port that keys a radio. Choose another port for one of them.")
	}
	return nil
}

// anyPort tells whether a port is one of those.
func anyPort(p string, of []string) bool {
	return slices.ContainsFunc(of, func(o string) bool { return SamePort(p, o) })
}

// View is what the screens show.
type View struct {
	On     bool    `json:"on"`
	OK     bool    `json:"ok"` // it has a place now
	Status string  `json:"status"`
	Lat    float64 `json:"lat"`
	Lon    float64 `json:"lon"`
	Sats   int     `json:"sats"`
	Speed  float64 `json:"speed"` // metres a second; below 0 if not known
	Course float64 `json:"course"`
}

// Times that tests shorten.
var (
	listen   = 2500 * time.Millisecond // for NMEA, at each speed
	silent   = 10 * time.Second        // a receiver that stops this long is gone
	again    = 5 * time.Second         // before looking again
	gpsdAddr = "127.0.0.1:2947"
)

const (
	fresh  = time.Minute // a place older than this is not given out
	settle = 5           // fixes in a row before the first is believed
)

// Receiver keeps one GPS going: it finds it, reads it, and looks for it again
// when it is unplugged. All methods may be called from anywhere.
type Receiver struct {
	choice     string
	avoid      []string
	quit, done chan struct{}

	mu     sync.Mutex
	status string
	name   string
	fix    Fix
	have   bool
	run    int // fixes in a row
	hold   steady
	speeds map[string]int // at which each port was last understood
}

// Start begins looking. avoid is the ports that key radios, which are never
// opened here.
func Start(choice string, avoid ...string) *Receiver {
	r := &Receiver{choice: choice, avoid: avoid, quit: make(chan struct{}), done: make(chan struct{}), status: "Looking for a GPS.", speeds: map[string]int{}}
	go r.loop()
	return r
}

// Stop lets go of the port before it returns.
func (r *Receiver) Stop() { close(r.quit); <-r.done }

func (r *Receiver) stopped() bool {
	select {
	case <-r.quit:
		return true
	default:
		return false
	}
}

func (r *Receiver) pause(d time.Duration) {
	select {
	case <-r.quit:
	case <-time.After(d):
	}
}

// Fix is where the station is now, if that is known.
func (r *Receiver) Fix() (Fix, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.fix, r.have && time.Since(r.fix.At) < fresh
}

func (r *Receiver) View() View {
	f, ok := r.Fix()
	r.mu.Lock()
	defer r.mu.Unlock()
	v := View{On: true, OK: ok, Status: r.status}
	if ok {
		v.Lat, v.Lon, v.Sats, v.Speed, v.Course = f.Lat, f.Lon, f.Sats, f.Speed, f.Course
	}
	return v
}

func (r *Receiver) say(s string) {
	r.mu.Lock()
	r.status = s
	r.mu.Unlock()
}

// got takes a fix, once need of them have come in a row.
func (r *Receiver) got(f Fix, need int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.run++; r.run < need {
		r.status = "Connected to " + r.name + ". It has found its place and is settling."
		return
	}
	r.hold.add(&f)
	r.fix, r.have, r.status = f, true, "Connected to "+r.name+"."
}

func (r *Receiver) lost(why string) {
	r.mu.Lock()
	r.run = 0
	r.status = "Connected to " + r.name + ". " + why
	r.mu.Unlock()
}

func (r *Receiver) begin(name string) {
	r.mu.Lock()
	r.name, r.run = name, 0
	r.hold = steady{}
	r.mu.Unlock()
}

// errNone is for a source that is not there at all, which is not worth telling
// when there are others to try.
var errNone = errors.New("No GPS was found. Plug one in, or pick its port from the list.")

func (r *Receiver) loop() {
	defer close(r.done)
	for !r.stopped() {
		var told error
		for _, c := range r.candidates() {
			if r.stopped() {
				return
			}
			if err := r.read(c); err != nil && told == nil && err != errNone {
				told = err
			}
		}
		if told == nil {
			told = errNone
		}
		r.say(told.Error())
		r.pause(again)
	}
}

func (r *Receiver) candidates() []Choice {
	if p, ok := strings.CutPrefix(r.choice, "port:"); ok {
		c := Choice{r.choice, p}
		for _, q := range ports() {
			if SamePort(q.Path, p) {
				c.Label = q.Label
			}
		}
		return []Choice{c}
	}
	switch r.choice {
	case GPSD, Garmin, Windows:
		return []Choice{{ID: r.choice}}
	}
	out := []Choice{{ID: GPSD}}
	if hasGarmin() {
		out = append(out, Choice{ID: Garmin})
	}
	for _, p := range ports() {
		if p.GPS {
			out = append(out, Choice{"port:" + p.Path, p.Label})
		}
	}
	if hasLocation {
		out = append(out, Choice{ID: Windows})
	}
	return out
}

func (r *Receiver) read(c Choice) error {
	switch c.ID {
	case GPSD:
		return r.gpsd()
	case Garmin:
		return r.garminUSB()
	case Windows:
		return r.location()
	}
	path := strings.TrimPrefix(c.ID, "port:")
	if anyPort(path, r.avoid) {
		return errors.New("That port keys the radio, so the GPS is not looked for there.")
	}
	return r.serial(path, c.Label)
}

// ports lists what may be read as NMEA.
func ports() (out []Port) {
	for _, p := range allPorts() {
		if !p.garmin {
			out = append(out, p)
		}
	}
	return out
}

// serialPort is an open port. Read waits a fifth of a second at most and may
// give nothing.
type serialPort interface {
	Read([]byte) (int, error)
	Speed(baud int) error
	Close() error
}

var bauds = []int{9600, 4800, 38400, 115200, 57600, 19200, 230400, 460800}

func (r *Receiver) serial(path, label string) error {
	p, err := openPort(path)
	if err != nil {
		return err
	}
	defer p.Close()
	r.begin(label)
	try := bauds
	if b := r.speeds[path]; b != 0 {
		try = append([]int{b}, bauds...)
	}
	noise := false
	for _, baud := range try {
		if p.Speed(baud) != nil {
			continue // not every chip has every speed
		}
		r.say(fmt.Sprintf("Listening to %s at %d baud.", label, baud))
		worked, heard, err := r.nmea(p)
		if worked {
			r.speeds[path] = baud
			if err == nil {
				err = errors.New(label + " has stopped sending.")
			}
		}
		if r.stopped() || worked || err != nil {
			return err
		}
		noise = noise || heard
	}
	if noise {
		return errors.New(label + " sends something, but not NMEA, which GPS receivers use. Is it a GPS? If so, set it to send NMEA.")
	}
	return errors.New(label + " sends nothing. Is a GPS connected to it?")
}

// nmea reads until the port fails or falls silent. worked tells that NMEA came
// in, and heard that anything did.
func (r *Receiver) nmea(p serialPort) (worked, heard bool, err error) {
	var d decoder
	buf, line := make([]byte, 1024), []byte{}
	until := time.Now().Add(listen)
	for !r.stopped() && time.Now().Before(until) {
		n, err := p.Read(buf)
		if err != nil {
			return worked, heard, errors.New("The GPS was unplugged, or its port failed. Looking for it again.")
		}
		for _, c := range buf[:n] {
			heard = true
			if c != '\n' && c != '\r' {
				if len(line) < 200 {
					line = append(line, c)
				}
				continue
			}
			if len(line) == 0 {
				continue
			}
			now := time.Now()
			f, whole, gone := d.line(string(line), now)
			line = line[:0]
			if whole {
				if !worked {
					worked = true
					r.lost("It is looking for satellites.")
				}
				until = now.Add(silent)
			}
			if f != nil {
				r.got(*f, settle)
			} else if gone {
				s := "It is looking for satellites. That can take some minutes, and it needs a clear view of the sky."
				if k := d.satellites(); k > 0 {
					s += fmt.Sprintf(" It sees %d so far.", k)
				}
				r.lost(s)
			}
		}
	}
	return worked, heard, nil
}

// gpsd reads from the gpsd program, which many Linux stations run already and
// which then keeps the port to itself.
func (r *Receiver) gpsd() error {
	conn, err := net.DialTimeout("tcp", gpsdAddr, time.Second)
	if err != nil {
		if r.choice == GPSD {
			return errors.New("gpsd is not running on this computer.")
		}
		return errNone
	}
	defer conn.Close()
	over := make(chan struct{})
	defer close(over)
	go func() { // so that Stop need not wait for the next line
		select {
		case <-r.quit:
			conn.Close()
		case <-over:
		}
	}()
	r.begin("gpsd")
	fmt.Fprint(conn, "?WATCH={\"enable\":true,\"json\":true};\n")
	sc := bufio.NewScanner(conn)
	sc.Buffer(nil, 1<<20)
	for {
		conn.SetReadDeadline(time.Now().Add(3 * silent))
		if !sc.Scan() {
			return errors.New("gpsd has stopped sending.")
		}
		var m struct {
			Class   string
			Devices []json.RawMessage
			Mode    int
			Lat     *float64
			Lon     *float64
			Speed   *float64
			Track   *float64
			AltMSL  *float64
			Alt     *float64
			Eph     float64
			HDOP    float64
			USat    int
		}
		if json.Unmarshal(sc.Bytes(), &m) != nil {
			continue
		}
		switch m.Class {
		case "DEVICES":
			if len(m.Devices) == 0 {
				return errors.New("gpsd is running, but has no GPS.")
			}
			r.lost("It is looking for satellites.")
		case "SKY":
			r.mu.Lock()
			r.fix.Sats, r.fix.HDOP = m.USat, m.HDOP
			r.mu.Unlock()
		case "TPV":
			if m.Mode < 2 || m.Lat == nil || m.Lon == nil || m.Eph > 50 {
				r.lost("It is looking for satellites. That can take some minutes, and it needs a clear view of the sky.")
				continue
			}
			or := func(p *float64, none float64) float64 {
				if p == nil {
					return none
				}
				return *p
			}
			r.mu.Lock()
			sats, hdop := r.fix.Sats, r.fix.HDOP
			r.mu.Unlock()
			if hdop > maxHDOP {
				r.lost("It sees too few satellites to be exact.")
				continue
			}
			r.got(Fix{Lat: *m.Lat, Lon: *m.Lon, Speed: or(m.Speed, -1), Course: or(m.Track, -1),
				Alt: or(m.AltMSL, or(m.Alt, math.NaN())), Sats: sats, HDOP: hdop, At: time.Now()}, settle)
		}
	}
}

// steady takes the wander out of a receiver that stands still, by averaging
// over the last two minutes or so. The moment it moves, the place it gives is
// the place.
type steady struct {
	lat, lon float64
	n        float64
}

const (
	still  = 0.7 // metres a second; standing receivers show less
	wander = 10  // metres
)

func (s *steady) add(f *Fix) {
	if s.n == 0 || f.Speed > still || Metres(s.lat, s.lon, f.Lat, f.Lon) > wander {
		*s = steady{f.Lat, f.Lon, 1}
		return
	}
	s.n = min(s.n+1, 120)
	s.lat += (f.Lat - s.lat) / s.n
	s.lon += (f.Lon - s.lon) / s.n
	f.Lat, f.Lon = s.lat, s.lon
}

// Metres is the distance between two places, good for short ones.
func Metres(lat1, lon1, lat2, lon2 float64) float64 {
	const r = math.Pi / 180
	dx := math.Remainder(lon2-lon1, 360) * math.Cos((lat1+lat2)/2*r)
	return math.Hypot(dx, lat2-lat1) * r * 6371000
}
