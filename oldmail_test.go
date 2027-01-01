package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// After a change of callsign the mail under the old one can still be read,
// without changing it or the callsign on the air.
func TestOldCallsigns(t *testing.T) {
	dir := t.TempDir()
	a := newApp(t, dir, `{"call":"W7AAA","speed":20}`)
	if len(a.State("").Boxes) != 0 {
		t.Error("a new station lists earlier callsigns")
	}
	if _, err := a.Send("QK7PAL", "Before", "Sent under the old callsign"); err != nil {
		t.Fatal(err)
	}
	wait(t, "the message kept", 10*time.Second, func() bool { return len(a.State("").Mail["sent"]) == 1 })
	if err := a.Change([]byte(`{"call":"W7AAA-1"}`)); err != nil {
		t.Fatal(err)
	}
	s := a.State("")
	if len(s.Mail["sent"]) != 0 || len(s.Boxes) != 1 || s.Boxes[0] != "W7AAA" || s.Me.Call.String() != "W7AAA-1" {
		t.Fatalf("sent %d, earlier callsigns %v, on the air as %v", len(s.Mail["sent"]), s.Boxes, s.Me.Call)
	}
	old := filepath.Join(dir, "stations", "W7AAA")
	// A file that cannot be read is passed over, and left as it is.
	bad := filepath.Join(old, "mail", "bad.json")
	os.WriteFile(bad, []byte("{"), 0o600)
	files := func() string {
		all := map[string]string{}
		filepath.Walk(old, func(p string, i os.FileInfo, err error) error {
			if err == nil && !i.IsDir() {
				b, _ := os.ReadFile(p)
				all[p] = string(b)
			}
			return nil
		})
		b, _ := json.Marshal(all)
		return string(b)
	}
	before := files()
	m, err := a.OldMail("W7AAA")
	if err != nil || len(m["sent"]) != 1 || m["sent"][0].Subject != "Before" || m["sent"][0].Body != "Sent under the old callsign" {
		t.Fatal(m, err)
	}
	if files() != before {
		t.Error("looking at old mail changed its folder")
	}
	for _, c := range []string{"W7AAA-1", "W7ZZZ", "../stations/W7AAA", ""} {
		if _, err := a.OldMail(c); err == nil {
			t.Errorf("%q has old mail", c)
		}
	}
	// Changing back makes it the station's own mail again.
	if err := a.Change([]byte(`{"call":"W7AAA"}`)); err != nil {
		t.Fatal(err)
	}
	if s := a.State(""); len(s.Mail["sent"]) != 1 || len(s.Boxes) != 0 {
		t.Errorf("back again: sent %d, earlier callsigns %v", len(s.Mail["sent"]), s.Boxes)
	}
}
