package core

import (
	"sort"
	"time"
)

// Snapshot is a copy of what a station knows, for the screens.
type Snapshot struct {
	Call       Addr            `json:"call"`
	Role       string          `json:"role"`
	Home       Addr            `json:"home"`
	Neighbors  []NeighborView  `json:"neighbors"`
	Routes     []RouteView     `json:"routes"`
	Directory  []DirectoryView `json:"directory"`
	Attached   []Addr          `json:"attached"`
	Log        []LogView       `json:"log"`
	Load       float64         `json:"load"`
	Sent       int             `json:"sent"`
	Relayed    int             `json:"relayed"`
	Held       int             `json:"held"`
	Unproven   int             `json:"unproven"`   // routing frames refused for want of a good signature
	KeyChanged []Addr          `json:"keyChanged"` // stations signing with a different key than the one on file
	Piece      int             `json:"piece"`      // bytes of mail in a full-size piece the sturdy way
	PieceSecs  float64         `json:"pieceSecs"`  // airtime of that piece on this station's slowest radio
	ShortSecs  float64         `json:"shortSecs"`  // of the smallest frame that holds a short message
	AckSecs    float64         `json:"ackSecs"`    // of an acknowledgement
}

type NeighborView struct {
	Call    Addr    `json:"call"`
	Role    string  `json:"role"`
	Band    string  `json:"band"`
	SNR     float64 `json:"snr"`
	Their   float64 `json:"their"`  // how well it hears us
	Their6  float64 `json:"their6"` // how well it hears our wide frames; 0 if it has not said lately
	Steps   int     `json:"steps"`  // how many speed steps this radio has above the sturdy way
	Mode    string  `json:"mode"`   // the mode a full-size piece to it would go in now
	Step6   int     `json:"step6"`  // the wide step a full-size frame to it would use now; 0 for the standard layout
	Said    bool    `json:"said"`   // it has told us
	Rate    int     `json:"rate"`   // speed step for mail to it now: 0 sturdy, 1, 2
	Piece   int     `json:"piece"`  // bytes of mail in a full-size piece to it now
	Secs    float64 `json:"secs"`   // airtime of that piece
	Quality float64 `json:"quality"`
	Ago     int     `json:"ago"`
	Down    bool    `json:"down"`
	Use     bool    `json:"use"` // of the radios that reach it, mail to it goes by this one now
	Wide    bool    `json:"wide"`
	Mailbox bool    `json:"mailbox"`
	Squeeze bool    `json:"squeeze"` // it reads squeezed mail
	Mixed   bool    `json:"mixed"`   // and by the second method too
	Signed  bool    `json:"signed"`  // what it says of itself is under its signature
	Home    Addr    `json:"home"`
	Lat     float64 `json:"lat"`
	Lon     float64 `json:"lon"`
}

type RouteView struct {
	To   Addr    `json:"to"`
	Via  Addr    `json:"via"`
	Cost float64 `json:"cost"` // expected seconds of airtime
	Lost bool    `json:"lost"`
}

type DirectoryView struct {
	Call Addr `json:"call"`
	Home Addr `json:"home"`
	Ago  int  `json:"ago"`
}

type LogView struct {
	Ago  int    `json:"ago"`
	Text string `json:"text"`
}

func (n *Node) Home() Addr { return n.home }

func (n *Node) Snapshot() Snapshot {
	now := n.L.Now()
	ago := func(t time.Time) int { return int(now.Sub(t).Seconds()) }
	s := Snapshot{Call: n.Cfg.Call, Role: n.Cfg.Role.String(), Home: n.home, Sent: n.Sent, Relayed: n.Relayed,
		Neighbors: []NeighborView{}, Routes: []RouteView{}, Directory: []DirectoryView{}, Attached: []Addr{}, Log: []LogView{}}
	for _, nb := range n.sortedNeighbors() {
		use, _ := n.bestLink(nb)
		for i, p := range n.ports {
			lk := nb.Links[i]
			if lk == nil {
				continue
			}
			piece, air := n.pieceTo(p, nb.Addr)
			s.Neighbors = append(s.Neighbors, NeighborView{Call: nb.Addr, Role: nb.Role.String(), Band: p.name, SNR: lk.SNR, Their: lk.Their, Their6: their6(lk, n.L.Now()), Step6: n.wide6(p, nb.Addr), Steps: steps(p), Mode: stepName(p, n.rung(p, nb.Addr)), Said: !lk.said.IsZero(), Rate: n.rung(p, nb.Addr),
				Piece: piece, Secs: air.Seconds(), Squeeze: n.Store.State.Squeeze[nb.Addr.String()], Mixed: n.Store.State.Mixed[nb.Addr.String()],
				Quality: lk.Quality, Ago: ago(lk.Heard), Use: p == use, Down: now.Before(lk.DownUntil) || now.Sub(lk.Heard) > neighborExpiry,
				Wide: nb.Caps&capWide != 0, Mailbox: nb.Caps&capMailbox != 0, Signed: nb.proved != nil && !nb.doubt, Home: nb.Home, Lat: nb.Lat, Lon: nb.Lon})
		}
	}
	for d, r := range n.routes {
		s.Routes = append(s.Routes, RouteView{To: d, Via: r.Via, Cost: float64(r.Metric) / 100, Lost: r.Metric == unreachable})
	}
	sort.Slice(s.Routes, func(i, j int) bool { return s.Routes[i].To.String() < s.Routes[j].To.String() })
	if n.Cfg.Role == Backbone {
		for a, r := range n.dir {
			s.Directory = append(s.Directory, DirectoryView{a, r.Home, ago(r.At)})
		}
		sort.Slice(s.Directory, func(i, j int) bool { return s.Directory[i].Call.String() < s.Directory[j].Call.String() })
	}
	for a := range n.atch {
		s.Attached = append(s.Attached, a)
	}
	sort.Slice(s.Attached, func(i, j int) bool { return s.Attached[i].String() < s.Attached[j].String() })
	for i := len(n.Log) - 1; i >= 0 && len(s.Log) < 60; i-- {
		s.Log = append(s.Log, LogView{int(n.L.Stamp().Sub(n.Log[i].At).Seconds()), n.Log[i].Text})
	}
	s.Piece = n.long() - HeaderSize - dataHeader
	for _, p := range n.ports {
		s.Load = max(s.Load, p.load())
		s.PieceSecs = max(s.PieceSecs, p.air(n.long(), false).Seconds())
		s.ShortSecs = max(s.ShortSecs, p.air(ShortFrame, false).Seconds())
		s.AckSecs = max(s.AckSecs, p.air(HeaderSize+6, false).Seconds())
	}
	s.Held = len(n.Store.List(Held))
	s.Unproven, s.KeyChanged = n.Unproven, []Addr{}
	for a := range n.KeyChanged {
		s.KeyChanged = append(s.KeyChanged, a)
	}
	sort.Slice(s.KeyChanged, func(i, j int) bool { return s.KeyChanged[i].String() < s.KeyChanged[j].String() })
	return s
}

func their6(lk *Link, now time.Time) float64 {
	if lk.Their6At.IsZero() || now.Sub(lk.Their6At) > reportAge {
		return 0
	}
	return lk.Their6
}

func steps(p *port) int {
	if r, ok := p.m.(Rated); ok {
		return r.Steps()
	}
	return 0
}

func stepName(p *port, step int) string {
	if r, ok := p.m.(Rated); ok {
		return r.StepName(step)
	}
	return ""
}
