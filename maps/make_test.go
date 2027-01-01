package maps

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"math"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
)

func field(n int, b []byte) []byte {
	o := binary.AppendUvarint(nil, uint64(n)<<3|2)
	return append(binary.AppendUvarint(o, uint64(len(b))), b...)
}

func packed(vs ...uint64) (b []byte) {
	for _, v := range vs {
		b = binary.AppendUvarint(b, v)
	}
	return b
}

// drawn makes one layer of a tile, with a single feature.
func drawn(name string, kind int, tags map[string]string, ring bool, ps ...point) []byte {
	var f, keys, vals []byte
	var at []uint64
	i := uint64(0)
	for k, v := range tags {
		at = append(at, i, i)
		keys, vals = append(keys, field(3, []byte(k))...), append(vals, field(4, field(1, []byte(v)))...)
		i++
	}
	zig := func(v float64) uint64 { return uint64(int64(v)<<1 ^ int64(v)>>63) }
	g := []uint64{1<<3 | 1, zig(ps[0].x), zig(ps[0].y)}
	if len(ps) > 1 {
		g = append(g, uint64(len(ps)-1)<<3|2)
	}
	for i := 1; i < len(ps); i++ {
		g = append(g, zig(ps[i].x-ps[i-1].x), zig(ps[i].y-ps[i-1].y))
	}
	if ring {
		g = append(g, 1<<3|7)
	}
	f = append(f, field(2, packed(at...))...)
	f = append(append(f, 3<<3), byte(kind))
	f = append(f, field(4, packed(g...))...)
	l := append(field(1, []byte(name)), field(2, f)...)
	return field(3, append(append(l, keys...), vals...))
}

// A map service with a road from west to east through every tile, a lake over
// all of it, and a town in each; and hills that rise to the east.
func service(t *testing.T) (*Store, *[]string, func()) {
	var mu sync.Mutex
	asked := &[]string{}
	var road []byte
	for _, l := range [][]byte{
		drawn("transportation", 2, map[string]string{"class": "primary"}, false, point{-64, 2048}, point{4160, 2048}),
		drawn("transportation_name", 2, map[string]string{"class": "primary", "ref": "97", "network": "us-highway"}, false, point{-64, 2048}, point{4160, 2048}),
		drawn("water", 3, map[string]string{"class": "lake"}, true, point{-64, -64}, point{4160, -64}, point{4160, 4160}, point{-64, 4160}),
		drawn("place", 1, map[string]string{"class": "town", "name": "Мадрас", "name:latin": "Madras"}, false, point{100, 100}),
		drawn("building", 3, map[string]string{}, true, point{0, 0}, point{9, 0}, point{9, 9}),
	} {
		road = append(road, l...)
	}
	img := image.NewNRGBA(image.Rect(0, 0, 256, 256))
	for i := range 256 * 256 {
		img.Set(i%256, i/256, color.NRGBA{131, uint8(i % 256), 0, 255})
	}
	var hill bytes.Buffer
	png.Encode(&hill, img)
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		*asked = append(*asked, r.URL.Path)
		mu.Unlock()
		if r.UserAgent() != "SkyHop73/test" {
			t.Error("asked as ", r.UserAgent())
		}
		switch {
		case r.URL.Path == "/planet":
			json.NewEncoder(w).Encode(map[string]any{"tiles": []string{srv.URL + "/new/{z}/{x}/{y}.pbf"}})
		case strings.HasPrefix(r.URL.Path, "/new/11/"):
			w.Write(road)
		case strings.HasPrefix(r.URL.Path, "/hills/10/"):
			w.Write(hill.Bytes())
		default:
			http.NotFound(w, r)
		}
	}))
	s := Open(t.TempDir(), "SkyHop73/test")
	s.URL, s.Tiles, s.Hills = srv.URL+"/none", srv.URL+"/planet", srv.URL+"/hills"
	return s, asked, func() { s.Close(); srv.Close() }
}

