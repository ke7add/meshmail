// Package release describes a signed list of the files in one release. The
// signatures travel with it, so it does not matter who carried it.
package release

import (
	"archive/zip"
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	ListName = "release.json"
	app      = "meshmail"
	context  = "meshmail release list v1\n"
	MaxList  = 64 << 10
	MaxFile  = 64 << 20
)

// Trust says whose signatures count. It is built into the program.
type Trust struct {
	URL       string   `json:"url"`       // folder holding release.json; empty: no internet checks
	Threshold int      `json:"threshold"` // how many different keys must sign
	Keys      [][]byte `json:"keys"`
}

// Ready reports whether updates can be trusted at all.
func (t Trust) Ready() bool { return t.Threshold > 0 && len(t.Keys) >= t.Threshold }

func ParseTrust(b []byte) (Trust, error) {
	var t Trust
	if err := json.Unmarshal(b, &t); err != nil {
		return t, err
	}
	seen := map[string]bool{}
	for _, k := range t.Keys {
		if len(k) != ed25519.PublicKeySize || seen[string(k)] {
			return Trust{}, errors.New("a release key is damaged or repeated")
		}
		seen[string(k)] = true
	}
	if len(t.Keys) > 0 && !t.Ready() {
		return Trust{}, errors.New("the release key threshold is wrong")
	}
	if t.URL != "" && !strings.HasPrefix(t.URL, "https://") {
		return Trust{}, errors.New("the release address must start with https://")
	}
	return t, nil
}

type File struct {
	Name   string `json:"name"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

type List struct {
	App     string          `json:"app"`
	Version string          `json:"version"`
	Expires time.Time       `json:"expires"`
	Notes   string          `json:"notes"`
	Files   map[string]File `json:"files"` // by system, such as windows-amd64
}

type Sig struct {
	Key []byte `json:"key"`
	Sig []byte `json:"sig"`
}

type Envelope struct {
	Signed []byte `json:"signed"` // the list, exactly as signed
	Sigs   []Sig  `json:"sigs"`
}

func (e *Envelope) Sign(k ed25519.PrivateKey) {
	pub := k.Public().(ed25519.PublicKey)
	for _, s := range e.Sigs {
		if bytes.Equal(s.Key, pub) {
			return
		}
	}
	e.Sigs = append(e.Sigs, Sig{pub, ed25519.Sign(k, append([]byte(context), e.Signed...))})
}

var fileName = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,80}$`)

// Verify checks signatures first and reads the list only if enough are good.
func (t Trust) Verify(b []byte, now time.Time) (*List, error) {
	if !t.Ready() {
		return nil, errors.New("This copy has no release keys, so it cannot check updates.")
	}
	var e Envelope
	if len(b) > MaxList || json.Unmarshal(b, &e) != nil {
		return nil, errors.New("This is not a SkyHop73 update.")
	}
	good := 0
	for _, k := range t.Keys {
		for _, s := range e.Sigs {
			if bytes.Equal(s.Key, k) && ed25519.Verify(k, append([]byte(context), e.Signed...), s.Sig) {
				good++
				break
			}
		}
	}
	if good < t.Threshold {
		return nil, fmt.Errorf("This update is not signed by enough release keys: %d of the %d needed.", good, t.Threshold)
	}
	var l List
	if json.Unmarshal(e.Signed, &l) != nil || l.App != app {
		return nil, errors.New("This is not a SkyHop73 update.")
	}
	if _, err := parse(l.Version); err != nil {
		return nil, err
	}
	for _, f := range l.Files {
		if h, err := hex.DecodeString(f.SHA256); err != nil || len(h) != sha256.Size || !fileName.MatchString(f.Name) || f.Size <= 0 || f.Size > MaxFile {
			return nil, errors.New("The update's file list is damaged.")
		}
	}
	if !now.Before(l.Expires) {
		return nil, fmt.Errorf("This update's signature expired on %s. Get a newer copy, and check that this computer's clock is right.", l.Expires.Format("2 January 2006"))
	}
	return &l, nil
}

func parse(v string) ([3]int, error) {
	var out [3]int
	p := strings.Split(v, ".")
	if len(p) != 3 {
		return out, errors.New("bad version number")
	}
	for i, s := range p {
		n, err := strconv.Atoi(s)
		if err != nil || n < 0 || strconv.Itoa(n) != s {
			return out, errors.New("bad version number")
		}
		out[i] = n
	}
	return out, nil
}

// Newer reports whether version a is later than b.
func Newer(a, b string) bool {
	x, e1 := parse(a)
	y, e2 := parse(b)
	if e1 != nil || e2 != nil {
		return false
	}
	for i := range x {
		if x[i] != y[i] {
			return x[i] > y[i]
		}
	}
	return false
}

// Copy copies exactly the listed file, or fails.
func (f File) Copy(w io.Writer, r io.Reader) error {
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(w, h), io.LimitReader(r, f.Size+1))
	if err != nil {
		return err
	}
	if n != f.Size || hex.EncodeToString(h.Sum(nil)) != f.SHA256 {
		return errors.New("The update file is damaged or has been changed.")
	}
	return nil
}

// FromZip reads one named file out of an offline update.
func FromZip(z *zip.Reader, name string) (io.ReadCloser, error) {
	for _, f := range z.File {
		if f.Name == name {
			return f.Open()
		}
	}
	return nil, errors.New("The update file is incomplete.")
}
