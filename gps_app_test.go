package main

import (
	"runtime"
	"strings"
	"testing"
	"time"
)

// What an owner may choose, and that no place is ever made up.
func TestGPSSetting(t *testing.T) {
	a, err := OpenApp(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	must := func(body string) {
		t.Helper()
		if err := a.Change([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	must(`{"call":"W7TST"}`)
	if !a.set.APRS.Follow {
		t.Error("following is not on from the start")
	}
	if a.Change([]byte(`{"aprs":{"share":true}}`)) == nil {
		t.Error("shared no place at all")
	}
	if a.Change([]byte(`{"aprs":{"gps":"port:/etc/passwd"}}`)) == nil {
		t.Error("took a file for a GPS")
	}
	// With a GPS no place has to be typed in, and while it has none nothing is
	// shared, rather than a made-up one.
	must(`{"aprs":{"gps":"auto","share":true}}`)
	if a.gps == nil || !a.State("").APRS.GPS.On {
		t.Error("the GPS did not start")
	}
	a.mu.Lock()
	src := gpsSource{a.gps, a.set.APRS.position()}
	a.mu.Unlock()
	if p, ok := src.Position(time.Now()); ok {
		t.Errorf("a place from nowhere: %+v", p)
	}
	if a.Change([]byte(`{"aprs":{"comment":"no | here"}}`)) == nil {
		t.Error("the comment is not checked with a GPS")
	}
	if a.Change([]byte(`{"aprs":{"gps":""}}`)) == nil {
		t.Error("went on sharing with neither a GPS nor a place")
	}
	must(`{"aprs":{"gps":"","lat":44,"lon":-121}}`)
	if a.gps != nil {
		t.Error("the GPS did not stop")
	}
	// The port that keys the radio, either way round.
	must(`{"radio":{"ptt":"com","comPort":"/dev/ttyUSB0","comLine":"rts"}}`)
	if runtime.GOOS != "linux" {
		return
	}
	if err := a.Change([]byte(`{"aprs":{"gps":"port:/dev/ttyUSB0"}}`)); err == nil || !strings.Contains(err.Error(), "keys the radio") {
		t.Error(err)
	}
	must(`{"aprs":{"gps":"port:/dev/ttyUSB1"}}`)
	if a.Change([]byte(`{"radio":{"comPort":"/dev/ttyUSB1"}}`)) == nil {
		t.Error("keying went onto the GPS's port")
	}
}
