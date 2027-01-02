package main

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestSavedGroups(t *testing.T) {
	dir := t.TempDir()
	a := newApp(t, dir, `{"call":"W7AAA"}`)
	for _, c := range []struct {
		was, name, calls, err string
	}{
		{"", "Net", "w7bbb W7CCC w7bbb", ""},
		{"", " Fire   crew ", "W7BBB KE7-D2", ""},
		{"", "net", "W7BBB W7CCC", "already"},
		{"", "W7NET", "W7BBB W7CCC", "callsign"},
		{"", "a, b", "W7BBB W7CCC", "commas"},
		{"", strings.Repeat("x", 25), "W7BBB W7CCC", "24"},
		{"", "One", "W7BBB", "2 to 10"},
		{"", "Bad", "W7BBB HELLO", "Check the callsign"},
		{"", "", "W7BBB W7CCC", "name"},
		{"Gone", "Here", "W7BBB W7CCC", "no saved group"},
		{"Fire crew", "NET", "W7BBB W7CCC", "already"},
		{"Fire crew", "Fire", "W7BBB W7CCC W7DDD", ""},
		{"net", "NET", "W7BBB W7CCC", ""},
	} {
		err := a.SaveGroup(c.was, c.name, strings.Fields(c.calls))
		if (err == nil) != (c.err == "") || err != nil && !strings.Contains(err.Error(), c.err) {
			t.Errorf("%q to %q: %v", c.was, c.name, err)
		}
	}
	// Other settings leave them alone, whatever they say, and a restart too.
	if err := a.Change([]byte(`{"hopLimit":7,"groups":[{"name":"X","calls":["Y"]}]}`)); err != nil {
		t.Fatal(err)
	}
	a.mu.Lock()
	a.stop()
	a.mu.Unlock()
	a = newApp(t, dir, "")
	b, _ := json.Marshal(a.set.Groups)
	if string(b) != `[{"name":"Fire","calls":["W7BBB","W7CCC","W7DDD"]},{"name":"NET","calls":["W7BBB","W7CCC"]}]` {
		t.Error(string(b))
	}
	if err := a.SaveGroup("Fire", "", nil); err != nil || len(a.set.Groups) != 1 {
		t.Error("not removed: ", err, a.set.Groups)
	}
}

// One message from the Write form to several callsigns, in the practice region.
func TestSendSeveral(t *testing.T) {
	a := newApp(t, t.TempDir(), `{"call":"W7AAA","speed":20}`)
	wait(t, "a home cloud", 20*time.Second, func() bool { return a.State("").Me.Home.String() != "" })
	for to, want := range map[string]string{"": "Enter a callsign", "QK7ANN, hello": `"hello"`, "QK7ANN W7AAA": "your own"} {
		if _, err := a.Send(to, "s", "text"); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v", to, err)
		}
	}
	id, err := a.Send("qk7ann; QK7JOE,QR1VAL", "Net", "At seven.")
	if err != nil {
		t.Fatal(err)
	}
	var sent []*mailView
	wait(t, "all have it", 60*time.Second, func() bool {
		sent = a.State("").Mail["sent"]
		n := 0
		for _, m := range sent {
			if m.Status == "delivered" {
				n++
			}
		}
		return n == 3
	})
	seen := false
	for _, m := range sent {
		seen = seen || m.ID == id
		if m.Group == "" || m.Group != sent[0].Group || m.Body != "To: QK7ANN, QK7JOE, QR1VAL\n\nAt seven." {
			t.Errorf("%+v", m)
		}
	}
	if !seen {
		t.Error("the message given back is not under Sent")
	}
}
