package main

import (
	"bytes"
	"encoding/xml"
	"io"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestTabIcon(t *testing.T) {
	logo, err := web.ReadFile("web/favicon.svg")
	if err != nil {
		t.Fatal(err)
	}
	get := func(q string) string {
		w := httptest.NewRecorder()
		serveIcon(logo)(w, httptest.NewRequest("GET", "/favicon.svg"+q, nil))
		d := xml.NewDecoder(bytes.NewReader(w.Body.Bytes()))
		for {
			if _, err := d.Token(); err == io.EOF {
				break
			} else if err != nil {
				t.Fatalf("%q: %v", q, err)
			}
		}
		return w.Body.String()
	}
	for _, q := range []string{"", "?mail=0&chat=0", "?mail=-3", "?mail=%3Cscript%3E"} {
		if get(q) != string(logo) {
			t.Errorf("%q: not the plain picture", q)
		}
	}
	for q, want := range map[string][]string{"?mail=2": {">2</text>"}, "?chat=3": {">3</text>"}, "?mail=2&chat=14": {">2</text>", ">9+</text>"}} {
		got := get(q)
		if strings.Count(got, "</text>") != len(want) {
			t.Errorf("%q: %d counts", q, strings.Count(got, "</text>"))
		}
		for _, w := range want {
			if !strings.Contains(got, w) {
				t.Errorf("%q: no %s", q, w)
			}
		}
	}
}
