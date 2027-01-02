package core

import (
	"crypto/ed25519"
	"encoding/binary"
	"time"
)

// Routing traffic is signed, never encrypted. Mail was always signed; from
// 0.3.9 so is everything that changes what a station believes about the
// network: what a station says of itself in its hello, route tables,
// directory records, answers to a search, "cannot be delivered" notices,
// position reports and chat.
// Questions (a search, a route request) and single-frame acknowledgements are
// not: a forged one can waste a little air time but cannot mislead.
//
// A station's key is learned the first time it introduces itself, exactly as
// for mail, and a different key later is refused until the operator accepts
// it. Every signature covers a stamp that only goes up, so an old frame
// recorded off the air cannot be played back.

func signedType(t Type) bool {
	return t == TRoute || t == TDir || t == TFound || t == TUnreach || t == TPos || t == TChat
}

const (
	sigPlain   = 1 + 4 + 64    // flags, stamp, signature
	sigWithKey = sigPlain + 32 // and the key, for a station that may never have met us
	introSize  = 32 + 4 + 64   // key, stamp, signature at the end of a hello
	stampSlack = 120           // signed frames may overtake each other by this much
	stampSave  = 600           // how far stamps run ahead of what is saved to disk
)

// stamp gives the next stamp: the time in seconds, but never the same twice
// and never going back, whatever the computer's clock does.
func (n *Node) stamp() uint32 {
	s := uint32(n.L.Stamp().Unix())
	if s <= n.lastStamp {
		s = n.lastStamp + 1
	}
	n.lastStamp = s
	if s > n.Store.State.Stamp {
		n.Store.State.Stamp = s + stampSave
		n.Store.SaveState()
	}
	return s
}

func sigText(what string, t Type, src, dst Addr, id uint32, body []byte, stamp uint32) []byte {
	b := append([]byte("meshmail "+what+" 1\x00"), byte(t))
	b = append(b, src[:]...)
	b = append(b, dst[:]...)
	b = binary.BigEndian.AppendUint32(b, id)
	b = binary.BigEndian.AppendUint32(b, stamp)
	return append(b, body...)
}

// seal signs a routing frame of our own.
func (n *Node) seal(f *Frame) {
	// A station that has heard our introduction has our key. Anyone further
	// away may not, so the key goes along.
	nb := n.nb[f.Dst]
	n.sealWith(f, f.Type == TPos || f.Dst != Everyone && (nb == nil || !nb.introduced))
}

// sealWith is seal for one who knows whether the key has to go along.
func (n *Node) sealWith(f *Frame, key bool) {
	if !signedType(f.Type) || f.Signed {
		return
	}
	k := n.Store.Key()
	stamp := n.stamp()
	sig := ed25519.Sign(k, sigText("frame", f.Type, f.Src, f.Dst, f.ID, f.Payload, stamp))
	flags := byte(0)
	if key {
		flags = 1
	}
	b := append(append([]byte(nil), f.Payload...), flags)
	b = binary.BigEndian.AppendUint32(b, stamp)
	if flags&1 != 0 {
		b = append(b, k.Public().(ed25519.PublicKey)...)
	}
	f.Payload, f.Signed = append(b, sig...), true
}

// proven checks the signature on a routing frame and takes it off. A frame
// that fails is not acted on.
func (n *Node) proven(f *Frame) bool {
	if !signedType(f.Type) {
		return true
	}
	why := n.unseal(f)
	if why == "" {
		return true
	}
	n.Unproven++
	n.distrust(f.Src, "Ignored "+f.Type.String()+" from "+f.Src.String()+": "+why)
	return false
}

const (
	whyNoKey    = "its sender has not introduced itself"
	whyOtherKey = "it is signed with a different key than before"
	whyWrong    = "the signature is wrong"
)

// openSeal takes a signed frame's contents apart without judging them. key is
// nil if it did not come along.
func openSeal(f *Frame) (body, key []byte, stamp uint32, sig []byte, why string) {
	if !f.Signed {
		return nil, nil, 0, nil, "it is not signed"
	}
	b := f.Payload
	if len(b) < 64 {
		return nil, nil, 0, nil, "it is cut short"
	}
	sig = b[len(b)-64:]
	b = b[:len(b)-64]
	// The flags say whether a key is there, and they sit before the stamp.
	switch {
	case len(b) >= 37 && b[len(b)-37] == 1:
		key = b[len(b)-32:]
		b = b[:len(b)-32]
	case len(b) >= 5 && b[len(b)-5] == 0:
	default:
		return nil, nil, 0, nil, "it is cut short"
	}
	return b[:len(b)-5], key, binary.BigEndian.Uint32(b[len(b)-4:]), sig, ""
}

