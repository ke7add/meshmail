package core

import (
	"bytes"
	"compress/flate"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math/bits"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// One message for several stations. It goes over the air once and all of them
// hear it. The transmission ends by naming the stations, and each answers in
// a slot of its own, so that no two answers meet: with a signed receipt, or
// with a list of the pieces it missed. What anyone missed goes once more, to
// all who still need something, and only they are named again.
//
// For its author and for each addressee it is an ordinary message with a
// number and a signature of its own (see memberID): the shared copy holds the
// text once and the signatures of all. So whoever does not get it this way,
// because it is too far away, switched off or of an older version, gets the
// very same message the ordinary way, and nobody gets it twice.
//
// A cloud that hears the copy can be named for those who do not. It answers
// that it keeps the message for them, sends one copy to all of them in the
// same way, and then tells the author in one message who has signed for it.
//
// The bytes are in docs/PROTOCOL.md, "One message for several stations".

// MaxGroup is the most stations one message can be for.
const MaxGroup = 10

const (
	ackMore   = 128 // in an acknowledgement's seventh byte: a second byte of flags follows the list of chat lines
	ackGroups = 1   // in that byte: reads messages for several stations

	groupPiece  = 1
	groupAnswer = 2

	groupMark = 'G' // then how the text is squeezed: squeezeKind or mixedKind

	groupHead  = 1 + 8 + 1 + 1 + 1 // kind, number, piece, pieces, how many are named
	groupName  = 7 + 2             // a station, and which of the addressees it answers for
	groupRoom  = 0x80              // beside how many are named: after them others get a moment to start
	groupLines = 7                 // the most lines of chat that are named at once
	groupMany  = 0x80              // beside how many those are: there are more
	groupTell  = 1 + 8 + 1 + 1     // where an answer says how long a line of chat its station has waiting, and then which have come
	groupKey   = 1 << 15           // in the latter: its receipt must hold its key
	groupTrail = 8                 // clouds that may pass a shared copy on, one after another: each saves as many copies as it is for
	groupCall  = 6                 // the most stations named at once

	groupSilent = 3                       // a station that leaves so many calls unanswered gets the message the ordinary way
	groupDeaf   = 5                       // or so many, if nobody else answers either
	groupAgain  = 3                       // and then all go together again, this many times in all
	groupStuck  = 4                       // and so does one that answers this often without having got anything more
	groupLate   = 500 * time.Millisecond  // an answer that cannot start within this of its slot is not sent
	groupSpare  = 900 * time.Millisecond  // a slot is this much longer than the answer itself
	groupAfter  = 400 * time.Millisecond  // and after the last one the sender listens this much longer
	groupQuiet  = 15 * time.Minute        // a station not heard for so long has missed a call, and is most likely not there
	groupThere  = 3 * time.Minute         // and one heard within this most likely is
	groupSeek   = 30 * time.Second        // stations nobody here knows are looked for when the others have theirs, or after this
	groupGather = 2 * time.Second         // when one of those is found, others have this long to be found too
	groupNext   = 2500 * time.Millisecond // after the answers its sender goes on within this
	groupGone   = 6 * time.Second         // if nothing more of it is heard for so long, it is over
	groupKeeps  = 10 * time.Minute        // pieces that lead to nothing are dropped after this
	groupNo     = 24 * time.Hour          // a station too old for this is asked again after a day
)

// GroupRef says which message for several stations a message belongs to.
type GroupRef struct {
	ID    MailID `json:"id"`
	I     int    `json:"i"`               // its place among the addressees
	Proof []byte `json:"proof,omitempty"` // at a cloud: the receipt, until its author has been told
}

type groups struct {
	plans []*groupPlan
	busy  map[MailID]bool // messages that are in one of them
	solo  map[MailID]bool // messages that go the ordinary way from now on
	in    map[rxKey]*rxMail
	took  map[MailID]*groupTook
	wait  map[MailID]bool // messages for stations that are most likely not there, until the others have theirs
	take  *byte           // set while a message out of a shared copy is being taken in: what became of it
}

// groupTook is what this station has answered for so far.
type groupTook struct {
	own, held, no uint16
	at            time.Time
}

func (n *Node) groupInit() {
	n.gr = groups{busy: map[MailID]bool{}, solo: map[MailID]bool{}, wait: map[MailID]bool{}, in: map[rxKey]*rxMail{}, took: map[MailID]*groupTook{}}
}

// memberID is the number of the message for one of the addressees.
func memberID(g MailID, i int) (id MailID) {
	h := sha256.Sum256(append(append([]byte("group "), g[:]...), byte(i)))
	copy(id[:], h[:])
	return id
}

// ---- writing one ----

// GroupLine is the first line of a message for several stations. It is part of
// the text, so that stations of every version show who else has it.
func GroupLine(to []Addr) string {
	s := make([]string, len(to))
	for i, a := range to {
		s[i] = a.String()
	}
	return "To: " + strings.Join(s, ", ") + "\n\n"
}

// ComposeGroup signs and saves one message for several stations and starts
// sending it. There is an item for each of them.
func (n *Node) ComposeGroup(to []Addr, subject, body string) ([]*Item, error) {
	to = uniq(to)
	if len(to) == 1 {
		it, err := n.Compose(to[0], subject, body)
		return []*Item{it}, err
	}
	subject = strings.TrimSpace(subject)
	switch {
	case len(to) == 0:
		return nil, errors.New("Enter a callsign to send to.")
	case len(to) > MaxGroup:
		return nil, fmt.Errorf("A message can go to %d stations at most.", MaxGroup)
	case slices.ContainsFunc(to, func(a Addr) bool { return !a.Valid() }):
		return nil, errors.New("One of the callsigns is not valid.")
	case slices.Contains(to, n.Cfg.Call):
		return nil, errors.New("One of those is your own callsign.")
	case !utf8.ValidString(subject) || !utf8.ValidString(body):
		return nil, errors.New("The message has characters that cannot be sent.")
	case len(subject) > 4*MaxSubject || utf8.RuneCountInString(subject) > MaxSubject:
		return nil, errors.New("The subject is too long.")
	case strings.TrimSpace(body) == "" && subject == "":
		return nil, errors.New("Write a message first.")
	}
	if body = GroupLine(to) + body; len(body) > MaxBody {
		return nil, errors.New("The message is too long for the radio channel.")
	}
	ms := make([]*Mail, len(to))
	for i, a := range to {
		ms[i] = &Mail{Kind: KindMail, To: a, Subject: subject, Body: body}
	}
	return n.postGroup(ms, false)
}

// ComposeOutsideGroup sends one message to several people on APRS through an
// iGate. One copy goes to the iGate, which writes to each of them.
func (n *Node) ComposeOutsideGroup(via Addr, calls []string, text string) ([]*Item, error) {
	var ms []*Mail
	seen := map[string]bool{}
	for _, c := range calls {
		call, t, err := CheckOutside(c, text)
		if err != nil {
			return nil, err
		}
		if call == n.Cfg.Call.String() {
			return nil, errors.New("One of those is your own callsign. On APRS, use another number after the dash.")
		}
		if !seen[call] {
			seen[call] = true
			ms = append(ms, outsideTo(via, call, t))
		}
	}
	if len(ms) > MaxGroup {
		return nil, fmt.Errorf("A message can go to %d callsigns at most.", MaxGroup)
	}
	if len(ms) < 2 || via == n.Cfg.Call {
		// Nothing of this goes over the air more than once.
		var out []*Item
		for _, m := range ms {
			o, _ := ParseOutside(m.Body)
			it, err := n.ComposeOutside(via, o.Call, o.Text)
			if err != nil {
				return out, err
			}
			out = append(out, it)
		}
		if len(out) == 0 {
			return nil, errors.New("Enter the callsign on APRS, such as KE7XYZ-7.")
		}
		return out, nil
	}
	if !via.Valid() {
		return nil, errors.New("Enter the callsign of the iGate to send it through.")
	}
	if len(n.Cfg.Call.String()) > 9 {
		return nil, errors.New("Your callsign is too long for APRS, which takes 9 characters.")
	}
	return n.postGroup(ms, true)
}

func outsideTo(via Addr, call, text string) *Mail {
	return &Mail{Kind: KindMail, To: via, Subject: "APRS to " + call, Body: "@aprs " + call + "\n" + text}
}

func uniq(in []Addr) (out []Addr) {
	for _, a := range in {
		if !slices.Contains(out, a) {
			out = append(out, a)
		}
	}
	return out
}

func (n *Node) postGroup(ms []*Mail, aprs bool) ([]*Item, error) {
	var g MailID
	if _, err := rand.Read(g[:]); err != nil {
		return nil, err
	}
	now := n.L.Stamp()
	var out []*Item
	for i, m := range ms {
		m.ID, m.From, m.Time = memberID(g, i), n.Cfg.Call, now.Unix()
		m.Sign(n.Store.Key())
		it := &Item{Mail: m, Box: Sent, Status: Waiting, Since: now, Read: true, Group: &GroupRef{ID: g, I: i}}
		if aprs {
			it.Outside = &OutState{State: OutWaiting}
		}
		n.step(it, "Signed and saved on this computer")
		if err := n.Store.Save(it); err != nil {
			for _, o := range out {
				n.Store.Remove(o.Mail.ID)
			}
			return nil, errors.New("The message could not be saved, so it was not sent: " + err.Error())
		}
		out = append(out, it)
	}
	for _, it := range out {
		n.startIn(it, 0)
	}
	return out, nil
}

// ---- the shared copy ----

// groupForm makes the shared copy of messages that belong together. For APRS
// the text each of them has is the same but for the callsign in front.
func groupForm(items []*Item) []byte {
	m := items[0].Mail
	subject, text, aprs := m.Subject, m.Body, byte(0)
	if o, ok := ParseOutside(m.Body); ok && o.What == "to" {
		subject, text, aprs = "", o.Text, 1
	}
	t := append([]byte(nil), m.From[:]...)
	t = binary.BigEndian.AppendUint32(t, uint32(m.Time))
	t = append(t, aprs)
	for _, it := range items {
		t = append(append(t, byte(it.Group.I)), it.Mail.To[:]...)
		if aprs != 0 {
			o, _ := ParseOutside(it.Mail.Body)
			t = append(append(t, byte(len(o.Call))), o.Call...)
		}
	}
	t = append(append(t, byte(len(subject))), subject...)
	t = append(t, text...)
	method, z := groupSqueeze(t)
	b := append([]byte{groupMark, method, byte(len(items))}, m.Key...)
	for _, it := range items {
		b = append(b, it.Mail.Sig...)
	}
	b = binary.BigEndian.AppendUint32(b, uint32(len(t)))
	return append(b, z...)
}

// groupSqueeze squeezes the text by whichever method makes it smaller.
func groupSqueeze(t []byte) (method byte, out []byte) {
	var z bytes.Buffer
	w, _ := flate.NewWriterDict(&z, flate.BestCompression, words)
	w.Write(t)
	w.Close()
	if m := mixedText(t); len(m) < z.Len() && len(t) <= mixMost*(len(m)+1) {
		return mixedKind, m
	}
	return squeezeKind, z.Bytes()
}

func groupUnsqueeze(method byte, b []byte, size int) ([]byte, error) {
	if method == mixedKind {
		return unmixedText(b, size)
	}
	in := bytes.NewReader(b)
	t, err := io.ReadAll(io.LimitReader(flate.NewReaderDict(in, words), int64(size)+1))
	if method != squeezeKind || err != nil || len(t) != size || in.Len() > 0 {
		return nil, errMail
	}
	return t, nil
}

// openGroup gives the messages a shared copy is made of, by their places, and
// the mailboxes that have kept them. Their signatures are yet to be checked.
func openGroup(g MailID, blob []byte) (trail []Addr, ms map[int]*Mail, err error) {
	r := reader{b: blob}
	for k := int(r.u8()); k > 0 && !r.bad; k-- {
		trail = append(trail, r.addr())
	}
	head := r.take(2)
	k := int(r.u8())
	key := r.take(32)
	if r.bad || head[0] != groupMark || k < 1 || k > MaxGroup {
		return nil, nil, errMail
	}
	sigs := make([][]byte, k)
	for i := range sigs {
		sigs[i] = r.take(64)
	}
	size := r.u32()
	if r.bad || size > squeezeMost+MaxGroup*20 {
		return nil, nil, errMail
	}
	t, err := groupUnsqueeze(head[1], r.b, int(size))
	if err != nil {
		return nil, nil, err
	}
	r = reader{b: t}
	from, at, aprs := r.addr(), int64(r.u32()), r.u8()
	ms = map[int]*Mail{}
	places, calls := make([]int, k), make([]string, k)
	to := make([]Addr, k)
	for i := range places {
		places[i], to[i] = int(r.u8()), r.addr()
		if aprs != 0 {
			calls[i] = string(r.take(int(r.u8())))
		}
	}
	subject := string(r.take(int(r.u8())))
	if r.bad || len(r.b) > 65535 {
		return nil, nil, errMail
	}
	text := string(r.b)
	for i, p := range places {
		if p >= MaxGroup || ms[p] != nil {
			return nil, nil, errMail
		}
		m := &Mail{Kind: KindMail, To: to[i], Subject: subject, Body: text}
		if aprs != 0 {
			m = outsideTo(to[i], calls[i], text)
		}
		m.ID, m.From, m.Time, m.Key, m.Sig = memberID(g, p), from, at, append([]byte(nil), key...), append([]byte(nil), sigs[i]...)
		ms[p] = m
	}
	return trail, ms, nil
}

// ---- who reads it ----

// noteGroups learns from an acknowledgement whether its sender reads messages
// for several stations. It is kept over a restart.
func (n *Node) noteGroups(f *Frame) {
	reads := false
	if b := f.Payload; len(b) >= 8 && b[6]&ackMore != 0 {
		at := 7
		if b[6]&ackTells != 0 {
			at += 1 + 11*int(b[7])
		}
		reads = len(b) > at && b[at]&ackGroups != 0
	}
	n.noteReads(f.Prev, reads)
}

func (n *Node) noteReads(a Addr, reads bool) {
	s, c, now := &n.Store.State, a.String(), n.L.Stamp()
	v := s.Groups[c]
	if reads && v > 0 || !reads && v < 0 && now.Sub(time.Unix(-v, 0)) < groupNo/2 {
		return
	}
	if s.Groups == nil {
		s.Groups = map[string]int64{}
	}
	if s.Groups[c] = now.Unix(); !reads {
		s.Groups[c] = -now.Unix()
	}
	n.Store.SaveState()
}

// readsGroups says whether a station reads such messages, if that is known.
func (n *Node) readsGroups(a Addr) (reads, known bool) {
	v := n.Store.State.Groups[a.String()]
	return v > 0, v > 0 || v < 0 && n.L.Stamp().Sub(time.Unix(-v, 0)) < groupNo
}

// ---- sending: who gets it how ----

// groupPlan is one try at getting messages that belong together to their
// stations: one shared copy on each radio, and then the ordinary way for
// those left over.
type groupPlan struct {
	n     *Node
	id    MailID
	items []*Item
	asked map[Addr]int // link tests so far
	gone  map[Addr]bool
	doubt map[Addr]bool // it did not answer a link test
	outs  []*groupOut
	over  bool
	moved time.Time // when it began, or last sent something
}

// groupStart takes a message that is about to go together with those it belongs
// to, and says whether it did.
func (n *Node) groupStart(it *Item) bool {
	if it.Group == nil || n.gr.solo[it.Mail.ID] {
		return false
	}
	if n.gr.busy[it.Mail.ID] {
		return true
	}
	var items []*Item
	for _, o := range n.Store.Items {
		if o.Group != nil && o.Group.ID == it.Group.ID && o.Box == it.Box && o.pending() && !n.gr.solo[o.Mail.ID] && !n.gr.busy[o.Mail.ID] && n.xfers[o.Mail.ID] == nil {
			items = append(items, o)
		}
	}
	if len(items) < 2 {
		return false
	}
	slices.SortFunc(items, func(a, b *Item) int { return a.Group.I - b.Group.I })
	for _, o := range items {
		n.gr.busy[o.Mail.ID] = true
		o.retry.Stop()
	}
	// Nobody waits for a station that may not be there. Those heard lately get
	// theirs first, then those not heard for long, and only then are those
	// looked for whom nobody here knows.
	var here, quiet, strange []*Item
	for _, o := range items {
		a, p, ok := n.nextHop(o.Mail.To, None)
		switch {
		case !ok:
			strange = append(strange, o)
		case n.L.Now().Sub(n.link(p, a).Heard) > groupQuiet:
			quiet = append(quiet, o)
		default:
			here = append(here, o)
		}
	}
	if len(here) == 0 {
		here, quiet = quiet, nil
	}
	n.groupGo(here)
	n.groupAside(here, quiet, 0, n.groupGo)
	n.groupAside(here, strange, groupSeek, n.groupSearch)
	return true
}

// groupGo sends messages that belong together to stations there is a way to:
// in one copy, or a single one the ordinary way.
func (n *Node) groupGo(items []*Item) {
	if len(items) == 1 {
		n.groupAlone(items[0])
	}
	if len(items) < 2 {
		return
	}
	pl := &groupPlan{n: n, id: items[0].Group.ID, items: items, asked: map[Addr]int{}, gone: map[Addr]bool{}, doubt: map[Addr]bool{}, moved: n.L.Now()}
	for _, o := range items {
		n.gr.busy[o.Mail.ID] = true
		o.Status, o.lastTry = Sending, n.L.Now()
	}
	n.gr.plans = append(n.gr.plans, pl)
	pl.meet()
}

// groupAlone lets a message go the ordinary way from now on.
func (n *Node) groupAlone(it *Item) {
	delete(n.gr.busy, it.Mail.ID)
	n.gr.solo[it.Mail.ID] = true
	n.startIn(it, 0)
}

// groupOpen says whether a message is still on its way out.
func (n *Node) groupOpen(it *Item) bool {
	id := it.Mail.ID
	return n.Store.Items[id] == it && it.pending() && (n.gr.busy[id] || n.xfers[id] != nil || n.gr.solo[id] && it.Tries == 0)
}

// groupAside keeps messages back until those in first are done with, or for
// most at the longest if that is given, and then does with them what is next.
func (n *Node) groupAside(first, rest []*Item, most time.Duration, next func([]*Item)) {
	if len(rest) == 0 {
		return
	}
	since := n.L.Now()
	open := func(it *Item) bool { return n.groupOpen(it) }
	for _, it := range rest {
		n.gr.busy[it.Mail.ID], n.gr.wait[it.Mail.ID] = true, true
		it.Status = Sending
		it.retry.Stop()
		if slices.ContainsFunc(first, open) {
			n.step(it, "The others get theirs first, as "+it.Mail.To.String()+" has not been heard lately")
		}
	}
	var look func()
	look = func() {
		// A search also lets a line of chat that waits go first.
		lines := most > 0 && slices.ContainsFunc(n.ports, (*port).linesFirst)
		if (lines || slices.ContainsFunc(first, open)) && (most == 0 || n.L.Now().Sub(since) < most) {
			n.after(500*time.Millisecond, look)
			return
		}
		var left []*Item
		for _, it := range rest {
			delete(n.gr.wait, it.Mail.ID)
			if n.Store.Items[it.Mail.ID] == it && it.pending() {
				left = append(left, it)
			} else {
				delete(n.gr.busy, it.Mail.ID)
			}
		}
		next(left)
	}
	look()
}

// groupSearch looks for the stations of messages nobody here knows a way for.
// Those found at about the same time get one copy.
func (n *Node) groupSearch(items []*Item) {
	var found []*Item
	for _, it := range items {
		it.lastTry = n.L.Now()
		n.step(it, "Looking for "+it.Mail.To.String())
		n.search(it.Mail.To, func(ok bool) {
			if !n.gr.busy[it.Mail.ID] {
				return
			}
			if _, _, way := n.nextHop(it.Mail.To, None); !ok || !way {
				n.groupAlone(it) // and that says what comes of it
				return
			}
			if found = append(found, it); len(found) > 1 {
				return
			}
			n.after(groupGather, func() {
				now := slices.DeleteFunc(found, func(it *Item) bool {
					gone := n.Store.Items[it.Mail.ID] != it || !it.pending()
					if gone {
						delete(n.gr.busy, it.Mail.ID)
					}
					return gone
				})
				found = nil
				n.groupGo(now)
			})
		})
	}
}

// by sorts the messages by the radio and the station each would go to next:
// its addressee, or a cloud that can keep it for them.
func (pl *groupPlan) by() (to map[*port]map[Addr][]*Item, many int) {
	n := pl.n
	to = map[*port]map[Addr][]*Item{}
	for _, it := range pl.items {
		a, p, ok := n.nextHop(it.Mail.To, None)
		if !ok || pl.gone[a] || !it.pending() {
			continue
		}
		if a != it.Mail.To {
			nb := n.nb[a]
			if nb == nil || nb.Role == Client || nb.Caps&capMailbox == 0 || slices.Contains(it.Trail, a) || a == it.Mail.From || len(it.Trail) >= groupTrail {
				continue
			}
		}
		if reads, known := n.readsGroups(a); known && !reads {
			continue
		}
		if to[p] == nil {
			to[p] = map[Addr][]*Item{}
		}
		to[p][a] = append(to[p][a], it)
	}
	for p, m := range to {
		k := 0
		for _, its := range m {
			k += len(its)
		}
		if k < 2 {
			delete(to, p)
			continue
		}
		many += k
	}
	return to, many
}

// meet asks, before a long message, the stations that have not said yet whether
// they read one for several, and how well they hear this station. Both are in
// the acknowledgement of a short test frame. Then it begins. A short message
// goes at once: it takes less time than the questions.
func (pl *groupPlan) meet() {
	if pl.over {
		return
	}
	n := pl.n
	to, _ := pl.by()
	short := len(groupForm(pl.items))+1+7*len(pl.items[0].Trail) <= n.long()-HeaderSize-groupHead
	for _, p := range n.ports {
		if short {
			break
		}
		ask := sortedAddrs(to[p])
		heard := func(a Addr) (t time.Time) {
			if lk := n.link(p, a); lk != nil {
				t = lk.Heard
			}
			return t
		}
		// First those heard last, and a second time only when all have been asked.
		slices.SortStableFunc(ask, func(a, b Addr) int {
			if d := pl.asked[a] - pl.asked[b]; d != 0 {
				return d
			}
			return heard(b).Compare(heard(a))
		})
		unsure := func(a Addr) (known, yes bool) {
			_, known = n.readsGroups(a)
			lk := n.link(p, a)
			_, rated := p.m.(Rated)
			long := rated && n.Cfg.Wide && len(pl.items[0].Mail.Body) > 2*n.long() &&
				lk != nil && (lk.TheirAt.IsZero() || n.L.Now().Sub(lk.TheirAt) > reportAge)
			return known, !known || long
		}
		ready := slices.ContainsFunc(ask, func(a Addr) bool { _, yes := unsure(a); return !yes })
		for _, a := range ask {
			known, yes := unsure(a)
			if yes && pl.asked[a] == 1 && ready && n.L.Now().Sub(heard(a)) > groupThere {
				// Most likely it is not there, and the others do not wait for
				// it. It is named all the same: one test may just get lost.
				pl.doubt[a] = true
				continue
			}
			if !yes || pl.asked[a] >= 2 {
				if !known {
					pl.gone[a] = true // it does not answer
				}
				continue
			}
			pl.asked[a]++
			n.probe(p.i, a, HeaderSize+60, true, func(ok, said bool, _ float64) {
				if ok && !said {
					pl.asked[a] = 2
				}
				pl.meet()
			})
			return
		}
	}
	to, many := pl.by()
	if many > 0 {
		for _, p := range n.ports {
			if to[p] != nil {
				pl.outs = append(pl.outs, pl.out(p, to[p]))
			}
		}
	}
	outs := pl.outs
	if len(outs) == 0 {
		pl.end()
		return
	}
	for _, s := range outs {
		s.begin()
	}
}

// onlySilent says whether those who are there have theirs, and what is left is
// asking stations that have not said a word. Nobody's line waits for that.
func (pl *groupPlan) onlySilent() bool {
	for _, s := range pl.outs {
		if !s.over && (!s.met || slices.ContainsFunc(s.to, func(t *groupTo) bool { return !t.done && t.heard })) {
			return false
		}
	}
	return len(pl.outs) > 0
}

func sortedAddrs[V any](m map[Addr]V) []Addr {
	var out []Addr
	for a := range m {
		out = append(out, a)
	}
	slices.SortFunc(out, func(a, b Addr) int { return bytes.Compare(a[:], b[:]) })
	return out
}

// ended is called when the copy on one radio is done with.
func (pl *groupPlan) ended() {
	for _, s := range pl.outs {
		if !s.over {
			return
		}
	}
	pl.end()
}

// end leaves what is left over to the ordinary way.
func (pl *groupPlan) end() {
	if pl.over {
		return
	}
	pl.over = true
	n := pl.n
	n.gr.plans = slices.DeleteFunc(n.gr.plans, func(o *groupPlan) bool { return o == pl })
	d := n.jitter(300, 1500)
	met := len(pl.outs) == 0 || slices.ContainsFunc(pl.outs, func(s *groupOut) bool { return s.met })
	many := func(it *Item) bool {
		for _, s := range pl.outs {
			for _, t := range s.to {
				if slices.Contains(t.items, it) && !t.took && len(t.items) > 1 {
					return bits.OnesCount16(t.mask()) > 1
				}
			}
		}
		return false
	}
	// Those who did not answer come after those who did.
	silent := func(it *Item) bool {
		for _, s := range pl.outs {
			for _, t := range s.to {
				if slices.Contains(t.items, it) {
					return !t.heard
				}
			}
		}
		a, _, _ := n.nextHop(it.Mail.To, None)
		return a == None || pl.gone[a]
	}
	if len(pl.outs) == 0 {
		d = 0
	}
	var first, rest []*Item
	for _, it := range pl.items {
		delete(n.gr.busy, it.Mail.ID)
		if it.pending() && n.Store.Items[it.Mail.ID] == it {
			it.Status = Waiting
			if it.Tries++; !met && it.Tries < groupAgain || many(it) && it.Tries < 2*groupAgain {
				// Not one of them was heard, so the fault is not with any of them.
				// Or it is for a cloud that passes on several, and one copy for
				// that is worth a few more tries.
				n.step(it, "No answer came back. It will be tried again by itself")
				n.startIn(it, time.Duration(it.Tries)*time.Minute+d)
				continue
			}
			n.gr.solo[it.Mail.ID] = true
			it.Tries = 0
			if silent(it) {
				rest = append(rest, it)
				continue
			}
			first = append(first, it)
			n.startIn(it, d)
			d += 2 * time.Second
		}
	}
	n.groupAside(first, rest, 0, func(items []*Item) {
		for i, it := range items {
			delete(n.gr.busy, it.Mail.ID)
			n.startIn(it, d+time.Duration(i)*2*time.Second)
		}
	})
	n.groupReport(pl.id)
}

// ---- sending: the copy on one radio ----

type groupOut struct {
	fell  int   // times it had to go slower
	clean bool  // all that were asked have answered, and have all that went
	run   []int // the pieces that went since they last answered
	room  bool  // others get a moment after the answers
	talk  bool  // somebody who has answered has a line of chat
	pl    *groupPlan
	n     *Node
	p     *port
	to    []*groupTo
	b     []byte   // the shared copy
	frags [][]byte // and as it is cut now
	step  int      // the speed step it is cut for
	top   int      // no step above this
	plain bool     // and no quick mode for small frames either
	queue []int    // pieces still to go before the stations are named
	names []*groupTo
	asked []*groupTo // those named last
	until time.Time  // their slots last until then
	tm    *Timer
	air   time.Duration // of the run now going
	early bool          // the first run has ended with a call, to see whether it arrives
	sent  int           // pieces since the last answers were looked at
	runs  bool          // the next frame follows another of this copy
	deaf  int           // calls in a row that nobody answered
	met   bool          // somebody has answered
	over  bool
}

// groupTo is a station that is named, for itself or for others.
type groupTo struct {
	a       Addr
	items   []*Item
	need    []bool // pieces it still lacks, as far as is known
	has     spans  // what has arrived, over several cuts
	left    int    // how many it lacked by its last list
	silent  int
	stuck   int
	replied bool // since it was last named
	heard   bool // it has answered at least once
	doubt   bool // it did not answer a link test, so the speed is that of the others
	took    bool // it has said what it takes, and the rest goes another way
	done    bool
}

func (t *groupTo) mask() (m uint16) {
	for _, it := range t.items {
		if it.pending() {
			m |= 1 << it.Group.I
		}
	}
	return m
}

func (pl *groupPlan) out(p *port, to map[Addr][]*Item) *groupOut {
	s := &groupOut{pl: pl, n: pl.n, p: p, top: 1 << 10}
	var items []*Item
	for _, a := range sortedAddrs(to) {
		s.to = append(s.to, &groupTo{a: a, items: to[a], left: 1 << 30, doubt: pl.doubt[a]})
		items = append(items, to[a]...)
		for _, it := range to[a] {
			if a == it.Mail.To {
				pl.n.step(it, fmt.Sprintf("Sending one copy to %d stations", len(to)))
			} else {
				pl.n.step(it, "Sending one copy, which "+a.String()+" passes on")
			}
		}
	}
	slices.SortFunc(items, func(a, b *Item) int { return a.Group.I - b.Group.I })
	s.b = []byte{byte(len(items[0].Trail))}
	for _, a := range items[0].Trail {
		s.b = append(s.b, a[:]...)
	}
	s.b = append(s.b, groupForm(items)...)
	return s
}

func (s *groupOut) active() (out []*groupTo) {
	for _, t := range s.to {
		if t.mask() == 0 {
			t.done = true
		}
		if !t.done {
			out = append(out, t)
		}
	}
	return out
}

// speed gives the highest step that all who still need something can read,
// and how well the one who hears this station worst does.
func (s *groupOut) speed() (step int, low float64, said bool) {
	r, ok := s.p.m.(Rated)
	if !ok || !s.n.Cfg.Wide {
		return 0, 0, false
	}
	step, low, said = min(s.top, r.Steps()), 99, true
	all := s.active()
	sure := slices.ContainsFunc(all, func(t *groupTo) bool { return !t.doubt || t.heard })
	for _, t := range all {
		if sure && t.doubt && !t.heard {
			continue
		}
		step = min(step, s.n.rung(s.p, t.a))
		lk := s.n.link(s.p, t.a)
		if lk == nil || lk.TheirAt.IsZero() || s.n.L.Now().Sub(lk.TheirAt) > reportAge || s.n.L.Now().Before(lk.NoQuick) {
			said = false
			continue
		}
		low = min(low, lk.theirAvg, lk.Their)
	}
	return step, low, said
}

func (s *groupOut) begin() {
	s.cut()
	s.send()
}

// cut cuts the copy for the speed that suits them all.
func (s *groupOut) cut() {
	s.step, _, _ = s.speed()
	size := s.n.long()
	if r, ok := s.p.m.(Rated); ok && s.step > 0 && len(s.b) > size-HeaderSize-groupHead {
		size = max(size, r.Frame(s.step))
	}
	size -= HeaderSize + groupHead
	s.frags = nil
	for b := s.b; len(b) > 0; {
		k := min(size, len(b))
		s.frags = append(s.frags, b[:k])
		b = b[k:]
	}
	for _, t := range s.to {
		t.need, t.left = make([]bool, len(s.frags)), 1<<30
		at := 0
		for i, f := range s.frags {
			t.need[i] = !t.has.covers(at, at+len(f))
			at += len(f)
		}
	}
}

// strange gives a station that has not answered and may be too old to. It is
// asked with a link test, once the others have what they need.
func (s *groupOut) strange() *groupTo {
	var t *groupTo
	for _, x := range s.active() {
		if _, known := s.n.readsGroups(x.a); known || x.silent == 0 {
			return nil
		}
		t = x
	}
	return t
}

// send sends what anyone still needs, and then names all who need something.
func (s *groupOut) send() {
	if t := s.strange(); t != nil {
		s.pl.asked[t.a]++
		s.n.probe(s.p.i, t.a, HeaderSize+60, true, func(ok, _ bool, _ float64) {
			if reads, known := s.n.readsGroups(t.a); known && !reads || !known && (s.pl.asked[t.a] > 2 || s.met && s.pl.asked[t.a] > 1) {
				t.done = true
			}
			if !s.over {
				s.send()
			}
		})
		return
	}
	s.names = s.active()
	if len(s.names) == 0 {
		s.end()
		return
	}
	if len(s.frags) > maxPieces {
		s.end()
		return
	}
	s.queue, s.air = nil, 0
	for i := range s.frags {
		if slices.ContainsFunc(s.names, func(t *groupTo) bool { return t.need[i] }) {
			s.queue = append(s.queue, i)
		}
	}
	s.next()
}

// next sends the next frame: a piece, the names, or both in one.
func (s *groupOut) next() {
	if s.over {
		return
	}
	n, p := s.n, s.p
	b := append([]byte{groupPiece}, s.pl.id[:]...)
	var named []*groupTo
	var data []byte
	i := len(s.frags) - 1
	more := false
	if len(s.queue) > 0 {
		i = s.queue[0]
		s.queue = s.queue[1:]
		data = s.frags[i]
		s.sent++
		s.run = append(s.run, i)
		for _, t := range s.to {
			t.need[i] = false
		}
		most := maxRun
		if n.chatting() {
			most /= 2
		}
		s.air += s.onAir(HeaderSize + groupHead + len(data))
		if more = true; s.air > most && len(s.queue) > 0 {
			more = false // others get a moment to send
			if !s.early || n.chatting() {
				s.early, s.queue = true, nil // and here the far ends say how it arrives, and who has a line
				more = true
			}
		}
	}
	if len(s.queue) == 0 {
		named = s.active()
		named = slices.DeleteFunc(named, func(t *groupTo) bool { return !slices.Contains(s.names, t) })
		named = named[:min(len(named), groupCall)]
		if len(named) == 0 {
			s.send()
			return
		}
		room := max(n.long(), HeaderSize+groupHead+len(s.frags[0]))
		if len(data) > 0 && HeaderSize+groupHead+3+groupName*len(named)+1+len(data) > room {
			named = nil // they are named in a frame of their own, which follows
		} else {
			more = false
		}
	}
	s.room = len(named) > 0 && n.othersNear(None) && n.chatBesides(named)
	b = append(b, byte(i), byte(len(s.frags)), byte(len(named)))
	if s.room {
		b[len(b)-1] |= groupRoom
	}
	wait := time.Duration(0)
	if len(named) > 0 {
		b, wait = s.call(b, named)
		size := HeaderSize + len(b) + len(data)
		b = append(b, n.groupGot(p, nil, func(more int) bool {
			return len(data) == 0 || size+more <= max(n.long(), HeaderSize+groupHead+len(s.frags[0]))
		})...)
	}
	b = append(b, data...)
	f := &Frame{Type: TGroup, Hops: 1, Next: Everyone, Src: n.Cfg.Call, Dst: Everyone, ID: n.newID(), Payload: b, NoAck: more}
	prio := prioShort
	if len(b)+HeaderSize > ShortFrame {
		prio = prioBulk
	}
	quick := s.runs
	s.runs = more
	p.enqueue(&txItem{f: f, prio: prio, quick: quick, groupStep: s.mode(len(b) + HeaderSize), make: func() *Frame {
		if s.over {
			return nil // it has become needless while it waited
		}
		return f
	}, done: func(ok bool) {
		if ok {
			s.pl.moved = n.L.Now()
		}
		switch {
		case s.over:
		case !ok:
			s.end() // this radio has been switched off
		case len(named) > 0:
			s.asked = named
			s.names = slices.DeleteFunc(s.names, func(t *groupTo) bool { return slices.Contains(named, t) })
			s.until = n.L.Now().Add(wait)
			s.talk, p.talkAt = false, s.until.Add(-groupAfter-p.slack()/4)
			p.setNav(s.until)
			s.tm = n.after(wait, func() { s.answers(0) })
		case more || len(s.queue) == 0:
			s.next()
		default:
			s.air = 0
			d := n.jitter(2800, 3000)
			if !n.othersNear(None) {
				d = 300 * time.Millisecond
			} else if t := n.L.Now().Add(d); t.After(n.roomTill) {
				n.roomTill = t
			}
			s.tm = n.after(d, s.next)
		}
	}})
}

// mode is the speed step a frame of that size goes at: see SendStep.
func (s *groupOut) mode(size int) int {
	step, low, said := s.speed()
	r, ok := s.p.m.(Rated)
	if !ok {
		return 0
	}
	if size > r.Room(step) {
		step = s.step // it was cut for that
	}
	if step < r.FastStep() && said && !s.plain && !s.p.longRange() {
		if k := r.ChatStep(size, low); k < 0 {
			return k
		}
	}
	return step
}

func (s *groupOut) onAir(size int) time.Duration {
	if t, ok := s.p.m.(StepTimed); ok && s.step > 0 {
		return t.StepAirtime(size, s.step)
	}
	return s.p.air(size, false)
}

// call names stations at the end of a frame and gives each its slot: the time
// until the first slot, the length of a slot, and that of one for a station
// whose key is not on file here, all in tenths of a second; then the stations.
func (s *groupOut) call(b []byte, named []*groupTo) ([]byte, time.Duration) {
	p := s.p
	lead := 50 * time.Millisecond
	if k, ok := p.m.(Keyed); ok {
		lead = k.Hang() + letGo
	}
	tenths := func(d time.Duration) byte { return byte(min(255, (d+99*time.Millisecond)/(100*time.Millisecond))) }
	l, short, long := tenths(lead), tenths(p.air(HeaderSize+82, false)+groupSpare), tenths(p.air(HeaderSize+114, false)+groupSpare)
	b = append(b, l, short, long)
	wait := time.Duration(l)
	for _, t := range named {
		m := t.mask()
		t.replied = false
		if s.n.Store.State.Contacts[t.a.String()] == nil {
			m |= groupKey
			wait += time.Duration(long)
		} else {
			wait += time.Duration(short)
		}
		b = append(b, t.a[:]...)
		b = binary.BigEndian.AppendUint16(b, m)
	}
	return b, wait*100*time.Millisecond + groupAfter + p.slack()/4
}

// answers looks at what has come back once the slots are over, or as soon as
// all have answered.
func (s *groupOut) answers(checks int) {
	if s.over {
		return
	}
	n := s.n
	if s.p.m.Busy() && checks < 15 && slices.ContainsFunc(s.asked, func(t *groupTo) bool { return !t.replied }) {
		s.tm = n.after(200*time.Millisecond, func() { s.answers(checks + 1) })
		return
	}
	if !s.p.nav.After(s.until) {
		s.p.nav = n.L.Now()
	}
	lost := 0
	for _, t := range s.asked {
		if t.done {
			continue
		}
		if t.replied {
			k := 0
			for _, need := range t.need {
				if need {
					k++
				}
			}
			if t.stuck++; k < t.left {
				t.stuck = 0
			}
			t.left = k
			for i := range s.frags {
				if t.need[i] && !slices.Contains(s.queue, i) {
					lost++
				}
			}
		} else if t.silent++; len(s.frags) == 1 {
			t.need[0] = true // names and text were one frame, so it has missed both
			s.plain = true
		}
		if t.silent >= groupSilent && (s.met || t.silent >= groupDeaf) || t.doubt && !t.heard && s.met && t.silent >= groupSilent-1 || t.stuck >= groupStuck {
			t.done = true
			n.logf("%s does not answer the copy for several stations, so it gets its own", t.a)
		}
	}
	some := slices.ContainsFunc(s.asked, func(t *groupTo) bool { return t.replied })
	s.clean = len(s.run) > 0 && !slices.ContainsFunc(s.asked, func(t *groupTo) bool {
		return !t.replied || slices.ContainsFunc(s.run, func(i int) bool { return i < len(t.need) && t.need[i] })
	})
	s.asked = nil
	s.runs = some // go on before anyone else starts
	rest := time.Duration(0)
	if s.talk {
		// Those who have a line of chat say it now, one after another.
		rest = max(0, s.p.talkAt.Sub(n.L.Now()))
		s.p.setNav(s.p.talkAt)
	}
	if s.room {
		// And then those who were not asked.
		s.runs = false
		rest += n.jitter(2800, 3000)
		if n.chatRushed() {
			rest += gapMore
		}
		n.roomTill = n.L.Now().Add(rest)
	}
	if some {
		s.p.lost, s.deaf = 0, 0
		s.met = true
	} else {
		// Nobody at all: it most likely met a station that does not hear this
		// one. The more often, the longer it waits, so that they get apart.
		s.p.lost, s.p.lostAt = s.p.lost+1, n.L.Now()
		s.deaf++
		s.tm = n.after(rest+n.jitter(500, 2000<<min(s.deaf, 4)), s.goOn)
		return
	}
	if rest > 0 {
		s.tm = n.after(rest, s.goOn)
		return
	}
	s.goOn()
}

// goOn sends what is next after answers have been looked at.
func (s *groupOut) goOn() {
	if s.over {
		return
	}
	if len(s.queue) == 0 && len(s.names) > 0 {
		s.next() // more were to be named than fit at once
		return
	}
	if s.step > 0 && s.sent > 0 && s.tooFast() {
		s.top = max(0, s.step-2)
		s.fell++
		s.sent = 0
		s.cut()
	} else {
		if s.clean && s.fell < 2 && s.top < s.step+1 {
			s.top = s.step + 1 // most likely it was not the speed, but somebody else's frame
		}
		if step, _, _ := s.speed(); step > s.step && s.most() >= 3 {
			// Nobody had said how this station arrives there, so it began the
			// sturdy way. Now they have, and the rest goes as fast as it may.
			s.cut()
		}
	}
	s.sent, s.run = 0, nil
	s.send()
}

// most is how many pieces the one who lacks the most still needs.
func (s *groupOut) most() (k int) {
	for _, t := range s.active() {
		i := 0
		for _, need := range t.need {
			if need {
				i++
			}
		}
		k = max(k, i)
	}
	return k
}

// tooFast says whether one of them lacks a third or more of what has gone.
func (s *groupOut) tooFast() bool {
	for _, t := range s.active() {
		k := 0
		for i, need := range t.need {
			if need && i <= s.reached() {
				k++
			}
		}
		if t.left < 1<<30 && k*3 >= s.sent {
			return true
		}
	}
	return false
}

// reached is the highest piece that anyone has.
func (s *groupOut) reached() (k int) {
	for _, t := range s.to {
		for i, need := range t.need {
			if !need {
				k = max(k, i)
			}
		}
	}
	return k
}

func (s *groupOut) end() {
	if s.over {
		return
	}
	s.over = true
	s.tm.Stop()
	s.pl.ended()
}

// ---- answers ----

// groupText is what a station signs when a message for several has reached it:
// the places it answers for are in mask, and it is the addressee of each.
func groupText(g MailID, mask uint16, by Addr) []byte {
	b := append([]byte("delivered group"), g[:]...)
	return append(binary.BigEndian.AppendUint16(b, mask), by[:]...)
}

func (n *Node) onGroupAnswer(p *port, f *Frame, r reader) {
	var g MailID
	copy(g[:], r.take(8))
	code, snr, talk := r.u8(), r.u8(), r.u8()
	r.take(2 * int(r.u8()&^groupMany)) // for readMarks
	if r.bad || f.Next != n.Cfg.Call {
		return
	}
	if snr != 0 {
		p.hearsSo(f.Prev, byteSNR(snr), true)
	}
	n.linkResult(p, f.Prev, true, false)
	var s *groupOut
	var t *groupTo
	for _, pl := range n.gr.plans {
		for _, o := range pl.outs {
			if i := slices.IndexFunc(o.to, func(t *groupTo) bool { return t.a == f.Src }); pl.id == g && !o.over && i >= 0 {
				s, t = o, o.to[i]
			}
		}
	}
	switch code {
	case stPartial:
		if t == nil || t.done || int(r.u8()) != len(s.frags) {
			return
		}
		m := r.take(listBytes(len(s.frags)))
		if r.bad {
			return
		}
		at := 0
		for i, fr := range s.frags {
			if t.need[i] = m[i/8]&(1<<(i%8)) == 0; !t.need[i] {
				t.has.add(at, at+len(fr))
			}
			at += len(fr)
		}
	case stAccepted:
		own, held := r.u16(), r.u16()
		if r.bad {
			return
		}
		if own != 0 && !n.groupSigned(f.Src, g, own, r.b) {
			return
		}
		if t != nil {
			// Only of what it was given: this word is not signed, and a cloud
			// lets go of a message on the strength of it.
			for _, it := range t.items {
				if i := it.Group.I; held&(1<<i) != 0 {
					n.groupHeld(f.Src, it.Mail.ID)
				}
			}
			t.done, t.took = true, true
		}
	default:
		return
	}
	if t == nil {
		return
	}
	t.replied, t.heard, t.silent = true, true, 0
	s.talk = s.talk || talk > 0
	if len(s.asked) > 0 && !slices.ContainsFunc(s.asked, func(t *groupTo) bool { return !t.replied }) {
		s.tm.Stop()
		s.tm = n.after(20*time.Millisecond, func() { s.answers(0) })
	}
}

// groupSigned takes a receipt for a message for several stations: the key, if
// it came along, and the signature.
func (n *Node) groupSigned(by Addr, g MailID, mask uint16, b []byte) bool {
	key := n.Store.State.Contacts[by.String()]
	if len(b) >= 32+64 {
		key, b = b[:32], b[32:]
	}
	if len(key) != 32 || len(b) < 64 || !ed25519.Verify(key, groupText(g, mask, by), b[:64]) {
		return false
	}
	state := ""
	for i := 0; i < MaxGroup; i++ {
		id := memberID(g, i)
		it := n.Store.Items[id]
		if mask&(1<<i) == 0 || it == nil || it.Mail.To != by || it.Status == Delivered || it.Box != Sent && it.Box != Held {
			continue
		}
		if state == "" {
			state = n.checkKey(by, key)
		}
		if x := n.xfers[id]; x != nil {
			x.end()
		}
		if it.Box == Sent {
			n.delivered(it, state)
			continue
		}
		// Kept here for its author, who is told of all of them at once. Until
		// then the receipt stays on disk.
		n.logf("Delivered held mail to %s", by)
		n.Store.markDone(id, n.L.Now())
		it.Status = Delivered
		it.Group.Proof = append(append(binary.BigEndian.AppendUint16(nil, mask), key...), b[:64]...)
		n.Store.Save(it)
		n.groupReportSoon(g)
	}
	return true
}

// groupHeld notes that a cloud now keeps the message for its addressee.
func (n *Node) groupHeld(at Addr, id MailID) {
	it := n.Store.Items[id]
	if it == nil || !it.pending() {
		return
	}
	if it.Box == Held {
		n.logf("Passed mail for %s to %s", it.Mail.To, at)
		n.Store.Remove(id)
		return
	}
	it.Status, it.HeldAt = AtMailbox, at
	n.step(it, "Waiting in the mailbox at "+at.String()+", which passes it on to "+it.Mail.To.String())
	n.Store.Save(it)
}

// groupEcho notes that a cloud is heard sending on what this station gave it,
// which is as good as its answer, and is there when that was lost.
func (n *Node) groupEcho(from Addr, g MailID, mask uint16) {
	for _, pl := range n.gr.plans {
		for _, s := range pl.outs {
			for _, t := range s.to {
				for _, it := range t.items {
					if pl.id == g && t.a == from && it.Mail.To != from && mask&(1<<it.Group.I) != 0 {
						s.met = true
						n.groupHeld(from, it.Mail.ID)
					}
				}
			}
			if pl.id == g && len(s.active()) == 0 {
				n.after(0, s.end)
			}
		}
	}
}

// groupReportSoon sees to it that the author is told even if no plan is under
// way that would do so at its end.
func (n *Node) groupReportSoon(g MailID) {
	n.after(5*time.Second, func() {
		if !slices.ContainsFunc(n.gr.plans, func(pl *groupPlan) bool { return pl.id == g }) {
			n.groupReport(g)
		}
	})
}

// groupReport sends the author the receipts of all who have signed here.
func (n *Node) groupReport(g MailID) {
	var body []byte
	var done []MailID
	to := None
	told := map[string]bool{}
	for i := 0; i < MaxGroup; i++ {
		it := n.Store.Items[memberID(g, i)]
		if it == nil || it.Box != Held || it.Group == nil || len(it.Group.Proof) == 0 {
			continue
		}
		to = it.Mail.From
		done = append(done, it.Mail.ID)
		if rec := append(append([]byte(nil), it.Mail.To[:]...), it.Group.Proof...); !told[string(rec)] {
			told[string(rec)] = true
			body = append(body, rec...)
		}
	}
	if len(done) == 0 {
		return
	}
	if _, err := n.post(&Mail{Kind: KindReceipts, To: to, Ref: g, Body: base64.RawStdEncoding.EncodeToString(body)}); err != nil {
		return // they stay, and are tried again after a restart
	}
	for _, id := range done {
		n.Store.Remove(id)
	}
}

// groupResume tells authors what was still to be told before a restart.
func (n *Node) groupResume() {
	told := map[MailID]bool{}
	for _, it := range n.Store.Items {
		if it.Box == Held && it.Group != nil && len(it.Group.Proof) > 0 && !told[it.Group.ID] {
			told[it.Group.ID] = true
			n.groupReportSoon(it.Group.ID)
		}
	}
}

// onReceipts takes the receipts that a cloud has gathered.
func (n *Node) onReceipts(m *Mail) {
	b, err := base64.RawStdEncoding.DecodeString(m.Body) // as text, because older mailboxes refuse anything else
	if err != nil {
		return
	}
	r := reader{b: b}
	for len(r.b) > 0 {
		by, mask, rest := r.addr(), r.u16(), r.take(32+64)
		if r.bad {
			return
		}
		n.groupSigned(by, m.Ref, mask, rest)
	}
}

// ---- receiving ----

func (n *Node) onGroup(p *port, f *Frame) {
	r := reader{b: f.Payload}
	if f.Src != f.Prev {
		return // it is never passed on as it is
	}
	n.noteReads(f.Prev, true)
	switch r.u8() {
	case groupPiece:
		n.onGroupPiece(p, f, r)
	case groupAnswer:
		n.onGroupAnswer(p, f, r)
	}
}

func (n *Node) onGroupPiece(p *port, f *Frame, r reader) {
	var g MailID
	copy(g[:], r.take(8))
	i, total, named := int(r.u8()), int(r.u8()), int(r.u8())
	if r.bad || total == 0 || i >= total || n.Cfg.Plain {
		return
	}
	now := n.L.Now()
	room := named&groupRoom != 0
	named &^= groupRoom
	all := named < groupCall // who is not named now will not be
	var mine uint16
	var before, wait, slots time.Duration
	if named > 0 {
		lead, short, long := time.Duration(r.u8()), time.Duration(r.u8()), time.Duration(r.u8())
		slots = lead
		for ; named > 0 && !r.bad; named-- {
			a, m := r.addr(), r.u16()
			if a == n.Cfg.Call {
				mine, before = m, slots
			}
			n.groupEcho(f.Src, g, m)
			if m&groupKey != 0 {
				slots += long
			} else {
				slots += short
			}
		}
		r.take(2 * int(r.u8()&^groupMany))
		if r.bad {
			return
		}
		if k, ok := p.m.(Keyed); ok {
			wait = -k.Lag() // the slots count from when the frame ended
		}
		before, slots = before*100*time.Millisecond+wait, slots*100*time.Millisecond+wait
		if free := now.Add(lead*100*time.Millisecond + wait); p.quiet.After(free) {
			// The sender says itself when it has let go of its transmitter.
			// What is assumed of a station that has just been met is so long
			// that the first of them let its slot pass, every time.
			p.quiet = free
		}
		p.talkAt, p.talkRoom = now.Add(slots), room
		p.groupPause()
		p.setNav(now.Add(min(slots, 2*time.Minute)))
	}
	if slots == 0 {
		p.talkAt, p.talkRoom = now, !f.NoAck // the last of a run, or not
		p.groupPause()
	}
	next := groupGone + 2*p.air(HeaderSize+len(f.Payload), false)
	switch {
	case slots > 0 && mine == 0 && all:
		p.groupNot, p.groupTill = g, now
	case g != p.groupNot:
		p.groupTill = p.talkAt.Add(next)
	}
	k := rxKey{f.Src, g}
	m := n.gr.in[k]
	if len(r.b) > 0 {
		if m != nil && m.cutAgain(i, total, r.b) {
			m.recut(total)
			if i == total-1 {
				m.length = 0
			}
		}
		if m == nil {
			if len(n.gr.in) >= 20 {
				return
			}
			m = &rxMail{parts: make([][]byte, total)}
			n.gr.in[k] = m
		}
		m.at = now
		m.parts[i] = r.b
		m.refill()
	}
	if mine == 0 {
		return
	}
	key := mine&groupKey != 0
	mine &^= groupKey
	t := n.groupTake(k, mine, now.Add(slots))
	heard := byte(0)
	if !p.rxSix {
		heard = snrByte(p.rxSNR)
	}
	answer := func() []byte {
		b := append([]byte{groupAnswer}, g[:]...)
		size, tail := 82, 0 // of the slot, and of what follows the marks
		if key {
			size = 114
		}
		fits := func(more int) bool {
			return p.air(HeaderSize+1+8+3+more+tail, false) <= p.air(HeaderSize+size, false)
		}
		if mine&^(t.own|t.held|t.no) != 0 {
			bits := make([]byte, listBytes(total))
			if m != nil && len(m.parts) == total {
				for i, part := range m.parts {
					if part != nil {
						bits[i/8] |= 1 << (i % 8)
					}
				}
			}
			tail = 1 + len(bits)
			got := n.groupGot(p, nil, fits)
			b = append(append(b, stPartial, heard, p.talk()), got...)
			return append(append(b, byte(total)), bits...)
		}
		own := mine & t.own
		if tail = 4; own != 0 {
			if tail += 64; key {
				tail += 32
			}
		}
		got := n.groupGot(p, nil, fits)
		b = append(append(b, stAccepted, heard, p.talk()), got...)
		p.groupNot, p.groupTill = g, n.L.Now() // it needs nothing more, and is not named again
		b = binary.BigEndian.AppendUint16(b, own)
		b = binary.BigEndian.AppendUint16(b, mine&t.held)
		if own != 0 {
			sk := n.Store.Key()
			if key {
				b = append(b, sk.Public().(ed25519.PublicKey)...)
			}
			b = append(b, ed25519.Sign(sk, groupText(g, own, n.Cfg.Call))...)
		}
		return b
	}
	at := now.Add(before)
	n.after(before, func() {
		a := &Frame{Type: TGroup, Hops: 1, Next: f.Src, Src: n.Cfg.Call, Dst: f.Src, ID: n.newID(), NoAck: true}
		p.enqueue(&txItem{f: a, prio: prioAck, make: func() *Frame {
			if n.L.Now().After(at.Add(groupLate)) {
				return nil // it would run into the next one's: we shall be named again
			}
			a.Payload = answer()
			return a
		}})
	})
}

// groupTake takes in the messages that this station is named for, once it has
// all of the copy, and says what it can answer for. Those it is to pass on
// set out after the slots.
func (n *Node) groupTake(k rxKey, mine uint16, free time.Time) *groupTook {
	t := n.gr.took[k.id]
	if t == nil {
		t = &groupTook{}
		n.gr.took[k.id] = t
	}
	t.at = n.L.Now()
	var left []int
	for i := 0; i < MaxGroup; i++ {
		if mine&^(t.own|t.held|t.no)&(1<<i) == 0 {
			continue
		}
		id := memberID(k.id, i)
		it := n.Store.Items[id]
		switch _, no := n.Store.State.Refused[id.String()]; {
		case no:
			t.no |= 1 << i
		case it != nil && it.Box == Held:
			t.held |= 1 << i
		case it != nil && it.Box != Sent:
			t.own |= 1 << i
		default:
			left = append(left, i)
		}
	}
	m := n.gr.in[k]
	if len(left) == 0 || m == nil || slices.ContainsFunc(m.parts, func(b []byte) bool { return b == nil }) {
		return t
	}
	trail, ms, err := openGroup(k.id, bytes.Join(m.parts, nil))
	if err != nil {
		n.logf("A copy for several stations from %s did not fit together", k.from)
		delete(n.gr.in, k) // so all of it is asked for again
		return t
	}
	head := []byte{byte(len(trail))}
	for _, a := range trail {
		head = append(head, a[:]...)
	}
	for _, i := range left {
		mail, bit := ms[i], uint16(1)<<i
		if mail == nil {
			t.no |= bit
			continue
		}
		if n.Store.isDone(mail.ID) {
			if mail.To == n.Cfg.Call {
				t.own |= bit
			} else {
				t.held |= bit // it has reached its station from here already
			}
			continue
		}
		code := byte(stDamaged)
		n.gr.take = &code
		n.complete(k.from, mail.ID, append(slices.Clip(head), mail.Encode()...))
		n.gr.take = nil
		switch it := n.Store.Items[mail.ID]; {
		case code != stAccepted:
			t.no |= bit
		case it != nil && it.Box == Held:
			t.held |= bit
			it.Group = &GroupRef{ID: k.id, I: i}
			n.Store.Save(it)
			n.startIn(it, free.Sub(n.L.Now())+n.jitter(500, 1500))
		default:
			t.own |= bit
		}
	}
	return t
}

// mostTrail is how many mailboxes may have kept a message that now comes in.
func (n *Node) mostTrail() int {
	if n.gr.take != nil {
		return groupTrail
	}
	return maxMailboxes
}

// groupOn says whether a copy for several stations is on its way from here by
// a radio.
func (n *Node) groupOn(p *port) bool {
	for _, pl := range n.gr.plans {
		if slices.ContainsFunc(pl.outs, func(s *groupOut) bool { return s.p == p && !s.over }) {
			return true
		}
	}
	return false
}

// groupMoving says whether a message for several stations is under way from here.
func (n *Node) groupMoving() bool { return len(n.gr.plans)+len(n.gr.wait) > 0 }

func (n *Node) expireGroups() {
	now := n.L.Now()
	for k, m := range n.gr.in {
		if now.Sub(m.at) > groupKeeps {
			delete(n.gr.in, k)
		}
	}
	for g, t := range n.gr.took {
		if now.Sub(t.at) > time.Hour {
			delete(n.gr.took, g)
		}
	}
	for id := range n.gr.solo {
		if it := n.Store.Items[id]; it == nil || !it.pending() {
			delete(n.gr.solo, id)
		}
	}
}
