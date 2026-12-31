package maps

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"image"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

func made(t *testing.T, lat, lon int, change func(*Lines)) []byte {
	t.Helper()
	l := Lines{V: 1, Lat: lat, Lon: lon, Width: 1720, Height: 2400, Major: "M0 0L10 -5", Towns: [][]any{{"Bend", 1, 2, 3}}}
	if change != nil {
		change(&l)
	}
	j, _ := json.Marshal(l)
	var p, b bytes.Buffer
	jpeg.Encode(&p, image.NewGray(image.Rect(0, 0, 8, 8)), nil)
	z := zip.NewWriter(&b)
	for n, c := range map[string][]byte{"lines.json": j, "relief.jpg": p.Bytes()} {
		w, _ := z.Create(n)
		w.Write(c)
	}
	z.Close()
	return b.Bytes()
}

func TestAround(t *testing.T) {
	got := Around(44.05, -121.3, Reach)
	if got[0] != "N44W122" {
		t.Error("the piece the place is in does not come first: ", got)
	}
	for _, n := range []string{"N43W122", "N45W122", "N44W121", "N44W123"} {
		if !slices.Contains(got, n) {
			t.Error("missing ", n)
		}
	}
	if len(got) > 16 {
		t.Error("too many: ", got)
	}
	if got := Around(0.5, 179.9, 20); !slices.Contains(got, "N00W180") || !slices.Contains(got, "N00E179") {
		t.Error("across the date line: ", got)
	}
	if got := Around(-33.9, 18.4, 5); !slices.Contains(got, "S34E018") {
		t.Error("in the south: ", got)
	}
	if Around(90, 0, 75) != nil {
		t.Error("a map of the pole")
	}
}

func done(t *testing.T, s *Store) View {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		if v := s.View(44.05, -121.3, true); !v.Busy {
			return v
		}
	}
	t.Fatal("the fetch did not end")
	return View{}
}

func TestFetchKeepAndCarry(t *testing.T) {
	var mu sync.Mutex
	asked, broken := 0, false
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	add := func(n string, c []byte) {
		w, _ := z.CreateHeader(&zip.FileHeader{Name: n, Method: zip.Store})
		w.Write(c)
	}
	add("N44W122.map", made(t, 44, -122, nil))
	add("N10W010.map", make([]byte, 2*farEnd)) // so that not all is in the end
	add("N43W122.map", made(t, 43, -122, nil))
	z.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if r.UserAgent() != "SkyHop73/test" {
			t.Error("asked as ", r.UserAgent())
		}
		asked++
		if strings.HasPrefix(r.Header.Get("Range"), "bytes=-") {
			w.WriteHeader(http.StatusNotImplemented) // as GitHub's store does
			return
		}
		if broken {
			w.Write([]byte("<html>not a map"))
			return
		}
		if r.URL.Path == "/planet" {
			http.NotFound(w, r) // OpenFreeMap is gone, so the ready-made pieces serve
			return
		}
		http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(b.Bytes()))
	}))
	defer srv.Close()
	dir := filepath.Join(t.TempDir(), "maps")
	s := Open(dir, "SkyHop73/test")
	s.URL, s.Tiles, s.Hills = srv.URL, srv.URL+"/planet", srv.URL

	broken = true
	if v := s.View(44.05, -121.3, true); len(v.Need) == 0 || asked != 0 {
		t.Fatal("asked for something before the owner said so, or needs nothing")
	}
	s.Fetch(44.05, -121.3)
	if v := done(t, s); !v.Bad || len(v.Pieces) != 0 {
		t.Error("kept a page that is not a map: ", v)
	}
	mu.Lock()
	broken = false
	mu.Unlock()

	if err := s.Fetch(44.05, -121.3); err != nil {
		t.Fatal(err)
	}
	v := done(t, s)
	if len(v.Pieces) != 2 || len(v.Need) != 0 || v.Bad || !strings.Contains(v.Note, "saved") {
		t.Errorf("after the fetch: %+v", v)
	}
	srv.Close() // no internet from here on
	s = Open(dir, "SkyHop73/test")
	if b, err := s.Part("N44W122", "lines.json"); err != nil || !bytes.Contains(b, []byte("Bend")) {
		t.Error("not there after a restart: ", err)
	}
	for _, x := range [][2]string{{"N44W122", "../../settings.json"}, {"../maps/N44W122", "lines.json"}, {"N10W010", "lines.json"}} {
		if _, err := s.Part(x[0], x[1]); err == nil {
			t.Error("gave out ", x)
		}
	}

	var f bytes.Buffer
	if err := s.Save(&f); err != nil {
		t.Fatal(err)
	}
	other := Open(filepath.Join(t.TempDir(), "maps"), "")
	if n, err := other.Load(bytes.NewReader(f.Bytes()), int64(f.Len())); n != 2 || err != nil {
		t.Error("carried to another computer: ", n, err)
	}
	if err := other.Clear(); err != nil || len(other.View(0, 0, false).Pieces) != 0 {
		t.Error("not removed: ", err)
	}
	if fs, _ := os.ReadDir(other.dir); len(fs) != 0 {
		t.Error("files left: ", fs)
	}
	one := made(t, 45, 7, nil)
	if n, err := other.Load(bytes.NewReader(one), int64(len(one))); n != 1 || err != nil {
		t.Error("a single piece: ", n, err)
	}
}

func TestStop(t *testing.T) {
	hold := make(chan bool)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { <-hold; http.NotFound(w, r) }))
	defer srv.Close()
	s := Open(t.TempDir(), "")
	s.URL, s.Tiles, s.Hills = srv.URL, srv.URL+"/planet", srv.URL
	s.Fetch(44, -121)
	if s.Fetch(44, -121) == nil {
		t.Error("two fetches at once")
	}
	go func() { time.Sleep(20 * time.Millisecond); close(hold) }()
	s.Close()
	s.Close()
	if s.Fetch(44, -121) == nil {
		t.Error("a fetch after the end")
	}
}

func TestOddPieces(t *testing.T) {
	good := made(t, 44, -122, nil)
	if err := check("N44W122", good); err != nil {
		t.Fatal(err)
	}
	for what, b := range map[string][]byte{
		"another place":   made(t, 43, -122, nil),
		"a later version": made(t, 44, -122, func(l *Lines) { l.V = 2 }),
		"markup":          made(t, 44, -122, func(l *Lines) { l.Water = `M0 0"><script>` }),
		"no height":       made(t, 44, -122, func(l *Lines) { l.Height = 0 }),
		"cut short":       good[:len(good)/2],
	} {
		if check("N44W122", b) == nil {
			t.Error("took ", what)
		}
	}
	s := Open(t.TempDir(), "")
	for _, b := range [][]byte{nil, []byte("hello"), made(t, 144, -122, nil)} {
		if _, err := s.Load(bytes.NewReader(b), int64(len(b))); err == nil {
			t.Error("loaded nonsense")
		}
	}
}
