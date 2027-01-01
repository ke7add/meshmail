package main

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"meshmail/radio"
)

// A station from 0.3.24 keeps its radio exactly as it was, and its settings
// stay ones that 0.3.24 can read.
func TestOldRadioStays(t *testing.T) {
	dir := t.TempDir()
	const old = `{"kind":"kiss","addr":"127.0.0.1:1","in":"plughw:CARD=Device,DEV=0","out":"plughw:CARD=Device,DEV=0","ptt":"cm108","comPort":"","comLine":"rts","gpio":3,"txLevel":14,"txDelay":250,"voxLead":300,"voxTail":0,"wide6":false,"center":0,"sense":true,"cwId":true,"fastAt":22}`
	a := newApp(t, dir, `{"call":"W7AAA","mode":"radio","txOff":false,"radio":`+old+`}`)
	var want radio.Config
	json.Unmarshal([]byte(old), &want)
	if got := a.State("").Settings; got.Radio != want || got.More != nil || !got.TxOff {
		t.Fatalf("%+v", got)
	}
	// Another change on the screens leaves it alone too.
	if err := a.Change([]byte(`{"txOff":false,"hopLimit":5}`)); err != nil {
		t.Fatal(err)
	}
	s := a.State("")
	if s.Settings.Radio != want || s.Settings.TxOff || s.Radios[0].Name != "radio" {
		t.Fatalf("%+v %+v", s.Settings, s.Radios)
	}
	if err := a.Change([]byte(`{"moreRadios":[{"name":"HF","band":"hf","off":true}]}`)); err != nil && radio.HasBuiltin() {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(dir + "/settings.json")
	var back struct{ Radio radio.Config }
	json.Unmarshal(b, &back)
	if back.Radio.In != want.In || back.Radio.Out != want.Out || back.Radio.TxLevel != 14 || back.Radio.Kind != "kiss" {
		t.Errorf("0.3.24 would find %+v", back.Radio)
	}
}

func TestRadiosClash(t *testing.T) {
	if !radio.HasBuiltin() {
		t.Skip("no modem73 for this computer in this build")
	}
	a := newApp(t, t.TempDir(), `{"call":"W7AAA"}`)
	for _, c := range []struct{ one, two, want string }{
		{`{"in":"a","out":"a"}`, `{"in":"a","out":"b"}`, "same sound card"},
		{`{"in":"a","out":"a","ptt":"com","comPort":"/dev/ttyUSB7"}`, `{"in":"b","out":"b","ptt":"cat","comPort":"/dev/ttyUSB7"}`, "same serial port"},
		{`{"in":"a","out":"a","ptt":"cm108"}`, `{"in":"b","out":"b","ptt":"cm108"}`, "keying chip"},
		{`{"in":"a","out":"a","name":"VHF"}`, `{"in":"b","out":"b","name":"vhf"}`, "called"},
		{`{"in":"a","out":"a"}`, `{"in":"b","out":"b","ptt":"cat","comPort":"/dev/ttyUSB7","cat":"icom","catAddr":"zz"}`, "CI-V"},
	} {
		err := a.Change([]byte(`{"mode":"radio","radio":` + c.one + `,"moreRadios":[` + c.two + `]}`))
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v", c.want, err)
		}
	}
	if s := a.State("").Settings; s.Mode != "practice" || s.More != nil {
		t.Error("a refused change was kept")
	}
}

// Two radios run side by side. The one added starts quiet, and either can be
// switched off or changed while the other carries on.
func TestTwoRadios(t *testing.T) {
	if !radio.HasBuiltin() {
		t.Skip("no modem73 for this computer in this build")
	}
	t.Setenv("MESHMAIL_RADIO_AUDIO", silence(t)+","+silence(t))
	a := newApp(t, t.TempDir(), `{"call":"W7AAA"}`)
	before := modems()
	must := func(s string) {
		t.Helper()
		if err := a.Change([]byte(s)); err != nil {
			t.Fatal(s, err)
		}
	}
	must(`{"mode":"radio","radio":{"name":"VHF"}}`)
	must(`{"moreRadios":[{"name":"HF","band":"hf","mute":false}]}`)
	s := a.State("")
	if !s.Settings.TxOff || !s.Settings.More[0].Mute || s.Settings.Radio.Mute {
		t.Fatalf("the new radio may transmit: %+v", s.Settings)
	}
	wait(t, "both modems run", 30*time.Second, func() bool { return a.State("").LinkOK })
	if n := modems(); n != before+2 {
		t.Errorf("%d modems, want %d", n, before+2)
	}
	eng := a.eng
	must(`{"txOff":false}`)
	wait(t, "the first calls", 20*time.Second, func() bool { return a.State("").Me.Sent > 0 })
	for _, l := range a.Trace() {
		if strings.Contains(l, "sending") && strings.HasSuffix(l, "on HF") {
			t.Error("the muted radio sent: " + l)
		}
	}
	hf := a.State("").Settings.More[0]
	set := func(f func(*radio.Config)) {
		f(&hf)
		b, _ := json.Marshal(map[string]any{"moreRadios": []radio.Config{hf}})
		must(string(b))
	}
	set(func(c *radio.Config) { c.Mute = false; c.TxLevel = 30 })
	wait(t, "HF calls once it may", 30*time.Second, func() bool { return strings.Contains(strings.Join(a.Trace(), "\n"), "on HF") })
	set(func(c *radio.Config) { c.Off = true })
	wait(t, "the HF modem has gone", 10*time.Second, func() bool { return modems() == before+1 && a.State("").Radios[1].Off })
	wait(t, "the rest is well", 5*time.Second, func() bool { return a.State("").LinkOK })
	if a.eng != eng {
		t.Error("the station was restarted for a switch")
	}
	set(func(c *radio.Config) { c.Off = false })
	wait(t, "and it is back", 30*time.Second, func() bool { return a.State("").Radios[1].OK })
	// Removing the first leaves the other as it was.
	b, _ := json.Marshal(map[string]any{"radio": hf, "moreRadios": []radio.Config{}})
	must(string(b))
	if s := a.State("").Settings; s.More != nil || s.Radio.Band != "hf" || s.Radio.TxLevel != 30 {
		t.Errorf("%+v", s)
	}
	wait(t, "one modem", 30*time.Second, func() bool { return a.State("").LinkOK && modems() == before+1 })
}
