package core

import (
	_ "embed"
	"errors"
	"sync"
)

// The second way to squeeze text: context mixing. It takes about a third
// fewer bytes than DEFLATE for a message of ordinary length. docs/PROTOCOL.md
// describes it step by step, and docs/unsqueeze.py reads it without this program.
//
// One bit at a time, ten small memories each say how likely a 1 is, going by
// what came before: the last few letters, the word so far, the words before
// it. An eleventh looks for the last place where the same five letters stood.
// Their opinions are weighed, and the weights learn from every bit which of
// them to trust. An arithmetic coder then spends few bits on what was likely.
// The far end goes through the same steps, so it always has the same opinion.
//
// Before a message, both ends read words2.txt, so they know English and the
// ways of hams from the first letter on.
//
// All of it is whole numbers of a stated size, so every computer gets the
// same result. Nothing here may ever change: another way gets another number.

//go:embed words2.txt
var words2 string

const (
	mixSets  = 10            // memories
	mixIn    = 2*mixSets + 3 // opinions: two of each memory, two of the repeat, and a fixed one
	mixBits  = 17            // each memory has 2^17 places
	mixLimit = 60            // after this many sightings a place goes on learning at one speed
	mixMost  = 64            // a message may unpack to this many times its bytes, and as many more
)

var (
	mixStretch [4096]int32 // from a chance, in 1/4096, to its weight of evidence
	mixSquash  [4096]int32 // and back
	mixStep    [mixLimit + 1]int32
)

func init() {
	t := [33]int32{1, 2, 3, 6, 10, 16, 27, 45, 73, 120, 194, 310, 488, 747, 1101, 1546, 2047, 2549, 2994, 3348, 3607, 3785, 3901, 3975, 4022, 4050, 4068, 4079, 4085, 4089, 4092, 4093, 4094}
	for i := range mixSquash {
		lo, part := i>>7, int32(i&127)
		mixSquash[i] = (t[lo]*(128-part) + t[lo+1]*part + 64) >> 7
	}
	next := int32(0)
	for x := int32(-2047); x <= 2047; x++ {
		for ; next <= mixSquash[x+2048]; next++ {
			mixStretch[next] = x
		}
	}
	for ; next < 4096; next++ {
		mixStretch[next] = 2047
	}
	for i := range mixStep {
		mixStep[i] = int32(655360 / (10*i + 13))
	}
}

func mixHash(a, b uint32) uint32 {
	h := a*0x2F0B4C47 + b*0x9E3779B1 + 0x01234567
	return h ^ h>>15
}

// mixPlace is what a memory knows of one context and the bits so far of the
// letter under way.
type mixPlace struct {
	p      uint16 // chance of a 1, in 1/65536
	n, chk uint8  // how often seen, and whose place it is
}

type mixer struct {
	mem   [mixSets][]mixPlace
	at    [mixSets]uint32 // the places in use for this bit
	ctx   [mixSets]uint32
	in    [mixIn]int32
	w     [3][]int32 // three sets of weights, each chosen by something else
	row   [3]int
	said  [3]int32
	seen  []byte
	c0    uint32 // a 1 and the bits so far of this letter
	bit   int
	word  [3]uint32 // the word under way and the two before it
	last  []int32   // where the last five letters stood before
	from  int       // the repeat: where it is being read, and how long it has held
	held  int
	trust [32]uint16 // how often a repeat of that length goes on
	p     int32      // the chance that the next bit is a 1, in 1/4096
}

func newMixer() *mixer {
	m := &mixer{c0: 1, last: make([]int32, 1<<16)}
	for i := range m.mem {
		m.mem[i] = make([]mixPlace, 1<<mixBits)
		for j := range m.mem[i] {
			m.mem[i][j].p = 32768
		}
	}
	for i, rows := range [3]int{256, 256, 21 * 8} {
		m.w[i] = make([]int32, rows*mixIn)
		for j := range m.w[i] {
			m.w[i][j] = 10000
		}
	}
	for i := range m.trust {
		m.trust[i] = 32768
	}
	m.contexts()
	m.predict()
	return m
}

