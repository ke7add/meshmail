package main

import (
	"encoding/json"
	"net"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"meshmail/radio"
)

// silence feeds a modem a steady stream of nothing, like a quiet radio.
func silence(t *testing.T) string {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				go func() {
					b := make([]byte, 4096)
					for {
						if _, err := c.Read(b); err != nil {
							return
						}
					}
				}()
				z := make([]byte, 960)
				for next := time.Now(); ; next = next.Add(10 * time.Millisecond) {
					time.Sleep(time.Until(next))
					if _, err := c.Write(z); err != nil {
						return
					}
				}
			}()
		}
	}()
	return "tcp:" + ln.Addr().String()
}

func modems() int {
	out, _ := exec.Command("pgrep", "-fc", "modem73-").Output()
	n := 0
	json.Unmarshal([]byte(strings.TrimSpace(string(out))), &n)
	return n
}

// Going on a real radio starts the built-in modem with transmit off, keeps
// it off across a restart, and stops the modem when Meshmail stops.
func TestRadioMode(t *testing.T) {
	if !radio.HasBuiltin() {
		t.Skip("no modem73 for this computer in this build")
	}
	t.Setenv("MESHMAIL_RADIO_AUDIO", silence(t))
	dir := t.TempDir()
	a := newApp(t, dir, `{"call":"W7AAA"}`)
	before := modems()
	if err := a.Change([]byte(`{"mode":"radio","radio":{"ptt":"bad"}}`)); err == nil {
		t.Fatal("a bad keying choice was accepted")
	}
	if a.State("").Settings.Mode != "practice" {
		t.Fatal("a refused change was kept")
	}
	if err := a.Change([]byte(`{"mode":"radio"}`)); err != nil {
		t.Fatal(err)
	}
	s := a.State("")
	if !s.Settings.TxOff || !s.Radio.On || s.Settings.Radio.Kind != "builtin" || s.Settings.Radio.PTT != "none" {
		t.Fatalf("radio mode did not start safe: %+v %+v", s.Settings, s.Radio)
	}
	wait(t, "modem running", 30*time.Second, func() bool { return a.State("").Radio.OK })
	if n := modems(); n != before+1 {
		t.Errorf("%d modems running, want %d", n, before+1)
	}
	if d, err := a.Devices(); err != nil || len(d.In) == 0 || len(d.Out) == 0 {
		t.Errorf("devices: %+v %v", d, err)
	}
	// The owner switches transmit on; a hello goes out through the modem.
	if err := a.Change([]byte(`{"txOff":false}`)); err != nil {
		t.Fatal(err)
	}
	wait(t, "a hello is sent", 30*time.Second, func() bool { return a.State("").Me.Sent > 0 })
	// A changed radio setting restarts the modem, and only one runs.
	if err := a.Change([]byte(`{"radio":{"txDelay":400}}`)); err != nil {
		t.Fatal(err)
	}
	wait(t, "modem running again", 30*time.Second, func() bool { return a.State("").Radio.OK })
	if n := modems(); n != before+1 {
		t.Errorf("after a change %d modems running, want %d", n, before+1)
	}
	// The transmit level alone changes while the modem runs, and is kept.
	sent := a.State("").Me.Sent
	if err := a.Change([]byte(`{"radio":{"txLevel":40}}`)); err != nil {
		t.Fatal(err)
	}
	if s := a.State(""); !s.Radio.OK || s.Settings.Radio.TxLevel != 40 || s.Settings.TxOff || s.Me.Sent < sent {
		t.Errorf("a level change restarted the station: %+v", s.Radio)
	}
	// Meshmail stops and starts: transmit is off again, though it was on.
	a.mu.Lock()
	a.stop()
	a.mu.Unlock()
	wait(t, "modem stopped", 10*time.Second, func() bool { return modems() == before })
	b, _ := os.ReadFile(dir + "/settings.json")
	if !strings.Contains(string(b), `"txOff": false`) {
		t.Fatalf("settings: %s", b)
	}
	a2 := newApp(t, dir, "")
	if s := a2.State(""); !s.Settings.TxOff || s.Settings.Mode != "radio" || s.Settings.Radio.TxLevel != 40 {
		t.Fatalf("after a restart: %+v", s.Settings)
	}
	wait(t, "modem running after restart", 30*time.Second, func() bool { return a2.State("").Radio.OK })
	time.Sleep(4 * time.Second)
	if n := a2.State("").Me.Sent; n != 0 {
		t.Errorf("%d frames sent with transmit off", n)
	}
	// Back to practice: the modem goes away.
	if err := a2.Change([]byte(`{"mode":"practice"}`)); err != nil {
		t.Fatal(err)
	}
	wait(t, "modem stopped", 10*time.Second, func() bool { return modems() == before })
}

// With no sound card or modem to be had, the screen says so plainly and
// Meshmail keeps running.
func TestRadioTrouble(t *testing.T) {
	a := newApp(t, t.TempDir(), `{"call":"W7AAA"}`)
	if err := a.Change([]byte(`{"mode":"radio","radio":{"kind":"kiss","addr":"127.0.0.1:1"}}`)); err != nil {
		t.Fatal(err)
	}
	wait(t, "says the modem cannot be reached", 30*time.Second, func() bool {
		s := a.State("")
		return !s.LinkOK && strings.Contains(s.Link, "Cannot reach a modem at 127.0.0.1:1")
	})
}
