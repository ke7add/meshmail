// Package maps keeps the local map: pieces one degree each way, fetched once
// while there is internet and kept in the data folder for when there is not.
// maps/README.md has the format and where the pieces come from.
package maps

import (
	"archive/zip"
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"image/jpeg"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"meshmail/core"
)

const (
	// Site has ready-made pieces, all in one zip, for when OpenFreeMap does not
	// answer. A station asks for the parts of it that it needs.
	Site = "https://github.com/ke7add/meshmail/releases/download/maps-1/skyhop73-map.zip"
	// Reach is how far around a place the map goes, in miles.
	Reach = 75

	mostPiece = 6 << 20   // bytes in one piece
	mostLines = 8 << 20   // bytes of its lines, unpacked
	mostKept  = 400       // pieces on one station
	MostFile  = 400 << 20 // bytes in a file of pieces
)

// Names are like N44W122, for the square whose south-west corner is there.
var nameForm = regexp.MustCompile(`^[NS]\d\d[EW]\d\d\d$`)

// corner reads a name.
func corner(n string) (lat, lon int) {
	lat, _ = strconv.Atoi(n[1:3])
	lon, _ = strconv.Atoi(n[4:])
	if n[0] == 'S' {
		lat = -lat
	}
	if n[3] == 'W' {
		lon = -lon
	}
	return lat, lon
}

func name(lat, lon int) string {
	ns, ew := 'N', 'E'
	if lat < 0 {
		ns, lat = 'S', -lat
	}
	if lon < 0 {
		ew, lon = 'W', -lon
	}
	return fmt.Sprintf("%c%02d%c%03d", ns, lat, ew, lon)
}

// Around names the pieces that touch a circle around a place, nearest first.
func Around(lat, lon, miles float64) []string {
	if math.IsNaN(lat) || math.IsNaN(lon) || math.Abs(lat) > 84 || math.Abs(lon) > 180 {
		return nil
	}
	type piece struct {
		name string
		far  float64
	}
	var ps []piece
	const mile = 1 / 69.0 // in degrees of latitude
	dy := miles * mile
	dx := dy / math.Cos(math.Min(math.Abs(lat)+dy, 88)*math.Pi/180)
	for y := math.Floor(lat - dy); y <= lat+dy; y++ {
		for x := math.Floor(lon - dx); x <= lon+dx; x++ {
			// The nearest point of the square to the place.
			ny, nx := math.Max(y, math.Min(lat, y+1)), math.Max(x, math.Min(lon, x+1))
			far := math.Hypot(ny-lat, (nx-lon)*math.Cos((ny+lat)/2*math.Pi/180))
			if far > dy || y < -85 || y > 84 {
				continue
			}
			w := int(math.Mod(x+540, 360)) - 180 // past the date line
			ps = append(ps, piece{name(int(y), w), far})
		}
	}
	sort.SliceStable(ps, func(i, j int) bool { return ps[i].far < ps[j].far })
	out := make([]string, len(ps))
	for i, p := range ps {
		out[i] = p.name
	}
	return out
}

// Piece is one kept piece, for the screens.
type Piece struct {
	Name string `json:"name"`
	Time int64  `json:"time"` // changes when the piece does
	Size int64  `json:"size"`
}

// View is how the map stands, for the screens.
type View struct {
	Pieces []Piece  `json:"pieces"`
	Need   []string `json:"need"` // pieces around this station that are not kept
	Busy   bool     `json:"busy"`
	Done   int      `json:"done"`
	Total  int      `json:"total"`
	Note   string   `json:"note"` // how the last fetch or file went
	Bad    bool     `json:"bad"`  // the note is about something that went wrong
}

// Store is the folder of pieces.
type Store struct {
	URL    string // Site, and so on, unless a test sets others
	Tiles  string
	Hills  string
	Client *http.Client
	Agent  string

	dir  string
	mu   sync.Mutex
	kept map[string]Piece
	none map[string]bool // pieces the site said it does not have
	view View
	stop chan struct{}
	ctx  context.Context // ends with stop
	end  func()
	wg   sync.WaitGroup
}

