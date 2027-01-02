package core

import (
	"crypto/rand"
	"encoding/binary"
	"errors"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// The bulletin board. A cloud (a repeater that keeps things for others) may
// carry a board of up to five threads. Its owner names them and switches each
// on or off. A station asks for the titles it does not have yet, then for the
// text of the bulletins it wants, one at a time, and keeps what it has read.
//
// On the air: a question is one small frame (TBoard). A list of titles and a
// bulletin come back the way mail does, in signed pieces at whatever speed
// the link takes. A bulletin is signed by its author, so a cloud cannot
// change one. A new bulletin travels to the cloud as ordinary mail of its
// own kind. Nothing is ever sent unless somebody asked for it, and all of it
// waits for private mail.

const (
	BoardThreads   = 5
	MaxThreadName  = 24
	MaxPostChars   = 2000
	postsPerThread = 10
	MaxPostDays    = 30

	maxPending     = 20 // bulletins waiting for the owner's approval
	maxPendingFrom = 3  // and from any one station
	maxJobs        = 40 // questions a cloud has still to answer
	maxJobsFrom    = 6
	maxGone        = 60 // removed bulletins remembered, to tell stations that have them
	maxCopies      = 10 // other clouds' boards kept here
	maxAsks        = 12

	jobLife  = 6 * time.Minute
	askLife  = 7 * time.Minute // a little longer than a cloud keeps a question
	askAgain = 50 * time.Second
)

// What a TBoard frame says, in its first byte.
const (
	boAskList = 1 // epoch(4) since(4): what is new after that number?
	boAskPost = 2 // epoch(4) number(4): the text of one bulletin
	boNoNews  = 3 // epoch(4) newest(4): you have everything
	boNoBoard = 4 // there is no board here
	boNoPost  = 5 // epoch(4) number(4): that bulletin is not here any more
)

// BoardThread is one thread as the owner set it.
type BoardThread struct {
	Name string `json:"name"`
	On   bool   `json:"on"`
}

// BoardConfig is how a cloud's owner has set the board.
type BoardConfig struct {
	On      bool                      `json:"on"`
	Approve bool                      `json:"approve"` // hold a new station's first bulletin for the owner
	Threads [BoardThreads]BoardThread `json:"threads"`
}

// DefaultBoard is a board as it starts: off, with one thread.
func DefaultBoard() BoardConfig {
	return BoardConfig{Approve: true, Threads: [BoardThreads]BoardThread{{Name: "General", On: true}}}
}

func (c *BoardConfig) Check() error {
	any := false
	for i := range c.Threads {
		t := &c.Threads[i]
		t.Name = strings.TrimSpace(t.Name)
		if !utf8.ValidString(t.Name) || utf8.RuneCountInString(t.Name) > MaxThreadName || strings.ContainsAny(t.Name, "\r\n\t") {
			return errors.New("A thread's name may have 24 characters at most.")
		}
		if t.On && t.Name == "" {
			return errors.New("Give each thread that is on a name.")
		}
		any = any || t.On
		for j := 0; j < i; j++ {
			if t.On && c.Threads[j].On && strings.EqualFold(t.Name, c.Threads[j].Name) {
				return errors.New("Two threads have the same name.")
			}
		}
	}
	if c.On && !any {
		return errors.New("Switch on at least one thread, or switch the board off.")
	}
	return nil
}

// A thread is known by its cloud's callsign and its number, 1 to 5, so its
// name can change without starting it over. Number 0 is kept for a thread
// shared between clouds.
type boardPost struct {
	N     uint32    `json:"n"` // order of arrival at this cloud
	Until time.Time `json:"until"`
	Mail  *Mail     `json:"mail"`
}

func (p *boardPost) thread() byte { return p.Mail.Ref[0] }

type gonePost struct {
	N   uint32 `json:"n"`   // when it went, in the board's own order
	Ref uint32 `json:"ref"` // the bulletin that went
}

// ownBoard is the board this station keeps for others.
type ownBoard struct {
	Epoch    uint32                    `json:"epoch"` // drawn once, so stations notice a board that was started over
	Last     uint32                    `json:"last"`  // the last number given out
	TableN   uint32                    `json:"tableN"`
	Table    [BoardThreads]BoardThread `json:"table"`
	Posts    []*boardPost              `json:"posts"`
	Gone     []gonePost                `json:"gone"`
	Floor    uint32                    `json:"floor"` // removals up to here are forgotten
	Pending  []*Mail                   `json:"pending"`
	Approved map[string][]byte         `json:"approved"` // stations the owner has let in, with their keys
	Blocked  map[string]bool           `json:"blocked"`
}

// boardCopy is what this station has of another cloud's board.
type boardCopy struct {
	Cloud   Addr        `json:"cloud"`
	Epoch   uint32      `json:"epoch"`
	Newest  uint32      `json:"newest"`
	At      time.Time   `json:"at"`     // when we last heard
	Listed  int64       `json:"listed"` // the signed time of the last list, so an old one cannot come back
	Threads []threadRow `json:"threads"`
	Posts   []*copyPost `json:"posts"`
}

type threadRow struct {
	ID   byte   `json:"id"`
	Name string `json:"name"`
}

type copyPost struct {
	N      uint32    `json:"n"`
	Thread byte      `json:"thread"`
	From   Addr      `json:"from"`
	Time   int64     `json:"time"`
	Until  time.Time `json:"until"`
	Size   int       `json:"size"`
	Title  string    `json:"title"`
	Have   bool      `json:"have"`
	Body   string    `json:"body"`
	Key    string    `json:"key"` // new, same or changed, when the text came
}

type boardJob struct {
	to Addr
	op byte
	n  uint32 // since, or the bulletin's number
	at time.Time
}

type boardAsk struct {
	cloud  Addr
	op     byte
	n      uint32
	at     time.Time
	tries  int
	asked  bool // the question is there
	out    bool // it has left at least once
	timer  *Timer
	closed bool
}

type board struct {
	cfg     BoardConfig
	own     *ownBoard
	copies  []*boardCopy
	jobs    []*boardJob
	jobTm   *Timer
	reply   *Frame    // the question now being handled, if its answer may go in place of our acknowledgement
	replied bool      // and it has
	from    time.Time // since when this station has asked without leaving others a pause
	before  bool      // for tests: as before 0.3.30
	busy    bool      // a list or a bulletin is going out
	end     time.Time // when board traffic of ours last ended
	asks    []*boardAsk
	note    map[Addr]string // how the last question to each cloud went
	noteBad map[Addr]bool
}

const (
	boardFile  = "board.json"
	copiesFile = "boards.json"
)

// SetBoard starts, changes or stops this station's board. Only a cloud has one.
func (n *Node) SetBoard(c BoardConfig) error {
	c.On = c.On && n.isRepeater()
	b := &n.bd
	b.cfg = c
	if !c.On && b.own == nil && !n.Store.has(boardFile) {
		return nil
	}
	o := b.own
	if o == nil {
		o = &ownBoard{}
		if n.Store.has(boardFile) && !n.Store.read(boardFile, o) {
			b.cfg.On = false
			return errors.New("The bulletin board's file is damaged, so the board is off.")
		}
		if o.Epoch == 0 {
			o.Epoch = n.rng.Uint32() | 1
			var r [4]byte
			if _, err := rand.Read(r[:]); err == nil {
				o.Epoch = binary.BigEndian.Uint32(r[:]) | 1
			}
		}
		if o.Approved == nil {
			o.Approved = map[string][]byte{}
		}
		if o.Blocked == nil {
			o.Blocked = map[string]bool{}
		}
		b.own = o
	}
	if o.Table != c.Threads {
		for i := range c.Threads {
			if c.Threads[i].On && !o.Table[i].On {
				// Stations dropped this thread when it went off. Its
				// bulletins get new numbers, so that they are asked for again.
				for _, p := range o.Posts {
					if p.thread() == byte(i+1) {
						o.Last++
						p.N = o.Last
					}
				}
			}
		}
		sort.Slice(o.Posts, func(i, j int) bool { return o.Posts[i].N < o.Posts[j].N })
		o.Last++
		o.TableN, o.Table = o.Last, c.Threads
	}
	return n.Store.write(boardFile, o)
}

func (n *Node) threadOn(id byte) bool {
	return n.bd.cfg.On && id >= 1 && id <= BoardThreads && n.bd.cfg.Threads[id-1].On
}

// ---- the owner's side: keeping bulletins ----

func (o *ownBoard) add(m *Mail, now time.Time) {
	days := int(m.Ref[1])
	if days < 1 || days > MaxPostDays {
		days = MaxPostDays
	}
	o.Last++
	o.Posts = append(o.Posts, &boardPost{N: o.Last, Until: now.Add(time.Duration(days) * 24 * time.Hour), Mail: m})
	// A full thread lets its oldest bulletin go. Stations that have a copy
	// count the same way, so nobody need be told.
	k := 0
	for i := len(o.Posts) - 1; i >= 0; i-- {
		if o.Posts[i].thread() == m.Ref[0] {
			if k++; k > postsPerThread {
				o.Posts = append(o.Posts[:i:i], o.Posts[i+1:]...)
			}
		}
	}
}

func (o *ownBoard) remove(i int) {
	o.Last++
	o.Gone = append(o.Gone, gonePost{o.Last, o.Posts[i].N})
	o.Posts = append(o.Posts[:i:i], o.Posts[i+1:]...)
	for len(o.Gone) > maxGone {
		o.Floor = o.Gone[0].N
		o.Gone = o.Gone[1:]
	}
}

func checkPost(m *Mail) error {
	switch {
	case strings.TrimSpace(m.Subject) == "":
		return errors.New("Give the bulletin a title.")
	case utf8.RuneCountInString(m.Subject) > MaxSubject || strings.ContainsAny(m.Subject, "\r\n"):
		return errors.New("The title is too long.")
	case strings.TrimSpace(m.Body) == "":
		return errors.New("Write the bulletin first.")
	case utf8.RuneCountInString(m.Body) > MaxPostChars:
		return errors.New("A bulletin may have 2,000 characters at most.")
	}
	return nil
}

// boardTake handles a bulletin, or the withdrawal of one, sent to this cloud.
// It gives the answer for the sender: stAccepted only once it is on disk.
func (n *Node) boardTake(m *Mail) byte {
	o := n.bd.own
	if o == nil || !n.bd.cfg.On {
		return stRefused
	}
	was := *o
	was.Posts, was.Gone, was.Pending = append([]*boardPost(nil), o.Posts...), append([]gonePost(nil), o.Gone...), append([]*Mail(nil), o.Pending...)
	who := m.From.String()
	if m.Kind == KindWithdraw {
		n.Store.markDone(m.Ref, n.L.Now()) // should it still be on its way here, by a mailbox
		for i, p := range o.Posts {
			if p.Mail.ID == m.Ref {
				if p.Mail.From != m.From || string(p.Mail.Key) != string(m.Key) {
					return stRefused
				}
				o.remove(i)
				n.logf("%s withdrew a bulletin", who)
				break
			}
		}
		for i, p := range o.Pending {
			if p.ID == m.Ref && p.From == m.From && string(p.Key) == string(m.Key) {
				o.Pending = append(o.Pending[:i:i], o.Pending[i+1:]...)
				break
			}
		}
	} else {
		if o.Blocked[who] || !n.threadOn(m.Ref[0]) || checkPost(m) != nil {
			return stRefused
		}
		for _, p := range o.Posts {
			if p.Mail.ID == m.ID {
				return stAccepted
			}
		}
		key := o.Approved[who]
		if m.From != n.Cfg.Call && (key != nil && string(key) != string(m.Key) || key == nil && n.bd.cfg.Approve) {
			// Not let in yet, or signing with another key than when it was.
			same := 0
			for _, p := range o.Pending {
				if p.ID == m.ID {
					return stAccepted
				}
				if p.From == m.From {
					same++
				}
			}
			if len(o.Pending) >= maxPending || same >= maxPendingFrom {
				return stNoRoom
			}
			o.Pending = append(o.Pending, m)
			n.logf("A bulletin from %s waits for your approval", who)
		} else {
			o.Approved[who] = append([]byte(nil), m.Key...)
			o.add(m, n.L.Stamp())
			n.logf("New bulletin from %s", who)
		}
	}
	if n.Store.write(boardFile, o) != nil {
		*o = was
		return stNoRoom
	}
	return stAccepted
}

// complete hands bulletins, withdrawals and lists over to here. It reports
// whether the message was one of those and is dealt with.
func (n *Node) boardMail(from Addr, m *Mail) bool {
	switch {
	case (m.Kind == KindBulletin || m.Kind == KindWithdraw) && m.To == n.Cfg.Call:
		code := n.boardTake(m)
		if code != stAccepted {
			n.sendStatus(from, m.ID, code, nil)
			return true
		}
		n.Store.markDone(m.ID, n.L.Now())
		n.accept(from, m.ID)
		if from != m.From {
			// It waited in a mailbox on the way, so its author has not had our answer.
			n.post(&Mail{Kind: KindReceipt, To: m.From, Ref: m.ID})
		}
	case m.Kind == KindBulletin && from == m.To:
		// The cloud that has it sends it to a reader.
		n.gotPost(from, m)
		n.sendStatus(from, m.ID, stAccepted, nil)
	case m.Kind == KindBoardList && m.To == n.Cfg.Call && from == m.From:
		n.gotList(m)
		n.sendStatus(from, m.ID, stAccepted, nil)
	default:
		return false
	}
	return true
}

func (n *Node) expireBoard() {
	b, now := &n.bd, n.L.Stamp()
	if o := b.own; o != nil {
		k := o.Posts[:0:0]
		for _, p := range o.Posts {
			if now.Before(p.Until) {
				k = append(k, p)
			}
		}
		if len(k) != len(o.Posts) {
			o.Posts = k
			n.Store.write(boardFile, o)
		}
	}
	gone := false
	for _, c := range b.copies {
		c.Posts = keepPosts(c.Posts, func(p *copyPost) bool { gone = gone || !now.Before(p.Until); return now.Before(p.Until) })
	}
	if gone {
		n.saveCopies()
	}
	for id, it := range n.Store.Items {
		if it.Box == Sent && it.Mail.Kind == KindBulletin && (it.Status == Delivered || it.Status == Expired) && now.Sub(it.Since) > MaxPostDays*24*time.Hour {
			n.Store.Remove(id)
		}
	}
}

func keepPosts(l []*copyPost, keep func(*copyPost) bool) []*copyPost {
	out := []*copyPost{}
	for _, p := range l {
		if keep(p) {
			out = append(out, p)
		}
	}
	return out
}

// BoardOwner carries out what the owner decides: approve or reject a waiting
// bulletin by its message number, remove one by its number on the board, or
// block or unblock a station.
func (n *Node) BoardOwner(action string, num uint32, id MailID, who Addr) error {
	o := n.bd.own
	if o == nil {
		return errors.New("This station has no bulletin board.")
	}
	switch action {
	case "approve", "reject":
		for i, m := range o.Pending {
			if m.ID != id {
				continue
			}
			if action == "approve" {
				if !n.threadOn(m.Ref[0]) {
					return errors.New("That thread is switched off. Switch it on first.")
				}
				o.Approved[m.From.String()] = append([]byte(nil), m.Key...)
				o.add(m, n.L.Stamp())
			}
			o.Pending = append(o.Pending[:i:i], o.Pending[i+1:]...)
			return n.Store.write(boardFile, o)
		}
		return errors.New("That bulletin is no longer waiting.")
	case "remove":
		for i, p := range o.Posts {
			if p.N == num {
				o.remove(i)
				return n.Store.write(boardFile, o)
			}
		}
		return errors.New("That bulletin is no longer here.")
	case "block":
		if !who.Valid() || who == n.Cfg.Call {
			return errors.New("Choose another station to block.")
		}
		o.Blocked[who.String()] = true
		delete(o.Approved, who.String())
		k := o.Pending[:0:0]
		for _, m := range o.Pending {
			if m.From != who {
				k = append(k, m)
			}
		}
		o.Pending = k
		return n.Store.write(boardFile, o)
	case "unblock":
		delete(o.Blocked, who.String())
		return n.Store.write(boardFile, o)
	}
	return errors.New("Unknown action.")
}

// ---- the owner's side: answering ----

// The list of titles: format, whether it is the whole board, epoch, newest
// number; the threads that are on, if they changed; then what is new.
const listFormat = 1

func (o *ownBoard) list(since uint32, on func(byte) bool, now time.Time) []byte {
	whole := since == 0 || since > o.Last || since < o.Floor
	if whole {
		since = 0
	}
	b := []byte{listFormat, 0}
	if whole {
		b[1] = 1
	}
	b = binary.BigEndian.AppendUint32(b, o.Epoch)
	b = binary.BigEndian.AppendUint32(b, o.Last)
	if since < o.TableN {
		k := byte(0)
		at := len(b)
		b = append(b, 0)
		for i, t := range o.Table {
			if t.On {
				k++
				b = append(b, byte(i+1), byte(len(t.Name)))
				b = append(b, t.Name...)
			}
		}
		b[at] = k
	} else {
		b = append(b, 0) // a board always has a thread, so none means "as before"
	}
	for _, p := range o.Posts {
		if p.N <= since || !on(p.thread()) || !now.Before(p.Until) {
			continue
		}
		days := (p.Until.Sub(now) + 24*time.Hour - 1) / (24 * time.Hour)
		b = binary.BigEndian.AppendUint32(b, p.N)
		b = append(b, p.thread())
		b = append(b, p.Mail.From[:]...)
		b = binary.BigEndian.AppendUint32(b, uint32(p.Mail.Time))
		b = append(b, byte(days))
		b = binary.BigEndian.AppendUint16(b, uint16(len(p.Mail.Body)))
		b = append(b, byte(len(p.Mail.Subject)))
		b = append(b, p.Mail.Subject...)
	}
	if !whole {
		for _, g := range o.Gone {
			if g.N > since {
				b = binary.BigEndian.AppendUint32(b, g.Ref)
				b = append(b, 0) // thread 0: this one is gone
			}
		}
	}
	return b
}

func (n *Node) onBoard(f *Frame) {
	if f.Dst != n.Cfg.Call || f.Src == n.Cfg.Call {
		return
	}
	r := reader{b: f.Payload}
	op, epoch, num := r.u8(), uint32(0), uint32(0)
	if op != boNoBoard {
		epoch, num = r.u32(), r.u32()
	}
	if r.bad {
		return
	}
	b := &n.bd
	switch op {
	case boAskList, boAskPost:
		if !b.cfg.On || b.own == nil {
			n.boardSend(f.Src, []byte{boNoBoard}, n.L.Now().Add(jobLife), func(bool) {})
			return
		}
		if epoch != b.own.Epoch {
			// It knows an earlier board of ours, or none: tell it all.
			op, num = boAskList, 0
		}
		same := 0
		for _, j := range b.jobs {
			if j.to == f.Src {
				if j.op == op && (op == boAskList || j.n == num) {
					j.n = num
					return // asked again before we got to it
				}
				same++
			}
		}
		if len(b.jobs) >= maxJobs || same >= maxJobsFrom {
			return
		}
		b.jobs = append(b.jobs, &boardJob{to: f.Src, op: op, n: num, at: n.L.Now()})
		if b.reply != nil && len(b.jobs) == 1 && !b.busy && !n.privateMoving() {
			n.nextJob()
			return
		}
		n.pumpJobs(n.jitter(50, 200))
	case boNoNews, boNoBoard, boNoPost:
		a := n.currentAsk(f.Src)
		if a == nil {
			return
		}
		c := n.copyOf(f.Src)
		switch {
		case op == boNoBoard:
			n.askDone(a, f.Src.String()+" has no bulletin board.", true)
		case op == boNoNews && a.op == boAskList && c != nil && c.Epoch == epoch && c.Newest == num:
			c.At = n.L.Stamp()
			n.saveCopies()
			n.askDone(a, "Nothing new.", false)
		case op == boNoPost && a.op == boAskPost && a.n == num && c != nil && c.Epoch == epoch:
			c.Posts = keepPosts(c.Posts, func(p *copyPost) bool { return p.N != num || p.Have })
			n.saveCopies()
			n.askDone(a, "That bulletin is not on the board any more.", true)
		}
	}
}

// privateMoving says whether mail is moving, not counting the board's own
// that has just ended: a station reading several bulletins in a row need not
// wait for its own traffic to die down.
func (n *Node) privateMoving() bool {
	now := n.L.Now()
	for _, p := range n.ports {
		if p.lastMail.After(n.bd.end.Add(4*time.Second)) && now.Sub(p.lastMail) < 8*time.Second {
			return true
		}
	}
	if n.mailUnderWay() {
		return true
	}
	for _, m := range n.rxs {
		if now.Sub(m.at) < 40*time.Second {
			return true
		}
	}
	return false
}

// mailUnderWay says whether this station is itself sending private mail.
func (n *Node) mailUnderWay() bool {
	for _, x := range n.xfers {
		if x.board == nil && !x.over && !x.began.IsZero() && n.L.Now().Sub(x.began) < 3*time.Minute {
			return true
		}
	}
	return false
}

// clearFor is how long a question waits for silence. A station with mail that
// finds the channel taken looks again within about four seconds, so it gets
// its turn between two questions. On a channel that is never silent that
// long, a question goes anyway after a while.
const (
	clearFor  = 4500 * time.Millisecond
	clearWait = 90 * time.Second
)

// crowded says whether a frame was on the air a moment ago.
func (n *Node) crowded() bool {
	for _, p := range n.ports {
		if p.m.Busy() || !p.lastAir.IsZero() && n.L.Now().Sub(p.lastAir) < clearFor {
			return true
		}
	}
	return false
}

// boardSend sends one small board frame once no mail is moving. attempt hands
// it back here if mail begins while it is queued. A question also waits for
// a clear channel; an answer does not, since the question did.
func (n *Node) boardSend(to Addr, payload []byte, until time.Time, done func(bool)) {
	n.boardSendIf(to, payload, until, nil, nil, done)
}

// boardSendIf is boardSend for a question: gone says whether it has been
// answered already, and out is called when it leaves.
func (n *Node) boardSendIf(to Addr, payload []byte, until time.Time, gone func() bool, out func(), done func(bool)) {
	question := payload[0] == boAskList || payload[0] == boAskPost
	start := n.L.Now()
	hold := func() bool {
		if gone != nil && gone() {
			return true // to have it dropped
		}
		return n.privateMoving() || question && n.L.Now().Sub(start) < clearWait && !n.boardFollows(to) && n.crowded()
	}
	var again func()
	again = func() {
		if gone != nil && gone() {
			return
		}
		if n.txOff() || n.L.Now().After(until) {
			done(false)
			return
		}
		if hold() {
			n.after(n.jitter(800, 2500), again)
			return
		}
		nh, p, ok := n.nextHop(to, None)
		if !ok {
			n.search(to, func(ok bool) {
				if _, _, way := n.nextHop(to, None); ok && way {
					n.after(n.jitter(500, 1500), again)
					return
				}
				done(false)
			})
			return
		}
		f := &Frame{Type: TBoard, Hops: byte(n.Cfg.HopLimit), Next: nh, Src: n.Cfg.Call, Dst: to, ID: n.newID(), Payload: payload}
		t := &txItem{f: f, prio: prioShort, again: again, hold: hold, done: done}
		if question && !n.bd.before {
			if nh == to {
				f.Payload = append(slices.Clip(payload), boInPlace, p.boardHears(to))
			}
			follows := n.boardFollows(to)
			t.quick = follows && !n.othersNear(to)
			if !follows {
				n.bd.from = n.L.Now()
			}
		} else if n.answersNow(to) && nh == to {
			f.ID, t.quick, t.answer, n.bd.replied = ^n.bd.reply.ID, true, true, true
		}
		if out != nil {
			t.make = func() *Frame { out(); return f }
		}
		p.enqueue(t)
	}
	again()
}

// From 0.3.30 the answer to a question goes in place of the acknowledgement,
// under the question's frame number with every bit turned over: a list or a
// bulletin in its first piece, or a short answer. (The receipt for a piece has
// the number of that piece, and must not look like the question come again.)
// Waiting for an acknowledgement and then for a turn
// on the channel took as long as a short bulletin itself. A question says that
// its sender understands this, in a byte that older clouds read past, and how
// well it hears the cloud, so that a long answer need not begin with a link test.
const boInPlace = 1

// boardHears is how well this station hears another, as in an
// acknowledgement, or 0 if it has not lately.
func (p *port) boardHears(a Addr) byte {
	if lk := p.n.link(p, a); lk != nil && p.n.L.Now().Sub(lk.Heard) < reportAge {
		return snrByte(lk.SNR)
	}
	return 0
}

// boardQuestion handles a question that came straight from the station that
// asks, if that takes the answer in place of an acknowledgement.
func (n *Node) boardQuestion(p *port, f *Frame, snr float64) bool {
	b := f.Payload
	if f.Type != TBoard || f.Src != f.Prev || f.Dst != n.Cfg.Call || n.bd.before || len(b) < 11 || b[0] != boAskList && b[0] != boAskPost || b[9]&boInPlace == 0 {
		return false
	}
	now := n.L.Now()
	if lk := n.link(p, f.Src); lk != nil && b[10] != 0 && (lk.TheirAt.IsZero() || now.Sub(lk.TheirAt) > reportAge) && (lk.level.IsZero() || now.Sub(lk.level) > reportAge) {
		said := byteSNR(b[10])
		lk.Their, lk.said, lk.theirAvg, lk.TheirAt = said, now, said, now
	}
	// Only if it can leave at once: the asker waits no longer for it than for
	// an acknowledgement.
	if p.idle() && len(p.rides) == 0 && !now.Before(p.nav) && !now.Before(n.roomTill) && !p.mustWait(false, now) &&
		!p.fl.on && !p.floorBusy() {
		n.bd.reply = f
	}
	n.bd.replied = false
	n.handle(p, f, snr)
	n.bd.reply = nil
	if !n.bd.replied {
		p.ack(f)
	}
	return true
}

// answersNow says whether what is about to go to a station answers the
// question now being handled.
func (n *Node) answersNow(to Addr) bool {
	return n.bd.reply != nil && !n.bd.replied && n.bd.reply.Src == to
}

// boardPiece sends the first piece of a list or a bulletin in place of the
// acknowledgement of the question. It reports whether it did.
func (n *Node) boardPiece(to Addr, payload []byte, more bool, done func(bool)) bool {
	if !n.answersNow(to) {
		return false
	}
	nh, p, ok := n.nextHop(to, None)
	if !ok || nh != to {
		return false
	}
	n.bd.replied = true
	f := &Frame{Type: TData, Hops: byte(n.Cfg.HopLimit), Next: to, Src: n.Cfg.Call, Dst: to, ID: ^n.bd.reply.ID, Payload: payload, NoAck: more}
	p.enqueue(&txItem{f: f, prio: prioFor(f), quick: true, answer: true, done: done})
	return true
}

// answers says whether f is the answer to a question of ours, sent in place
// of an acknowledgement.
func answers(f, question *Frame) bool {
	return question.Type == TBoard && (f.Type == TData || f.Type == TBoard) && f.ID == ^question.ID &&
		f.Src == question.Dst && f.Prev == question.Dst && f.Next == question.Src
}

// otherAnswer looks for mail from a station that we have just asked, which is
// not marked as the answer: a later piece of it, or what an older cloud sends
// when its acknowledgement was lost. The question no longer stands in the way
// of our receipt. It goes again when that mail is through, if it is still open.
func (p *port) otherAnswer(t *txItem, f *Frame) bool {
	n := p.n
	if n.bd.before || t.f.Type != TBoard || t.f.Src != n.Cfg.Call || t.again == nil || f.Type != TData ||
		f.Src != t.f.Dst || f.Prev != t.f.Next || f.Next != n.Cfg.Call || answers(f, t.f) {
		return false
	}
	p.waitTm.Stop()
	p.waiting, p.lost = nil, 0
	n.after(1500*time.Millisecond, t.again)
	p.kick()
	return true
}

// answeredLate takes a question off the queue that was to go again, when its
// answer comes after all.
func (p *port) answeredLate(f *Frame) {
	for i, t := range p.q {
		if !answers(f, t.f) {
			continue
		}
		p.q = slices.Delete(p.q, i, i+1)
		if i == 0 {
			p.tryTm.Stop()
			p.tryTm = nil
		}
		p.lost = 0
		if t.done != nil {
			t.done(true)
		}
		p.kick()
		return
	}
}

// watchFor notes whether anything comes on the channel while the answer to a
// question is awaited.
func (p *port) watchFor(t *txItem) {
	if p.n.bd.before || len(t.f.Payload) < 11 || t.f.Src != p.n.Cfg.Call {
		return
	}
	var look func()
	look = func() {
		if p.waiting != t {
			return
		}
		t.came = t.came || p.m.Busy()
		p.n.after(150*time.Millisecond, look)
	}
	p.n.after(500*time.Millisecond, look)
}

// answerAgain is how long after an answer that was not heard the same one may
// take to be known to be on the air again.
func (p *port) answerAgain() time.Duration {
	return 100*time.Millisecond + p.air(HeaderSize+4, false) + 300*time.Millisecond + p.slack() + 2*time.Second
}

// askedAgain sends an answer again when the question that it stood for comes
// once more: the asker has not heard it.
func (p *port) askedAgain(f *Frame) bool {
	if t := p.waiting; t != nil && answers(t.f, f) {
		p.waitTm.Stop()
		p.waiting = nil
		t.sturdy = true
		p.enqueue(t)
		return true
	}
	return slices.ContainsFunc(p.q, func(t *txItem) bool { return answers(t.f, f) })
}

// boardFollows says whether a question to a cloud may go without the pause that
// others are left: nothing but our own exchange with the board has been
// on the channel, and nobody else is about, or it has not been long: a
// bulletin may follow the titles, and one short bulletin another.
func (n *Node) boardFollows(cloud Addr) bool {
	b, now := &n.bd, n.L.Now()
	if b.before || b.end.IsZero() || now.Sub(b.end) > boardTail+clearFor {
		return false
	}
	for _, p := range n.ports {
		if p.lastAir.After(b.end.Add(boardTail)) || p.otherAt.After(b.end) {
			return false
		}
	}
	return !n.othersNear(cloud) || b.end.Sub(b.from) < boardTurn
}

// boardTail is how long after an answer our receipt and its acknowledgement
// may still be on the air.
const boardTail = 6 * time.Second

// boardTurn is how long questions and answers may have gone on for another to
// follow at once.
const boardTurn = 7 * time.Second

// holdRelay passes a board frame on for others, later, because mail is moving.
func (n *Node) holdRelay(f *Frame, until time.Time) {
	nh, p, ok := n.nextHop(f.Dst, f.Prev)
	if !ok || n.L.Now().After(until) {
		return
	}
	again := func() { n.holdRelay(f, until) }
	if n.privateMoving() {
		n.after(n.jitter(2000, 5000), again)
		return
	}
	g := *f
	g.Next = nh
	p.enqueue(&txItem{f: &g, prio: prioShort, again: again, hold: n.privateMoving})
}

func (n *Node) pumpJobs(d time.Duration) {
	n.bd.jobTm.Stop()
	n.bd.jobTm = n.after(d, n.nextJob)
}

// nextJob answers one question, if the channel is free of mail.
func (n *Node) nextJob() {
	b := &n.bd
	for len(b.jobs) > 0 && n.L.Now().Sub(b.jobs[0].at) > jobLife {
		b.jobs = b.jobs[1:]
	}
	if len(b.jobs) == 0 || b.busy {
		return
	}
	if n.txOff() || !b.cfg.On {
		b.jobs = nil
		return
	}
	if n.privateMoving() || len(n.xfers) >= maxTransfers {
		n.pumpJobs(n.jitter(2000, 5000))
		return
	}
	j := b.jobs[0]
	b.jobs = b.jobs[1:]
	o := b.own
	small := func(op byte, num uint32) {
		p := binary.BigEndian.AppendUint32([]byte{op}, o.Epoch)
		p = binary.BigEndian.AppendUint32(p, num)
		b.busy = true
		n.boardSend(j.to, p, j.at.Add(jobLife), func(bool) { n.jobEnded() })
	}
	var m *Mail
	if j.op == boAskList {
		if j.n == o.Last {
			small(boNoNews, o.Last)
			return
		}
		m = &Mail{Kind: KindBoardList, From: n.Cfg.Call, To: j.to, Time: n.L.Stamp().Unix(), Body: string(o.list(j.n, n.threadOn, n.L.Stamp()))}
		if _, err := rand.Read(m.ID[:]); err != nil {
			return
		}
		m.Sign(n.Store.Key())
	} else {
		for _, p := range o.Posts {
			if p.N == j.n && n.threadOn(p.thread()) && n.L.Stamp().Before(p.Until) {
				m = p.Mail
			}
		}
		if m == nil {
			small(boNoPost, j.n)
			return
		}
	}
	if n.xfers[m.ID] != nil {
		n.pumpJobs(5 * time.Second)
		return
	}
	b.busy = true
	// It goes the way mail goes, but is kept in no box and tried only now.
	x := &xfer{n: n, it: &Item{Mail: m, Box: Sent, Status: Sending}, target: j.to, board: func(ok bool) {
		if !ok {
			n.logf("%s did not take what it asked for from the bulletin board", j.to)
		}
		n.jobEnded()
	}}
	n.xfers[m.ID] = x
	if _, _, ok := n.nextHop(j.to, None); ok {
		x.begin()
		return
	}
	n.search(j.to, func(ok bool) {
		if x.over {
			return
		}
		if _, _, way := n.nextHop(j.to, None); ok && way {
			x.begin()
			return
		}
		x.end()
	})
}

func (n *Node) jobEnded() {
	n.bd.busy, n.bd.end = false, n.L.Now()
	n.pumpJobs(n.jitter(500, 1500))
}

// ---- the reader's side ----

func (n *Node) loadCopies() {
	n.bd.note, n.bd.noteBad = map[Addr]string{}, map[Addr]bool{}
	var l []*boardCopy
	if n.Store.read(copiesFile, &l) {
		for _, c := range l {
			if c != nil && c.Cloud.Valid() {
				n.bd.copies = append(n.bd.copies, c)
			}
		}
	}
}

func (n *Node) saveCopies() { n.Store.write(copiesFile, n.bd.copies) }

func (n *Node) copyOf(a Addr) *boardCopy {
	for _, c := range n.bd.copies {
		if c.Cloud == a {
			return c
		}
	}
	return nil
}

func (c *boardCopy) post(num uint32) *copyPost {
	for _, p := range c.Posts {
		if p.N == num {
			return p
		}
	}
	return nil
}

// BoardGet asks a cloud for the titles this station does not have.
func (n *Node) BoardGet(cloud Addr) error { return n.ask(cloud, boAskList, 0) }

// BoardRead asks a cloud for the text of one bulletin.
func (n *Node) BoardRead(cloud Addr, num uint32) error {
	c := n.copyOf(cloud)
	if c == nil || c.post(num) == nil {
		return errors.New("That bulletin is no longer listed. Get the titles again.")
	}
	if c.post(num).Have {
		return nil
	}
	return n.ask(cloud, boAskPost, num)
}

func (n *Node) ask(cloud Addr, op byte, num uint32) error {
	switch {
	case !cloud.Valid():
		return errors.New("Enter the callsign of a cloud.")
	case cloud == n.Cfg.Call:
		return errors.New("That is your own board.")
	case n.txOff():
		return errors.New("Transmit is off, so the cloud cannot be asked.")
	}
	for _, a := range n.bd.asks {
		if a.cloud == cloud && a.op == op && a.n == num {
			return nil
		}
	}
	if len(n.bd.asks) >= maxAsks {
		return errors.New("Several questions are already waiting. Let those finish first.")
	}
	delete(n.bd.note, cloud)
	n.bd.asks = append(n.bd.asks, &boardAsk{cloud: cloud, op: op, n: num, at: n.L.Now()})
	if len(n.bd.asks) == 1 {
		n.sendAsk(n.bd.asks[0])
	}
	return nil
}

func (n *Node) currentAsk(cloud Addr) *boardAsk {
	if len(n.bd.asks) > 0 && n.bd.asks[0].cloud == cloud {
		return n.bd.asks[0]
	}
	return nil
}

func (n *Node) sendAsk(a *boardAsk) {
	if a.closed {
		return
	}
	a.tries++
	a.asked = false
	epoch, num := uint32(0), a.n
	if c := n.copyOf(a.cloud); c != nil {
		epoch = c.Epoch
		if a.op == boAskList {
			num = c.Newest
		}
	}
	p := binary.BigEndian.AppendUint32([]byte{a.op}, epoch)
	p = binary.BigEndian.AppendUint32(p, num)
	n.boardSendIf(a.cloud, p, a.at.Add(askLife), func() bool { return a.closed }, func() { a.out = true }, func(ok bool) {
		if a.closed {
			return
		}
		if !ok && a.tries >= 2 {
			n.askDone(a, a.cloud.String()+" could not be reached.", true)
			return
		}
		a.asked = ok
		a.timer.Stop()
		a.timer = n.after(askAgain, func() { n.askLate(a) })
	})
}

// askLate asks once more when no answer has come, unless the answer is
// arriving or the cloud is probably waiting for mail to stop moving.
func (n *Node) askLate(a *boardAsk) {
	switch {
	case a.closed:
	case n.L.Now().Sub(a.at) > askLife:
		n.askDone(a, "No answer from "+a.cloud.String()+". It may have no bulletin board, or be too busy with mail.", true)
	case n.privateMoving():
		a.timer = n.after(n.jitter(8000, 12000), func() { n.askLate(a) })
	case a.tries < 3:
		n.sendAsk(a)
	default:
		n.askDone(a, "No answer from "+a.cloud.String()+". It may have no bulletin board, or be too busy with mail.", true)
	}
}

func (n *Node) askDone(a *boardAsk, note string, bad bool) {
	if a.closed {
		return
	}
	a.closed = true
	a.timer.Stop()
	if note != "" {
		n.bd.note[a.cloud], n.bd.noteBad[a.cloud] = note, bad
	}
	n.bd.end = n.L.Now()
	for i, b := range n.bd.asks {
		if b == a {
			n.bd.asks = append(n.bd.asks[:i:i], n.bd.asks[i+1:]...)
			if i == 0 && len(n.bd.asks) > 0 {
				next := n.bd.asks[0]
				next.at = n.L.Now()
				// Leave room for our answer to the cloud and its own to that.
				wait := n.jitter(2500, 4000)
				if n.boardFollows(next.cloud) {
					wait = n.jitter(20, 100) // it goes when those have
				}
				n.after(wait, func() { n.sendAsk(next) })
			}
			break
		}
	}
}

// boardUnreach hears that a question could not be delivered.
func (n *Node) boardUnreach(dst Addr) {
	if a := n.currentAsk(dst); a != nil && a.asked {
		n.askDone(a, dst.String()+" could not be reached.", true)
	}
}

// keyOf compares a signing key with the one on file, without filing it: a
// bulletin comes by way of somebody else, so it is no introduction.
func (n *Node) keyOf(a Addr, key []byte) string {
	switch old := n.Store.State.Contacts[a.String()]; {
	case a == n.Cfg.Call:
		return "same"
	case old == nil:
		return "new"
	case string(old) == string(key):
		return "same"
	}
	return "changed"
}

func (n *Node) gotList(m *Mail) {
	a := n.currentAsk(m.From)
	if a == nil {
		return // not asked for, or a copy of one already used
	}
	if n.keyOf(m.From, m.Key) == "changed" {
		n.askDone(a, m.From.String()+" signs with a different key than before, so its list was not used. See the Stations screen.", true)
		return
	}
	c := n.copyOf(m.From)
	if c != nil && m.Time < c.Listed {
		return
	}
	r := reader{b: []byte(m.Body)}
	format, whole, epoch, newest := r.u8(), r.u8() == 1, r.u32(), r.u32()
	if r.bad || format != listFormat || !whole && (c == nil || c.Epoch != epoch) {
		n.askDone(a, "The list from "+m.From.String()+" could not be read. It may run a newer version.", true)
		return
	}
	if a.op == boAskPost && c != nil && c.Epoch == epoch {
		return // the last list once more: our answer to it was lost
	}
	next := &boardCopy{Cloud: m.From, Epoch: epoch, Newest: newest, At: n.L.Stamp(), Listed: m.Time}
	if c != nil {
		next.Threads = c.Threads
		if c.Epoch == epoch {
			for _, p := range c.Posts {
				if !whole || p.Have {
					next.Posts = append(next.Posts, p)
				}
			}
		}
	}
	if k := int(r.u8()); k > 0 {
		next.Threads = nil
		for ; k > 0 && !r.bad; k-- {
			id := r.u8()
			next.Threads = append(next.Threads, threadRow{id, strings.ToValidUTF8(string(r.take(int(r.u8()))), "?")})
		}
	}
	listed := map[uint32]bool{}
	fresh := 0
	for len(r.b) > 0 && !r.bad {
		num, thread := r.u32(), r.u8()
		if thread == 0 {
			next.Posts = keepPosts(next.Posts, func(p *copyPost) bool { return p.N != num })
			continue
		}
		p := &copyPost{N: num, Thread: thread, From: r.addr(), Time: int64(r.u32())}
		p.Until = n.L.Stamp().Add(time.Duration(min(r.u8(), MaxPostDays)) * 24 * time.Hour)
		p.Size = int(r.u16())
		p.Title = strings.ToValidUTF8(string(r.take(int(r.u8()))), "?")
		if r.bad {
			break
		}
		listed[num] = true
		if next.post(num) == nil {
			next.Posts = keepPosts(next.Posts, func(q *copyPost) bool {
				if q.From != p.From || q.Time != p.Time || q.Title != p.Title {
					return true
				}
				// Known already under an older number, from before its thread was switched off and on.
				p.Have, p.Body, p.Key = q.Have, q.Body, q.Key
				return false
			})
			if p.From == n.Cfg.Call {
				for _, it := range n.Store.Items {
					if w := it.Mail; it.Box == Sent && w.Kind == KindBulletin && w.To == m.From && w.Time == p.Time && w.Subject == p.Title {
						p.Have, p.Body, p.Key = true, w.Body, "same" // our own, so there is nothing to fetch
					}
				}
			}
			next.Posts = append(next.Posts, p)
			fresh++
		}
	}
	if r.bad {
		n.askDone(a, "The list from "+m.From.String()+" could not be read. It may run a newer version.", true)
		return
	}
	on := map[byte]bool{}
	for _, t := range next.Threads {
		on[t.ID] = true
	}
	next.Posts = keepPosts(next.Posts, func(p *copyPost) bool { return on[p.Thread] && (!whole || listed[p.N]) })
	sort.Slice(next.Posts, func(i, j int) bool { return next.Posts[i].N > next.Posts[j].N })
	count := map[byte]int{}
	next.Posts = keepPosts(next.Posts, func(p *copyPost) bool { count[p.Thread]++; return count[p.Thread] <= postsPerThread })
	b := &n.bd
	rest := []*boardCopy{next}
	for _, o := range b.copies {
		if o.Cloud != m.From && len(rest) < maxCopies {
			rest = append(rest, o)
		}
	}
	b.copies = rest
	n.saveCopies()
	switch fresh {
	case 0:
		n.askDone(a, "Up to date.", false)
	case 1:
		n.askDone(a, "1 new title.", false)
	default:
		n.askDone(a, strconv.Itoa(fresh)+" new titles.", false)
	}
}

func (n *Node) gotPost(cloud Addr, m *Mail) {
	a := n.currentAsk(cloud)
	if a == nil || a.op != boAskPost {
		return
	}
	c := n.copyOf(cloud)
	if c == nil {
		return
	}
	p := c.post(a.n)
	if p == nil || p.Have {
		n.askDone(a, "", false)
		return
	}
	if p.From != m.From || p.Time != m.Time || checkPost(m) != nil {
		return // another bulletin than the one asked for
	}
	// The title and the thread as the author signed them, not as listed.
	p.Have, p.Body, p.Title, p.Size, p.Key = true, m.Body, m.Subject, len(m.Body), n.keyOf(m.From, m.Key)
	n.saveCopies()
	n.askDone(a, "", false)
}

// ---- the author's side ----

// BoardPost signs a bulletin and sends it to a cloud, or puts it on our own board.
func (n *Node) BoardPost(cloud Addr, thread byte, days int, title, body string) error {
	m := &Mail{Kind: KindBulletin, To: cloud, Subject: strings.TrimSpace(title), Body: body}
	if !utf8.ValidString(title) || !utf8.ValidString(body) {
		return errors.New("The bulletin has characters that cannot be sent.")
	}
	if err := checkPost(m); err != nil {
		return err
	}
	if days < 1 || days > MaxPostDays {
		return errors.New("A bulletin can stay up for 1 to 30 days.")
	}
	m.Ref[0], m.Ref[1] = thread, byte(days)
	if cloud == n.Cfg.Call {
		if !n.threadOn(thread) {
			return errors.New("Choose a thread that is on.")
		}
		return n.boardOwn(m)
	}
	c := n.copyOf(cloud)
	ok := false
	if c != nil {
		for _, t := range c.Threads {
			ok = ok || t.ID == thread
		}
	}
	if !ok {
		return errors.New("Get the titles from that cloud first, then choose one of its threads.")
	}
	_, err := n.post(m)
	return err
}

func (n *Node) boardOwn(m *Mail) error {
	if _, err := rand.Read(m.ID[:]); err != nil {
		return err
	}
	m.From, m.Time = n.Cfg.Call, n.L.Stamp().Unix()
	m.Sign(n.Store.Key())
	if n.boardTake(m) != stAccepted {
		return errors.New("The bulletin could not be saved.")
	}
	return nil
}

// BoardWithdraw takes back a bulletin this station wrote.
func (n *Node) BoardWithdraw(id MailID) error {
	it := n.Store.Items[id]
	if it == nil || it.Box != Sent || it.Mail.Kind != KindBulletin {
		return errors.New("That bulletin is no longer here.")
	}
	x := n.xfers[id]
	if it.Status == Expired && !it.Withdrawn || it.pending() && x == nil && len(it.Steps) <= 1 {
		// It never left this computer.
		it.retry.Stop()
		n.Store.Remove(id)
		return nil
	}
	if it.Withdrawn {
		return nil
	}
	if x != nil {
		x.end()
	}
	if it.pending() {
		it.Status = Expired // stop sending it; some of it may have arrived
	}
	it.Withdrawn = true
	if err := n.Store.Save(it); err != nil {
		return err
	}
	_, err := n.post(&Mail{Kind: KindWithdraw, To: it.Mail.To, Ref: id})
	return err
}

// ---- for the screens ----

type BoardPostView struct {
	N      uint32 `json:"n"`
	Thread byte   `json:"thread"`
	From   Addr   `json:"from"`
	Time   int64  `json:"time"`
	Days   int    `json:"days"` // left before it expires
	Size   int    `json:"size"`
	Title  string `json:"title"`
	Have   bool   `json:"have"`
	Body   string `json:"body"`
	Key    string `json:"key"`
	Asked  bool   `json:"asked"` // its text has been asked for
}

type BoardView struct {
	Cloud   Addr            `json:"cloud"`
	Own     bool            `json:"own"`
	Ago     int             `json:"ago"` // since the titles were last fetched
	Threads []threadRow     `json:"threads"`
	Posts   []BoardPostView `json:"posts"` // newest first
}

type BoardWaiting struct {
	ID     MailID `json:"id"`
	From   Addr   `json:"from"`
	Thread byte   `json:"thread"`
	Time   int64  `json:"time"`
	Title  string `json:"title"`
	Body   string `json:"body"`
	Why    string `json:"why"` // first or changed
}

type BoardMine struct {
	ID        MailID `json:"id"`
	Cloud     Addr   `json:"cloud"`
	Time      int64  `json:"time"`
	Title     string `json:"title"`
	Status    Status `json:"status"`
	HeldAt    Addr   `json:"heldAt"`
	Step      string `json:"step"`
	Withdrawn bool   `json:"withdrawn"`
}

type BoardsView struct {
	Boards  []BoardView     `json:"boards"`
	Asking  Addr            `json:"asking"` // the cloud being asked now
	Titles  bool            `json:"titles"` // for its titles, not a bulletin
	Sent    bool            `json:"sent"`   // the question has gone out
	Notes   map[string]Note `json:"notes"`
	Mine    []BoardMine     `json:"mine"`
	Waiting []BoardWaiting  `json:"waiting"`
	Blocked []string        `json:"blocked"`
}

type Note struct {
	Text string `json:"text"`
	Bad  bool   `json:"bad"`
}

func (n *Node) Boards() BoardsView {
	b, now := &n.bd, n.L.Stamp()
	v := BoardsView{Boards: []BoardView{}, Notes: map[string]Note{}, Mine: []BoardMine{}, Waiting: []BoardWaiting{}, Blocked: []string{}}
	left := func(t time.Time) int { return max(0, int((t.Sub(now)+24*time.Hour-1)/(24*time.Hour))) }
	if o := b.own; o != nil {
		if b.cfg.On {
			w := BoardView{Cloud: n.Cfg.Call, Own: true, Threads: []threadRow{}, Posts: []BoardPostView{}}
			for i, t := range b.cfg.Threads {
				if t.On {
					w.Threads = append(w.Threads, threadRow{byte(i + 1), t.Name})
				}
			}
			for i := len(o.Posts) - 1; i >= 0; i-- {
				if p := o.Posts[i]; n.threadOn(p.thread()) && now.Before(p.Until) {
					w.Posts = append(w.Posts, BoardPostView{N: p.N, Thread: p.thread(), From: p.Mail.From, Time: p.Mail.Time, Days: left(p.Until),
						Size: len(p.Mail.Body), Title: p.Mail.Subject, Have: true, Body: p.Mail.Body, Key: n.keyOf(p.Mail.From, p.Mail.Key)})
				}
			}
			v.Boards = append(v.Boards, w)
		}
		for _, m := range o.Pending {
			why := "first"
			if k := o.Approved[m.From.String()]; k != nil && string(k) != string(m.Key) {
				why = "changed"
			}
			v.Waiting = append(v.Waiting, BoardWaiting{m.ID, m.From, m.Ref[0], m.Time, m.Subject, m.Body, why})
		}
		for c := range o.Blocked {
			v.Blocked = append(v.Blocked, c)
		}
		sort.Strings(v.Blocked)
	}
	asked := map[Addr]map[uint32]bool{}
	for i, a := range b.asks {
		if i == 0 {
			v.Asking, v.Titles, v.Sent = a.cloud, a.op == boAskList, a.asked || a.out
		}
		if a.op == boAskPost {
			if asked[a.cloud] == nil {
				asked[a.cloud] = map[uint32]bool{}
			}
			asked[a.cloud][a.n] = true
		}
	}
	for _, c := range b.copies {
		w := BoardView{Cloud: c.Cloud, Ago: int(now.Sub(c.At).Seconds()), Threads: append([]threadRow{}, c.Threads...), Posts: []BoardPostView{}}
		for _, p := range c.Posts {
			if now.Before(p.Until) {
				w.Posts = append(w.Posts, BoardPostView{p.N, p.Thread, p.From, p.Time, left(p.Until), p.Size, p.Title, p.Have, p.Body, p.Key, asked[c.Cloud][p.N]})
			}
		}
		v.Boards = append(v.Boards, w)
	}
	for a, t := range b.note {
		if t != "" {
			v.Notes[a.String()] = Note{t, b.noteBad[a]}
		}
	}
	for _, it := range n.Store.List(Sent) {
		if it.Mail.Kind == KindBulletin {
			step := ""
			if k := len(it.Steps); k > 0 {
				step = it.Steps[k-1].Text
			}
			v.Mine = append(v.Mine, BoardMine{it.Mail.ID, it.Mail.To, it.Mail.Time, it.Mail.Subject, it.Status, it.HeldAt, step, it.Withdrawn})
		}
	}
	return v
}

// BoardAsBefore makes this station's board work as versions before 0.3.30 do. For tests.
func (n *Node) BoardAsBefore() { n.bd.before = true }
