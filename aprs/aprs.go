// Package aprs passes position reports from the mesh to APRS-IS, the network
// of servers that aprs.fi and other maps read. Only if its owner switches that
// on does it pass messages too, both ways. Otherwise whatever the server sends
// is thrown away.
package aprs

import (
	"errors"
	"fmt"
	"math"
	"net"
	"strconv"
	"strings"
	"time"
)

// Server is the usual server for North America, and Port what aprs2.net
// asks every client to use. With no filter set, a server sends nothing there
// but a line now and then to show that the connection is alive.
const (
	Server = "noam.aprs2.net:14580"
	Port   = "14580"
)

// tocall names the program that made a packet. APZ is what the APRS
// specification sets aside for programs still being tried out. Ask for one of
// our own at github.com/aprsorg/aprs-deviceid before wide use.
const tocall = "APZMSH"

// Passcode is the operator's APRS-IS passcode. It prints as nothing useful,
// so it cannot reach a log or a screen by accident.
type Passcode string

func (Passcode) String() string               { return "(hidden)" }
func (Passcode) GoString() string             { return "(hidden)" }
func (Passcode) MarshalJSON() ([]byte, error) { return []byte(`"(hidden)"`), nil }

// ParsePasscode checks what the operator typed. The error never repeats it.
func ParsePasscode(s string) (Passcode, error) {
	s = strings.TrimSpace(s)
	if n, err := strconv.ParseUint(s, 10, 15); err != nil || len(s) > 5 || n == 0 {
		return "", errors.New("An APRS-IS passcode is a number of up to 5 digits.")
	}
	return Passcode(s), nil
}

// CheckCall says whether APRS-IS takes a callsign: 3 to 9 characters with
// its station number, which is less than the mesh allows.
func CheckCall(call string) error {
	base, ssid, dash := strings.Cut(call, "-")
	ok := len(call) <= 9 && len(base) >= 3 && (!dash || len(ssid) >= 1 && len(ssid) <= 2)
	for _, c := range base + ssid {
		ok = ok && (c >= 'A' && c <= 'Z' || c >= '0' && c <= '9')
	}
	if !ok {
		return errors.New("APRS takes callsigns of 3 to 9 letters and numbers, counting the dash and number")
	}
	return nil
}

// CheckServer checks a server's address, adding the usual port if none is given.
func CheckServer(s string) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return Server, nil
	}
	if !strings.Contains(s, ":") {
		s += ":" + Port
	}
	host, port, err := net.SplitHostPort(s)
	if n, e := strconv.Atoi(port); err != nil || e != nil || n < 1 || n > 65535 || host == "" || strings.ContainsAny(host, " /@") {
		return "", errors.New("Give the APRS-IS server as a name and port, such as " + Server + ".")
	}
	return s, nil
}

// Report is one station's position, ready to pass on.
type Report struct {
	Call     string
	Lat, Lon float64
	Symbol   string // two characters
	Comment  string
	Fix      time.Time
	Motion   bool    // Speed and Course are known
	Speed    float64 // metres a second
	Course   float64 // degrees
	High     bool    // Alt is known
	Alt      float64 // metres
}

// packet writes a report as APRS-IS wants it: no time stamp, no messaging.
// The login's own station goes in as an internet station. Everything else
// is marked qAO, the mark for a gateway that cannot pass messages back, or qAR
// for one that can.
func (r Report) packet(login string, both bool) string {
	path := "qAO," + login
	if both {
		path = "qAR," + login
	}
	if r.Call == login {
		path = "TCPIP*"
	}
	lat, a := degrees(r.Lat, 2, "NS")
	lon, b := degrees(r.Lon, 3, "EW")
	// Course and speed in knots come first in the comment, and height in feet
	// anywhere in it. North is 360, as 0 means the course is not known.
	before, after := "", ""
	if r.Motion {
		c := (int(math.Round(r.Course))%360 + 360) % 360
		if c == 0 {
			c = 360
		}
		if r.Speed < 0.5 {
			c = 0
		}
		before = fmt.Sprintf("%03d/%03d", c, int(min(math.Round(r.Speed*3600/1852), 999)))
	}
	if r.High && r.Alt >= 0 {
		after = fmt.Sprintf("/A=%06d", int(math.Round(r.Alt/0.3048)))
	}
	return fmt.Sprintf("%s>%s,%s:!%s%c%s%c%s%s%s!w%c%c!", r.Call, tocall, path, lat, r.Symbol[0], lon, r.Symbol[1], before, r.Comment, after, a, b)
}

// degrees gives degrees and minutes to a hundredth, about 18 metres, and the
// character that tells where in that hundredth, to a ninety-first part. Those
// characters, between !w and !, are how APRS carries an exact place (the "DAO"
// extension of APRS 1.2). Programs that do not know it show them as comment.
func degrees(v float64, width int, ends string) (string, byte) {
	end := ends[0]
	if v < 0 {
		v, end = -v, ends[1]
	}
	u := int(math.Round(v * 6000 * 91))
	n := u / 91
	return fmt.Sprintf("%0*d%02d.%02d%c", width, n/6000, n/100%60, n%100, end), byte('!' + u%91)
}