// Open reads what is kept. The folder is made when the first piece comes.
func Open(dir, agent string) *Store {
	s := &Store{URL: Site, Tiles: Tiles, Hills: Hills, Agent: agent, dir: dir, kept: map[string]Piece{}, none: map[string]bool{}, stop: make(chan struct{}),
		Client: &http.Client{Timeout: 2 * time.Minute, CheckRedirect: func(r *http.Request, via []*http.Request) error {
			if r.URL.Scheme != "https" || len(via) > 5 {
				return errors.New("the map site sent us somewhere unsafe")
			}
			return nil
		}}}
	s.ctx, s.end = context.WithCancel(context.Background())
	fs, _ := os.ReadDir(dir)
	for _, f := range fs {
		n, ok := strings.CutSuffix(f.Name(), ".map")
		if i, err := f.Info(); ok && nameForm.MatchString(n) && err == nil && i.Mode().IsRegular() {
			s.kept[n] = Piece{n, i.ModTime().UnixMilli(), i.Size()}
		}
	}
	return s
}

// Close ends a fetch under way.
func (s *Store) Close() {
	s.mu.Lock()
	select {
	case <-s.stop:
	default:
		close(s.stop)
		s.end()
	}
	s.mu.Unlock()
	s.wg.Wait()
}

// View tells how the map stands for a station at a place; here is false when
// its place is not known.
func (s *Store) View(lat, lon float64, here bool) View {
	s.mu.Lock()
	defer s.mu.Unlock()
	v := s.view
	v.Pieces, v.Need = []Piece{}, []string{}
	for _, p := range s.kept {
		v.Pieces = append(v.Pieces, p)
	}
	sort.Slice(v.Pieces, func(i, j int) bool { return v.Pieces[i].Name < v.Pieces[j].Name })
	if here {
		for _, n := range Around(lat, lon, Reach) {
			if _, ok := s.kept[n]; !ok && !s.none[n] {
				v.Need = append(v.Need, n)
			}
		}
	}
	return v
}

// Fetch brings the pieces around a place that are not kept yet, in the
// background. Only the owner starts it: which pieces are asked for tells the
// site roughly where the station is.
func (s *Store) Fetch(lat, lon float64) error {
	names := Around(lat, lon, Reach)
	if len(names) == 0 {
		return errors.New("Enter a latitude from -84 to 84 and a longitude from -180 to 180.")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.view.Busy {
		return errors.New("A map is already on its way.")
	}
	select {
	case <-s.stop:
		return errors.New("SkyHop73 is stopping.")
	default:
	}
	var want []string
	for _, n := range names {
		if _, ok := s.kept[n]; !ok {
			want = append(want, n)
		}
	}
	if len(want) == 0 {
		s.view.Note, s.view.Bad = "The map for that area is already on this computer.", false
		return nil
	}
	if len(s.kept)+len(want) > mostKept {
		return errors.New("There are too many saved maps. Remove them first.")
	}
	s.view = View{Busy: true, Total: len(want)}
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		s.fetch(want)
	}()
	return nil
}

var errNone = errors.New("no such piece")

