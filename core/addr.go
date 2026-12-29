// Package core is the mesh itself: frames, links, routing and mail.
// It knows nothing about how a signal is made; that is the Modem's job.
package core

import (
	"encoding/json"
	"errors"
	"strconv"
	"strings"
)

// Addr is a callsign of up to 9 characters packed base-40 into 6 bytes,
// followed by a station number (0 to 15), like an APRS SSID.
type Addr [7]byte

var None Addr
var Everyone = Addr{255, 255, 255, 255, 255, 255, 255}

const alphabet = " ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789/."

func ParseAddr(s string) (Addr, error) {
	var a Addr
	s = strings.ToUpper(strings.TrimSpace(s))
	call := s
	if i := strings.IndexByte(s, '-'); i >= 0 {
		call = s[:i]
		n, err := strconv.Atoi(s[i+1:])
		if err != nil || n < 0 || n > 15 {
			return a, errors.New("the number after the dash must be 0 to 15")
		}
		a[6] = byte(n)
	}
	if len(call) < 3 || len(call) > 9 {
		return a, errors.New("a callsign has 3 to 9 letters and numbers")
	}
	letter, digit := false, false
	var v uint64
	for i := len(call) - 1; i >= 0; i-- {
		c := call[i]
		if c >= 'A' && c <= 'Z' {
			letter = true
		} else if c >= '0' && c <= '9' {
			digit = true
		} else {
			return a, errors.New("a callsign has only letters and numbers")
		}
		v = v*40 + uint64(strings.IndexByte(alphabet, c))
	}
	if !letter || !digit {
		return a, errors.New("a callsign has at least one letter and one number")
	}
	for i := 5; i >= 0; i-- {
		a[i] = byte(v)
		v >>= 8
	}
	return a, nil
}

func MustAddr(s string) Addr {
	a, err := ParseAddr(s)
	if err != nil {
		panic(err)
	}
	return a
}

func (a Addr) String() string {
	if a == None {
		return ""
	}
	if a == Everyone {
		return "everyone"
	}
	var v uint64
	for i := 0; i < 6; i++ {
		v = v<<8 | uint64(a[i])
	}
	b := []byte{}
	for v > 0 && len(b) < 9 {
		c := v % 40
		if c >= uint64(len(alphabet)) {
			c = 0
		}
		b = append(b, alphabet[c])
		v /= 40
	}
	s := string(b)
	if a[6] != 0 {
		s += "-" + strconv.Itoa(int(a[6]))
	}
	return s
}

// Valid reports whether a came from a well-formed callsign.
func (a Addr) Valid() bool {
	b, err := ParseAddr(a.String())
	return err == nil && a == b
}

func (a Addr) MarshalJSON() ([]byte, error) { return json.Marshal(a.String()) }
func (a *Addr) UnmarshalJSON(b []byte) error {
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return err
	}
	if s == "" {
		*a = None
		return nil
	}
	v, err := ParseAddr(s)
	*a = v
	return err
}
