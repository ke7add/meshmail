package core

import (
	"crypto/ed25519"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"unicode/utf8"
)

type MailID [8]byte

func (m MailID) String() string               { return hex.EncodeToString(m[:]) }
func (m MailID) MarshalJSON() ([]byte, error) { return json.Marshal(m.String()) }
func (m *MailID) UnmarshalJSON(b []byte) error {
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return err
	}
	return m.Parse(s)
}
func (m *MailID) Parse(s string) error {
	d, err := hex.DecodeString(s)
	if err != nil || len(d) != 8 {
		return errors.New("bad message number")
	}
	copy(m[:], d)
	return nil
}

const (
	KindMail    = 0
	KindReceipt = 1 // Ref was delivered
	KindBounce  = 2 // Ref expired

	// For the bulletin board, see board.go.
	KindBulletin  = 3 // Ref holds the thread and how many days to keep it
	KindBoardList = 4 // titles, from a cloud to a station that asked
	KindWithdraw  = 5 // the author takes back bulletin Ref

	KindReceipts = 6 // receipts that a cloud has gathered for group Ref, see group.go
)

const MaxSubject = 60

// MaxBody was 8,000 while mail went in pieces of 450 bytes. The length is
// carried in two bytes, and a message this long is 134 pieces the sturdy way.
const MaxBody = 60000

// Mail is signed by its author and never encrypted: amateur rules do not
// allow messages whose meaning is hidden.
type Mail struct {
	ID      MailID `json:"id"`
	Kind    byte   `json:"kind"`
	From    Addr   `json:"from"`
	To      Addr   `json:"to"`
	Time    int64  `json:"time"`
	Ref     MailID `json:"ref"`
	Subject string `json:"subject"`
	Body    string `json:"body"`
	Key     []byte `json:"key"`
	Sig     []byte `json:"sig"`
}

func (m *Mail) content() []byte {
	b := []byte{'M', version, m.Kind}
	b = append(b, m.ID[:]...)
	b = append(b, m.From[:]...)
	b = append(b, m.To[:]...)
	b = binary.BigEndian.AppendUint32(b, uint32(m.Time))
	if m.Kind != KindMail {
		b = append(b, m.Ref[:]...)
	}
	b = append(b, byte(len(m.Subject)))
	b = append(b, m.Subject...)
	b = binary.BigEndian.AppendUint16(b, uint16(len(m.Body)))
	b = append(b, m.Body...)
	return append(b, m.Key...)
}

func (m *Mail) Sign(k ed25519.PrivateKey) {
	m.Key = append([]byte(nil), k.Public().(ed25519.PublicKey)...)
	m.Sig = ed25519.Sign(k, m.content())
}

func (m *Mail) Encode() []byte { return append(m.content(), m.Sig...) }

var errMail = errors.New("damaged message")

func DecodeMail(b []byte) (*Mail, error) {
	r := reader{b: b}
	m := &Mail{}
	if h := r.take(2); r.bad || h[0] != 'M' || h[1] != version {
		return nil, errMail
	}
	m.Kind = r.u8()
	copy(m.ID[:], r.take(8))
	m.From, m.To = r.addr(), r.addr()
	m.Time = int64(r.u32())
	if m.Kind != KindMail {
		copy(m.Ref[:], r.take(8))
	}
	m.Subject = string(r.take(int(r.u8())))
	m.Body = string(r.take(int(r.u16())))
	m.Key = append([]byte(nil), r.take(32)...)
	m.Sig = append([]byte(nil), r.take(64)...)
	if r.bad || len(r.b) != 0 || !m.From.Valid() || !m.To.Valid() || !utf8.ValidString(m.Subject) || m.Kind != KindBoardList && !utf8.ValidString(m.Body) {
		return nil, errMail
	}
	if !ed25519.Verify(m.Key, m.content(), m.Sig) {
		return nil, errors.New("signature does not match")
	}
	return m, nil
}

// reader walks a payload; after the first short read everything is zero.
type reader struct {
	b   []byte
	bad bool
}

func (r *reader) take(n int) []byte {
	if n > len(r.b) {
		r.bad = true
		r.b = nil
		return make([]byte, n)
	}
	v := r.b[:n]
	r.b = r.b[n:]
	return v
}
func (r *reader) u8() byte    { return r.take(1)[0] }
func (r *reader) u16() uint16 { return binary.BigEndian.Uint16(r.take(2)) }
func (r *reader) u32() uint32 { return binary.BigEndian.Uint32(r.take(4)) }
func (r *reader) addr() (a Addr) {
	copy(a[:], r.take(7))
	return
}
