package core

import (
	"encoding/json"
	"os"
	"path/filepath"
	"time"
)

// A station that is restarted, as after an update, used to forget every
// neighbour: the first message afterwards waited for calls to be exchanged
// and for a test frame before it could go. What it knew of its neighbours is
// now written down when it stops and every few minutes, and read back if it
// starts again within rememberFor.

const rememberFor = 10 * time.Minute

type savedLink struct {
	SNR, Quality, Their, TheirAvg, Basis float64
	Heard, TheirAt                       time.Time
	Boost                                int
	Based                                bool
}

type savedNeighbor struct {
	Addr       string
	Role       Role
	Caps       byte
	Home       string
	HomeSeq    uint32
	Lat, Lon   float64
	Hang       time.Duration
	Proved     bool
	PRole      Role
	PCaps      byte
	PHome      string
	PSeq       uint32
	Introduced bool
	Links      map[int]savedLink
}

type savedNeighbors struct {
	At time.Time
	Nb []savedNeighbor
}

func (s *Store) has(name string) bool {
	if s.dir == "" {
		return false
	}
	_, err := os.Stat(filepath.Join(s.dir, name))
	return err == nil
}

func (s *Store) read(name string, v any) bool {
	if s.dir == "" {
		return false
	}
	b, err := os.ReadFile(filepath.Join(s.dir, name))
	return err == nil && json.Unmarshal(b, v) == nil
}

func (n *Node) remember() {
	now := n.L.Now()
	out := savedNeighbors{At: now}
	for a, nb := range n.nb {
		sn := savedNeighbor{Addr: a.String(), Role: nb.Role, Caps: nb.Caps, Home: nb.Home.String(), HomeSeq: nb.HomeSeq,
			Lat: nb.Lat, Lon: nb.Lon, Hang: nb.Hang, Introduced: nb.introduced, Links: map[int]savedLink{}}
		if nb.proved != nil {
			sn.Proved, sn.PRole, sn.PCaps, sn.PHome, sn.PSeq = true, nb.proved.role, nb.proved.caps, nb.proved.home.String(), nb.proved.seq
		}
		for i, lk := range nb.Links {
			if lk == nil || lk.unmet || now.Sub(lk.Heard) > neighborExpiry || now.Before(lk.DownUntil) {
				continue
			}
			sn.Links[i] = savedLink{SNR: lk.SNR, Quality: lk.Quality, Their: lk.Their, TheirAvg: lk.theirAvg, Basis: lk.basis,
				Heard: lk.Heard, TheirAt: lk.TheirAt, Boost: lk.boost, Based: lk.based}
		}
		if len(sn.Links) > 0 {
			out.Nb = append(out.Nb, sn)
		}
	}
	n.Store.write("neighbors.json", &out)
	n.keepPositions()
	n.keepRoutes()
}

func (n *Node) recall() {
	var in savedNeighbors
	now := n.L.Now()
	if !n.Store.read("neighbors.json", &in) || in.At.After(now) || now.Sub(in.At) > rememberFor {
		return
	}
	addr := func(s string) (Addr, bool) {
		if s == "" || s == None.String() {
			return None, true
		}
		a, err := ParseAddr(s)
		return a, err == nil
	}
	for _, sn := range in.Nb {
		a, ok := addr(sn.Addr)
		home, ok2 := addr(sn.Home)
		phome, ok3 := addr(sn.PHome)
		if !ok || !ok2 || !ok3 || a == None || a == n.Cfg.Call || n.nb[a] != nil || sn.Role > Backbone {
			continue
		}
		nb := &Neighbor{Addr: a, Role: sn.Role, Caps: sn.Caps, Home: home, HomeSeq: sn.HomeSeq, Lat: sn.Lat, Lon: sn.Lon,
			Hang: sn.Hang, introduced: sn.Introduced, Links: map[int]*Link{}}
		if sn.Proved {
			nb.proved = &claims{sn.PRole, sn.PCaps, phome, sn.PSeq}
		}
		for i, sl := range sn.Links {
			if i < 0 || i >= len(n.ports) || sl.Heard.After(now) || sl.TheirAt.After(now) {
				continue
			}
			nb.Links[i] = &Link{SNR: sl.SNR, Quality: sl.Quality, Their: sl.Their, theirAvg: sl.TheirAvg, basis: sl.Basis,
				Heard: sl.Heard, TheirAt: sl.TheirAt, boost: sl.Boost, based: sl.Based}
		}
		if len(nb.Links) > 0 {
			n.nb[a] = nb
			n.logf("%s is remembered from before this station was restarted", a)
		}
	}
	if len(n.nb) > 0 {
		n.chooseHome()
	}
}
