package core

import "time"

// A cloud writes down which ways its neighbours have offered, what it has
// promised others itself, and which station uses which cloud. After a restart
// mail goes on at once, and not only when the next tables have come round,
// which on HF takes an hour. What is too old by then is left out: a route is
// used only while it would have been without the restart, and only once its
// first cloud is in reach.

type savedRoute struct {
	To, Via string // Via is empty for what this cloud has promised itself
	Seq     uint32
	Metric  uint16
	At      time.Time
	HF      bool `json:",omitempty"`
}

type savedStation struct {
	Addr, Home string
	Seq        uint32
	At         time.Time
	Here       time.Time // when it last said that it uses this cloud
}

type savedRoutes struct {
	At       time.Time
	Routes   []savedRoute
	Stations []savedStation
}

// forgetRoutes is how long after it stopped a cloud still takes up its
// directory. Newer entries of its neighbours replace older ones in any case.
const forgetRoutes = 7 * 24 * time.Hour

func (n *Node) keepRoutes() {
	if !n.isRepeater() {
		return
	}
	out := savedRoutes{At: n.L.Now()}
	for d, m := range n.adv {
		for v, a := range m {
			if !a.stale(out.At) {
				out.Routes = append(out.Routes, savedRoute{d.String(), v.String(), a.seq, a.metric, a.at, a.hf})
			}
		}
	}
	for d, a := range n.fd {
		out.Routes = append(out.Routes, savedRoute{To: d.String(), Seq: a.seq, Metric: a.metric})
	}
	for a, r := range n.dir {
		out.Stations = append(out.Stations, savedStation{a.String(), r.Home.String(), r.Seq, r.At, n.atch[a]})
	}
	n.Store.write("routes.json", &out)
}

func (n *Node) recallRoutes() {
	var in savedRoutes
	now := n.L.Now()
	if !n.isRepeater() || !n.Store.read("routes.json", &in) || in.At.After(now) || now.Sub(in.At) > forgetRoutes {
		return
	}
	for _, s := range in.Stations {
		a, err := ParseAddr(s.Addr)
		home, err2 := ParseAddr(s.Home)
		if err != nil || err2 != nil || !a.Valid() || !home.Valid() || s.At.After(now) || s.Here.After(now) {
			continue
		}
		n.dir[a] = dirRec{home, s.Seq, s.At}
		if home == n.Cfg.Call && !s.Here.IsZero() && now.Sub(s.Here) < attachedExpiry {
			n.atch[a] = s.Here
		}
	}
	if n.Cfg.Role != Backbone {
		return
	}
	for _, s := range in.Routes {
		d, err := ParseAddr(s.To)
		if err != nil || d == n.Cfg.Call {
			continue
		}
		if s.Via == "" {
			n.fd[d] = advert{seq: s.Seq, metric: s.Metric, at: n.L.Now()}
			continue
		}
		v, err := ParseAddr(s.Via)
		a := advert{seq: s.Seq, metric: s.Metric, at: s.At, hf: s.HF}
		if err != nil || v == n.Cfg.Call || s.At.After(now) || a.stale(now) {
			continue
		}
		if n.adv[d] == nil {
			n.adv[d] = map[Addr]advert{}
		}
		n.adv[d][v] = a
	}
	for d := range n.adv {
		n.pick(d)
	}
}
