package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// What neighbours said of this station's signal holds for the settings it was
// said under. After a change of setup the station must start without it.
func TestSetupForgetsNeighbors(t *testing.T) {
	dir := t.TempDir()
	a := newApp(t, dir, `{"call":"W7AAA","speed":20}`)
	wait(t, "a neighbour", 20*time.Second, func() bool { return len(a.State("").Me.Neighbors) > 0 })
	if err := a.Change([]byte(`{"place":2}`)); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "stations", "W7AAA", "neighbors.json")); err == nil {
		t.Error("the station still has what it knew of its neighbours under the old setup")
	}
}
