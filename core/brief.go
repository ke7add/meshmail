package core

import (
	"encoding/binary"
	"hash/crc32"
	"time"
)

// The brief header. On HF a frame of up to 170 bytes takes half as long as a
// bigger one, and a signed line of 60 characters with its full header is 177.
// A chat frame goes to everyone, so its header says "everyone" twice, and
// mostly names its writer twice. The brief header leaves that out and is 23
// bytes shorter, or 16 when a cloud passes a line on. What is signed is the
// same, so a cloud that hears a line this way passes it on with a full header
// on another radio, and its signature still holds.
//
//	0     2, in place of the version of the full header
//	1     the type, as in the full header
//	2     hops left, and 0x80 if the station transmitting also wrote it
//	3-9   the station transmitting, where the full header has it too
//	then  the station that wrote it, if it is another (7); the frame's number
//	      (4); the contents; a CRC-32 of everything before it (4)
//
// Older versions do not read it, so it is used only for chat, only on HF, only
// where it saves time, and only while every station about has shown that it
// reads it. A line that still goes unanswered after two tries takes the full
// header again.

const (
	versionBrief = 2
	briefSize    = 3 + 7 + 4 + 4
	briefOwn     = 0x80

	ackBrief  = 32 // in an acknowledgement's seventh byte: reads the brief header
	hereBrief = 8  // the same in "I am here"
	gotBrief  = 4  // and in the byte after receipts alone
	gotFree   = 16 // and this: it speaks in a slot for anyone, see netTakeFree
	gotMore   = 32 // it has a line waiting
	hereFree  = 16 // in "I am here": this cloud calls the roll, so nobody need answer
	gotIdle   = 8  // in the same byte: the lines have come, but nobody has had a screen open for a while
)

// encodeBrief is Encode with the brief header. Only a frame to everyone has one.
func (f *Frame) encodeBrief() []byte {
	b := f.Encode()
	t, hops := b[1], f.Hops&^briefOwn
	if f.Src == f.Prev {
		hops |= briefOwn
	}
	b = append(b[:0], versionBrief, t, hops)
	b = append(b, f.Prev[:]...)
	if f.Src != f.Prev {
		b = append(b, f.Src[:]...)
	}
	b = binary.BigEndian.AppendUint32(b, f.ID)
	b = append(b, f.Payload...)
	return binary.BigEndian.AppendUint32(b, crc32.ChecksumIEEE(b))
}

func decodeBrief(b []byte) (*Frame, error) {
	k := len(b) - 4
	if k < briefSize-4 || crc32.ChecksumIEEE(b[:k]) != binary.BigEndian.Uint32(b[k:]) {
		return nil, errDamaged
	}
	r := reader{b: b[1:k]}
	t, hops := r.u8(), r.u8()
	f := &Frame{Type: Type(t &^ (signedBit | noAckBit)), Signed: t&signedBit != 0, NoAck: t&noAckBit != 0, Hops: hops &^ briefOwn, Next: Everyone, Dst: Everyone, brief: true}
	f.Prev = r.addr()
	if f.Src = f.Prev; hops&briefOwn == 0 {
		f.Src = r.addr()
	}
	f.ID = r.u32()
	if r.bad || f.Type != TChat {
		return nil, errDamaged
	}
	f.Payload = append([]byte(nil), r.b...)
	if !f.Prev.Valid() || !f.Src.Valid() {
		return nil, errCall
	}
	return f, nil
}

// saysBrief is a flag by which this station shows that it reads the brief header.
func (n *Node) saysBrief(flag byte) byte {
	if n.ct.net.off {
		return 0
	}
	return flag
}

// readsBrief notes whether a station has just shown that it reads the brief header.
func (n *Node) readsBrief(a Addr, yes bool) {
	if yes {
		n.brief[a] = true
	} else {
		delete(n.brief, a) // it has gone back to an older version
	}
}

// briefs says whether everyone who may be listening on this port reads the
// brief header: all in the chat, and all stations heard here.
func (p *port) briefs() bool {
	if !p.longRange() || p.n.ct.net.off {
		return false
	}
	others := p.n.chatOthers()
	for _, a := range others {
		if !p.n.brief[a] {
			return false
		}
	}
	for a, nb := range p.n.nb {
		if p.n.usable(nb.Links[p.i]) && !p.n.brief[a] {
			return false
		}
	}
	return len(others) > 0
}

// chatAir is how long a chat frame to everyone holds the channel, with so many
// bytes of contents and signature.
func (p *port) chatAir(size int) time.Duration {
	if p.briefs() {
		size -= HeaderSize - briefSize
	}
	return p.air(HeaderSize+size, false)
}

// encode is the frame as it goes on the air here.
func (p *port) encode(f *Frame) []byte {
	b := f.Encode()
	if f.Type == TChat && f.Signed && !f.full && f.Next == Everyone && f.Dst == Everyone && p.longRange() {
		if s := f.encodeBrief(); p.air(len(s), false) < p.air(len(b), false) && p.briefs() {
			return s
		}
	}
	return b
}