func (s *Store) fetch(want []string) {
	got, none := 0, 0
	one, bad := s.source()
	if bad != nil {
		want = nil
	}
	for _, n := range want {
		select {
		case <-s.stop:
			return
		default:
		}
		err := one(n)
		s.mu.Lock()
		switch {
		case err == nil:
			got++
			delete(s.none, n)
		case errors.Is(err, errNone):
			none++
			s.none[n] = true
		default:
			bad = err
		}
		s.view.Done++
		s.mu.Unlock()
		if bad != nil {
			break
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.view.Busy = false
	switch {
	case bad != nil:
		s.view.Bad = true
		s.view.Note = bad.Error()
		if got > 0 {
			s.view.Note += " Part of the map arrived and is saved. Try again for the rest."
		}
	case got == 0:
		s.view.Bad = true
		s.view.Note = "There is no map for that area. Stations still show, without roads and hills."
	case none > 0:
		s.view.Note = "The map is saved on this computer. The rest of the area is open sea or has no map."
	default:
		s.view.Note = "The map is saved on this computer and works without internet."
	}
}

// source says how to get a piece: made from OpenFreeMap, or if that does not
// answer, ready made.
func (s *Store) source() (func(n string) error, error) {
	m, bad := s.maker()
	if bad == nil {
		return func(n string) error {
			lat, lon := corner(n)
			b, err := m.piece(lat, lon)
			if err != nil {
				return err
			}
			if check(n, b) != nil {
				return errNotMap
			}
			return s.keep(n, b)
		}, nil
	}
	z, err := s.site()
	if err != nil || len(z.File) == 0 {
		return nil, bad
	}
	return func(n string) error { return s.fetchOne(z, n) }, nil
}

// site reads which pieces the map site has.
func (s *Store) site() (*zip.Reader, error) {
	f := &far{s: s}
	if err := f.open(); errors.Is(err, errNone) {
		return &zip.Reader{}, nil
	} else if err != nil {
		return nil, err
	}
	z, err := zip.NewReader(f, f.size)
	if f.err != nil {
		return nil, f.err
	} else if err != nil {
		return nil, errNotMap
	}
	return z, nil
}

func (s *Store) fetchOne(from *zip.Reader, n string) error {
	for _, e := range from.File {
		if e.Name != n+".map" {
			continue
		}
		if e.Method != zip.Store || e.UncompressedSize64 > mostPiece || e.CompressedSize64 != e.UncompressedSize64 {
			return errNotMap
		}
		r, err := e.OpenRaw()
		b := make([]byte, e.UncompressedSize64)
		if err == nil {
			_, err = io.ReadFull(r, b)
		}
		if err != nil {
			return errPart
		}
		if crc32.ChecksumIEEE(b) != e.CRC32 || check(n, b) != nil {
			return errNotMap
		}
		return s.keep(n, b)
	}
	return errNone
}

var (
	errNotMap = errors.New("What the map site sent is not a map, so it was not kept.")
	errReach  = errors.New("The map service could not be reached. Check the internet connection, or load a map from a file.")
	errPart   = errors.New("The map did not arrive whole. Try again.")
)

// far reads parts of the zip on the map site. Its end, which lists the pieces,
// is read once and kept.
type far struct {
	s         *Store
	size, off int64 // of the whole; where the end begins
	end       []byte
	err       error
}

const farEnd = 256 << 10 // room for a list of some 2,000 pieces

func (f *far) open() error {
	// GitHub's store does not know "the last so many bytes", so ask the size.
	_, _, size, err := f.get("bytes=0-0", 1)
	if err != nil {
		return err
	}
	from := max(0, size-farEnd)
	b, at, all, err := f.get(fmt.Sprintf("bytes=%d-%d", from, size-1), farEnd)
	if err == nil && (at != from || all != size || int64(len(b)) != size-from) {
		err = errPart
	}
	f.end, f.off, f.size = b, at, size
	return err
}

func (f *far) ReadAt(b []byte, off int64) (int, error) {
	if off < 0 || off >= f.size {
		return 0, io.EOF
	}
	if off >= f.off {
		n := copy(b, f.end[off-f.off:])
		if n < len(b) {
			return n, io.EOF
		}
		return n, nil
	}
	want := min(int64(len(b)), f.size-off)
	got, at, _, err := f.get(fmt.Sprintf("bytes=%d-%d", off, off+want-1), want)
	if err == nil && (at != off || int64(len(got)) != want) {
		err = errPart
	}
	if err != nil {
		f.err = err
		return 0, err
	}
	n := copy(b, got)
	if n < len(b) {
		return n, io.EOF
	}
	return n, nil
}

// get asks for one part, and tells where it begins and the size of the whole.
func (f *far) get(what string, most int64) (b []byte, at, size int64, err error) {
	q, err := http.NewRequestWithContext(f.s.ctx, "GET", f.s.URL, nil)
	if err != nil {
		return nil, 0, 0, errors.New("The map address is wrong.")
	}
	q.Header.Set("User-Agent", f.s.Agent)
	q.Header.Set("Range", what)
	r, err := f.s.Client.Do(q)
	if err != nil {
		return nil, 0, 0, errReach
	}
	defer r.Body.Close()
	switch r.StatusCode {
	case http.StatusPartialContent:
	case http.StatusNotFound:
		return nil, 0, 0, errNone
	case http.StatusOK, http.StatusRequestedRangeNotSatisfiable:
		return nil, 0, 0, errNotMap
	default:
		return nil, 0, 0, fmt.Errorf("The map site answered with error %d. Try again later.", r.StatusCode)
	}
	b, err = io.ReadAll(io.LimitReader(r.Body, most+1))
	if err != nil {
		return nil, 0, 0, errPart
	}
	var last int64
	if _, err := fmt.Sscanf(r.Header.Get("Content-Range"), "bytes %d-%d/%d", &at, &last, &size); err != nil || at < 0 || size <= last || last-at+1 != int64(len(b)) || int64(len(b)) > most {
		return nil, 0, 0, errNotMap
	}
	return b, at, size, nil
}

func (s *Store) keep(n string, b []byte) error {
	path := filepath.Join(s.dir, n+".map")
	err := os.MkdirAll(s.dir, 0o700)
	if err == nil {
		err = core.WriteFile(path, b)
	}
	if err != nil {
		return fmt.Errorf("The map could not be saved: %w", err)
	}
	s.mu.Lock()
	s.kept[n] = Piece{n, time.Now().UnixMilli(), int64(len(b))}
	s.mu.Unlock()
	return nil
}

// Lines is the drawn part of a piece. Places are in dots from its north-west
// corner, 1720 to a degree of longitude, on the Mercator projection.
type Lines struct {
	V       int     `json:"v"`
	Lat     int     `json:"lat"`
	Lon     int     `json:"lon"`
	Width   float64 `json:"width"`
	Height  float64 `json:"height"`
	Water   string  `json:"water"`
	Rivers  string  `json:"rivers"`
	Minor   string  `json:"minor"`
	Mid     string  `json:"mid"`
	Major   string  `json:"major"`
	Shields [][]any `json:"shields"`
	Towns   [][]any `json:"towns"`
}

var pathForm = regexp.MustCompile(`^[MLz0-9 -]*$`)

func part(z *zip.Reader, file string, most int64) ([]byte, error) {
	f, err := z.Open(file)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, most+1))
	if err == nil && int64(len(b)) > most {
		err = errors.New("too large")
	}
	return b, err
}

