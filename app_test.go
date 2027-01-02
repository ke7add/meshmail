package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func newApp(t *testing.T, dir, set string) *App {
	t.Helper()
	a, err := OpenApp(dir)
	if err != nil {
		t.Fatal(err)
	}
	if set != "" {
		if err := a.Change([]byte(set)); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() { a.mu.Lock(); a.stop(); a.mu.Unlock() })
	return a
}

func wait(t *testing.T, what string, d time.Duration, f func() bool) {
	t.Helper()
	for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		if f() {
			return
		}
	}
	t.Fatal("timed out: ", what)
}

func TestTwoComputers(t *testing.T) {
	d1, d2 := t.TempDir(), t.TempDir()
	a := newApp(t, d1, `{"call":"W7AAA","share":true,"speed":20}`)
	b := newApp(t, d2, `{"call":"W7BBB","mode":"join","join":"127.0.0.1","place":2}`)
	wait(t, "joined", 20*time.Second, func() bool { return a.State("").Me.Home.String() != "" && b.State("").Me.Home.String() != "" })
	if h := b.State("").Me.Home.String(); h != "QR3BAY" {
		t.Error("second computer is at ", h)
	}
	if _, err := a.Send("w7bbb", "hello", "from the first computer"); err != nil {
		t.Fatal(err)
	}
	wait(t, "arrives with receipt", 60*time.Second, func() bool {
		s, m := a.State(""), b.State("")
		return len(m.Mail["inbox"]) == 1 && s.Mail["sent"][0].Status == "delivered"
	})
	// The second computer is switched off, mail waits, and it comes back.
	b.mu.Lock()
	b.stop()
	b.mu.Unlock()
	a.Send("W7BBB", "later", "for when you are back")
	wait(t, "held", 60*time.Second, func() bool { return a.State("").Mail["sent"][0].Status == "held" })
	b2 := newApp(t, d2, "")
	wait(t, "delivered after return", 90*time.Second, func() bool {
		return len(b2.State("").Mail["inbox"]) == 2 && a.State("").Mail["sent"][0].Status == "delivered"
	})
	// A third computer may not take a callsign that is in use.
	c := newApp(t, t.TempDir(), `{"call":"W7AAA","mode":"join","join":"127.0.0.1"}`)
	wait(t, "refusal", 10*time.Second, func() bool { return strings.Contains(c.State("").Link, "already in use") })
}

func TestRestartKeepsMail(t *testing.T) {
	dir := t.TempDir()
	a := newApp(t, dir, `{"call":"W7AAA","speed":20}`)
	if err := a.Change([]byte(`{"txOff":true}`)); err != nil {
		t.Fatal(err)
	}
	a.Send("QK7PAL", "one", "written with transmit off")
	time.Sleep(300 * time.Millisecond)
	a.mu.Lock()
	a.stop()
	a.mu.Unlock()
	b := newApp(t, dir, `{"txOff":false}`)
	wait(t, "sent after restart, with an answer", 90*time.Second, func() bool {
		s := b.State("")
		return s.Mail["sent"][0].Status == "delivered" && len(s.Mail["inbox"]) == 1
	})
}

func TestWebGuard(t *testing.T) {
	a := newApp(t, t.TempDir(), `{"call":"W7AAA"}`)
	try := func(h http.Handler, method, host, path, body string, head map[string]string) int {
		r := httptest.NewRequest(method, "http://"+host+path, bytes.NewReader([]byte(body)))
		for k, v := range head {
			r.Header.Set(k, v)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	ok := map[string]string{"X-Meshmail": "1"}
	h := guard(a.routes(), "")
	for i, c := range []struct{ got, want int }{
		{try(h, "GET", "127.0.0.1:8073", "/api/state", "", nil), 200},
		{try(h, "GET", "evil.example", "/api/state", "", nil), 403},
		{try(h, "POST", "127.0.0.1:8073", "/api/send", `{}`, nil), 403},
		{try(h, "POST", "127.0.0.1:8073", "/api/send", `{"to":"W7BBB","body":"x"}`, ok), 200},
		{try(h, "POST", "127.0.0.1:8073", "/api/send", `{"to":"??","body":"x"}`, ok), 400},
		{try(guard(a.routes(), "longpassword"), "GET", "10.0.0.2", "/api/state", "", nil), 401},
	} {
		if c.got != c.want {
			t.Error("case ", i, ": ", c.got, " not ", c.want)
		}
	}
}

func TestBadSettings(t *testing.T) {
	a := newApp(t, t.TempDir(), `{"call":"W7AAA"}`)
	for _, s := range []string{`{"call":"HELLO"}`, `{"call":"QK7PAL"}`, `{"place":99}`, `{"place":-1}`, `{"role":7}`, `{"speed":0}`, `{"hopLimit":99}`, `{"mode":"x"}`, `{"mode":"join","join":""}`, `nonsense`} {
		if a.Change([]byte(s)) == nil {
			t.Error("accepted ", s)
		}
	}
	b, _ := json.Marshal(a.State("").Settings)
	if !strings.Contains(string(b), "W7AAA") {
		t.Error(fmt.Sprint(string(b)))
	}
}

// The guide shows by itself for someone new, here or to a real radio, and not
// for a station that was set up before there was one.
func TestGuide(t *testing.T) {
	a := newApp(t, t.TempDir(), "")
	if a.State("").Settings.Guide {
		t.Error("before there is a callsign")
	}
	try := func(set string, want bool) {
		t.Helper()
		if err := a.Change([]byte(set)); err != nil {
			t.Fatal(err)
		}
		if s := a.State("").Settings; s.Guide != want || s.Mode == "radio" && !s.TxOff {
			t.Errorf("after %s: guide %v, transmit off %v", set, s.Guide, s.TxOff)
		}
	}
	try(`{"call":"W7AAA"}`, true)
	try(`{"guide":false}`, false)
	try(`{"mode":"radio","radio":{"kind":"kiss","addr":"127.0.0.1:1"}}`, true)
	try(`{"guide":false}`, false)
	try(`{"radio":{"kind":"kiss","addr":"127.0.0.1:1","ptt":"none"}}`, false)
	try(`{"mode":"practice"}`, false)
	try(`{"mode":"radio"}`, false)
}

// N0CALL is for practice: it never gets on a real radio, and never on the air.
func TestNoCall(t *testing.T) {
	a := newApp(t, t.TempDir(), "")
	for _, c := range []string{"N0CALL", "n0call-7"} {
		if a.Change([]byte(`{"call":"`+c+`","mode":"radio","radio":{"kind":"kiss","addr":"127.0.0.1:1"}}`)) == nil {
			t.Error(c + " went on a real radio")
		}
		if err := a.Change([]byte(`{"call":"` + c + `","mode":"practice"}`)); err != nil {
			t.Error(err)
		}
		if a.Change([]byte(`{"mode":"radio","radio":{"kind":"kiss","addr":"127.0.0.1:1"}}`)) == nil {
			t.Error(c + " went from practice to a real radio")
		}
	}
	if err := a.Change([]byte(`{"call":"QK1TST","mode":"radio","radio":{"kind":"kiss","addr":"127.0.0.1:1"}}`)); err != nil {
		t.Fatal(err)
	}
	if a.Change([]byte(`{"call":"N0CALL"}`)) == nil {
		t.Error("a station on a real radio became N0CALL")
	}
	a.set.Call, a.set.TxOff = "N0CALL", true // as an older version may have left it
	if a.Change([]byte(`{"txOff":false}`)) == nil {
		t.Error("N0CALL may transmit")
	}
}
