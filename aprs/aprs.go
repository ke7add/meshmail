// Package aprs passes position reports from the mesh to APRS-IS, the network
// of servers that aprs.fi and other maps read. It goes one way only: whatever
// the server sends is thrown away, so nothing from the internet can reach a
// transmitter through it.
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
}

// packet writes a report as APRS-IS wants it: no time stamp, no messaging.
// The login's own station goes in as an internet station. Everything else
// is marked qAO, the mark for a gateway that cannot pass messages back.
func (r Report) packet(login string) string {
	path := "qAO," + login
	if r.Call == login {
		path = "TCPIP*"
	}
	return fmt.Sprintf("%s>%s,%s:!%s%c%s%c%s", r.Call, tocall, path,
		degrees(r.Lat, 2, "NS"), r.Symbol[0], degrees(r.Lon, 3, "EW"), r.Symbol[1], r.Comment)
}

// degrees gives degrees and minutes to a hundredth, about 18 metres.
func degrees(v float64, width int, ends string) string {
	end := ends[0]
	if v < 0 {
		v, end = -v, ends[1]
	}
	n := int(math.Round(v * 6000))
	return fmt.Sprintf("%0*d%02d.%02d%c", width, n/6000, n/100%60, n%100, end)
}