// check looks a piece over before it is kept, since a page will draw it.
func check(n string, b []byte) error {
	if len(b) > mostPiece {
		return errors.New("too large")
	}
	z, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		return err
	}
	j, err := part(z, "lines.json", mostLines)
	if err != nil {
		return err
	}
	var l Lines
	if err := json.Unmarshal(j, &l); err != nil {
		return err
	}
	if l.V != 1 || !nameForm.MatchString(n) || name(l.Lat, l.Lon) != n || l.Width != 1720 || !(l.Height > 0 && l.Height < 40000) {
		return errors.New("not a piece this version can draw")
	}
	for _, p := range []string{l.Water, l.Rivers, l.Minor, l.Mid, l.Major} {
		if !pathForm.MatchString(p) {
			return errors.New("odd lines")
		}
	}
	p, err := part(z, "relief.jpg", mostPiece)
	if err != nil {
		return err
	}
	c, err := jpeg.DecodeConfig(bytes.NewReader(p))
	if err != nil || c.Width > 4000 || c.Height > 40000 {
		return errors.New("not a picture")
	}
	return nil
}

// Part gives one file of a kept piece: relief.jpg or lines.json.
func (s *Store) Part(n, file string) ([]byte, error) {
	s.mu.Lock()
	_, ok := s.kept[n]
	s.mu.Unlock()
	if !ok || file != "relief.jpg" && file != "lines.json" {
		return nil, errors.New("There is no such map.")
	}
	b, err := os.ReadFile(filepath.Join(s.dir, n+".map"))
	if err != nil {
		return nil, err
	}
	z, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		return nil, err
	}
	return part(z, file, mostLines)
}