var primed = sync.OnceValue(func() *mixer {
	m := newMixer()
	for i := 0; i < len(words2); i++ {
		for k := 7; k >= 0; k-- {
			m.learn(int32(words2[i] >> k & 1))
		}
	}
	return m
})

// freshMixer is one that has read the words and nothing else.
func freshMixer() *mixer {
	p := primed()
	m := *p
	for i := range m.mem {
		m.mem[i] = append([]mixPlace(nil), p.mem[i]...)
	}
	for i := range m.w {
		m.w[i] = append([]int32(nil), p.w[i]...)
	}
	m.seen = append([]byte(nil), p.seen...)
	m.last = append([]int32(nil), p.last...)
	return &m
}

// contexts is done once a letter.
func (m *mixer) contexts() {
	h, n := uint32(0), len(m.seen)
	for o := 1; o <= 6; o++ {
		c := uint32(0)
		if n >= o {
			c = uint32(m.seen[n-o])
		}
		h = mixHash(h+uint32(o), c+1)
		m.ctx[o] = h
	}
	m.ctx[7] = mixHash(m.word[0], 77)
	m.ctx[8] = mixHash(m.word[0], m.word[1]+99)
	m.ctx[9] = mixHash(m.word[1], m.word[2]+mixHash(m.word[0], 5))
}

func (m *mixer) heldRow() int {
	if m.held < 16 {
		return m.held
	}
	return min(15+(m.held-15)/4, 31)
}

func (m *mixer) predict() {
	long := 0 // the longest run of letters that has been seen before
	for i := range m.mem {
		h := mixHash(m.ctx[i]+uint32(i)*0x3D4D51CB, m.c0)
		at, chk := h>>(32-mixBits), uint8(h)
		s := &m.mem[i][at]
		if i > 1 && s.chk != chk {
			other := &m.mem[i][at^1]
			if other.chk == chk {
				s, at = other, at^1
			} else {
				if other.n < s.n {
					s, at = other, at^1
				}
				*s = mixPlace{32768, 0, chk}
			}
		}
		m.at[i] = at
		m.in[2*i], m.in[2*i+1] = 0, 0
		if s.n > 0 {
			p := int32(s.p >> 4)
			m.in[2*i] = mixStretch[p]
			m.in[2*i+1] = (p - 2048) * min(int32(s.n), 16) / 16
			if i > 0 && i < 7 {
				long = i
			}
		}
	}
	rep := 0
	m.in[2*mixSets], m.in[2*mixSets+1] = 0, 0
	if m.held > 0 {
		c := uint32(m.seen[m.from]) | 256
		if c>>(8-m.bit) == m.c0 {
			rep = 1
			if m.held > 15 {
				rep = 2
			}
			p := int32(m.trust[m.heldRow()] >> 4)
			a, b := max(mixStretch[p], 0), p-2048
			if c>>(7-m.bit)&1 == 0 {
				a, b = -a, -b
			}
			m.in[2*mixSets], m.in[2*mixSets+1] = a, b
		} else {
			m.held = 0
		}
	}
	m.in[mixIn-1] = 256
	before := 0
	if n := len(m.seen); n > 0 {
		before = int(m.seen[n-1])
	}
	m.row = [3]int{int(m.c0), before, (long*3+rep)*8 + m.bit}
	total := int32(0)
	for s := range m.w {
		sum := int64(0)
		w := m.w[s][m.row[s]*mixIn:][:mixIn]
		for i, x := range m.in {
			sum += int64(w[i]) * int64(x)
		}
		x := int32(max(-2047, min(2047, sum>>16)))
		m.said[s] = mixSquash[x+2048]
		total += x
	}
	m.p = max(1, min(4095, mixSquash[total/3+2048]))
}

func isWord(c byte) bool {
	return c >= 'a' && c <= 'z' || c == '\'' || c >= 128
}

