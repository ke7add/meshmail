package core

import (
	"encoding/binary"
	"errors"
	"hash/crc32"
	"time"
)

var (
	errDamaged = errors.New("damaged frame")
	errCall    = errors.New("bad callsign")
)

type Type byte

const (
	THello   Type = 1 + iota // who I am, one hop only
	TAck                     // link acknowledgement
	TRoute                   // backbone route table
	TSeqReq                  // backbone asks a lost station for a fresh route
	TDir                     // directory records: which repeater a callsign uses
	TFind                    // search when no directory answers
	TFound                   // answer to a search
	TData                    // piece of a message
	TStatus                  // receiver's answer about a message
	TUnreach                 // could not be delivered, and why
	TProbe                   // nothing but a frame to acknowledge, to measure the link
	TPos                     // where a station is, passed on for a hop or two
	TBoard                   // a question to a bulletin board, or a short answer from one
	TChat                    // a line of live chat, or a word about who is in it
	TTurn                    // whose mail goes next, or a question for a turn: see floor.go
	TGroup                   // one copy of a message for several stations, and their answers: see group.go
)

var typeNames = map[Type]string{THello: "hello", TAck: "ack", TRoute: "routes", TSeqReq: "route request",
	TDir: "directory", TFind: "search", TFound: "search answer", TData: "mail", TStatus: "mail answer", TUnreach: "not reachable", TProbe: "link test", TPos: "position", TBoard: "bulletins", TChat: "chat", TTurn: "turn", TGroup: "mail for several"}

func (t Type) String() string { return typeNames[t] }

const HeaderSize = 41
const version = 1

// Frame is one radio transmission. Prev is always the station transmitting, so
// every frame identifies its sender.
type Frame struct {
	Type    Type
	Hops    byte // transmissions left, counting this one
	Prev    Addr
	Next    Addr
	Src     Addr
	Dst     Addr
	ID      uint32
	Payload []byte
	Signed  bool      // the payload ends in a time stamp and the sender's signature
	NoAck   bool      // one of a run of mail pieces: not to be acknowledged, the last one is
	lines   []chatRef // the lines of chat in a pack; not sent

	brief bool // came with the brief header, see brief.go
	full  bool // must not go with it
}

// signedBit in the type byte marks a signed frame. Versions before 0.3.9 do
// not know the type and leave such a frame alone, apart from passing it on.
const signedBit = 0x80

// noAckBit marks a piece of mail sent in a run with others. The receiver
// keeps quiet until the last piece, which is an ordinary frame, and then
// answers for all of them at once.
const noAckBit = 0x40

func (f *Frame) Encode() []byte {
	b := make([]byte, 0, HeaderSize+len(f.Payload))
	t := byte(f.Type)
	if f.Signed {
		t |= signedBit
	}
	if f.NoAck {
		t |= noAckBit
	}
	b = append(b, version, t, f.Hops)
	b = append(b, f.Prev[:]...)
	b = append(b, f.Next[:]...)
	b = append(b, f.Src[:]...)
	b = append(b, f.Dst[:]...)
	b = binary.BigEndian.AppendUint32(b, f.ID)
	b = append(b, byte(len(f.Payload)>>8), byte(len(f.Payload)))
	b = append(b, f.Payload...)
	return binary.BigEndian.AppendUint32(b, crc32.ChecksumIEEE(b))
}

func Decode(b []byte) (*Frame, error) {
	if len(b) > 0 && b[0] == versionBrief {
		return decodeBrief(b)
	}
	if len(b) < HeaderSize || b[0] != version {
		return nil, errors.New("not a mesh frame")
	}
	n := int(b[35])<<8 | int(b[36])
	if len(b) < HeaderSize+n {
		return nil, errors.New("short frame")
	}
	b = b[:HeaderSize+n]
	if crc32.ChecksumIEEE(b[:37+n]) != binary.BigEndian.Uint32(b[37+n:]) {
		return nil, errDamaged
	}
	f := &Frame{Type: Type(b[1] &^ (signedBit | noAckBit)), Signed: b[1]&signedBit != 0, NoAck: b[1]&noAckBit != 0, Hops: b[2], ID: binary.BigEndian.Uint32(b[31:])}
	copy(f.Prev[:], b[3:])
	copy(f.Next[:], b[10:])
	copy(f.Src[:], b[17:])
	copy(f.Dst[:], b[24:])
	f.Payload = append([]byte(nil), b[37:37+n]...)
	if !f.Prev.Valid() || !f.Src.Valid() {
		return nil, errCall
	}
	return f, nil
}

// Rx is what a modem hands up for each frame it decodes.
type Rx struct {
	Data []byte
	SNR  float64
	Wide bool
	Six  bool // arrived in the wide layout; its signal reading is not comparable with a standard frame's
}

// Modem is the slot a real modem plugs into. All calls happen on the Loop.
type Modem interface {
	Send(data []byte, wide bool, done func()) // done once the transmission has ended
	Busy() bool                               // someone is on the channel
	CanWide() bool
	SetReceiver(func(Rx))
}

const (
	ShortFrame = 256
	LongFrame  = 1024
)

// Airtime is how long a frame holds the channel, key-up included. The figures
// are modem73's published narrow short frames, and 5,500 / 10,500 bit/s for
// long narrow / wide frames, as used in the routing design.
func Airtime(n int, wide bool) time.Duration {
	const key = 350 * time.Millisecond
	switch {
	case wide:
		return key + 780*time.Millisecond
	case n <= 128:
		return key + 930*time.Millisecond
	case n <= ShortFrame:
		return key + 980*time.Millisecond
	default:
		return key + 1490*time.Millisecond
	}
}
