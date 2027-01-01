package core

import "time"

// The places other stations have told are kept over a restart, which a change
// of radio setting is too. Without that the map was empty until each of them
// reported again, up to half an hour later. Each keeps the time it was heard,
// so it still goes after posExpiry, and its number, so that the same report
// played back is still refused.

const positionsFile = "positions.json"

type savedPos struct {
	Call, Via string
	Pos       Position
	ID        uint32
	Hops      int
	At        time.Time
}

func (n *Node) keepPositions() {
	out := []savedPos{}
	for a, h := range n.pos {
		if a != n.Cfg.Call {
			out = append(out, savedPos{a.String(), h.via.String(), h.pos, h.id, h.hops, h.at})
		}
	}
	if len(out) > 0 || n.Store.has(positionsFile) {
		n.Store.write(positionsFile, out)
	}
}

func (n *Node) recallPositions() {
	var in []savedPos
	if !n.Store.read(positionsFile, &in) {
		return
	}
	now := n.L.Now()
	for _, s := range in {
		a, err := ParseAddr(s.Call)
		if err != nil || a == n.Cfg.Call || n.pos[a] != nil || len(n.pos) >= posMost ||
			s.At.After(now) || now.Sub(s.At) > posExpiry || s.Pos.Check() != nil {
			continue
		}
		via, _ := ParseAddr(s.Via) // none if it does not say
		n.pos[a] = &heardPos{pos: s.Pos, id: s.ID, hops: s.Hops, via: via, at: s.At}
	}
}
