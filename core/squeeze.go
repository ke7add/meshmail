package core

import (
	"bytes"
	"compress/flate"
	_ "embed"
	"encoding/binary"
	"errors"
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
	ackMixed    = 64  // the same, and the second method too
	squeezeMark = 'Z' // in place of the 'M' a plain message starts with
	squeezeKind = 1   // the method and the word list; another of either gets another number
	mixedKind   = 2   // the second method: see mix.go and mixedMail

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
func unsqueezed(b []byte, by sentBy) ([]byte, error) {
	if len(b) == 0 || b[0] != squeezeMark {
		return b, nil
	}
	if len(b) > 1 && b[1] == mixedKind {
		return unmixedMail(b[2:], by)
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

// sentBy is what the frames that bring a message say of it, and what this
// station knows of who wrote it. The second method does not say it again.
type sentBy struct {
	id       MailID
	from, to Addr
	key      []byte // the key on file for the station that sends it
}

// What the first byte of a message in the second form says, next to its kind.
const (
	mixNoKey = 16  // the author's key is left out: the receiver has it on file
	mixFrom  = 32  // the author is the station that sends it
	mixTo    = 64  // it is for the station that it is sent to
	mixSpare = 128 // refused, so that it can come to mean something
)

// mixedMail gives mail in the second squeezed form, or nil if it does not go
// into it. Besides a better method for the text, it leaves out what the far
// end knows already: a short message is mostly that.
func mixedMail(m *Mail, by sentBy, noKey bool) []byte {
	text := append([]byte(m.Subject), m.Body...)
	if m.Kind > 15 || len(m.Subject) > 255 || len(m.Body) > 65535 || m.ID != by.id {
		return nil
	}
	flags := m.Kind
	if noKey = noKey && m.From == by.from; noKey {
		flags |= mixNoKey
	}
	if m.From == by.from {
		flags |= mixFrom
	}
	if m.To == by.to {
		flags |= mixTo
	}
	b := append([]byte{squeezeMark, mixedKind, flags}, m.Sig...)
	if !noKey {
		b = append(b, m.Key...)
	}
	b = binary.BigEndian.AppendUint32(b, uint32(m.Time))
	if flags&mixFrom == 0 {
		b = append(b, m.From[:]...)
	}
	if flags&mixTo == 0 {
		b = append(b, m.To[:]...)
	}
	if m.Kind != KindMail {
		b = append(b, m.Ref[:]...)
	}
	b = append(b, byte(len(m.Subject)))
	b = binary.BigEndian.AppendUint16(b, uint16(len(m.Body)))
	packed := mixedText(text)
	if len(text) > mixMost*(len(packed)+1) {
		return nil // one letter over and over: DEFLATE does well enough
	}
	return append(b, packed...)
}

// errNoKey is mail whose author's key was left out and is not on file here.
var errNoKey = errors.New("its author's key is not on file")

func unmixedMail(b []byte, by sentBy) ([]byte, error) {
	r := reader{b: b}
	flags := r.u8()
	if flags&mixSpare != 0 || flags&mixNoKey != 0 && flags&mixFrom == 0 {
		return nil, errMail
	}
	m := &Mail{Kind: flags & 15, ID: by.id, From: by.from, To: by.to, Key: by.key}
	m.Sig = r.take(64)
	if flags&mixNoKey == 0 {
		m.Key = r.take(32)
	}
	m.Time = int64(r.u32())
	if flags&mixFrom == 0 {
		m.From = r.addr()
	}
	if flags&mixTo == 0 {
		m.To = r.addr()
	}
	if m.Kind != KindMail {
		copy(m.Ref[:], r.take(8))
	}
	k := int(r.u8())
	n := int(r.u16())
	if r.bad {
		return nil, errMail
	}
	if len(m.Key) != 32 {
		return nil, errNoKey
	}
	text, err := unmixedText(r.b, k+n)
	if err != nil {
		return nil, errMail
	}
	m.Subject, m.Body = string(text[:k]), string(text[k:])
	return m.Encode(), nil
}

// openMail takes apart what the pieces of a message make up: the mailboxes
// that have kept it, and the message.
func openMail(blob []byte, by sentBy) ([]Addr, *Mail, error) {
	r := reader{b: blob}
	var trail []Addr
	for k := int(r.u8()); k > 0 && !r.bad; k-- {
		trail = append(trail, r.addr())
	}
	if r.bad {
		return nil, nil, errMail
	}
	b, err := unsqueezed(r.b, by)
	if err != nil {
		return nil, nil, err
	}
	m, err := DecodeMail(b)
	return trail, m, err
}

// open is openMail for what one station's pieces to this one make up.
func (n *Node) open(from Addr, id MailID, blob []byte) ([]Addr, *Mail, error) {
	by := sentBy{id, from, n.Cfg.Call, n.Store.State.Contacts[from.String()]}
	o := &n.opened
	if o.blob == nil || o.by.id != id || o.by.from != from || !bytes.Equal(o.by.key, by.key) || !bytes.Equal(o.blob, blob) {
		*o = openedMail{by: by, blob: blob}
		o.trail, o.mail, o.err = openMail(blob, by)
	}
	return o.trail, o.mail, o.err
}

// openedMail is the message opened last. One in several pieces is looked at
// twice, first to see whether the pieces fit together, and the receipt waits
// for both. On a small computer a long one takes a good part of a second.
type openedMail struct {
	by    sentBy
	blob  []byte
	trail []Addr
	mail  *Mail
	err   error
}

// ackFlags is the last byte of an acknowledgement.
func (n *Node) ackFlags() byte {
	if n.Cfg.Plain {
		return ackRides | n.saysBrief(ackBrief)
	}
	return ackRides | ackSqueeze | ackMixed | n.saysBrief(ackBrief)
}

// noteSqueeze remembers how a station reads mail, by the flags it sent. It is
// kept over a restart, and taken back when the station has gone to a version
// that does not.
func (n *Node) noteSqueeze(a Addr, flags byte) {
	s := &n.Store.State
	one := noteIn(&s.Squeeze, a, flags&ackSqueeze != 0)
	two := noteIn(&s.Mixed, a, flags&ackSqueeze != 0 && flags&ackMixed != 0)
	if one || two {
		n.Store.SaveState()
	}
}

func noteIn(set *map[string]bool, a Addr, is bool) (changed bool) {
	if (*set)[a.String()] == is {
		return false
	}
	if !is {
		delete(*set, a.String())
	} else {
		if *set == nil {
			*set = map[string]bool{}
		}
		(*set)[a.String()] = true
	}
	return true
}

// pack gives a message in the form it takes to the station it is going to.
// It keeps that form for as long as it is tried there: pieces of two forms
// do not go together.
func (x *xfer) pack() []byte {
	it, a, n := x.it, x.target, x.n
	form := it.form[a]
	if form == 0 {
		form = formPlain
		// One that came from the internet stays readable to relays, which
		// keep it off HF. A message that fits the smallest frame gains
		// nothing by the first method.
		switch {
		case it.fromOutside() || n.Cfg.Plain:
		case n.Store.State.Mixed[a.String()]:
			form = formMixed
			if nb := n.nb[a]; it.Mail.From == n.Cfg.Call && !n.wantsKey[a] && (n.hasKey[a] || nb != nil && nb.introduced) {
				form = formNoKey // it has our key from earlier mail or from our signed hello
			}
		case n.Store.State.Squeeze[a.String()] && len(it.Mail.Encode()) > ShortFrame/2:
			form = formSqueezed
		}
		x.goAs(form)
	}
	if x.packed != nil && x.packedAs == form && x.packedFor == a {
		return x.packed // it is asked for again whenever the message is cut anew
	}
	b := it.Mail.Encode()
	if form >= formMixed {
		c := mixedMail(it.Mail, sentBy{id: it.Mail.ID, from: n.Cfg.Call, to: a}, form == formNoKey)
		if d := squeezed(b); c == nil || len(d) < len(c) {
			c = d
		}
		b = c
	} else if form == formSqueezed {
		b = squeezed(b)
	}
	x.packed, x.packedAs, x.packedFor = b, form, a
	return b
}

func (x *xfer) goAs(form byte) {
	if x.it.form == nil {
		x.it.form = map[Addr]byte{}
	}
	x.it.form[x.target] = form
}

const (
	formPlain = iota + 1
	formSqueezed
	formMixed // the second method, with the author's key
	formNoKey // and without it
)

// plainAgain says whether a message that could not be read at the far end went
// there in a form that may be why, and if so sees to it that it goes in a
// plainer one from now on. That station may have another key of ours on file,
// or may have gone back to an older version.
func (x *xfer) plainAgain() bool {
	switch x.it.form[x.target] {
	case formNoKey:
		x.n.wantsKey[x.target] = true
		x.goAs(formMixed)
	case formMixed, formSqueezed:
		x.goAs(formPlain)
		x.n.noteSqueeze(x.target, 0)
	default:
		return false
	}
	return true
}

// A receipt that is not sent in place of an acknowledgement, as from a station
// further away, ends with these bytes after the signature. Nothing else of
// that length is sent, and older versions do not read past the signature.
var squeezeTail = []byte{squeezeMark, ackSqueeze | ackMixed, 0}

// tailSays gives the flags at the end of such a receipt, 0 if there are none.
func tailSays(rest []byte) byte {
	k := len(rest) - len(squeezeTail)
	if (k == 0 || k == 64 || k == 32+64) && rest[k] == squeezeMark {
		return rest[k+1]
	}
	return 0
}

// readTail takes the same three bytes off a receipt that was sent in place of
// an acknowledgement, where they stand after how well the piece was heard.
func (n *Node) readTail(f *Frame) {
	k := len(f.Payload) - len(squeezeTail)
	if f.Next == n.Cfg.Call && f.Src == f.Prev && (k == 9+2 || k == 9+64+2 || k == 9+32+64+2) && f.Payload[8] == stAccepted && f.Payload[k] == squeezeMark {
		n.noteSqueeze(f.Prev, f.Payload[k+1])
		f.Payload = f.Payload[:k]
	}
}

// isMixed says whether what the pieces made up came in the second form.
func isMixed(blob []byte) bool {
	at := 1 + 7*int(blob[0])
	return len(blob) > at+1 && blob[at] == squeezeMark && blob[at+1] == mixedKind
}
