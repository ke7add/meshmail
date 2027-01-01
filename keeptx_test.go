package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A station on a real radio starts with transmit off, except straight after
// the restart that installs an update, when Restart's note says it was on.
func TestTransmitKeptAcrossUpdate(t *testing.T) {
	for _, c := range []struct {
		name  string
		note  string // "" for none
		txOff bool
	}{
		{"an ordinary start", "", true},
		{"a start just after an update, transmit was on", time.Now().UTC().Format(time.RFC3339), false},
		{"a note left an hour ago", time.Now().Add(-time.Hour).UTC().Format(time.RFC3339), true},
		{"a note that cannot be read", "yes", true},
	} {
		dir := t.TempDir()
		os.WriteFile(filepath.Join(dir, "settings.json"), []byte(`{"mode":"radio","txOff":false,"radio":{"kind":"kiss","addr":"127.0.0.1:1"}}`), 0o600)
		if c.note != "" {
			os.WriteFile(filepath.Join(dir, keepTxNote), []byte(c.note), 0o600)
		}
		a, err := OpenApp(dir)
		if err != nil {
			t.Fatal(err)
		}
		if a.set.TxOff != c.txOff {
			t.Errorf("%s: transmit off = %v, want %v", c.name, a.set.TxOff, c.txOff)
		}
		if _, err := os.Stat(filepath.Join(dir, keepTxNote)); err == nil {
			t.Errorf("%s: the note was not removed", c.name)
		}
		a.Close()
	}
}

// A version that does not know a radio's own switch, or HF, must not find
// transmit on for it.
func TestTransmitGoingBack(t *testing.T) {
	for _, c := range []struct {
		radio       string
		older, want bool
	}{
		{`{}`, true, true}, {`{"mute":true}`, true, false}, {`{"band":"hf"}`, true, false},
		{`{"mute":true}`, false, true}, {`{"band":"hf"}`, false, true},
	} {
		s := Settings{Mode: "radio"}
		if err := json.Unmarshal([]byte(c.radio), &s.Radio); err != nil {
			t.Fatal(err)
		}
		if got := s.txAfter(c.older); got != c.want {
			t.Errorf("%s, to an older version %v: transmit on %v", c.radio, c.older, got)
		}
		s.TxOff = true
		if s.txAfter(c.older) {
			t.Error("transmit was off and is on after the restart")
		}
	}
}
