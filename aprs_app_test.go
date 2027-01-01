package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"net"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"meshmail/core"
)

// tap is a modem that hands what it is given to a channel, for making
// frames as another station would.
type tap chan []byte

func (c tap) Send(b []byte, _ bool, done func()) { c <- append([]byte(nil), b...); done() }
func (tap) Busy() bool                           { return false }
func (tap) CanWide() bool                        { return false }
func (tap) SetReceiver(func(core.Rx))            {}

// positionFrom makes the signed report another station would send.
func positionFrom(t *testing.T, call string, private bool) []byte {
	st, err := core.OpenStore("")
	if err != nil {
		t.Fatal(err)
	}
	l, out := core.NewLoop(time.Now()), make(tap, 100)
	n := core.NewNode(l, core.Config{Call: core.MustAddr(call)}, st, []core.Port{{Name: "x", Modem: out}}, 1)
	n.Start()
	n.SharePosition(core.PositionConfig{Source: core.Fixed{Lat: 45.5, Lon: -122.5, Symbol: "/>", Private: private}, Every: core.PosEvery, Hops: 2})
	l.RunUntil(time.Now().Add(time.Minute))
	for {
		select {
		case b := <-out:
			if f, err := core.Decode(b); err == nil && f.Type == core.TPos {
				return b
			}
		default:
			t.Fatal("no report was made")
		}
	}
}

func kiss(b []byte) []byte {
	b = bytes.ReplaceAll(b, []byte{0xDB}, []byte{0xDB, 0xDD})
	b = bytes.ReplaceAll(b, []byte{0xC0}, []byte{0xDB, 0xDC})
	return append(append([]byte{0xC0, 0}, b...), 0xC0)
}

func listen(t *testing.T) net.Listener {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	return ln
}

// A whole station with a stand-in modem and a stand-in APRS-IS server, both on
// this computer: what it hears reaches the server, and nothing keys the radio.
func TestGatewayStation(t *testing.T) {
	const pass = "23456"
	server, modem := listen(t), listen(t)
	lines, air, keyed := make(chan string, 50), make(chan net.Conn, 5), make(chan int, 50)
	go func() {
		for {
			c, err := server.Accept()
			if err != nil {
				return
			}
			go func() {
				fmt.Fprint(c, "# stand-in\r\n")
				sc := bufio.NewScanner(c)
				for sc.Scan() {
					if strings.HasPrefix(sc.Text(), "user ") {
						fmt.Fprint(c, "# logresp W7AAA-10 verified, server STANDIN\r\n")
					}
					lines <- sc.Text()
				}
			}()
		}
	}()
	go func() {
		for {
			c, err := modem.Accept()
			if err != nil {
				return
			}
			air <- c
			go func() {
				b := make([]byte, 4096)
				for {
					n, err := c.Read(b)
					if err != nil {
						return
					}
					keyed <- n
				}
			}()
		}
	}()
	line := func() string {
		t.Helper()
		select {
		case l := <-lines:
			return l
		case <-time.After(20 * time.Second):
			t.Fatal("nothing reached the server")
		}
		return ""
	}

	dir := t.TempDir()
	a := newApp(t, dir, `{"call":"W7AAA"}`)
	place := `"lat":44.0582,"lon":-121.3153,"comment":"test"`
	gate := `"gate":true,"login":"w7aaa-10","server":"` + server.Addr().String() + `"`
	if a.set.APRS.Share || a.set.APRS.Gate {
		t.Fatal("sharing or the gateway is on to begin with")
	}
	if a.Change([]byte(`{"aprs":{`+gate+`}}`)) == nil {
		t.Fatal("the gateway went on without a passcode")
	}
	if a.Change([]byte(`{"aprs":{"share":true}}`)) == nil {
		t.Fatal("sharing went on without a position")
	}
	if err := a.SetPasscode(pass); err != nil {
		t.Fatal(err)
	}
	if err := a.Change([]byte(`{"aprs":{"share":true,` + place + `,` + gate + `}}`)); err != nil {
		t.Fatal(err)
	}
	// On the practice channel it must not connect, and going on a real radio
	// switches both off, along with transmit.
	time.Sleep(200 * time.Millisecond)
	if a.eng.gate != nil || len(lines) != 0 {
		t.Fatal("a practice station connected to the internet")
	}
	if err := a.Change([]byte(`{"mode":"radio","radio":{"kind":"kiss","addr":"` + modem.Addr().String() + `"}}`)); err != nil {
		t.Fatal(err)
	}
	if a.set.APRS.Share || a.set.APRS.Gate || !a.set.TxOff {
		t.Fatal("sharing, the gateway or transmit stayed on when going on a real radio")
	}
	if err := a.Change([]byte(`{"aprs":{"share":true,` + gate + `}}`)); err != nil {
		t.Fatal(err)
	}
	if l := line(); l != "user W7AAA-10 pass "+pass+" vers SkyHop73 "+version {
		t.Fatal(l)
	}
	c := <-air
	hidden := positionFrom(t, "W7CCC", true)
	c.Write(kiss(hidden))
	b := positionFrom(t, "W7BBB-7", false)
	c.Write(kiss(b))
	c.Write(kiss(b))
	got := []string{line(), line()} // the station's own, and the one it heard, in either order
	all := strings.Join(got, "\n")
	for _, want := range []string{"W7AAA>APZMSH,qAO,W7AAA-10:!4403.49N\\12118.91W(test!w3j!", "W7BBB-7>APZMSH,qAO,W7AAA-10:!4530.00N/12230.00W>"} {
		if !strings.Contains(all, want) {
			t.Errorf("no %s in\n%s", want, all)
		}
	}
	time.Sleep(300 * time.Millisecond)
	if len(lines) != 0 {
		t.Error("also sent ", <-lines)
	}
	if len(keyed) != 0 || !a.set.TxOff {
		t.Error("something was sent to the modem with transmit off")
	}

	// The passcode is in its own file, and nowhere anyone would look.
	w := httptest.NewRecorder()
	guard(a.routes(), "").ServeHTTP(w, httptest.NewRequest("GET", "http://127.0.0.1/api/state", nil))
	set, _ := os.ReadFile(filepath.Join(dir, "settings.json"))
	trace, _ := json.Marshal(a.Trace())
	for where, s := range map[string]string{"the screens": w.Body.String(), "settings.json": string(set), "the trace": string(trace), "the settings": fmt.Sprintf("%+v", a.set)} {
		if strings.Contains(s, pass) {
			t.Error("the passcode is in ", where)
		}
	}
	if !strings.Contains(w.Body.String(), `"haveCode":true`) || !strings.Contains(w.Body.String(), "W7CCC") {
		t.Error("the screen does not show the saved passcode or the station that is for the mesh only")
	}
	if fi, err := os.Stat(a.passFile()); err != nil || runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600 {
		t.Error("the passcode file can be read by others: ", fi, err)
	}

	// Removing it stops the gateway. A setting that no longer checks out must
	// not stand in the way of other settings.
	if err := a.SetPasscode(""); err != nil || a.set.APRS.Gate || a.eng.gate != nil {
		t.Error("the gateway is still on without a passcode: ", err)
	}
	a.set.APRS.Gate = true
	if err := a.Change([]byte(`{"hold":true}`)); err != nil {
		t.Error(err)
	}
}

