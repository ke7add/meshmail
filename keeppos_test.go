package main

import (
	"os"
	"path/filepath"
	"testing"
)

// A change of a radio setting keeps the places heard; going from the practice
// channel to a real radio does not, as those stations are made up.
func TestPositionsOverChange(t *testing.T) {
	dir := t.TempDir()
	a := newApp(t, dir, `{"call":"W7AAA","speed":20}`)
	a.mu.Lock()
	a.stop()
	a.mu.Unlock()
	f := filepath.Join(dir, "stations", "W7AAA", "positions.json")
	kept := func() bool { _, err := os.Stat(f); return err == nil }
	put := func() {
		if err := os.WriteFile(f, []byte(`[]`), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	put()
	if err := a.Change([]byte(`{"place":2}`)); err != nil || !kept() {
		t.Fatal("places were dropped by a change of setup", err)
	}
	a.Change([]byte(`{"mode":"join","join":"127.0.0.1:1"}`))
	if kept() {
		t.Error("places of the practice channel were kept for another channel")
	}
}
