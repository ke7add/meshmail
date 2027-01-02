package core

import (
	"crypto/ed25519"
	"time"
)

// A station that was set up again has lost its key and signs with a new one.
// Until the operator accepts that, it is not believed: what it writes in the
// chat is marked, clouds do not pass it on, and nothing it says of itself or
// of routes counts. That must stay so, as it may just as well be someone else
// with the same callsign.
//
// But the chat used to take no notice even of its receipts. So every line went
// again and again, for one who had read it long ago, and everybody waited. Now
// its receipts do settle whether a line goes again, and nothing more. Each is
// checked against the new key, so all of them come from one and the same
// station, and the screen says that this is not the key known for it. They do
// not count while the key on file is in use as well: then there are two
// stations with one callsign, and the other must not say for the real one that
// a line has come.

const (
	newKeyRest = 3 * time.Minute // the key on file has not been heard for this long: setting a station up takes longer
)

type newKey struct {
	key   []byte
	stamp uint32
	first time.Time
	last  time.Time
	two   time.Time // when more than one new key was last heard
}

// noteKey keeps the key that a station signs with in place of the one on file,
// in memory only. The caller has checked the signature.
func (n *Node) noteKey(a Addr, key []byte, stamp uint32) {
	now, k := n.L.Now(), n.newKeys[a]
	n.KeyChanged[a] = n.L.Stamp()
	if k != nil && string(k.key) == string(key) {
		k.stamp, k.last = max(k.stamp, stamp), now
		return
	}
	if k == nil && len(n.newKeys) >= 200 {
		for b, o := range n.newKeys {
			if now.Sub(o.last) > chatGone {
				delete(n.newKeys, b)
			}
		}
		if len(n.newKeys) >= 200 {
			return
		}
	}
	w := &newKey{key: append([]byte(nil), key...), stamp: stamp, first: now, last: now}
	if k != nil && now.Sub(k.last) < chatGone {
		w.two = now
	}
	n.newKeys[a] = w
}

// otherKey checks a frame that the key on file does not fit, or for which there
// is none. It gives the contents if the frame is signed with the key that it
// brings along, or with the one that an earlier frame or call brought.
func (n *Node) otherKey(f *Frame) (body []byte, ok bool) {
	body, key, stamp, sig, why := openSeal(f)
	if why != "" {
		return nil, false
	}
	k := n.newKeys[f.Src]
	if key == nil {
		if k == nil {
			return nil, false
		}
		key = k.key
	}
	if !ed25519.Verify(key, sigText("frame", f.Type, f.Src, f.Dst, f.ID, body, stamp), sig) {
		return nil, false
	}
	if k != nil && string(k.key) == string(key) && stamp+stampSlack <= k.stamp {
		return nil, false // an old frame sent again
	}
	n.noteKey(f.Src, key, stamp)
	return body, true
}

// twoKeys says whether the callsign is in use with more than one key.
func (n *Node) twoKeys(a Addr) bool {
	k, now := n.newKeys[a], n.L.Now()
	if k == nil {
		return false
	}
	heard := n.provenAt[a]
	return !heard.IsZero() && heard.After(k.first) && now.Sub(heard) < chatGone || !k.two.IsZero() && now.Sub(k.two) < chatGone
}

// newKeyGot says whether the receipts of a station with a new key settle
// whether a line goes again.
func (n *Node) newKeyGot(a Addr) bool {
	k, heard := n.newKeys[a], n.provenAt[a]
	if k == nil || n.twoKeys(a) || !heard.IsZero() && n.L.Now().Sub(heard) < newKeyRest {
		return false
	}
	// One recorded before the key on file came into use is no new key. Stamps
	// run ahead of the clock by up to stampSave after a restart.
	return k.stamp+stampSave+stampSlack > n.Store.State.Stamps[a.String()]
}

// unaccepted says whether what a station says now comes under a new key.
func (n *Node) unaccepted(a Addr) bool {
	k := n.newKeys[a]
	return k != nil && n.Store.State.Contacts[a.String()] != nil && !n.provenAt[a].After(k.last)
}