func TestBadPositionSettings(t *testing.T) {
	a := newApp(t, t.TempDir(), `{"call":"W7AAA"}`)
	for _, s := range []string{`"lat":91,"lon":1`, `"lat":1,"lon":181`, `"lat":1,"lon":1,"comment":"a|b"`, `"lat":1,"lon":1,"symbol":"x"`, `"hops":0`, `"hops":5`, `"minutes":1`, `"login":"??"`, `"server":"a b"`} {
		if a.Change([]byte(`{"aprs":{`+s+`}}`)) == nil {
			t.Error("accepted ", s)
		}
	}
	if a.set.APRS != aprsDefaults {
		t.Error("a refused change was kept")
	}
}

// The cloud is the symbol of a new setup, and of an old one that never saved a
// position. A house that was saved with a position stays a house.
func TestDefaultSymbol(t *testing.T) {
	for saved, want := range map[string]string{"": "\\(", `{"aprs":{"symbol":"/-","minutes":30,"hops":2}}`: "\\(",
		`{"aprs":{"symbol":"/-","lat":44.1,"lon":-121.2,"minutes":30,"hops":2}}`: "/-", `{"aprs":{"symbol":"/>","minutes":30,"hops":2}}`: "/>"} {
		dir := t.TempDir()
		if saved != "" {
			os.WriteFile(filepath.Join(dir, "settings.json"), []byte(saved), 0o600)
		}
		a, err := OpenApp(dir)
		if err != nil {
			t.Fatal(err)
		}
		if got := a.set.APRS.Symbol; got != want {
			t.Errorf("%s: %q", saved, got)
		}
		if p := (core.Position{Lat: 44.1, Lon: -121.2, Symbol: want}); p.Check() != nil {
			t.Error(p.Check())
		}
	}
}
