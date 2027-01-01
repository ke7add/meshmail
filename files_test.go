package main

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"meshmail/core"
)

// The longest message goes through the page's own door, even one that JSON
// makes much longer. It was refused as too large when it was mostly lines or
// quotes, though it was within the limit the page shows.
func TestLongestMessageOverHTTP(t *testing.T) {
	a := newApp(t, t.TempDir(), `{"call":"W7AAA","txOff":true}`)
	h := guard(a.routes(), "")
	send := func(body string) int {
		b, _ := json.Marshal(map[string]string{"to": "W7BBB", "body": body})
		r := httptest.NewRequest("POST", "http://127.0.0.1:8073/api/send", bytes.NewReader(b))
		r.Header.Set("X-Meshmail", "1")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	for _, c := range []string{"x", "\n", `"`, "\x01"} {
		if got := send("a" + strings.Repeat(c, core.MaxBody-1)); got != 200 {
			t.Errorf("a full-length message of %q: %d", c, got)
		}
	}
	if got := send(strings.Repeat("x", core.MaxBody+1)); got != 400 {
		t.Error("one character over: ", got)
	}
}
