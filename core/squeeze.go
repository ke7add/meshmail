package core

import (
	"bytes"
	"compress/flate"
	_ "embed"
	"io"
	"strings"
)

// Mail goes over the air squeezed (compressed) to a station that has said it
// can read it that way. English text takes a bit under half the bytes. Nothing
// is hidden by it: the method is DEFLATE, RFC 1951, the one in every zip file,
// and docs/PROTOCOL.md says all it takes to read it, word list included.
//
// Squeezing is between the station that hands mail on and the one that takes
// it, and is undone there. What the author signed, what is kept on disk, and
// what the next station gets from there do not depend on it, so a station
// too old to know of it gets the same mail the plain way.
//
// Who can read it is learned from acknowledgements, and from receipts that
// come from further away: older versions ignore what these say of it.

const (
	ackSqueeze  = 2   // in an acknowledgement's seventh byte: reads squeezed mail
	squeezeMark = 'Z' // in place of the 'M' a plain message starts with
	squeezeKind = 1   // the method and the word list; another of either gets another number

	// The most a squeezed message may hold: every field at its longest. More
	// than this is never unpacked, whatever a piece from a stranger claims.
	squeezeMost = 3 + 8 + 7 + 7 + 4 + 8 + 1 + 255 + 2 + 65535
	mailSeal    = 32 + 64 // key and signature, which do not get smaller
)

//go:embed words.txt
var wordsFile string

// words stands in front of every message as if it had just been sent, so that
// even a short one can point back to the words in it. It must never change:
// a better list is another squeezeKind.
var words = []byte(strings.Join(strings.Fields(wordsFile), " ") + " ")

// squeezed gives mail, as Encode makes it, in squeezed form, or as it came if
// that is no smaller.
func squeezed(plain []byte) []byte {
	text, seal := plain[:len(plain)-mailSeal], plain[len(plain)-mailSeal:]
	var b bytes.Buffer
	b.Write([]byte{squeezeMark, squeezeKind})
	b.Write(seal)
	w, err := flate.NewWriterDict(&b, flate.BestCompression, words)
	if err != nil {
		return plain
	}
	w.Write(text)
	w.Close()
	if b.Len() >= len(plain) {
		return plain
	}
	return b.Bytes()
}

// unsqueezed gives mail as Encode makes it from either form.
func unsqueezed(b []byte) ([]byte, error) {
	if len(b) == 0 || b[0] != squeezeMark {
		return b, nil
	}
	if len(b) < 2+mailSeal || b[1] != squeezeKind {
		return nil, errMail
	}
	in := bytes.NewReader(b[2+mailSeal:])
	text, err := io.ReadAll(io.LimitReader(flate.NewReaderDict(in, words), squeezeMost+1))
	if err != nil || len(text) > squeezeMost || in.Len() > 0 {
		return nil, errMail
	}
	return append(text, b[2:2+mailSeal]...), nil
}

// openMail takes apart what the pieces of a message make up: the mailboxes
// that have kept it, and the message.
func openMail(blob []byte) ([]Addr, *Mail, error) {
	r := reader{b: blob}
	var trail []Addr
	for k := int(r.u8()); k > 0 && !r.bad; k-- {
		trail = append(trail, r.addr())
	}
	if r.bad {
		return nil, nil, errMail
	}
	b, err := unsqueezed(r.b)
	if err != nil {
		return nil, nil, err
	}
	m, err := DecodeMail(b)
	return trail, m, err
}

// ackFlags is the last byte of an acknowledgement.
func (n *Node) ackFlags() byte {
	if n.Cfg.Plain {
		return ackRides | n.saysBrief(ackBrief)
	}
	return ackRides | ackSqueeze | n.saysBrief(ackBrief)
}

// noteSqueeze remembers whether a station reads squeezed mail. It is kept
// over a restart, and taken back when the station has gone to a version that
// does not.
func (n *Node) noteSqueeze(a Addr, reads bool) {
	s := &n.Store.State
	if s.Squeeze[a.String()] == reads {
		return
	}
	if !reads {
		delete(s.Squeeze, a.String())
	} else {
		if s.Squeeze == nil {
			s.Squeeze = map[string]bool{}
		}
		s.Squeeze[a.String()] = true
	}
	n.Store.SaveState()
}

// pack gives a message in the form it takes to the station it is going to.
// It keeps that form for as long as it is tried there: pieces of the two
// forms do not go together.
func (x *xfer) pack() []byte {
	it, a := x.it, x.target
	plain := it.Mail.Encode()
	form := it.form[a]
	if form == 0 {
		form = formPlain
		// A message that fits the smallest frame gains nothing. One that came
		// from the internet stays readable to relays, which keep it off HF.
		if !it.fromOutside() && !x.n.Cfg.Plain && x.n.Store.State.Squeeze[a.String()] && len(plain) > ShortFrame/2 {
			form = formSqueezed
		}
		if it.form == nil {
			it.form = map[Addr]byte{}
		}
		it.form[a] = form
	}
	if form == formSqueezed {
		return squeezed(plain)
	}
	return plain
}

const (
	formPlain = iota + 1
	formSqueezed
)

// plainAgain says whether a message that could not be read at the far end went
// there squeezed, and if so sees to it that it goes plain from now on. That
// station may have gone back to an older version.
func (x *xfer) plainAgain() bool {
	if x.it.form[x.target] != formSqueezed {
		return false
	}
	x.it.form[x.target] = formPlain
	x.n.noteSqueeze(x.target, false)
	return true
}

// A receipt that is not sent in place of an acknowledgement, as from a station
// further away, ends with these bytes after the signature. Nothing else of
// that length is sent, and older versions do not read past the signature.
var squeezeTail = []byte{squeezeMark, ackSqueeze, 0}

func tailSays(rest []byte) bool {
	k := len(rest) - len(squeezeTail)
	return (k == 0 || k == 64 || k == 32+64) && rest[k] == squeezeMark && rest[k+1]&ackSqueeze != 0
}