// learn takes in the bit that came.
func (m *mixer) learn(y int32) {
	goal := int64(y) * 65535
	for s := range m.w {
		wrong := (y<<12 - m.said[s]) * 6
		w := m.w[s][m.row[s]*mixIn:][:mixIn]
		for i, x := range m.in {
			w[i] += (x*wrong + 8192) >> 14
		}
	}
	for i := range m.mem {
		s := &m.mem[i][m.at[i]]
		s.p = uint16(int64(s.p) + (goal-int64(s.p))*int64(mixStep[s.n])>>16)
		if s.n < mixLimit {
			s.n++
		}
	}
	if m.held > 0 {
		t := &m.trust[m.heldRow()]
		if int32(m.seen[m.from]>>(7-m.bit)&1) == y {
			*t = uint16(int32(*t) + (65535-int32(*t))>>6)
		} else {
			*t = uint16(int32(*t) - int32(*t)>>6)
			m.held = 0
		}
	}
	m.c0 = m.c0<<1 | uint32(y)
	if m.bit++; m.bit == 8 {
		m.letter(byte(m.c0))
	}
	m.predict()
}

func (m *mixer) letter(c byte) {
	m.seen = append(m.seen, c)
	m.c0, m.bit = 1, 0
	if c >= 'A' && c <= 'Z' {
		c += 'a' - 'A'
	}
	if isWord(c) {
		m.word[0] = mixHash(m.word[0], uint32(c))
	} else if m.word[0] != 0 {
		m.word = [3]uint32{0, m.word[0], m.word[1]}
	}
	if m.held > 0 {
		m.from++
		m.held++
	}
	if n := len(m.seen); n >= 5 {
		h := uint32(0)
		for _, b := range m.seen[n-5:] {
			h = mixHash(h, uint32(b))
		}
		h >>= 16
		if m.held == 0 {
			m.from = int(m.last[h])
			if m.from > 0 {
				for m.held < 60 && m.from > m.held && m.seen[m.from-m.held-1] == m.seen[n-1-m.held] {
					m.held++
				}
			}
			if m.held < 4 {
				m.held = 0
			}
		}
		m.last[h] = int32(n)
	}
	m.contexts()
}

// mixed gives text in squeezed form.
func mixedText(text []byte) []byte {
	var out []byte
	m := freshMixer()
	lo, hi := uint32(0), ^uint32(0)
	for _, c := range text {
		for k := 7; k >= 0; k-- {
			mid := lo + uint32(uint64(hi-lo)*uint64(m.p)>>12)
			y := int32(c >> k & 1)
			if y == 1 {
				hi = mid
			} else {
				lo = mid + 1
			}
			m.learn(y)
			for (lo^hi)>>24 == 0 {
				out = append(out, byte(hi>>24))
				lo, hi = lo<<8, hi<<8|255
			}
		}
	}
	// The fewest bytes that, with zeros after them, lie between the two.
	for k := 0; k <= 4; k++ {
		rest := uint32(uint64(1)<<(32-8*k) - 1)
		if v := uint64(lo) + uint64(rest); k == 4 || v&^uint64(rest) <= uint64(hi) {
			for j, v := 0, uint32(v)&^rest; j < k; j++ {
				out = append(out, byte(v>>(24-8*j)))
			}
			return out
		}
	}
	return out
}

var errMix = errors.New("damaged text")

// unmixedText gives the text of a known length back.
func unmixedText(in []byte, length int) ([]byte, error) {
	if length > mixMost*(len(in)+1) {
		return nil, errMix // no honest sender makes this: see mixedMail
	}
	var v uint32
	at := 0
	pull := func() {
		v <<= 8
		if at < len(in) {
			v |= uint32(in[at])
		}
		at++
	}
	for range 4 {
		pull()
	}
	m := freshMixer()
	text := make([]byte, length)
	lo, hi := uint32(0), ^uint32(0)
	for i := range text {
		for range 8 {
			mid := lo + uint32(uint64(hi-lo)*uint64(m.p)>>12)
			y := int32(0)
			if v <= mid {
				y, hi = 1, mid
			} else {
				lo = mid + 1
			}
			m.learn(y)
			for (lo^hi)>>24 == 0 {
				lo, hi = lo<<8, hi<<8|255
				pull()
			}
			if at > len(in)+4 {
				return nil, errMix // it ended long ago
			}
		}
		text[i] = m.seen[len(m.seen)-1]
	}
	if at < len(in) {
		return nil, errMix
	}
	return text, nil
}