func (n *Node) unseal(f *Frame) string {
	body, key, stamp, sig, why := openSeal(f)
	if why != "" {
		return why
	}
	known := n.Store.State.Contacts[f.Src.String()]
	if key == nil {
		if key = known; key == nil {
			return whyNoKey
		}
	} else if known != nil && string(known) != string(key) {
		return whyOtherKey
	}
	if !ed25519.Verify(key, sigText("frame", f.Type, f.Src, f.Dst, f.ID, body, stamp), sig) {
		return whyWrong
	}
	if stamp+stampSlack <= n.Store.State.Stamps[f.Src.String()] {
		return "it is an old frame sent again"
	}
	n.learnKey(f.Src, key, stamp)
	f.Payload, f.Signed = body, false
	return ""
}

// learnKey remembers a station's key the first time, and its newest stamp.
func (n *Node) learnKey(a Addr, key []byte, stamp uint32) {
	st, c := &n.Store.State, a.String()
	save := false
	n.provenAt[a] = n.L.Now()
	if k := n.newKeys[a]; k != nil && string(k.key) == string(key) {
		delete(n.newKeys, a) // accepted
		delete(n.KeyChanged, a)
	}
	if st.Contacts[c] == nil {
		st.Contacts[c] = append([]byte(nil), key...)
		save = true
	}
	if !st.Signers[c] {
		st.Signers[c] = true
		save = true
	}
	if stamp > st.Stamps[c] {
		// Saved now and then: after a restart, frames up to that old could
		// be played back once, which is of little use to anyone.
		save = save || stamp > n.savedStamp[c]+stampSave
		st.Stamps[c] = stamp
	}
	if save {
		n.savedStamp[c] = st.Stamps[c]
		n.Store.SaveState()
	}
}

// distrust logs a refused frame, but not over and over.
func (n *Node) distrust(a Addr, text string) {
	now := n.L.Now()
	if t, ok := n.distrusted[a]; ok && now.Sub(t) < 10*time.Minute {
		return
	}
	n.distrusted[a] = now
	n.logf("%s", text)
}

// ---- the hello ----

// claims are what a station says of itself that others act on.
type claims struct {
	role Role
	caps byte
	home Addr
	seq  uint32
}

// intro signs a hello. body is the hello up to here.
func (n *Node) intro(body []byte) []byte {
	k := n.Store.Key()
	stamp := n.stamp()
	b := append(body, k.Public().(ed25519.PublicKey)...)
	b = binary.BigEndian.AppendUint32(b, stamp)
	return append(b, ed25519.Sign(k, sigText("hello", THello, n.Cfg.Call, None, 0, b, stamp))...)
}

// checkIntro reads the introduction at the end of a hello, if there is one.
// It reports whether the hello is proven, and whether it must be dropped.
func (n *Node) checkIntro(from Addr, body, rest []byte) (proven, drop bool) {
	if len(rest) == 0 {
		return false, false
	}
	if len(rest) != introSize {
		return false, true
	}
	key, stamp, sig := rest[:32], binary.BigEndian.Uint32(rest[32:36]), rest[36:]
	signed := append(append([]byte(nil), body...), rest[:36]...)
	c := from.String()
	why := ""
	switch known := n.Store.State.Contacts[c]; {
	case !ed25519.Verify(key, sigText("hello", THello, from, None, 0, signed, stamp), sig):
		why = whyWrong
	case known != nil && string(known) != string(key):
		why = "it is signed with a different key than before. If that station was set up again, accept its new key"
		n.noteKey(from, key, stamp)
	case stamp <= n.Store.State.Stamps[c]:
		// The same hello heard twice, or an old one played back. Either
		// way it says nothing new.
		return false, false
	}
	if why != "" {
		n.Unproven++
		n.distrust(from, "Ignored the hello from "+c+": "+why)
		return false, true
	}
	n.learnKey(from, key, stamp)
	return true, false
}

// AcceptKey forgets the key on file for a station, so that the next one it
// introduces itself with is taken. For the operator, after that station was
// set up again and lost its old key.
func (n *Node) AcceptKey(a Addr) {
	c := a.String()
	delete(n.Store.State.Contacts, c)
	delete(n.Store.State.Signers, c)
	delete(n.Store.State.Stamps, c)
	delete(n.KeyChanged, a)
	delete(n.distrusted, a)
	delete(n.provenAt, a)
	n.Store.SaveState()
	n.logf("The operator accepted a new key for %s", c)
}
