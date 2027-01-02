package core

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// State is what a station remembers besides its messages.
type State struct {
	Key      []byte            `json:"key"` // private signing key seed
	HomeSeq  uint32            `json:"homeSeq"`
	RouteSeq uint32            `json:"routeSeq"`
	Contacts map[string][]byte `json:"contacts"`          // callsign to the first signing key seen
	Signers  map[string]bool   `json:"signers,omitempty"` // stations that have signed their routing frames
	Stamps   map[string]uint32 `json:"stamps,omitempty"`  // newest signed stamp seen from each, to refuse replays
	Stamp    uint32            `json:"stamp,omitempty"`   // our own last stamp, roughly
	Done     map[string]int64  `json:"done"`              // messages already accepted, so copies are dropped
	Refused  map[string]int64  `json:"refused"`           // messages the operator removed
	Squeeze  map[string]bool   `json:"squeeze,omitempty"` // stations that read squeezed mail: see squeeze.go
	Mixed    map[string]bool   `json:"mixed,omitempty"`   // and those that read the second method too
	Groups   map[string]int64  `json:"groups,omitempty"`  // when a station showed that it reads messages for several, or below 0 that it does not
}

// Store keeps messages and state in a folder, or only in memory if dir is "".
type Store struct {
	dir   string
	State State
	Items map[MailID]*Item
	Err   error // last failure to write
	last  uint64
}

func OpenStore(dir string) (*Store, error) {
	s := &Store{dir: dir, Items: map[MailID]*Item{}}
	if dir != "" {
		if err := os.MkdirAll(filepath.Join(dir, "mail"), 0o700); err != nil {
			return nil, err
		}
		b, err := os.ReadFile(filepath.Join(dir, "state.json"))
		if err == nil {
			// A damaged file holds the signing key: stop rather than replace it.
			if err := json.Unmarshal(b, &s.State); err != nil || len(s.State.Key) != ed25519.SeedSize {
				return nil, errors.New("the file " + filepath.Join(dir, "state.json") + " is damaged")
			}
		} else if !os.IsNotExist(err) {
			return nil, err
		}
		names, err := os.ReadDir(filepath.Join(dir, "mail"))
		if err != nil {
			return nil, err
		}
		for _, e := range names {
			if !strings.HasSuffix(e.Name(), ".json") {
				continue
			}
			path := filepath.Join(dir, "mail", e.Name())
			b, err := os.ReadFile(path)
			it := &Item{}
			if err != nil || json.Unmarshal(b, it) != nil || it.Mail == nil {
				os.Rename(path, path+".damaged")
				continue
			}
			s.Items[it.Mail.ID] = it
		}
		s.number()
	}
	if s.State.Signers == nil {
		s.State.Signers = map[string]bool{}
	}
	if s.State.Stamps == nil {
		s.State.Stamps = map[string]uint32{}
	}
	if s.State.Contacts == nil {
		s.State.Contacts = map[string][]byte{}
	}
	if s.State.Refused == nil {
		s.State.Refused = map[string]int64{}
	}
	if s.State.Done == nil {
		s.State.Done = map[string]int64{}
	}
	if s.State.Key == nil {
		s.State.Key = make([]byte, ed25519.SeedSize)
		if _, err := rand.Read(s.State.Key); err != nil {
			return nil, err
		}
		if err := s.SaveState(); err != nil {
			return nil, err
		}
	}
	return s, nil
}

// ReadMail reads the messages a folder holds and changes nothing there. The
// store it gives has no folder, so nothing done to it is ever saved.
func ReadMail(dir string) *Store {
	s := &Store{Items: map[MailID]*Item{}}
	names, _ := os.ReadDir(filepath.Join(dir, "mail"))
	for _, e := range names {
		if !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		b, err := os.ReadFile(filepath.Join(dir, "mail", e.Name()))
		it := &Item{}
		if err == nil && json.Unmarshal(b, it) == nil && it.Mail != nil {
			s.Items[it.Mail.ID] = it
		}
	}
	s.number()
	return s
}

// number gives an order to messages saved by versions that kept none.
func (s *Store) number() {
	var old []*Item
	for _, it := range s.Items {
		s.last = max(s.last, it.N)
		if it.N == 0 {
			old = append(old, it)
		}
	}
	sort.Slice(old, func(i, j int) bool { return old[i].Since.Before(old[j].Since) })
	for _, it := range old {
		s.Save(it)
	}
}

func (s *Store) Key() ed25519.PrivateKey { return ed25519.NewKeyFromSeed(s.State.Key) }

func (s *Store) write(name string, v any) error {
	if s.dir == "" {
		return nil
	}
	b, err := json.MarshalIndent(v, "", " ")
	if err == nil {
		err = WriteFile(filepath.Join(s.dir, name), b)
	}
	s.Err = err
	return err
}

// WriteFile replaces a file so that a power cut leaves the old or the new one.
func WriteFile(path string, b []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".new-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(b)
	if err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

func (s *Store) SaveState() error { return s.write("state.json", &s.State) }

func (s *Store) Save(it *Item) error {
	if it.N == 0 {
		s.last++
		it.N = s.last
	}
	if err := s.write("mail/"+it.Mail.ID.String()+".json", it); err != nil {
		return err
	}
	s.Items[it.Mail.ID] = it
	return nil
}

func (s *Store) Remove(id MailID) {
	delete(s.Items, id)
	if s.dir != "" {
		os.Remove(filepath.Join(s.dir, "mail", id.String()+".json"))
	}
}

// markDone remembers a message number for 60 days.
func (s *Store) markDone(id MailID, now time.Time) {
	for k, t := range s.State.Done {
		if now.Unix()-t > 60*86400 {
			delete(s.State.Done, k)
		}
	}
	s.State.Done[id.String()] = now.Unix()
	s.SaveState()
}

func (s *Store) isDone(id MailID) bool { _, ok := s.State.Done[id.String()]; return ok }

// List returns messages in one box, newest first.
func (s *Store) List(box Box) []*Item {
	var out []*Item
	for _, it := range s.Items {
		if it.Box == box {
			out = append(out, it)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].N > out[j].N
	})
	return out
}
