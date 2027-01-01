package maps

import (
	"archive/zip"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"math"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// A station makes its own pieces: roads, water and towns from OpenFreeMap, and
// hills from the open Terrain Tiles.
const (
	Tiles = "https://tiles.openfreemap.org/planet"
	Hills = "https://s3.amazonaws.com/elevation-tiles-prod/terrarium"

	dots     = 1720 // to a degree of longitude
	tileZoom = 11   // the first with the smaller through roads
	hillZoom = 10

	// OpenFreeMap allows one download of an area, which the user starts, up to
	// 3,000 tiles and 50 MB with 4 requests at a time and a User-Agent of our
	// own: https://openfreemap.org/tos/. Since 4 tiles may be on their way when
	// the count is looked at, no tile may be over 1 MB.
	atOnce    = 4
	mostTiles = 3000
	mostTile  = 1 << 20
	mostBytes = 50_000_000 - atOnce*mostTile
)

var errFull = errors.New("That is as much as the map service gives at one time. Press the button again for the rest.")

// maker brings tiles and makes pieces of them, for one press of the button.
type maker struct {
	s      *Store
	tiles  string // with {z}, {x} and {y}
	gate   chan struct{}
	mu     sync.Mutex
	count  int
	bytes  int64
	shared map[string][]byte // tiles that the next pieces need too
}

// maker asks OpenFreeMap where its newest tiles are.
func (s *Store) maker() (*maker, error) {
	m := &maker{s: s, gate: make(chan struct{}, atOnce), shared: map[string][]byte{}}
	b, err := m.get(s.Tiles, 1<<20)
	if err != nil {
		return nil, err
	}
	var j struct {
		Tiles []string `json:"tiles"`
	}
	if json.Unmarshal(b, &j) != nil || len(j.Tiles) == 0 {
		return nil, errNotMap
	}
	m.tiles = j.Tiles[0]
	a, err := url.Parse(m.tiles)
	home, _ := url.Parse(s.Tiles)
	if err != nil || home == nil || a.Scheme != home.Scheme || !strings.Contains(m.tiles, "{z}") || !strings.Contains(m.tiles, "{x}") || !strings.Contains(m.tiles, "{y}") {
		return nil, errNotMap
	}
	return m, nil
}

// get brings one file, unpacked. No answer and no such file are not the same:
// for the second there are no bytes.
func (m *maker) get(from string, most int64) ([]byte, error) {
	m.gate <- struct{}{}
	defer func() { <-m.gate }()
	select {
	case <-m.s.stop:
		return nil, errPart
	default:
	}
	var last error
	for range 3 {
		b, again, err := m.once(from, most)
		if !again {
			return b, err
		}
		last = err
	}
	return nil, last
}

func (m *maker) once(from string, most int64) (b []byte, again bool, err error) {
	q, err := http.NewRequestWithContext(m.s.ctx, "GET", from, nil)
	if err != nil {
		return nil, false, errNotMap
	}
	q.Header.Set("User-Agent", m.s.Agent)
	q.Header.Set("Accept-Encoding", "gzip") // by hand, to count what comes
	ours := m.tiles != "" && !strings.HasPrefix(from, m.s.Hills)
	if ours {
		m.mu.Lock()
		full := m.count >= mostTiles || m.bytes > mostBytes
		m.count++
		m.mu.Unlock()
		if full {
			return nil, false, errFull
		}
	}
	r, err := m.s.Client.Do(q)
	if err != nil {
		return nil, true, errReach
	}
	defer r.Body.Close()
	switch {
	case r.StatusCode == http.StatusNotFound || r.StatusCode == http.StatusNoContent:
		return nil, false, nil
	case r.StatusCode == http.StatusTooManyRequests:
		return nil, false, errors.New("The map service is busy. Try again later.")
	case r.StatusCode != http.StatusOK:
		return nil, r.StatusCode >= 500, fmt.Errorf("The map service answered with error %d. Try again later.", r.StatusCode)
	}
	b, err = io.ReadAll(io.LimitReader(r.Body, most+1))
	if ours {
		m.mu.Lock()
		m.bytes += int64(len(b))
		m.mu.Unlock()
	}
	if err != nil {
		return nil, true, errPart
	}
	if int64(len(b)) > most {
		return nil, false, errNotMap
	}
	if r.Header.Get("Content-Encoding") == "gzip" {
		z, err := gzip.NewReader(bytes.NewReader(b))
		if err != nil {
			return nil, false, errNotMap
		}
		b, err = io.ReadAll(io.LimitReader(z, 16*most+1))
		if err != nil || int64(len(b)) > 16*most {
			return nil, false, errNotMap
		}
	}
	return b, false, nil
}

func mercator(lat float64) float64 {
	return math.Asinh(math.Tan(lat*math.Pi/180)) * 180 / math.Pi
}

// grid is the tiles of one zoom that lie under a square, and turns places in
// them into dots from the square's north-west corner.
type grid struct {
	zoom           int
	size           float64 // of a tile, in dots
	left, top      float64 // of tile 0, 0
	x0, x1, y0, y1 int
	w, h           float64
}

func newGrid(zoom, lat, lon int, edge float64) grid {
	n := float64(int(1) << zoom)
	north := mercator(float64(lat + 1))
	g := grid{zoom: zoom, size: 360 / n * dots, w: dots, h: (north - mercator(float64(lat))) * dots}
	g.left, g.top = (-180-float64(lon))*dots, (north-180)*dots
	last := int(n) - 1
	in := func(v float64) int { return max(0, min(last, int(math.Floor(v)))) }
	g.x0, g.x1 = in((-edge-g.left)/g.size), in((g.w+edge-g.left)/g.size)
	g.y0, g.y1 = in((-edge-g.top)/g.size), in((g.h+edge-g.top)/g.size)
	// A tile that only touches the square is no use.
	if edge == 0 {
		if g.left+float64(g.x1)*g.size > g.w-1e-6 && g.x1 > g.x0 {
			g.x1--
		}
		if g.top+float64(g.y1)*g.size > g.h-1e-6 && g.y1 > g.y0 {
			g.y1--
		}
	}
	return g
}

func (g grid) corner(x, y int) (float64, float64) {
	return g.left + float64(x)*g.size, g.top + float64(y)*g.size
}

// bring gets every tile of a grid. use is called for one at a time.
func (m *maker) bring(g grid, address string, most int64, use func(x, y int, b []byte) error) error {
	var wg sync.WaitGroup
	var one sync.Mutex
	var bad error
	for y := g.y0; y <= g.y1; y++ {
		for x := g.x0; x <= g.x1; x++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				a := strings.NewReplacer("{z}", strconv.Itoa(g.zoom), "{x}", strconv.Itoa(x), "{y}", strconv.Itoa(y)).Replace(address)
				m.mu.Lock()
				b, ok := m.shared[a]
				m.mu.Unlock()
				one.Lock()
				stop := bad != nil
				one.Unlock()
				if stop {
					return
				}
				var err error
				if !ok {
					b, err = m.get(a, most)
				}
				one.Lock()
				defer one.Unlock()
				if err == nil && b != nil && bad == nil {
					err = use(x, y, b)
				}
				if err != nil && bad == nil {
					bad = err
				}
				if l, t := g.corner(x, y); err == nil && !ok && (l < 0 || t < 0 || l+g.size > g.w || t+g.size > g.h) {
					m.mu.Lock()
					m.shared[a] = b
					m.mu.Unlock()
				}
			}()
		}
	}
	wg.Wait()
	return bad
}

