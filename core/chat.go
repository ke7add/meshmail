package core

import (
	"encoding/binary"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Live keyboard chat: what one person types, everyone in reach reads at once,
// like a net or a round table. A line is one signed frame to everyone. Clouds
// pass it on for a hop or two, as they do a position report. It is not mail:
// nobody holds it for a station that is off, and one that comes too late is
// not sent at all.
//
// The link does not acknowledge a frame to everyone, so the chat does it
// itself. While the company is small, each station in it says which lines it
// has got, and a line that somebody has not got goes once more. In a larger
// one that would fill the channel, so there a station says so only along with
// its own next line.
//
// Versions before this one leave the frames alone: they neither show them nor
// pass them on.

const (
	MaxChat     = 200 // characters in a line
	maxChatSize = 300 // and bytes, so that it fits the sturdy full-size frame with all it may carry
	ChatHops    = 3   // the usual hop limit: our own transmission and two clouds, ours and that of whoever hears only another
	MaxChatHops = 4   // a cloud passes nothing on further than this

	chatKeep    = 200 // lines kept
	chatFew     = 3   // others in the chat up to which each says what it has got
	chatGone    = 30 * time.Minute
	chatAway    = 10 * time.Minute // no screen has been open for this long: nobody is reading
	chatLate    = 3 * time.Minute  // a line older than this is not asked about or sent again
	chatRelays  = 12               // frames a minute passed on for one station
	chatPatient = 8 * time.Second  // a line waits this long for mail to stop moving, and then goes between its pieces as a short message does
	chatStale   = 2 * time.Minute  // one still waiting then is given up, and its writer told
	chatWaiting = 4                // own lines that may wait for the channel
	chatNoWord  = 20 * time.Second // one that went out between two others' mail goes again if nobody at all has said so by then
	chatUnsaid  = 50 * time.Second // a line that went along with mail goes again if the other end has not said by then that it came
	chatYield   = 40 * time.Second // a line gives way to receipts until it is this old
	chatListed  = 4                // lines named in one receipt that goes along with a line
	chatAlone   = 8                // and in one that goes by itself

	// A modem takes about a second to tell that another station has keyed up.
	chatTurn   = 2200 * time.Millisecond // between one station's turn to say what it has got and the next one's
	chatPassIn = 1500 * time.Millisecond // a cloud starts to pass a frame on within this
	chatQuiet  = 6 * time.Second         // no word at all of a line for this long, besides its time on the air: it met another frame
)

// What a chat frame is. The first byte says, and the second holds the room in
// its low half, 0 for now, and the hop limit it set out with in the high half.
// A cloud passes on kinds and rooms it does not know.
const (
	chatLine = 1 // number (4 bytes, from the sender's clock), receipts after their count, text
	chatGot  = 2 // receipts after their count: for each, the station and the number of its line
	chatHere = 3 // flags: 1 asks who else is here
	chatLeft = 4
)

const chatFile = "chat.json"

type ChatConfig struct {
	Hops int  `json:"hops"`
	HF   bool `json:"hf"` // also send, and as a cloud pass on, by HF when there are other radios
}

func (c ChatConfig) Check() error {
	if c.Hops < 1 || c.Hops > MaxChatHops {
		return errors.New("A chat line may take 1 to 4 hops.")
	}
	return nil
}

// ChatLine is one line, as kept and as shown.
type ChatLine struct {
	N      uint64    `json:"n"` // counts up, in the order they came
	From   Addr      `json:"from"`
	Num    uint32    `json:"num"`
	At     time.Time `json:"at"` // when it was written or came in, by this computer's clock
	Text   string    `json:"text"`
	Mine   bool      `json:"mine"`
	Status string    `json:"status"`           // for our own: waiting, sent, again (sent a second time), failed
	Passed Addr      `json:"passed"`           // the cloud first heard passing it on
	Heard  []Addr    `json:"heard"`            // who has said they got it
	Idle   []Addr    `json:"idle,omitempty"`   // and of those, the ones with nobody at the screen
	NewKey []Addr    `json:"newKey,omitempty"` // and the ones whose word for it came under a key that is not accepted
	Key    string    `json:"key"`              // empty: signed with the key known for its sender; new: that key is not known yet; changed: it is another

	wrote  time.Time // on the loop's clock
	tries  int       // times it has gone out
	behind bool      // mail was moving when it was last looked at
	wanted []Addr    // who was expected to say they got it
	net    int       // where it stands in a net, see net.go
	packs  []byte    // the leader's packs it was in
	id     uint32    // of the frame it last went in
	went   time.Time // when it last went out beside mail
	due    bool      // it is waiting to go again
	named  bool      // the leader has it and does not pass it on, see netName
	rode   bool      // it last went along with mail, where it can meet nothing
}

type chatRef struct {
	from Addr
	num  uint32
}

type chatOwed struct {
	hops int // how far the line came, and so how far the receipt has to go
	at   time.Time
}

type chatter struct {
	acks   bool // reads in an acknowledgement which lines have come
	at     time.Time
	came   time.Time // when it came in, or was first heard of
	knows  bool      // it has said that it got a line of ours
	missed int       // own lines in a row it did not say it got
}

type chat struct {
	cfg     ChatConfig
	in      bool
	looked  time.Time
	lines   []*ChatLine
	last    uint64
	loaded  bool
	num     uint32
	who     map[Addr]*chatter
	owed    map[chatRef]chatOwed
	owedTm  *Timer
	turnAt  time.Time // when our own turn to say what we have got comes
	clearAt time.Time // and when everyone's turns are over
	hereTm  *Timer
	hereAt  time.Time
	spoke   int                  // own lines sent: a word of greeting still waiting then is dropped
	keyAt   time.Time            // when our key last went along
	keyDue  bool                 // someone has come since
	lineAt  time.Time            // when a line last went out or came in
	passed  map[Addr][]time.Time // what was passed on for each station lately
	noRelay int                  // own lines in a row that no cloud was heard passing on
	net     chatNet
	duo     chatDuo
	speed   chatSpeed
	since   time.Time // when this station joined
}

// CleanChat makes one line of what was typed or received: no line breaks, no
// control characters, and nothing that turns the direction of text around.
func CleanChat(s string) string {
	s = strings.Map(func(r rune) rune {
		switch {
		case unicode.IsSpace(r):
			return ' '
		case unicode.IsControl(r), r == utf8.RuneError, r >= 0x202A && r <= 0x202E, r >= 0x2066 && r <= 0x2069:
			return -1
		}
		return r
	}, strings.ToValidUTF8(s, ""))
	return strings.TrimSpace(s)
}

func (n *Node) chatLoad() {
	c := &n.ct
	if c.loaded {
		return
	}
	c.loaded = true
	c.who, c.owed, c.passed = map[Addr]*chatter{}, map[chatRef]chatOwed{}, map[Addr][]time.Time{}
	c.net.start(byte(n.L.Now().Unix()))
	if c.cfg.Hops == 0 {
		c.cfg.Hops = ChatHops
	}
	var in []*ChatLine
	if n.Store.read(chatFile, &in) {
		for _, l := range in {
			if l == nil || !l.From.Valid() {
				continue
			}
			if l.Status == "waiting" {
				l.Status = "failed" // it was still waiting when the station stopped
			}
			c.lines = append(c.lines, l)
			c.last = max(c.last, l.N)
		}
	}
}

func (n *Node) chatSave() { n.Store.write(chatFile, n.ct.lines) }

// SetChat says how far this station's lines go, and whether by HF too.
func (n *Node) SetChat(c ChatConfig) {
	n.chatLoad()
	c.Hops = max(1, min(c.Hops, MaxChatHops))
	n.ct.cfg = c
}

// ChatJoin comes into the chat and asks who is there; quiet does not ask, for
// a station that was in it before a restart.
func (n *Node) ChatJoin(quiet bool) {
	n.chatLoad()
	c := &n.ct
	c.looked = n.L.Now()
	if c.in {
		return
	}
	c.in, c.since = true, n.L.Now()
	if !quiet {
		n.chatSayHere(n.jitter(100, 4000), true)
		n.netRollSoon(6 * time.Second)
	}
}

// ChatLeave goes out of it and tells the others.
func (n *Node) ChatLeave() {
	n.chatLoad()
	c := &n.ct
	if !c.in {
		return
	}
	c.in = false
	c.owedTm.Stop()
	c.hereTm.Stop()
	c.owed = map[chatRef]chatOwed{}
	if len(c.who) > 0 {
		n.chatNotice(chatLeft, nil, c.cfg.Hops, n.L.Now().Add(time.Minute), nil)
	}
}

// ChatLook notes that someone has a screen open. With none open for a while
// the station says that it has got a line only as chatSays tells.
func (n *Node) ChatLook() {
	if n.ct.in {
		n.ct.looked = n.L.Now()
	}
}

func (n *Node) chatAttended() bool {
	return n.ct.in && (n.OnChat != nil || n.L.Now().Sub(n.ct.looked) < chatAway)
}

// chatSays says whether this station tells that a line has come. With nobody at
// the screen it does so only for the one other in the chat, who would send the
// line again and again for want of a word; chatIdle then says how it is.
func (n *Node) chatSays() bool {
	return n.chatAttended() || n.ct.in && len(n.chatOthers()) == 1
}

func (n *Node) chatIdle() byte {
	if n.chatAttended() {
		return 0
	}
	return gotIdle
}

// ChatSend sends a line to everyone in reach.
func (n *Node) ChatSend(text string) error {
	n.chatLoad()
	c := &n.ct
	text = CleanChat(text)
	switch {
	case text == "":
		return errors.New("Type something first.")
	case utf8.RuneCountInString(text) > MaxChat || len(text) > maxChatSize:
		return errors.New("That is too long for one line. Send it as two, or write a message.")
	case len(n.chatPorts(false)) == 0:
		return errors.New("Transmit is off, so the line cannot go out. Chat is live and does not wait.")
	}
	waiting := 0
	for _, l := range c.lines {
		if l.Mine && l.Status == "waiting" {
			waiting++
		}
	}
	if waiting >= chatWaiting {
		return errors.New("The channel is busy and your last lines are still waiting. Give them a moment.")
	}
	n.ChatJoin(true)
	now := n.L.Now()
	// A number counts up even over a restart or a clock set back.
	c.num = max(c.num+1, n.stamp())
	l := &ChatLine{From: n.Cfg.Call, Num: c.num, Text: text, Mine: true, Status: "waiting", Heard: []Addr{}, wrote: now}
	if len(n.chatOthers()) <= chatFew {
		for a, w := range c.who {
			if w.missed < 2 {
				l.wanted = append(l.wanted, a)
			}
		}
	}
	n.chatKeepLine(l)
	c.lineAt = now
	n.chatTransmit(l, false)
	return nil
}

// ChatClear empties the page on this computer.
func (n *Node) ChatClear() {
	n.chatLoad()
	n.ct.lines = slices.DeleteFunc(n.ct.lines, func(l *ChatLine) bool { return l.Status != "waiting" })
	n.chatSave()
}

func (n *Node) chatKeepLine(l *ChatLine) {
	c := &n.ct
	c.last++
	l.N, l.At = c.last, n.L.Stamp()
	c.lines = append(c.lines, l)
	if len(c.lines) > chatKeep {
		c.lines = append([]*ChatLine(nil), c.lines[len(c.lines)-chatKeep:]...)
	}
	n.chatSave()
}

// chatPorts are the radios a chat frame goes out on. HF is slow and heard far
// away, so a station that has another radio uses it for chat only if told to,
// and nothing is ever passed on there otherwise.
func (n *Node) chatPorts(relay bool) []*port {
	var out, far []*port
	for _, p := range n.ports {
		switch {
		case p.mute():
		case p.longRange() && !n.ct.cfg.HF:
			far = append(far, p)
		default:
			out = append(out, p)
		}
	}
	if len(out) == 0 && !relay && len(far) == len(n.ports) {
		return far // it has nothing else
	}
	return out
}

func (n *Node) chatHead(kind byte, hops int) []byte { return []byte{kind, byte(hops << 4)} }

// chatOwing takes the receipts that are due, and how far they have to go.
func (n *Node) chatOwing(most int) (b []byte, hops int, refs []chatRef) {
	c, now := &n.ct, n.L.Now()
	for r, o := range c.owed {
		if now.Sub(o.at) > chatLate {
			delete(c.owed, r)
			continue
		}
		refs = append(refs, r)
	}
	slices.SortFunc(refs, func(a, b chatRef) int { return c.owed[a].at.Compare(c.owed[b].at) })
	refs = refs[max(0, len(refs)-most):] // the newest matter most
	b = []byte{byte(len(refs))}
	for _, r := range refs {
		b = append(b, r.from[:]...)
		b = binary.BigEndian.AppendUint32(b, r.num)
		hops = max(hops, c.owed[r].hops)
	}
	return b, hops, refs
}

func (n *Node) chatTransmit(l *ChatLine, again bool) {
	c := &n.ct
	l.due = l.due || again
	if n.netOwn(l) {
		l.due = false
		return
	}
	// While the others are saying what they have got, a line waits for its
	// station's own turn, and takes the place of the receipt it carries.
	// Started at any other moment it would meet one of theirs. What goes
	// along with mail can meet nothing.
	if now := n.L.Now(); !slices.ContainsFunc(n.chatPorts(false), func(p *port) bool { return p.rideSoon() || p.between() }) && now.Sub(l.wrote) < chatYield && len(n.chatOthers()) <= chatFew {
		at := c.clearAt
		if len(c.owed) > 0 {
			at = c.turnAt.Add(-50 * time.Millisecond) // ahead of the receipt
		}
		if at.After(now) {
			n.after(at.Sub(now), func() { n.chatTransmit(l, again) })
			return
		}
	}
	got, hops, _ := n.chatOwing(chatListed)
	if n.netPort() != nil {
		if self := n.netSelf(false); again || got[0] > 0 || !n.netBare(l, self) {
			got = n.netMark(got, self, again)
		}
	}
	c.owed = map[chatRef]chatOwed{} // they go along with this line
	c.owedTm.Stop()
	hops = max(hops, c.cfg.Hops)
	b := n.chatHead(chatLine, hops)
	b = binary.BigEndian.AppendUint32(b, l.Num)
	b = append(append(b, got...), l.Text...)
	ports := n.chatPorts(false)
	if len(ports) == 0 {
		l.due = false
		if !again {
			l.Status = "failed"
			n.chatSave()
		}
		return
	}
	c.hereTm.Stop() // a line shows as well that we are here
	c.hereAt = n.L.Now()
	c.spoke++
	f := &Frame{Type: TChat, Hops: byte(hops), Next: Everyone, Src: n.Cfg.Call, Dst: Everyone, ID: n.newID(), Payload: b, full: l.tries >= 2}
	l.id = f.ID
	left, out := len(ports), false
	var air time.Duration
	for _, p := range ports {
		air = max(air, p.chatAir(len(f.Payload)+sigWithKey))
		p.chatSendLine(n.L.Now(), chatPatient, chatStale, func() *Frame {
			g := *f
			n.chatSeal(&g, ports, again) // only now, so that the wait does not make it look old
			return &g
		}, func(ok bool) {
			if ok && !out {
				l.tries++
			}
			if ok && !p.runs() {
				p.chatRoom(byte(hops))
				// Those who got it are about to say so.
				w := time.Duration(1+len(n.chatOthers())) * chatTurn
				if hops > 1 && n.chatCloud() {
					w += chatPassIn + p.chatAir(len(f.Payload))
				}
				c.clearAt = n.L.Now().Add(w)
				if t := n.L.Now().Add(chatQuiet + p.chatAir(len(f.Payload))); t.After(p.hold) {
					p.hold = t
				}
			}
			out = out || ok
			if left--; left > 0 {
				return
			}
			l.due, l.went, l.rode = false, n.L.Now(), p.runs()
			switch {
			case again && out:
				l.Status = "again"
				n.after(chatQuiet+air, func() { n.chatCheck(l, true) })
			case out:
				l.Status = "sent"
				n.after(chatQuiet+air, func() { n.chatCheck(l, false) })
			case !again:
				l.Status = "failed"
			}
			n.chatSave()
		})
	}
}

// chatSendLine puts a line, or one being passed on, in the queue. It first
// waits a while for mail to stop moving, then goes between the pieces as a
// short message would: a long message must not silence everyone. One that is
// still here after the longest wait is dropped.
func (p *port) chatSendLine(since time.Time, patient, longest time.Duration, sealed func() *Frame, done func(bool)) {
	n := p.n
	if p.between() {
		patient = 0 // the mail is between others, who leave a gap for this
	}
	hold := func() bool {
		waited := n.L.Now().Sub(since)
		return waited > longest || waited < patient && n.mailOpen()
	}
	later := func() {
		if n.L.Now().Sub(since) > longest {
			done(false)
			return
		}
		n.after(n.jitter(2000, 5000), func() { p.chatSendLine(since, patient, longest, sealed, done) })
	}
	if p.rideSoon() && n.L.Now().Sub(since) <= longest {
		t := &txItem{f: sealed(), prio: prioShort, done: done}
		p.ride(t, func() { p.enqueue(t) }) // the message is over, so the channel is free
		return
	}
	if hold() {
		later()
		return
	}
	p.enqueue(&txItem{f: sealed(), prio: prioShort, hold: hold, again: later, done: done})
}

// chatRoom keeps this station quiet after a chat frame that a cloud will pass
// on, until the cloud has keyed up and the modem has noticed.
func (p *port) chatRoom(hops byte) {
	if hops > 1 && !p.n.isRepeater() && p.n.chatCloud() && !p.mailWith(p.n.home) {
		p.setNav(p.n.L.Now().Add(chatPassIn + chatTurn))
	}
}

// chatCloud says whether this station leans on a cloud, which passes chat on.
// One of an older version never does, so it is not counted on for long.
func (n *Node) chatCloud() bool {
	return n.home != None && n.up(n.home) && n.ct.noRelay <= 2
}

// chatByCloud says whether our cloud is sure to pass a line on when it gets it.
// Where stations hear only the cloud they meet often, and a line that it has
// not passed on never got there.
func (n *Node) chatByCloud() bool {
	return n.ct.cfg.Hops > 1 && n.home != None && n.up(n.home) && n.ct.net.frees[n.home] && n.netPort() != nil
}

// chatCheck looks whether a line has reached those it should have, and if not
// sends it once more. It looks twice: early on for a line of which nothing at
// all has been heard, which most likely met another frame, and then when
// everyone has had time to answer. A line goes a third time only if still
// nobody at all has been heard of.
func (n *Node) chatCheck(l *ChatLine, last bool) {
	c, now := &n.ct, n.L.Now()
	if now.Sub(l.wrote) > chatLate || l.net == netTaken || l.net == netWaits || l.due {
		return
	}
	for _, p := range n.ports {
		if (p.groupSoon() || p.mailWith(Everyone)) && now.Sub(l.wrote) < chatStale {
			l.behind = true
			n.after(n.jitter(4000, 7000), func() { n.chatCheck(l, last) }) // the next answers say who has it: see unsaid
			return
		}
		if n.mailInWay(p) {
			l.behind = true
			if l.tries == 1 && l.Passed == None && len(l.Heard) == 0 && (len(l.wanted) > 0 || n.ackersAbout() && n.chatLeisure()) && now.Sub(l.wrote) > chatNoWord && p.between() {
				n.chatTransmit(l, true) // not a word from anyone
				return
			}
			if l.tries < 4 && !l.rode && l.Passed == None && len(l.Heard) == 0 && now.Sub(l.went) > chatNoWord && p.rideSoon() {
				n.chatTransmit(l, true) // it met another, most likely; this time it goes along with the mail
				return
			}
			if l.tries == 1 && now.Sub(l.wrote) > chatUnsaid && slices.ContainsFunc(l.wanted, func(a Addr) bool {
				with := func(q *port) bool { return q.mailWith(a) } // on whichever radio the mail goes
				return !slices.Contains(l.Heard, a) && slices.ContainsFunc(n.ports, with) && n.longMail(a)
			}) {
				n.chatTransmit(l, true) // its answers come along with the mail as well, and none did
				return
			}
			n.after(n.jitter(4000, 7000), func() { n.chatCheck(l, last) }) // the answers wait for the mail too
			return
		}
		if p.m.Busy() {
			n.after(n.jitter(1000, 2000), func() { n.chatCheck(l, last) }) // that may be one
			return
		}
	}
	if l.behind {
		// The mail has just stopped. Answers that found no place beside it
		// come now, and sending the line again would run into them.
		l.behind = false
		n.after(n.jitter(8000, 12000), func() { n.chatCheck(l, last) })
		return
	}
	if l.Passed == None && len(l.Heard) == 0 {
		c.net.unled++
	}
	quiet, missing := l.Passed == None && len(l.Heard) == 0, false
	for _, a := range l.wanted {
		if c.who[a] != nil && !slices.Contains(l.Heard, a) {
			missing = true
		}
	}
	if quiet && c.cfg.Hops > 1 && n.chatCloud() {
		missing = true // the cloud should have passed it on
		if l.tries == 1 {
			c.noRelay++
		}
	}
	if len(n.chatOthers()) >= 2 && n.netAble() && n.netLed() && l.tries < 4 && n.netPort().lastMail.Before(l.wrote.Add(-40*time.Second)) {
		n.chatTransmit(l, true) // whoever leads would have said that it has the line
		return
	}
	switch {
	case missing && (l.tries == 1 && (quiet || last) || l.tries == 2 && quiet) || quiet && l.tries < 5 && n.chatByCloud() && now.Sub(l.wrote) < chatStale:
		n.chatTransmit(l, true)
	case last:
		n.after(25*time.Second, func() { n.chatSettle(l) })
	default:
		n.after(12*time.Second, func() { n.chatCheck(l, true) })
	}
}

// chatSettle notes who never said that they got a line, so that one who has
// gone without a word does not make every line go twice.
func (n *Node) chatSettle(l *ChatLine) {
	for _, a := range l.wanted {
		if w := n.ct.who[a]; w != nil && !slices.Contains(l.Heard, a) {
			w.missed++
		}
	}
	l.wanted = nil
}

// chatSeal signs a frame. Whoever has just come may not have our key, so it
// goes along when that costs no air time, or has to. force sends it anyway:
// a line that was not heard may have been refused for want of it.
func (n *Node) chatSeal(f *Frame, ports []*port, force bool) {
	c, now := &n.ct, n.L.Now()
	bare := len(f.Payload) + sigPlain
	with := force || c.keyDue || c.keyAt.IsZero() || now.Sub(c.keyAt) > 10*time.Minute
	if !with {
		with = true
		for _, p := range ports {
			if p.chatAir(bare+sigWithKey-sigPlain) > p.chatAir(bare) {
				with = false
			}
		}
	}
	if with {
		c.keyAt, c.keyDue = now, false
	}
	n.sealWith(f, with)
}

// chatNotice sends what is not a line. It keeps out of the way of mail, and
// is dropped if that takes too long. again is called in place of a wait, to
// make it afresh.
func (n *Node) chatNotice(kind byte, body []byte, hops int, until time.Time, again func()) {
	ports := n.chatPorts(false)
	if len(ports) == 0 {
		return
	}
	spoke := n.ct.spoke
	stale := func() bool { return kind == chatHere && n.ct.spoke != spoke }
	retry := func() {
		if stale() {
			return
		}
		if again != nil {
			again()
		} else if n.L.Now().Before(until) {
			n.after(n.jitter(6000, 10000), func() {
				if !stale() {
					n.chatNotice(kind, body, hops, until, nil)
				}
			})
		}
	}
	if p := ports[0]; kind == chatGot && len(ports) == 1 && p.rideSoon() {
		f := &Frame{Type: TChat, Hops: byte(hops), Next: Everyone, Src: n.Cfg.Call, Dst: Everyone, ID: n.newID(), Payload: append(n.chatHead(kind, hops), body...)}
		n.chatSeal(f, ports, false)
		p.ride(&txItem{f: f, prio: prioBulk}, retry)
		return
	}
	gaps := kind == chatGot && len(ports) == 1 && ports[0].between() // it goes where two others leave room
	for _, p := range ports {
		if n.mailInWay(p) && !gaps {
			retry()
			return
		}
	}
	f := &Frame{Type: TChat, Hops: byte(hops), Next: Everyone, Src: n.Cfg.Call, Dst: Everyone, ID: n.newID(), Payload: append(n.chatHead(kind, hops), body...)}
	n.chatSeal(f, ports, kind == chatHere)
	for _, p := range ports {
		g := *f
		p.enqueue(&txItem{f: &g, prio: prioBulk, again: retry, timed: kind == chatGot, hold: func() bool { return stale() || n.netQuiet() || n.mailInWay(p) && !(gaps && p.between()) }})
	}
}

// chatSayHere tells the others that this station is in the chat.
func (n *Node) chatSayHere(d time.Duration, ask bool) {
	c := &n.ct
	c.hereTm.Stop()
	c.hereTm = n.after(d, func() {
		flags := n.saysBrief(hereBrief)
		if ask {
			flags |= 1
		}
		if n.netPort() != nil {
			flags |= 2
			if n.ct.net.roll && n.isRepeater() {
				flags |= hereFree
			}
		}
		if c.in {
			c.hereAt = n.L.Now()
			if ask {
				c.speed.calledAt = n.L.Now()
			}
			n.chatNotice(chatHere, []byte{flags | hereAcks, n.chatWord()}, c.cfg.Hops, n.L.Now().Add(2*time.Minute), nil)
		}
	})
}

// chatOwe says later that a line has arrived, unless a line of our own says so first.
func (n *Node) chatOwe(r chatRef, hops int, d time.Duration) {
	c := &n.ct
	c.owed[r] = chatOwed{hops, n.L.Now()}
	if len(n.chatOthers()) > chatFew {
		return // along with our own next line only
	}
	n.chatGiveIn(r.from, d)
}

// chatGiveIn sets when this station says what it has got: after the time
// given, in its turn among those in the chat, so that two do not start at once.
func (n *Node) chatGiveIn(from Addr, d time.Duration) {
	c := &n.ct
	turn, more := 0, 0
	for _, a := range n.chatOthers() {
		if a == from {
			continue
		}
		more++
		if a.String() < n.Cfg.Call.String() {
			turn++
		}
	}
	if n.netCrowd() > more+1 && c.net.known[n.home] {
		// Others hear our cloud and not us. It is about to give turns.
		turn = n.rng.Intn(2 * n.netCrowd())
	} else if more == 0 {
		// There may be someone who has not been heard yet, and which
		// takes itself for the only one as well.
		turn = n.rng.Intn(3)
	}
	wait := d + time.Duration(turn)*chatTurn + n.jitter(0, 300)
	c.turnAt = n.L.Now().Add(wait)
	c.clearAt = n.L.Now().Add(d + time.Duration(1+max(more, 1))*chatTurn)
	if n.netLed() && c.net.host != from && !n.netMail(n.netPort()) {
		wait += netFirst // the one who leads says it first, and then this need not
	}
	c.owedTm.Stop()
	c.owedTm = n.after(wait, n.chatGive)
}

func (n *Node) chatGive() {
	c := &n.ct
	b, hops, refs := n.chatOwing(chatAlone)
	if len(refs) == 0 || !n.chatSays() {
		return
	}
	for _, p := range n.ports {
		for _, t := range slices.Concat(p.q, p.rides) {
			if f := t.f; f.Type == TChat && f.Src == n.Cfg.Call && f.Payload[0] == chatGot {
				// One is still waiting for the channel. What has come since
				// goes together in the next, not in a row of them.
				c.owedTm.Stop()
				c.owedTm = n.after(n.jitter(1500, 3000), n.chatGive)
				return
			}
		}
	}
	// While mail moves, an acknowledgement names them, or a few go together.
	if n.ackSoon(refs) || len(refs) < 3 && n.L.Now().Sub(c.owed[refs[0]].at) < gotWait && slices.ContainsFunc(n.ports, (*port).rideSoon) {
		c.owedTm.Stop()
		c.owedTm = n.after(n.jitter(1500, 3000), n.chatGive)
		return
	}
	was := c.owed
	c.owed = map[chatRef]chatOwed{}
	reads := n.saysBrief(gotBrief) | n.chatIdle()
	if n.netPort() != nil {
		reads |= 1 | gotFree // it reads packs
	}
	b = append(b, reads, n.chatWord()) // older versions leave what follows the receipts alone
	n.chatNotice(chatGot, b, hops, time.Time{}, func() {
		for _, r := range refs {
			if _, ok := c.owed[r]; !ok {
				c.owed[r] = was[r]
			}
		}
		c.owedTm.Stop()
		c.owedTm = n.after(n.jitter(4000, 9000), n.chatGive)
	})
}

// chatOthers lists the stations in the chat besides this one.
func (n *Node) chatOthers() []Addr {
	var out []Addr
	for a, w := range n.ct.who {
		if n.L.Now().Sub(w.at) > chatGone {
			delete(n.ct.who, a)
			continue
		}
		out = append(out, a)
	}
	slices.SortFunc(out, func(a, b Addr) int { return strings.Compare(a.String(), b.String()) })
	return out
}

// chatEcho is called for a chat frame of our own heard from someone else: a
// cloud has passed it on.
func (n *Node) chatEcho(f *Frame) {
	n.chatLoad()
	if len(f.Payload) < 6 || f.Payload[0] != chatLine {
		return
	}
	num := binary.BigEndian.Uint32(f.Payload[2:])
	if f.Src != n.Cfg.Call {
		// Someone else's line, which we have already: it has now been passed
		// on, so the time for the answers begins.
		if _, ok := n.ct.owed[chatRef{f.Src, num}]; ok && len(n.chatOthers()) <= chatFew {
			n.chatGiveIn(f.Src, chatTurn)
		}
		return
	}
	for _, l := range n.ct.lines {
		if l.Mine && l.Num == num && l.Passed == None {
			l.Passed, n.ct.noRelay = f.Prev, 0
			n.chatProved(f.Prev, l)
			n.chatSave()
		}
	}
	if n.ct.who[f.Prev] != nil {
		n.chatTaken(f.Prev, num) // a cloud in the chat leaves it at that
	}
}

func (n *Node) onChat(p *port, f *Frame) {
	n.chatLoad()
	if !f.Signed && len(f.Payload) > 0 && f.Payload[0] == chatPack {
		n.onPack(p, f)
		return
	}
	if f.Src == n.Cfg.Call || f.Dst != Everyone || !f.Signed {
		return
	}
	c, now := &n.ct, n.L.Now()
	g := *f // the signature comes off the copy; the frame is passed on whole
	why, key := n.unseal(&g), ""
	if why == whyNoKey || why == whyOtherKey || why == whyWrong {
		if body, ok := n.otherKey(f); ok && n.Store.State.Contacts[f.Src.String()] != nil {
			// Shown, but marked, and the reader can judge.
			why, key, g.Payload = "", "changed", body
		} else if k := n.newKeys[f.Src]; ok && k != nil {
			// It came without its key, which an earlier frame has brought.
			n.learnKey(f.Src, k.key, k.stamp)
			why, g.Payload = "", body
		} else if body, k, _, _, bad := openSeal(f); why == whyNoKey && bad == "" && k == nil {
			// A live chat is no use if the first line of a stranger is dropped.
			why, key, g.Payload = "", "new", body
		}
	}
	if why != "" {
		n.Unproven++
		n.distrust(f.Src, "Ignored chat from "+f.Src.String()+": "+why)
		return
	}
	// Its receipts count when it is known, and with a new key for one thing.
	counts := key == "" || key == "changed" && n.newKeyGot(f.Src)
	passing := key == "" && n.chatPassOn(f) || key == "changed" && counts && n.netName(f)
	// Our own cloud's line, or one it has just passed on, needs no room: nobody
	// else is going to send it again for us.
	// One that came along with mail makes room for nothing either.
	pass := f.Hops > 1 && f.Prev != n.home && n.chatCloud()
	if pass && !f.NoAck {
		p.chatRoom(f.Hops)
	}
	r := reader{b: g.Payload}
	kind, head := r.u8(), r.u8()
	if r.bad || head&15 != 0 || kind < chatLine || kind > chatLeft {
		return // for a later version
	}
	hops := max(1, min(int(head>>4)-int(f.Hops)+1, MaxChatHops))
	if kind == chatLeft {
		if key == "" {
			delete(c.who, f.Src)
		}
		return
	}
	w := c.who[f.Src]
	if w == nil {
		if len(c.who) >= 200 {
			return
		}
		w = &chatter{came: now}
		c.who[f.Src] = w
		c.keyDue = true
		if now.Sub(c.since) < netNew {
			n.netRollSoon(n.jitter(1000, 3000))
		}
	}
	w.at, w.missed = now, 0
	num := uint32(0)
	if kind == chatLine {
		num = r.u32()
	}
	if kind == chatLine {
		marked := false
		q := r
		for i := int(q.u8()); i > 0 && !q.bad; i-- {
			a, v := q.addr(), q.u32()
			marked = marked || a == f.Src && v>>24 == markSelf>>24
		}
		// A few words alone may leave it out, to fit the short frame.
		if marked || !c.net.known[f.Src] || p.air(HeaderSize+len(g.Payload)+11+sigPlain, false) <= p.air(HeaderSize+len(g.Payload)+sigPlain, false) {
			c.net.reads(f.Src, marked)
		}
	}
	var had []*ChatLine // lines of ours that it had said it has before this
	if kind == chatGot {
		for _, l := range c.lines {
			if l.Mine && slices.Contains(l.Heard, f.Src) {
				had = append(had, l)
			}
		}
	}
	if kind == chatLine || kind == chatGot {
		for i := int(r.u8()); i > 0 && !r.bad; i-- {
			a, k := r.addr(), r.u32()
			if !r.bad && counts && n.netReceipt(p, f, a, k) {
				continue
			}
			if !r.bad && a == n.Cfg.Call && counts {
				n.chatTaken(f.Src, k)
			}
			if kind == chatGot && !r.bad && a != n.Cfg.Call && k < markSelf && !slices.ContainsFunc(c.lines, func(l *ChatLine) bool { return l.From == a && l.Num == k }) {
				n.chatUnheard()
			}
		}
	}
	if r.bad {
		return
	}
	if kind == chatGot {
		c.net.reads(f.Src, len(r.b) > 0 && r.b[0]&1 != 0)
		n.readsBrief(f.Src, len(r.b) > 0 && r.b[0]&gotBrief != 0)
		c.net.frees[f.Src] = len(r.b) > 0 && r.b[0]&gotFree != 0
		if len(r.b) > 0 && r.b[0]&gotMore != 0 {
			c.net.more[f.Src] = true
		}
		if len(r.b) > 0 && r.b[0]&gotIdle != 0 && counts {
			for _, l := range c.lines {
				if l.Mine && slices.Contains(l.Heard, f.Src) && !slices.Contains(had, l) {
					l.Idle = append(l.Idle, f.Src)
					n.chatSave()
				}
			}
		}
		if len(r.b) > 1 && counts {
			n.readWord(p, f.Src, r.b[1])
		}
	}
	switch kind {
	case chatHere:
		flags := r.u8()
		c.net.reads(f.Src, flags&2 != 0)
		n.readsBrief(f.Src, flags&hereBrief != 0)
		w.acks = flags&hereAcks != 0
		if flags&1 == 0 && !c.speed.calledAt.IsZero() && now.Sub(c.speed.calledAt) < 20*time.Second {
			w.knows = true // it answers our own call
		}
		if b := r.u8(); !r.bad && counts {
			n.readWord(p, f.Src, b)
		}
		if others := len(n.chatOthers()); flags&1 != 0 && flags&hereFree == 0 && n.chatAttended() && now.Sub(c.hereAt) > time.Minute && n.rng.Intn(max(others, 1)) < chatFew {
			n.chatSayHere(n.jitter(2000, 9000), false)
		}
	case chatLine:
		c.lineAt = now
		c.net.got[f.ID] = now
		text := CleanChat(string(r.b))
		if text == "" || len(text) > 2*maxChatSize {
			return
		}
		if n.chatSays() {
			wait := chatTurn
			if pass {
				wait += chatPassIn + p.chatAir(len(f.Payload)) // after it has been passed on
			}
			// To pass a line on is to say that we have got it: a frame more
			// would only meet the answers. Otherwise one that comes again is
			// answered too, as our first receipt was lost.
			if !passing {
				n.chatOwe(chatRef{f.Src, num}, hops, wait)
			}
		}
		for _, l := range c.lines {
			if l.From == f.Src && l.Num == num {
				c.net.met = now // it comes again
				n.chatWent(chatRef{f.Src, num}, false)
				if key == "" && l.Key == "new" {
					l.Key = "" // the key has come since
					n.chatSave()
				}
				return
			}
		}
		n.chatKeepLine(&ChatLine{From: f.Src, Num: num, Text: text, Heard: []Addr{}, Key: key, wrote: now})
		if n.OnChat != nil {
			n.OnChat(f.Src, text)
		}
	}
}

// chatTaken notes that a station has got a line of ours.
func (n *Node) chatTaken(a Addr, num uint32) {
	if w := n.ct.who[a]; w != nil {
		w.knows = true
	}
	for _, l := range n.ct.lines {
		if l.Mine && l.Num == num && !slices.Contains(l.Heard, a) {
			l.Heard = append(l.Heard, a)
			if n.unaccepted(a) {
				l.NewKey = append(l.NewKey, a)
			}
			n.chatProved(a, l)
			n.chatSave()
		}
	}
}

// chatPassOn is the part of a cloud. The hop count is not under the
// signature, so a large one is not trusted. It says whether the frame will go.
func (n *Node) chatPassOn(f *Frame) bool {
	c, now := &n.ct, n.L.Now()
	if o, ok := n.duo(); ok && o == f.Src && n.chatSays() && len(f.Payload) > 0 && f.Payload[0] != chatHere && f.Payload[0] != chatLeft {
		return false // our receipt is shorter, and nobody else is to read it
	}
	hops := min(f.Hops, MaxChatHops)
	lead, _ := n.netLeads() // a station that hears everyone passes lines on too while it hands out turns
	if !n.isRepeater() && !lead || hops <= 1 || len(n.chatPorts(true)) == 0 {
		return false
	}
	late := slices.DeleteFunc(c.passed[f.Src], func(t time.Time) bool { return now.Sub(t) > time.Minute })
	if len(late) >= chatRelays {
		c.passed[f.Src] = late
		return false
	}
	c.passed[f.Src] = append(late, now)
	g := *f
	g.Hops, g.NoAck = hops-1, false
	line := len(f.Payload) > 0 && f.Payload[0] == chatLine
	if line && f.NoAck && n.chatAttended() && !n.othersNear(f.Src) {
		// It came along with mail between that station and this one, and no
		// other is about: our word that we have it is all that is needed.
		return false
	}
	if line && n.chatAttended() && n.netPort() != nil && n.netAll() && n.ackSoon([]chatRef{{from: f.Src}}) {
		return false // all have heard it themselves, and our next acknowledgement names it
	}
	if line && n.chatAttended() && n.netPort() != nil && n.netAll() && now.Before(n.netPort().talkAt.Add(time.Second)) {
		return false // the same: it came in its station's turn after the answers to a message for several
	}
	if n.netPass(&g) {
		return true
	}
	n.chatRelayAll(&g)
	return true
}

// passesOn says whether this line of somebody else waits here to go on.
func (p *port) passesOn(g *Frame) bool {
	same := func(t *txItem) bool {
		return t.make == nil && t.f.Type == TChat && t.f.Src == g.Src && len(t.f.Payload) >= 6 && len(g.Payload) >= 6 && string(t.f.Payload[:6]) == string(g.Payload[:6])
	}
	return slices.ContainsFunc(p.q, same) || slices.ContainsFunc(p.rides, same)
}

// chatRelayAll passes a frame on by itself.
func (n *Node) chatRelayAll(g *Frame) {
	now, line := n.L.Now(), len(g.Payload) > 0 && g.Payload[0] == chatLine
	n.after(n.jitter(200, 1500), func() {
		for _, p := range n.chatPorts(true) {
			if line && p.passesOn(g) {
				continue // its writer has sent it again, and it waits here already
			}
			n.Relayed++
			if line {
				// Someone is waiting to read it, and it has done its waiting
				// for mail where it was written.
				p.chatSendLine(now, 0, posRelayWait, func() *Frame { h := *g; return &h }, func(bool) {})
			} else {
				h := *g
				p.chatRelay(&h, now.Add(posRelayWait))
			}
		}
	})
}

func (p *port) chatRelay(f *Frame, until time.Time) {
	later := func() {
		if p.n.L.Now().Before(until) {
			p.n.after(p.n.jitter(6000, 10000), func() { p.chatRelay(f, until) })
		}
	}
	if p.n.mailInWay(p) {
		later()
		return
	}
	g := *f
	p.enqueue(&txItem{f: &g, prio: prioBulk, again: later})
}

func (n *Node) expireChat() {
	if !n.ct.loaded {
		return
	}
	n.chatOthers()
	n.ct.net.forget(n.L.Now())
	for a, l := range n.ct.passed {
		if n.L.Now().Sub(l[len(l)-1]) > time.Minute {
			delete(n.ct.passed, a)
		}
	}
}

// ChatView is the chat for the screens.
type ChatView struct {
	In    bool        `json:"in"`
	Who   []ChatWho   `json:"who"`
	Lines []*ChatLine `json:"lines"`
	Most  int         `json:"most"`
	Busy  bool        `json:"busy"`  // mail is moving, so a line may have to wait a little
	HasHF bool        `json:"hasHF"` // there is an HF radio beside others
}

type ChatWho struct {
	Call Addr   `json:"call"`
	Ago  int    `json:"ago"`
	Key  string `json:"key,omitempty"` // changed: it signs with a key that is not accepted; two: and the one on file is in use as well
}

func (n *Node) Chat() ChatView {
	n.chatLoad()
	v := ChatView{In: n.ct.in, Who: []ChatWho{}, Lines: []*ChatLine{}, Most: MaxChat}
	for _, a := range n.chatOthers() {
		w := ChatWho{Call: a, Ago: int(n.L.Now().Sub(n.ct.who[a].at).Seconds())}
		if k := n.newKeys[a]; k != nil && n.Store.State.Contacts[a.String()] != nil && n.L.Now().Sub(k.last) < chatGone {
			w.Key = "changed"
			if n.twoKeys(a) {
				w.Key = "two"
			}
		}
		v.Who = append(v.Who, w)
	}
	for _, l := range n.ct.lines {
		k := *l // the screens read it while the station goes on
		k.Heard = append([]Addr{}, l.Heard...)
		k.NewKey = append([]Addr(nil), l.NewKey...)
		v.Lines = append(v.Lines, &k)
	}
	for _, p := range n.ports {
		v.Busy = v.Busy || n.mailInWay(p)
		v.HasHF = v.HasHF || p.longRange() && len(n.ports) > 1
	}
	return v
}
