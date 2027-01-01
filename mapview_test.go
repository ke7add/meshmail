package main

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"image"
	"image/jpeg"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"meshmail/maps"
)

// The map through the page's door: nothing is fetched by itself, a file goes
// in, its pictures come out, and the station's own place need not be shared.
func TestMapScreens(t *testing.T) {
	asked := make(chan string, 100)
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { asked <- r.URL.Path; http.NotFound(w, r) }))
	defer site.Close()
	a := newApp(t, t.TempDir(), `{"call":"W7AAA"}`)
	a.maps.URL, a.maps.Tiles, a.maps.Hills = site.URL, site.URL, site.URL
	srv := httptest.NewServer(guard(a.routes(), ""))
	defer srv.Close()
	post := func(path string, b []byte) string {
		q, _ := http.NewRequest("POST", srv.URL+path, bytes.NewReader(b))
		q.Header.Set("X-Meshmail", "1")
		r, err := http.DefaultClient.Do(q)
		if err != nil {
			t.Fatal(err)
		}
		defer r.Body.Close()
		x, _ := io.ReadAll(r.Body)
		return string(x)
	}
	if err := a.Change([]byte(`{"aprs":{"lat":44.05,"lon":-121.3}}`)); err != nil {
		t.Fatal(err)
	}
	m := a.State("").Map
	if !m.Here || m.Lat != 44.05 || a.State("").Settings.APRS.Share || len(m.Need) == 0 || m.Need[0] != "N44W122" {
		t.Errorf("the station's place: %+v", m)
	}
	if len(asked) != 0 {
		t.Error("the map site was asked without the owner's word")
	}

	j, _ := json.Marshal(maps.Lines{V: 1, Lat: 44, Lon: -122, Width: 1720, Height: 2400})
	var pic, piece bytes.Buffer
	jpeg.Encode(&pic, image.NewGray(image.Rect(0, 0, 8, 8)), nil)
	z := zip.NewWriter(&piece)
	for n, c := range map[string][]byte{"lines.json": j, "relief.jpg": pic.Bytes()} {
		w, _ := z.Create(n)
		w.Write(c)
	}
	z.Close()
	if s := post("/api/map/file", []byte("nonsense")); !strings.Contains(s, "not a map file") {
		t.Error("nonsense: ", s)
	}
	if s := post("/api/map/file", piece.Bytes()); !strings.Contains(s, "ok") {
		t.Error("a piece: ", s)
	}
	for path, kind := range map[string]string{"/api/map/N44W122/relief.jpg?v=1": "image/jpeg", "/api/map/N44W122/lines.json": "application/json", "/api/map/skyhop73-map.zip": "application/zip", "/api/map/LICENSE.txt": "text/plain; charset=utf-8"} {
		r, err := http.Get(srv.URL + path)
		if err != nil || r.StatusCode != 200 || r.Header.Get("Content-Type") != kind {
			t.Error(path, err, r.Status, r.Header.Get("Content-Type"))
		}
		r.Body.Close()
	}
	if s := post("/api/map", []byte(`{"action":"fetch"}`)); !strings.Contains(s, "ok") {
		t.Error("fetch: ", s)
	}
	<-asked // now that the owner said so
	a.maps.Close()
}