func TestMakePiece(t *testing.T) {
	s, _, end := service(t)
	defer end()
	m, err := s.maker()
	if err != nil {
		t.Fatal(err)
	}
	b, err := m.piece(44, -122)
	if err != nil {
		t.Fatal(err)
	}
	if err := check("N44W122", b); err != nil {
		t.Fatal(err)
	}
	z, _ := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	j, _ := part(z, "lines.json", mostLines)
	var l Lines
	json.Unmarshal(j, &l)
	// The road is one line across for each row of tiles, though it came in pieces.
	g := newGrid(tileZoom, 44, -122, 0)
	if n := strings.Count(l.Major, "M"); n != g.y1-g.y0+1 && n != g.y1-g.y0 || !strings.HasPrefix(l.Major, "M0 ") && !strings.Contains(l.Major, "L0 ") {
		t.Errorf("roads for %d rows: %s", g.y1-g.y0+1, l.Major)
	}
	// Each tile's lake stops at the tile, or they would cancel out.
	if n := strings.Count(l.Water, "z"); n != (g.x1-g.x0+1)*(g.y1-g.y0+1) {
		t.Error("lakes: ", n)
	}
	if len(l.Shields) != 1 || l.Shields[0][0] != "97" || len(l.Towns) < 20 || l.Towns[0][0] != "Madras" || l.Towns[0][3] != 2.0 {
		t.Error("signs and towns: ", l.Shields, l.Towns)
	}
	if p, err := part(z, "LICENSE.txt", 1<<20); err != nil || !bytes.Contains(p, []byte("OpenFreeMap")) {
		t.Error("no credits in the piece: ", err)
	}
	p, _ := part(z, "relief.jpg", mostPiece)
	img, err := jpeg.Decode(bytes.NewReader(p))
	if err != nil || img.Bounds().Dx() != 1720 || float64(img.Bounds().Dy()) != math.Round(l.Height) {
		t.Error("hills: ", err)
	}
}

func TestFetchMakes(t *testing.T) {
	s, asked, end := service(t)
	defer end()
	if err := s.Fetch(44.05, -121.3); err != nil {
		t.Fatal(err)
	}
	v := done(t, s)
	if len(v.Pieces) != 13 || len(v.Need) != 0 || v.Bad {
		t.Errorf("%+v", v)
	}
	seen, tiles := map[string]bool{}, 0
	for _, p := range *asked {
		if seen[p] {
			t.Error("asked twice for ", p)
		}
		seen[p] = true
		if strings.HasPrefix(p, "/new/") {
			tiles++
		}
	}
	if tiles > 1000 || seen["/none"] {
		t.Error(tiles, " tiles, or asked for the ready-made map with no need")
	}
}

// One press never takes more than OpenFreeMap allows.
func TestFetchLimits(t *testing.T) {
	for what, set := range map[string]func(*maker){"tiles": func(m *maker) { m.count = mostTiles }, "bytes": func(m *maker) { m.bytes = mostBytes + 1 }} {
		s, asked, end := service(t)
		m, err := s.maker()
		if err != nil {
			t.Fatal(err)
		}
		set(m)
		if _, err := m.piece(44, -122); !errors.Is(err, errFull) || len(*asked) != 1 {
			t.Error(what, ": ", err, len(*asked))
		}
		end()
	}
}

func TestLines(t *testing.T) {
	if got := cutLine([]point{{-5, 5}, {5, 5}, {5, 15}, {6, 15}, {6, 5}}, 0, 0, 10, 10); !reflect.DeepEqual(got, [][]point{{{0, 5}, {5, 5}, {5, 10}}, {{6, 10}, {6, 5}}}) {
		t.Error("cut: ", got)
	}
	if got := cutLine([]point{{-5, 20}, {20, 20}}, 0, 0, 10, 10); got != nil {
		t.Error("outside: ", got)
	}
	if a := areaOf(cutArea([]point{{-5, -5}, {5, -5}, {5, 5}, {-5, 5}}, 0, 0, 10, 10)); a != 25 {
		t.Error("area: ", a)
	}
	// Three in a row, one of them backwards; a ring; and a crossroads.
	if got := join([][]point{{{10, 0}, {20, 0}}, {{10, 0}, {0, 0}}, {{20, 0}, {30, 0}}}); len(got) != 1 || length(got[0]) != 30 || len(got[0]) != 4 {
		t.Error("in a row: ", got)
	}
	if got := join([][]point{{{0, 0}, {9, 0}}, {{9, 0}, {9, 9}}, {{9, 9}, {0, 0}}}); len(got) != 1 || len(got[0]) != 4 {
		t.Error("ring: ", got)
	}
	if got := join([][]point{{{0, 0}, {9, 0}}, {{9, 0}, {9, 9}}, {{9, 0}, {18, 0}}}); len(got) != 3 {
		t.Error("crossroads: ", got)
	}
	if got := thinLine([]point{{0, 0}, {5, .5}, {10, 0}, {10, 10}}, 1); !reflect.DeepEqual(got, []point{{0, 0}, {10, 0}, {10, 10}}) {
		t.Error("thin: ", got)
	}
}

func TestOddTiles(t *testing.T) {
	good := drawn("water", 3, map[string]string{"class": "lake"}, true, point{0, 0}, point{9, 0}, point{9, 9})
	want := map[string]bool{"water": true}
	if ls, err := tile(good, want); err != nil || len(ls["water"].features) != 1 {
		t.Fatal(err, ls)
	}
	for i := range good {
		tile(good[:i], want) // must not fall over
		for _, c := range []byte{0, 0x7f, 0xff} {
			b := bytes.Clone(good)
			b[i] = c
			tile(b, want)
		}
	}
	if _, err := drawing([]uint64{1<<32 | 1, 0, 0}); err == nil {
		t.Error("took more points than there are")
	}
}
