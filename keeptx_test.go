package main

import (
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
