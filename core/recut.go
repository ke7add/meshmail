package core

// When a link changes speed in the middle of a message, the sender cuts the
// message again into pieces of another size. What had arrived in the old
// pieces is not lost: the receiver keeps it by its place in the message, and
// the sender leaves out the new pieces that lie wholly within it. Both do so
// only with a station that says it does (capResend). If they disagree about
// what had arrived, the usual list of missing pieces puts it right.

// spans says which bytes of a message have arrived.
type spans []bool

func (s *spans) add(from, to int) {
	for len(*s) < to {
		*s = append(*s, false)
	}
	for i := from; i < to; i++ {
		(*s)[i] = true
	}
}

func (s spans) covers(from, to int) bool {
	if from >= to || to > len(s) {
		return false
	}
	for _, ok := range s[from:to] {
		if !ok {
			return false
		}
	}
	return true
}

// ---- the sender ----

// arrived notes the pieces that the receiver's list says it has.
func (x *xfer) arrived() {
	missing := map[int]bool{}
	for _, i := range x.todo {
		missing[i] = true
	}
	at := 0
	for i, f := range x.frags {
		if !missing[i] {
			x.has.add(at, at+len(f))
		}
		at += len(f)
	}
}

// skip leaves out the pieces of a new cut that have arrived in an earlier one.
func (x *xfer) skip() {
	nb := x.n.nb[x.target]
	if x.hasAt != x.target || nb == nil || nb.Caps&capResend == 0 {
		return
	}
	var left []int
	at := 0
	for i, f := range x.frags {
		if !x.has.covers(at, at+len(f)) {
			left = append(left, i)
		}
		at += len(f)
	}
	if len(left) > 0 {
		x.todo = left
	}
}

// sound makes the first piece of a new cut go alone. The receiver answers it
// with its list, so that nothing that had arrived is sent again. The piece
// is the last full one: of all, the least likely to have arrived already.
func (x *xfer) sound(again bool) {
	nb := x.n.nb[x.target]
	x.ask = again && len(x.todo) > 2 && nb != nil && nb.Caps&capResend != 0 && x.n.burstTo(x.target)
	if !x.ask {
		return
	}
	full := len(x.frags) - 2
	for k, i := range x.todo {
		if i == full {
			copy(x.todo[1:k+1], x.todo[:k])
			x.todo[0] = full
			return
		}
	}
}

// ---- the receiver ----

// size is the length of every piece but the last, or 0 if not known yet.
func (m *rxMail) size() int {
	for _, p := range m.parts[:len(m.parts)-1] {
		if p != nil {
			return len(p)
		}
	}
	last := m.parts[len(m.parts)-1]
	if k := len(m.parts) - 1; k > 0 && last != nil && m.length > len(last) && (m.length-len(last))%k == 0 {
		return (m.length - len(last)) / k
	}
	return 0
}

// cutAgain says whether a piece belongs to another cut than those held. Both
// cuts may have the same number of pieces: 30,417 bytes are five at step 12
// and five at step 11. Then only the lengths tell. The last piece has a
// length of its own, so where nothing else is held there may be no telling:
// see mixed.
func (m *rxMail) cutAgain(i, total int, b []byte) bool {
	if len(m.parts) != total {
		return true
	}
	last := m.parts[total-1]
	if i == total-1 {
		s := m.size()
		return last != nil && len(last) != len(b) || s > 0 && (len(b) > s || m.length > 0 && i*s+len(b) != m.length)
	}
	for _, p := range m.parts[:total-1] {
		if p != nil {
			return len(p) != len(b)
		}
	}
	return last != nil && (len(last) > len(b) || m.length > 0 && (total-1)*len(b)+len(last) != m.length)
}

// fits says whether the pieces make up the message they are to be.
func fits(id MailID, blob []byte) bool {
	r := reader{b: blob}
	for k := int(r.u8()); k > 0 && !r.bad; k-- {
		r.addr()
	}
	m, err := DecodeMail(r.b)
	return !r.bad && err == nil && m.ID == id
}

// mixed drops what may come from another cut when all the pieces are there
// and are not the message. All but the last have one length and so are of one
// cut: the last goes first, and everything if that did not help.
func (m *rxMail) mixed() {
	m.bad++
	m.buf, m.has, m.length = nil, nil, 0
	if m.bad > 1 {
		clear(m.parts)
	}
	m.parts[len(m.parts)-1] = nil
}

// recut keeps what the held pieces bring and makes room for the new ones.
func (m *rxMail) recut(total int) {
	if s := m.size(); s > 0 {
		for i, p := range m.parts {
			if p == nil {
				continue
			}
			for len(m.buf) < i*s+len(p) {
				m.buf = append(m.buf, 0)
			}
			copy(m.buf[i*s:], p)
			m.has.add(i*s, i*s+len(p))
			if i == len(m.parts)-1 {
				m.length = i*s + len(p)
			}
		}
	}
	m.parts, m.fresh = make([][]byte, total), true
}

// refill fills in the pieces of the new cut that had arrived in the old one.
func (m *rxMail) refill() {
	s := m.size()
	if len(m.has) == 0 || s == 0 {
		return
	}
	for i := range m.parts {
		from, to := i*s, (i+1)*s
		if i == len(m.parts)-1 {
			to = m.length // 0 if the end has never been heard, and then not covered
		}
		if m.parts[i] == nil && to-from <= s && m.has.covers(from, to) {
			m.parts[i] = append([]byte(nil), m.buf[from:to]...)
		}
	}
}