// piece makes the square with its south-west corner at a place.
func (m *maker) piece(lat, lon int) ([]byte, error) {
	l, err := m.lines(lat, lon)
	if err != nil {
		return nil, err
	}
	if l.Rivers == "" && l.Minor == "" && l.Mid == "" && l.Major == "" && len(l.Towns) == 0 {
		return nil, errNone // open sea
	}
	p, err := m.relief(lat, lon)
	if err != nil {
		return nil, err
	}
	j, err := json.Marshal(l)
	if err != nil {
		return nil, err
	}
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for _, f := range []struct {
		name string
		how  uint16
		b    []byte
	}{{"lines.json", zip.Deflate, j}, {"relief.jpg", zip.Store, p}, {"LICENSE.txt", zip.Deflate, License}} {
		w, err := z.CreateHeader(&zip.FileHeader{Name: f.name, Method: f.how})
		if err == nil {
			_, err = w.Write(f.b)
		}
		if err != nil {
			return nil, err
		}
	}
	if err := z.Close(); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

type town struct {
	name       string
	x, y       int
	size, rank int
}

func (m *maker) lines(lat, lon int) (*Lines, error) {
	g := newGrid(tileZoom, lat, lon, 0)
	ways := map[string][][]point{}
	refs := map[string][][]point{} // by network and number
	var water strings.Builder
	var towns []town
	layers := map[string]bool{"transportation": true, "transportation_name": true, "water": true, "waterway": true, "place": true}
	err := m.bring(g, m.tiles, mostTile, func(x, y int, b []byte) error {
		ls, err := tile(b, layers)
		if err != nil {
			return errNotMap
		}
		left, top := g.corner(x, y)
		// Tiles overlap a little, so take from each only what is its own.
		x0, y0, x1, y1 := math.Max(0, left), math.Max(0, top), math.Min(g.w, left+g.size), math.Min(g.h, top+g.size)
		for name, l := range ls {
			step := g.size / l.extent
			for _, f := range l.features {
				for _, p := range f.parts {
					for i := range p {
						p[i] = point{left + p[i].x*step, top + p[i].y*step}
					}
				}
				class := f.tags["class"]
				switch {
				case name == "transportation" && f.kind == 2, name == "waterway" && f.kind == 2 && class == "river":
					for _, p := range f.parts {
						ways[class] = append(ways[class], cutLine(p, x0, y0, x1, y1)...)
					}
				case name == "transportation_name" && f.kind == 2:
					ref := f.tags["ref"]
					if ref != "" && len(ref) <= 5 && (class == "motorway" || class == "trunk" || class == "primary") {
						for _, p := range f.parts {
							k := f.tags["network"] + "\x00" + ref
							refs[k] = append(refs[k], cutLine(p, x0, y0, x1, y1)...)
						}
					}
				case name == "water" && f.kind == 3 && f.tags["intermittent"] != "1":
					for _, p := range f.parts {
						r := cutArea(p, x0, y0, x1, y1)
						least := 80.0
						for _, q := range r { // part of something larger, next door
							if q.x == x0 || q.x == x1 || q.y == y0 || q.y == y1 {
								least = 3
							}
						}
						if areaOf(r) >= least {
							write(&water, thinRing(r, 1.1), "z")
						}
					}
				case name == "place" && f.kind == 1:
					size, ok := map[string]int{"city": 3, "town": 2, "village": 1, "hamlet": 0}[class]
					n := f.tags["name:latin"]
					if n == "" {
						n = f.tags["name"]
					}
					if r := []rune(n); len(r) > 40 {
						n = string(r[:40])
					}
					rank, err := strconv.Atoi(f.tags["rank"])
					if err != nil {
						rank = 99
					}
					for _, p := range f.parts {
						if q := p[0]; ok && n != "" && q.x >= x0 && q.x < x1 && q.y >= y0 && q.y < y1 {
							towns = append(towns, town{n, int(q.x), int(q.y), size, rank})
						}
					}
				}
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	l := &Lines{V: 1, Lat: lat, Lon: lon, Width: dots, Height: math.Round(g.h*1000) / 1000, Water: water.String(), Shields: [][]any{}, Towns: [][]any{}}
	path := func(thin, least float64, classes ...string) string {
		var b strings.Builder
		var all [][]point
		for _, c := range classes {
			all = append(all, ways[c]...)
		}
		for _, p := range join(all) {
			if length(p) >= least {
				write(&b, thinLine(p, thin), "")
			}
		}
		return b.String()
	}
	l.Rivers = path(1.4, 20, "river")
	l.Minor = path(1.8, 25, "tertiary")
	l.Mid = path(1.4, 10, "secondary")
	l.Major = path(1.1, 5, "motorway", "trunk", "primary")

	type road struct {
		ref       string
		all, long float64
		x, y      int
	}
	var roads []road
	for k, ps := range refs {
		_, ref, _ := strings.Cut(k, "\x00")
		r := road{ref: ref}
		for _, p := range join(ps) {
			n := length(p)
			r.all += n
			if n > r.long {
				mid := along(p, n/2)
				r.long, r.x, r.y = n, int(mid.x), int(mid.y)
			}
		}
		roads = append(roads, r)
	}
	sort.Slice(roads, func(i, j int) bool {
		return roads[i].all > roads[j].all || roads[i].all == roads[j].all && roads[i].ref < roads[j].ref
	})
	for _, r := range roads[:min(12, len(roads))] {
		if r.long > 200 {
			l.Shields = append(l.Shields, []any{r.ref, r.x, r.y})
		}
	}
	sort.Slice(towns, func(i, j int) bool {
		a, b := towns[i], towns[j]
		if a.size != b.size {
			return a.size > b.size
		}
		if a.rank != b.rank {
			return a.rank < b.rank
		}
		return a.name < b.name || a.name == b.name && (a.x < b.x || a.x == b.x && a.y < b.y)
	})
	for _, t := range towns[:min(60, len(towns))] {
		l.Towns = append(l.Towns, []any{t.name, t.x, t.y, t.size})
	}
	return l, nil
}

// cutLine keeps the parts of a line inside a box.
func cutLine(p []point, x0, y0, x1, y1 float64) [][]point {
	var out [][]point
	var run []point
	end := func() {
		if len(run) > 1 {
			out = append(out, run)
		}
		run = nil
	}
	for i := 1; i < len(p); i++ {
		a, b := p[i-1], p[i]
		dx, dy := b.x-a.x, b.y-a.y
		from, to, in := 0.0, 1.0, true
		for _, e := range [4][2]float64{{-dx, a.x - x0}, {dx, x1 - a.x}, {-dy, a.y - y0}, {dy, y1 - a.y}} {
			switch {
			case e[0] == 0:
				in = in && e[1] >= 0
			case e[0] < 0:
				from = math.Max(from, e[1]/e[0])
			default:
				to = math.Min(to, e[1]/e[0])
			}
		}
		if !in || from >= to {
			if from > 0 || to < 1 || !in {
				end()
			}
			continue
		}
		if from > 0 {
			end()
		}
		if len(run) == 0 {
			run = append(run, point{a.x + from*dx, a.y + from*dy})
		}
		if to < 1 {
			run = append(run, point{a.x + to*dx, a.y + to*dy})
			end()
		} else {
			run = append(run, b)
		}
	}
	end()
	return out
}

// cutArea keeps the part of a ring inside a box.
func cutArea(p []point, x0, y0, x1, y1 float64) []point {
	side := func(p []point, far func(point) float64, at func(a, b point, t float64) point) []point {
		var out []point
		for i, b := range p {
			a := p[(i+len(p)-1)%len(p)]
			fa, fb := far(a), far(b)
			if (fa < 0) != (fb < 0) {
				out = append(out, at(a, b, fa/(fa-fb)))
			}
			if fb >= 0 {
				out = append(out, b)
			}
		}
		return out
	}
	onX := func(x float64) func(a, b point, t float64) point {
		return func(a, b point, t float64) point { return point{x, a.y + t*(b.y-a.y)} }
	}
	onY := func(y float64) func(a, b point, t float64) point {
		return func(a, b point, t float64) point { return point{a.x + t*(b.x-a.x), y} }
	}
	p = side(p, func(q point) float64 { return q.x - x0 }, onX(x0))
	p = side(p, func(q point) float64 { return x1 - q.x }, onX(x1))
	p = side(p, func(q point) float64 { return q.y - y0 }, onY(y0))
	return side(p, func(q point) float64 { return y1 - q.y }, onY(y1))
}

func areaOf(p []point) float64 {
	a := 0.0
	for i, q := range p {
		r := p[(i+1)%len(p)]
		a += q.x*r.y - r.x*q.y
	}
	return math.Abs(a) / 2
}

func length(p []point) float64 {
	n := 0.0
	for i := 1; i < len(p); i++ {
		n += math.Hypot(p[i].x-p[i-1].x, p[i].y-p[i-1].y)
	}
	return n
}

func along(p []point, far float64) point {
	for i := 1; i < len(p); i++ {
		n := math.Hypot(p[i].x-p[i-1].x, p[i].y-p[i-1].y)
		if n >= far && n > 0 {
			t := far / n
			return point{p[i-1].x + t*(p[i].x-p[i-1].x), p[i-1].y + t*(p[i].y-p[i-1].y)}
		}
		far -= n
	}
	return p[len(p)-1]
}

// join puts lines together where the ends of just two of them meet.
func join(ls [][]point) [][]point {
	key := func(p point) [2]int { return [2]int{int(math.Round(p.x)), int(math.Round(p.y))} }
	ends := map[[2]int][]int{} // twice the line's number, and one more for its last point
	for i, l := range ls {
		ends[key(l[0])] = append(ends[key(l[0])], 2*i)
		ends[key(l[len(l)-1])] = append(ends[key(l[len(l)-1])], 2*i+1)
	}
	used := make([]bool, len(ls))
	other := func(e int, at point) int {
		if v := ends[key(at)]; len(v) == 2 && v[0]/2 != v[1]/2 {
			for _, o := range v {
				if o/2 != e/2 && !used[o/2] {
					return o
				}
			}
		}
		return -1
	}
	var out [][]point
	for i := range ls {
		if used[i] {
			continue
		}
		// Back to one end of the run, or around a ring to here again.
		start := 2 * i
		for n := 0; n < len(ls); n++ {
			l := ls[start/2]
			at := l[0]
			if start%2 == 1 {
				at = l[len(l)-1]
			}
			o := other(start, at)
			if o < 0 || o/2 == i {
				break
			}
			start = o ^ 1
		}
		var run []point
		for e := start; e >= 0; {
			used[e/2] = true
			l := ls[e/2]
			from := len(run)
			if e%2 == 0 {
				run = append(run, l...)
			} else {
				for k := len(l) - 1; k >= 0; k-- {
					run = append(run, l[k])
				}
			}
			if from > 0 { // where they meet is one point
				run = append(run[:from], run[from+1:]...)
			}
			e = other(e^1, run[len(run)-1])
		}
		out = append(out, run)
	}
	return out
}

// thinLine leaves out points that are within tol of the line without them.
func thinLine(p []point, tol float64) []point {
	if len(p) < 3 {
		return p
	}
	keep := make([]bool, len(p))
	keep[0], keep[len(p)-1] = true, true
	todo := [][2]int{{0, len(p) - 1}}
	for len(todo) > 0 {
		a, b := todo[len(todo)-1][0], todo[len(todo)-1][1]
		todo = todo[:len(todo)-1]
		far, at := tol, -1
		dx, dy := p[b].x-p[a].x, p[b].y-p[a].y
		n := dx*dx + dy*dy
		for i := a + 1; i < b; i++ {
			t := 0.0
			if n > 0 {
				t = math.Max(0, math.Min(1, ((p[i].x-p[a].x)*dx+(p[i].y-p[a].y)*dy)/n))
			}
			if d := math.Hypot(p[i].x-p[a].x-t*dx, p[i].y-p[a].y-t*dy); d > far {
				far, at = d, i
			}
		}
		if at >= 0 {
			keep[at] = true
			todo = append(todo, [2]int{a, at}, [2]int{at, b})
		}
	}
	var out []point
	for i, k := range keep {
		if k {
			out = append(out, p[i])
		}
	}
	return out
}

func thinRing(p []point, tol float64) []point {
	if len(p) < 4 {
		return p
	}
	far, at := 0.0, 1
	for i, q := range p {
		if d := math.Hypot(q.x-p[0].x, q.y-p[0].y); d > far {
			far, at = d, i
		}
	}
	a := thinLine(p[:at+1], tol)
	b := thinLine(append(append([]point{}, p[at:]...), p[0]), tol)
	return append(append([]point{}, a...), b[1:len(b)-1]...)
}

func write(b *strings.Builder, p []point, end string) {
	lx, ly, n := 0, 0, 0
	for _, q := range p {
		x, y := int(math.Round(q.x)), int(math.Round(q.y))
		if n > 0 && x == lx && y == ly {
			continue
		}
		do := byte('L')
		if n == 0 {
			do = 'M'
		} else if n == 1 {
			fmt.Fprintf(b, "M%d %d", lx, ly)
		}
		if n > 0 {
			fmt.Fprintf(b, "%c%d %d", do, x, y)
		}
		lx, ly = x, y
		n++
	}
	if n > 1 {
		b.WriteString(end)
	}
}

// relief shades the hills of a square, lit from the north-west.
func (m *maker) relief(lat, lon int) ([]byte, error) {
	const edge = 1 // one dot more all around, for the slopes there
	g := newGrid(hillZoom, lat, lon, 8)
	const side = 256
	across, down := (g.x1-g.x0+1)*side, (g.y1-g.y0+1)*side
	high := make([]float32, across*down)
	err := m.bring(g, m.s.Hills+"/{z}/{x}/{y}.png", mostTile, func(x, y int, b []byte) error {
		c, err := png.DecodeConfig(bytes.NewReader(b))
		if err != nil || c.Width != side || c.Height != side {
			return errNotMap
		}
		p, err := png.Decode(bytes.NewReader(b))
		if err != nil {
			return errNotMap
		}
		for j := range side {
			row := high[((y-g.y0)*side+j)*across+(x-g.x0)*side:]
			for i := range side {
				q := color.NRGBAModel.Convert(p.At(i, j)).(color.NRGBA)
				row[i] = float32(q.R)*256 + float32(q.G) + float32(q.B)/256 - 32768
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	w, h := dots, int(math.Round(g.h))
	step := side / g.size // tile dots to a dot of ours
	left, top := g.corner(g.x0, g.y0)
	xs, xw := taps(w+2*edge, across, func(i int) float64 { return (float64(i-edge)+.5-left)*step - .5 })
	ys, yw := taps(h+2*edge, down, func(i int) float64 { return (float64(i-edge)+.5-top)*step - .5 })
	// Across first, a row at a time as they are needed, then down.
	rows := map[int][]float32{}
	rowOf := func(y int) []float32 {
		if r, ok := rows[y]; ok {
			return r
		}
		r := make([]float32, w+2*edge)
		from := high[y*across : (y+1)*across]
		for i := range r {
			k, c := &xs[i], &xw[i]
			r[i] = from[k[0]]*c[0] + from[k[1]]*c[1] + from[k[2]]*c[2] + from[k[3]]*c[3]
		}
		rows[y] = r
		return r
	}
	line := func(i int) []float32 {
		k, c := ys[i], yw[i]
		a, b, d, e := rowOf(k[0]), rowOf(k[1]), rowOf(k[2]), rowOf(k[3])
		delete(rows, k[0]-1)
		out := make([]float32, w+2*edge)
		for j := range out {
			out[j] = a[j]*c[0] + b[j]*c[1] + d[j]*c[2] + e[j]*c[3]
		}
		return out
	}
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	dot := 111320.0 / dots * math.Cos((float64(lat)+.5)*math.Pi/180) // in metres
	land := func(v float32) float64 { return math.Max(0, float64(v)) }
	up, here := line(0), line(1)
	for y := range h {
		under := line(y + 2)
		for x := range w {
			gx := 1.9 * (land(here[x+2]) - land(here[x])) / (2 * dot)
			gy := 1.9 * (land(under[x+1]) - land(up[x+1])) / (2 * dot)
			light := math.Max(0, math.Min(1.45, (.5*gx+.5*gy+.707)/math.Sqrt(gx*gx+gy*gy+1)/.707))
			shade := .62 + .38*math.Min(1, light) + .06*math.Max(0, light-1)
			q := math.Max(0, math.Min(1, float64(here[x+1])/2800))
			i := img.PixOffset(x, y)
			for c, v := range [3][3]float64{{222, 238, 250}, {233, 238, 250}, {222, 228, 248}} {
				t := v[0] + (v[1]-v[0])*q/.5
				if q >= .5 {
					t = v[1] + (v[2]-v[1])*(q-.5)/.5
				}
				img.Pix[i+c] = uint8(math.Max(0, math.Min(255, t*shade)))
			}
			img.Pix[i+3] = 255
		}
		up, here = here, under
	}
	var b bytes.Buffer
	if err := jpeg.Encode(&b, img, &jpeg.Options{Quality: 72}); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

// taps gives, for each of n new dots, the four old ones it is mixed from and
// how much of each (Catmull-Rom).
func taps(n, old int, at func(int) float64) ([][4]int, [][4]float32) {
	ks, cs := make([][4]int, n), make([][4]float32, n)
	for i := range n {
		p := at(i)
		f := math.Floor(p)
		t := p - f
		for j := range 4 {
			ks[i][j] = max(0, min(old-1, int(f)-1+j))
		}
		cs[i] = [4]float32{float32((-t + 2*t*t - t*t*t) / 2), float32((2 - 5*t*t + 3*t*t*t) / 2), float32((t + 4*t*t - 3*t*t*t) / 2), float32((t*t*t - t*t) / 2)}
	}
	return ks, cs
}