// License is the licence and the credits of the map data. They go wherever the data goes.
//
//go:embed LICENSE.txt
var License []byte

// Save writes every kept piece as one file, for a station without internet.
func (s *Store) Save(w io.Writer) error {
	z := zip.NewWriter(w)
	if f, err := z.Create("LICENSE.txt"); err != nil {
		return err
	} else if _, err := f.Write(License); err != nil {
		return err
	}
	for _, p := range s.View(0, 0, false).Pieces {
		b, err := os.ReadFile(filepath.Join(s.dir, p.Name+".map"))
		if os.IsNotExist(err) {
			continue // removed meanwhile
		}
		if err != nil {
			return err
		}
		f, err := z.CreateHeader(&zip.FileHeader{Name: p.Name + ".map", Method: zip.Store})
		if err == nil {
			_, err = f.Write(b)
		}
		if err != nil {
			return err
		}
	}
	return z.Close()
}

// Load takes the pieces out of a file made by Save, or a single piece.
func (s *Store) Load(r io.ReaderAt, size int64) (int, error) {
	not := errors.New("That is not a map file from SkyHop73.")
	z, err := zip.NewReader(r, size)
	if err != nil {
		return 0, not
	}
	// A piece is itself a zip, with the lines in it.
	if j, err := part(z, "lines.json", mostLines); err == nil {
		var l Lines
		b := make([]byte, min(size, mostPiece+1))
		if _, err := r.ReadAt(b, 0); err != nil && err != io.EOF || json.Unmarshal(j, &l) != nil {
			return 0, not
		}
		n := name(l.Lat, l.Lon)
		if check(n, b) != nil {
			return 0, not
		}
		if err := s.room([]string{n}); err != nil {
			return 0, err
		}
		if err := s.keep(n, b); err != nil {
			return 0, err
		}
		s.said(1)
		return 1, nil
	}
	var names []string
	for _, f := range z.File {
		if n, ok := strings.CutSuffix(f.Name, ".map"); ok && nameForm.MatchString(n) {
			names = append(names, n)
		}
	}
	if len(names) == 0 {
		return 0, not
	}
	if err := s.room(names); err != nil {
		return 0, err
	}
	for i, n := range names {
		b, err := part(z, n+".map", mostPiece)
		if err == nil {
			err = check(n, b)
		}
		if err != nil {
			return i, fmt.Errorf("The map file is damaged at %s. Copy it again.", n)
		}
		if err := s.keep(n, b); err != nil {
			return i, err
		}
	}
	s.said(len(names))
	return len(names), nil
}

func (s *Store) said(n int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.view.Busy {
		s.view = View{Note: fmt.Sprintf("Map pieces loaded from the file: %d. They work without internet.", n)}
	}
}

func (s *Store) room(names []string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := len(s.kept)
	for _, x := range names {
		if _, ok := s.kept[x]; !ok {
			n++
		}
	}
	if n > mostKept {
		return errors.New("There are too many saved maps. Remove them first.")
	}
	return nil
}

// Clear removes every kept piece.
func (s *Store) Clear() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.view.Busy {
		return errors.New("A map is on its way. Wait for it to finish.")
	}
	for n := range s.kept {
		if err := os.Remove(filepath.Join(s.dir, n+".map")); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("The map could not be removed: %w", err)
		}
		delete(s.kept, n)
	}
	s.none = map[string]bool{}
	s.view = View{Note: "The saved maps are removed."}
	return nil
}
