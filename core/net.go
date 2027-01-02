package core

import (
	"encoding/binary"
	"slices"
	"strings"
	"time"
)

// A busy chat is run like a net.
//
// Bundling: one transmission carries several lines, each still signed by the
// station that wrote it. A frame of up to 510 bytes takes the same time on
// the air whatever is in it, and one line fills less than half.
//
// Turns: one station that hears all the others says, in the transmission with
// which it passes their lines on, who speaks when. Its slots are counted from
// the end of that transmission, so stations need not hear each other. When it
// falls silent another takes over, or the chat goes on as it does without.
// Who leads: a cloud before others, then by callsign.
//
// A station in the chat of a version before 0.3.28 does not read a pack, so
// while one is about everything goes as before. The same holds for a station
// that chats on more than one radio, or on HF only.
//
// The turns, and who has which pack, are not signed, as the link's own
// acknowledgements are not: a forged one can waste time or show a wrong
// "got by", but cannot put a word in anyone's mouth.

const chatPack = 5 // flags, then turns if they say so, then records: src, ID, hops, length, contents

const (
	packTurns = 1 // number of the pack, long and short slot in 1/10 s, count, and for each station: call, flags, which packs it has
	packShare = 4 // the sender is a cloud that shares the channel with others, see netPeers
	packOver  = 2 // the turns are only to say who has what; the net closes

	packRoom = 510 // the sturdy full-size frame
	recHead  = 7 + 4 + 1 + 2
	recNamed = 1 // in place of the hop limit of a line that only its name goes of: the leader does not pass it on, so who hears its writer asks that one

	netLong     = 4200 * time.Millisecond // a slot for one who is known to have a line
	netShort    = 2300 * time.Millisecond // and for one who may have: a receipt fits, and a line that starts is heard by the next
	netLag      = 400 * time.Millisecond
	netWord     = 3500 * time.Millisecond // within this long after a line the leader has begun to say that it has it
	netRush     = 45 * time.Second        // after lines met, turns are given for this long
	netBrief    = 15 * time.Second        // or this long, where such turns are slow and few lines come
	netIdle     = 9 * time.Second         // when nobody has said anything for this long, there is time for receipts
	netFirst    = 6 * time.Second         // what the leader is given to answer a line before receipts of the old kind
	netAsk      = 12 * time.Second        // and for this long, for the leader to ask for them where not all hear each other
	netSure     = netIdle + 4*time.Second // by now one of the others has said that the leader's own line came
	netLost     = 20 * time.Second        // and by now somebody has, or it goes again beside mail
	netMany     = 5                       // with more others than this nobody gives receipts in a pause
	netTell     = 2100 * time.Millisecond // and they come this far apart
	netRollOf   = 6                       // slots when a cloud calls the roll
	netRollMost = 6                       // and how often it does so after it has started

	netCell  = 3                       // slots that a cloud leaves another for a round of its own: a pack, and two turns
	netTwo   = 2                       // as many give their receipts in one round where not all hear each other
	netNew   = 5 * time.Minute         // for this long after someone has come there is a slot for others who may have
	netEased = 3 * time.Minute         // one who led within this long still does
	netOpen  = 2500 * time.Millisecond // after the last slot the leader goes first; anyone else after this

	markHave = 0xFF000000 // in place of a line's number in a receipt to the leader: its pack, and the 16 up to it
	markSelf = 0xFE000000 // in one to the sender itself: what it is
	selfMore = 1 << 16    // it has more to say
	selfAll  = 2 << 16    // it hears everyone in the chat itself
	selfFree = 8 << 16    // it speaks in a slot for anyone
	selfOnce = 4 << 16    // this line has gone before, and nobody said that they had it
)

type packRec struct {
	f     *Frame    // one being passed on, sealed by its writer
	l     *ChatLine // or a line of our own, sealed when it goes
	src   Addr
	id    uint32
	num   uint32 // of the line
	line  bool
	brief bool   // everyone should have it: only its name goes
	named bool   // and never more than that: its writer has a new key that is not accepted here
	packs []byte // in which it has gone
	sent  int
	at    time.Time
	lacks int           // packs of the other cloud in which it was not
	from  Addr          // who we had it from
	over  map[Addr]bool // clouds that are to pass it on and have not been heard to
	last  time.Time     // when it last went in a pack
}

type netSlot struct {
	a    Addr
	long bool
	have uint16
}

type chatNet struct {
	off     bool // for tests: as before 0.3.28
	pend    []*packRec
	queued  bool
	flushTm *Timer
	known   map[Addr]bool // stations that showed that they do read them
	led     map[Addr]bool // and that have handed out turns
	alone   int           // rounds in a row that nobody at all was heard in
	shifted bool          // this round begins later than it should, see netStep
	rest    time.Time     // no leading before this
	met     time.Time     // when lines last met, or nearly
	old     map[Addr]bool // stations whose line or greeting showed that they do not read packs
	unled   int           // times in a row a line of ours went unanswered by any leader
	watchTm *Timer        // looks for lines that met, see netWatch
	garbled int           // times in this round that the channel was taken and nothing could be read
	rollAt  time.Time     // when this cloud last called the roll, see netRoll
	called  bool          // another cloud has left us room, and waits for our word
	roll    bool          // it is to do so
	rolled  int           // times in this run
	freeAt  int           // which slot for anyone this station uses
	free    bool          // this station uses the slot of this round that is for anyone
	unnamed int           // times in a row that it did in vain
	namedAt time.Time     // when it last had a slot of its own
	guess   int           // rounds reckoned without having heard the leader
	able    map[Addr]byte // stations that read packs: how many others they are in the chat with, and 128 if they hear them all
	direct  map[Addr]time.Time
	shares  map[Addr]bool // clouds that share the channel, see netPeers
	away    bool          // the slots now are another cloud's
	budget  int           // slots that another cloud has left us for this round, 0 if as many as we like
	lastTo  Addr          // whom we left some last
	frees   map[Addr]bool // stations that speak in a slot for anyone
	got     map[uint32]time.Time

	self   uint32 // what we last said of ourselves in a line
	selfAt time.Time

	// following, and while leading the same for ourselves
	host    Addr
	hostAt  time.Time
	talkAt  time.Time          // when a line or a pack was last heard
	ask     bool               // the next round asks for receipts
	lacks   bool               // the leader has still to hear that something did not come
	telling bool               // a receipt for the pause is waiting to go out
	num     byte               // of the last pack
	mine    byte               // and of the last we gave out ourselves
	have    map[byte]time.Time // the packs that came whole, and when
	owe     bool
	slots   []netSlot
	until   time.Time
	slotAt  time.Time
	slotTm  *Timer
	skipped bool
	out     []*packRec
	openTm  *Timer

	// leading
	leading bool
	stepTm  *Timer
	tellTm  *Timer                      // for a receipt in a pause
	recs    []*packRec                  // sent lately
	acked   map[Addr]map[byte]time.Time // who has said that they have which pack
	spoke   map[Addr]bool               // since the last pack
	silent  map[Addr]int
	more    map[Addr]bool
	round   int
	given   map[Addr]time.Time // when each last had a slot
}

// start makes the net ready. Its packs are numbered from anywhere, so that a
// station that has just restarted does not use numbers that others remember.
func (k *chatNet) start(from byte) {
	k.mine = from
	k.old, k.known, k.led = map[Addr]bool{}, map[Addr]bool{}, map[Addr]bool{}
	k.able, k.direct, k.got = map[Addr]byte{}, map[Addr]time.Time{}, map[uint32]time.Time{}
	k.frees, k.given, k.shares = map[Addr]bool{}, map[Addr]time.Time{}, map[Addr]bool{}
	k.have, k.acked = map[byte]time.Time{}, map[Addr]map[byte]time.Time{}
	k.spoke, k.silent, k.more = map[Addr]bool{}, map[Addr]int{}, map[Addr]bool{}
}

// forget drops what is known of stations not heard for long.
func (k *chatNet) forget(now time.Time) {
	for a, t := range k.direct {
		if now.Sub(t) > chatGone {
			delete(k.direct, a)
			delete(k.old, a)
			delete(k.known, a)
			delete(k.led, a)
			delete(k.able, a)
			delete(k.frees, a)
			delete(k.shares, a)
			delete(k.given, a)
			delete(k.acked, a)
			delete(k.silent, a)
		}
	}
	for id, t := range k.got {
		if now.Sub(t) > chatLate {
			delete(k.got, id)
		}
	}
}

// ChatAsBefore makes this station chat as versions before 0.3.28 do. For tests.
func (n *Node) ChatAsBefore() { n.ct.net.off = true }

// netPort is the one radio this station chats on, or nil if there is not just
// one or it is on HF.
func (n *Node) netPort() *port {
	if p := n.chatPorts(false); !n.ct.net.off && len(p) == 1 && !p[0].longRange() {
		return p[0]
	}
	return nil
}

// netMail says whether mail is moving, here or between two others: then there
// are no turns, and chat goes along with it or in the gaps it leaves.
func (n *Node) netMail(p *port) bool {
	return n.mailMoving(p) || p.rideSoon() && !(n.chatRushed() && n.L.Now().Sub(p.lastMail) > 12*time.Second) || p.between()
}

// netAble says whether everyone in the chat reads packs.
func (n *Node) netAble() bool {
	k := &n.ct.net
	if n.netPort() == nil {
		return false
	}
	for _, a := range n.chatOthers() {
		if k.old[a] {
			return false
		}
	}
	return true
}

func (n *Node) netHears(a Addr) bool {
	t, ok := n.ct.net.direct[a]
	return ok && n.L.Now().Sub(t) < chatGone || n.up(a)
}

// netSelf is what a station says of itself along with a line.
func (n *Node) netSelf(more bool) uint32 {
	v, all, o := uint32(markSelf|selfFree), true, n.chatOthers()
	for _, a := range o {
		all = all && n.netHears(a)
	}
	if more {
		v |= selfMore
	}
	if all {
		v |= selfAll
	}
	return v | uint32(min(len(o), 100))
}

// netLeads says whether this station should be the one to hand out turns, and
// how long it leaves those who come before it: a cloud before others, then by
// callsign.
func (n *Node) netLeads() (bool, time.Duration) {
	c, k := &n.ct, &n.ct.net
	o := n.chatOthers()
	if len(o) < 2 && !n.netRolls() || !n.netAble() || n.netMail(n.netPort()) {
		return false, 0
	}
	peers := n.netPeers()
	if k.host != None && k.host != n.Cfg.Call && !slices.Contains(peers, k.host) && n.L.Now().Before(k.until.Add(20*time.Second)) {
		return false, 0
	}
	if !n.isRepeater() && (!c.in || n.chatCloud() && (k.unled < 2 || !k.led[n.home])) {
		return false, 0
	}
	if n.L.Now().Before(k.rest) {
		return false, 0
	}
	rank := 0
	for _, a := range o {
		if !n.netHears(a) && len(peers) == 0 {
			return false, 0
		}
		if !n.isRepeater() && a.String() < n.Cfg.Call.String() {
			rank++
		}
	}
	if n.isRepeater() {
		for a, nb := range n.nb {
			if nb.Role != Client && n.up(a) && a.String() < n.Cfg.Call.String() {
				rank++
			}
		}
	}
	if k := &n.ct.net; k.host == n.Cfg.Call && n.L.Now().Sub(k.hostAt) < netEased {
		// The others know who leads. But two may take themselves for it, so
		// each leaves those before it the time in which it would notice them.
		return true, time.Duration(rank) * 1500 * time.Millisecond
	}
	return rank <= 2, time.Duration(rank) * 4 * time.Second
}

// netSplit says whether someone in the chat is known not to hear everyone.
func (n *Node) netSplit() bool {
	for _, a := range n.chatOthers() {
		if v, ok := n.ct.net.able[a]; ok && v&128 == 0 || !n.netHears(a) {
			return true
		}
	}
	return false
}

// netAll says whether everyone in the chat hears everyone else, so that
// nothing needs to be passed on unless it is missed.
func (n *Node) netAll() bool {
	o := n.chatOthers()
	for _, a := range o {
		if v := n.ct.net.able[a]; v&128 == 0 || int(v&127) < len(o)-1 {
			return false
		}
	}
	return true
}

func (n *Node) netRec(f *Frame) *packRec {
	r := &packRec{f: f, from: f.Prev, src: f.Src, id: f.ID, line: f.Payload[0] == chatLine, at: n.L.Now()}
	if r.line {
		r.num = binary.BigEndian.Uint32(f.Payload[2:])
	}
	return r
}

// netPass takes a frame that is to be passed on. It says whether it did.
func (n *Node) netPass(f *Frame) bool {
	k := &n.ct.net
	if !n.netAble() || !k.leading && n.netMail(n.netPort()) { // beside mail each line goes by itself
		return false
	}
	lead, wait := n.netLeads()
	r := n.netRec(f)
	if k.leading && !r.line {
		return true // the turns say who has what
	}
	same := func(o *packRec) bool { return r.line && o.src == r.src && o.num == r.num }
	if slices.ContainsFunc(k.pend, same) {
		// Its writer has sent it again, and it waits here already.
	} else if i := slices.IndexFunc(k.recs, same); i >= 0 && lead && slices.Contains(n.netPeers(), f.Prev) {
		// Another cloud has not heard us pass it on. Ours have it, or will ask.
		k.pend = append(k.pend, &packRec{f: f, src: f.Src, id: f.ID, at: n.L.Now(), brief: true, named: true})
	} else if i >= 0 && lead {
		k.recs[i].brief = false
		k.pend = append(k.pend, k.recs[i])
	} else {
		k.pend = append(k.pend, r)
	}
	if lead {
		n.netStepIn(n.jitter(150, 500) + wait)
	} else {
		n.netFlushIn(n.jitter(200, 1500))
	}
	return true
}

// netName has the one who leads say that it has a line from a station with a
// new key. Such a line is not passed on, but without that word its writer would
// send it again and again. It says whether it did.
func (n *Node) netName(f *Frame) bool {
	k := &n.ct.net
	lead, wait := n.netLeads() // not while mail moves
	if !lead || len(f.Payload) < 6 || f.Payload[0] != chatLine {
		return false
	}
	c, now := &n.ct, n.L.Now()
	late := slices.DeleteFunc(c.passed[f.Src], func(t time.Time) bool { return now.Sub(t) > time.Minute })
	if c.passed[f.Src] = late; len(late) >= chatRelays {
		return false // it takes no more air time than one that is passed on
	}
	c.passed[f.Src] = append(late, now)
	r := n.netRec(f)
	r.brief, r.named = true, true
	same := func(o *packRec) bool { return o.line && o.src == r.src && o.num == r.num }
	if !slices.ContainsFunc(k.pend, same) {
		k.recs = slices.DeleteFunc(k.recs, same) // sent again, with another ID
		k.pend = append(k.pend, r)
	}
	n.netStepIn(n.jitter(150, 500) + wait)
	return true
}

// netNewHost forgets what was counted by the last leader's numbers.
func (n *Node) netNewHost() {
	n.ct.net.have = map[byte]time.Time{}
	for _, l := range n.ct.lines {
		l.packs = nil
	}
}

// netOwn takes a line of our own. It says whether it did.
func (n *Node) netOwn(l *ChatLine) bool {
	k, now := &n.ct.net, n.L.Now()
	if !n.netAble() || !k.leading && n.netMail(n.netPort()) { // beside mail each line goes by itself
		return false
	}
	if slices.ContainsFunc(k.pend, func(r *packRec) bool { return r.l == l }) {
		return true
	}
	if n.duoOwn(l) {
		return true
	}
	r := &packRec{l: l, src: n.Cfg.Call, line: true, at: now}
	if k.host == n.Cfg.Call && len(k.pend) == 0 && !k.queued && n.netCalm() && n.netBare(l, n.netSelf(false)) {
		return false // a few words of the leader's own need no pack, which is longer
	}
	if lead, _ := n.netLeads(); lead && (k.leading || k.host == n.Cfg.Call || n.isRepeater()) {
		l.net = netWaits
		k.pend = append(k.pend, r)
		n.netStepIn(50 * time.Millisecond)
		return true
	}
	if k.host != None && k.host != n.Cfg.Call && now.Before(k.until.Add(netOpen)) {
		l.net = netWaits
		k.pend = append(k.pend, r)
		n.netOpenIn()
		return true
	}
	// Nobody has given us a turn. It goes with what is waiting already, in
	// our turn among the receipts if those are due.
	l.net = netWaits
	k.pend = append(k.pend, r)
	d := max(20*time.Millisecond, n.netClear())
	if l.tries > 0 {
		k.met = now
		// It met another, whose sender is about to try again too.
		if l.tries == 1 && !n.netSplit() {
			d += n.jitter(0, 5000)
		} else {
			d += n.jitter(0, 2500*min(n.netCrowd()+1, 8))
		}
	}
	n.netFlushIn(d)
	return true
}

const (
	netWaits = 1 + iota
	netSent
	netTaken // the leader has it and sees to the rest
)

// netBare says whether a line of our own goes without saying what this station
// is and has. A few words fit the short frame then, which is half as long on
// the air; the others know the rest from a line before.
func (n *Node) netBare(l *ChatLine, self uint32) bool {
	k, p := &n.ct.net, n.netPort()
	if p == nil || l.tries > 0 || self != k.self || n.L.Now().Sub(k.selfAt) > 10*time.Minute {
		return false
	}
	return p.air(chatBare(l.Text)+11, false) > p.air(chatBare(l.Text), false)
}

// chatBare is how long the frame of a line is that carries nothing else.
func chatBare(text string) int { return HeaderSize + 7 + len(text) + sigPlain }

// netBuild makes one transmission of what is waiting. turns is nil for a
// station that leads nobody.
func (n *Node) netBuild(turns []byte, leading, over bool) *Frame {
	c, k, now := &n.ct, &n.ct.net, n.L.Now()
	k.pend = slices.DeleteFunc(k.pend, func(r *packRec) bool {
		old := now.Sub(r.at) > chatStale || r.named && !leading
		if old && r.l != nil && r.l.Status == "waiting" {
			r.l.Status, r.l.net = "failed", 0
			n.chatSave()
		}
		return old
	})
	peers := n.netPeers()
	room := packRoom - HeaderSize - 3 - len(turns)
	var take []*packRec
	var body []byte
	most := 20
	if turns == nil && !n.netRead() {
		most = 1
	}
	for i := 0; i < len(k.pend) && len(take) < most; {
		r := k.pend[i]
		var b []byte
		if r.l != nil {
			// Sealed now, so that the wait does not make it look old.
			r.f = n.netSeal(r.l, len(take) == 0, len(k.pend) > len(take)+1)
			r.id, r.l.id = r.f.ID, r.f.ID
		}
		b = append(b, r.src[:]...)
		b = binary.BigEndian.AppendUint32(b, r.id)
		if r.named {
			b = append(b, recNamed, 0, 0)
		} else if r.brief {
			b = append(b, 0, 0, 0)
		} else {
			b = append(b, r.f.Hops)
			if r.l != nil && leading {
				b[len(b)-1] = 1
				if len(peers) > 0 {
					b[len(b)-1] = 2 // and those of another cloud are to have it too
				}
			}
			b = binary.BigEndian.AppendUint16(b, uint16(len(r.f.Payload)))
			b = append(b, r.f.Payload...)
		}
		if len(body)+len(b) > room {
			i++
			if len(take) == 0 {
				return nil // it needs a pack without turns
			}
			continue
		}
		body = append(body, b...)
		take = append(take, r)
		k.pend = slices.Delete(k.pend, i, i+1)
	}
	if len(take) == 0 && turns == nil {
		return nil
	}
	var lines []chatRef
	for _, r := range take {
		if b := r.f.Payload; !r.brief && len(b) >= 6 && b[0] == chatLine {
			lines = append(lines, chatRef{r.src, binary.BigEndian.Uint32(b[2:])})
		}
		r.sent++
		k.got[r.id] = now
		if l := r.l; l != nil {
			l.tries++
			l.Status = "sent"
			if l.tries > 1 {
				l.Status = "again"
			}
			l.net = netSent
			c.spoke++
			c.hereTm.Stop()
			c.hereAt = now
			if leading {
				l.net = netTaken
				if l.tries == 1 {
					n.after(netLost, func() { n.netOwnLost(l) })
				}
			} else {
				k.out = append(k.out, r)
			}
			n.chatSave()
		}
		if leading && r.line {
			if len(r.packs) == 0 && (r.l != nil || r.f.Hops > 1) {
				r.over = map[Addr]bool{}
				for _, a := range peers {
					r.over[a] = a != r.from && a != r.src
				}
			}
			r.lacks = 0
			r.packs, r.last = append(r.packs, k.num), now
			if r.l != nil {
				r.l.packs = append(r.l.packs, k.num)
			}
			if !slices.Contains(k.recs, r) {
				k.recs = append(k.recs, r)
			}
		}
	}
	if turns == nil && len(take) == 1 {
		g := *take[0].f // alone it goes as it always has, and any version reads it
		return &g
	}
	flags := byte(0)
	if turns != nil {
		flags |= packTurns
	}
	if over {
		flags |= packOver
	}
	if n.isRepeater() {
		flags |= packShare
	}
	b := append(append([]byte{chatPack, 0x10, flags}, turns...), body...)
	return &Frame{Type: TChat, Hops: 1, Next: Everyone, Src: n.Cfg.Call, Dst: Everyone, ID: n.newID(), Payload: b, lines: lines}
}

// netSeal signs a line of our own, with what we have of the leader's packs.
func (n *Node) netSeal(l *ChatLine, first, more bool) *Frame {
	c, k := &n.ct, &n.ct.net
	b := n.chatHead(chatLine, c.cfg.Hops)
	b = binary.BigEndian.AppendUint32(b, l.Num)
	self := n.netSelf(more)
	var got []byte
	bare := n.netBare(l, self) && (n.netCalm() || !n.netFollows()) && (n.netFollows() || len(c.owed) == 0)
	if bare {
		got = []byte{0} // and what we have is said in the next pause
	} else if first {
		if n.netFollows() {
			got = n.netHave()
			k.owe = false
			c.owed = map[chatRef]chatOwed{}
		} else {
			var refs []chatRef
			most := chatListed
			if _, ok := n.duo(); ok {
				most = chatAlone
			}
			got, _, refs = n.chatOwing(most)
			for _, r := range refs {
				delete(c.owed, r)
			}
		}
		c.owedTm.Stop()
	} else {
		got = []byte{0}
	}
	if !bare {
		got = n.netMark(got, self, l.tries > 0)
	}
	b = append(append(b, got...), l.Text...)
	f := &Frame{Type: TChat, Hops: byte(c.cfg.Hops), Next: Everyone, Src: n.Cfg.Call, Dst: Everyone, ID: n.newID(), Payload: b}
	n.chatSeal(f, n.chatPorts(false), l.tries > 0)
	return f
}

// netMark adds to the receipts of a line what this station is.
func (n *Node) netMark(got []byte, self uint32, again bool) []byte {
	n.ct.net.self, n.ct.net.selfAt = self, n.L.Now()
	got[0]++
	if again {
		self |= selfOnce
	}
	return binary.BigEndian.AppendUint32(append(got, n.Cfg.Call[:]...), self|uint32(n.chatWord())<<8)
}

// netQuiet says whether the turns are under way, so that receipts of the old
// kind and the like keep out.
func (n *Node) netQuiet() bool {
	return n.netFollows() && n.L.Now().Before(n.ct.net.until.Add(netOpen))
}

// netFresh says whether a pack of that number was lately enough to be meant:
// the numbers come round again.
func (n *Node) netFresh(at time.Time) bool {
	return !at.IsZero() && n.L.Now().Sub(at) < chatLate
}

func (n *Node) netFollows() bool {
	k := &n.ct.net
	return k.host != None && k.host != n.Cfg.Call && n.L.Now().Before(k.until.Add(20*time.Second))
}

// netLed says whether another station leads, or did lately. Where nobody hears
// everyone, as with two clouds and their stations, nobody does.
func (n *Node) netLed() bool {
	k := &n.ct.net
	return k.host != None && k.host != n.Cfg.Call && n.L.Now().Sub(k.hostAt) < netEased
}

// netRead says whether our cloud is known to read packs. If not it would
// pass none of ours on.
func (n *Node) netRead() bool {
	return n.home == None || !n.up(n.home) || n.ct.net.known[n.home]
}

func (k *chatNet) reads(a Addr, yes bool) {
	if yes {
		k.known[a] = true
		delete(k.old, a)
	} else {
		k.old[a] = true
		delete(k.known, a)
	}
}

// netHave is the one receipt that says which of the leader's packs have come.
func (n *Node) netHave() []byte {
	k := &n.ct.net
	v := uint32(markHave) | uint32(k.num)<<16
	for i := 0; i < 16; i++ {
		if n.netFresh(k.have[k.num-byte(i)]) {
			v |= 1 << i
		}
	}
	return binary.BigEndian.AppendUint32(append([]byte{1}, k.host[:]...), v)
}

// ---- bundling without turns ----

func (n *Node) netFlushIn(d time.Duration) {
	k := &n.ct.net
	if k.queued || k.flushTm != nil {
		return
	}
	k.flushTm = n.after(d, func() {
		k.flushTm = nil
		if w := n.netClear(); w > 0 && len(n.chatOthers()) < 2 {
			n.netFlushIn(w) // receipts have become due since
			return
		}
		if len(k.pend) == 0 || k.queued || n.netFollows() && n.L.Now().Before(k.until) {
			return
		}
		p, since := n.netPort(), n.L.Now()
		if p == nil {
			for _, r := range k.pend {
				if r.l != nil {
					r.l.Status, r.l.net = "failed", 0
				}
			}
			k.pend = nil
			n.chatSave()
			return
		}
		k.queued = true
		if len(n.chatOthers()) < 2 && slices.ContainsFunc(k.pend, func(r *packRec) bool { return r.l != nil }) {
			n.ct.owedTm.Stop() // the receipts go along with our line
		}
		n.netFlush(p, since)
	})
}

// netClear is how long what is waiting has to leave the channel to others'
// receipts, if there is a line of our own in it.
func (n *Node) netClear() time.Duration {
	c, now := &n.ct, n.L.Now()
	i := slices.IndexFunc(c.net.pend, func(r *packRec) bool { return r.l != nil })
	if i < 0 || now.Sub(c.net.pend[i].l.wrote) >= chatYield || len(n.chatOthers()) > chatFew {
		return 0
	}
	if len(c.owed) > 0 {
		return c.turnAt.Add(-50 * time.Millisecond).Sub(now)
	}
	return c.clearAt.Sub(now)
}

// netScatter sends what is waiting one by one, as chat goes beside mail:
// along with a piece or an answer, or in a gap.
func (n *Node) netScatter() {
	was := n.ct.net.pend
	n.ct.net.pend = nil
	for _, r := range was {
		switch {
		case r.l != nil:
			r.l.net = 0
			n.chatTransmit(r.l, r.l.tries > 0)
		case r.line && !r.named && n.L.Now().Sub(r.at) < chatStale && (n.isRepeater() || n.netSplit()):
			// Where everyone hears everyone this is needed only with turns. Up
			// to seven such lines stood ahead of a new one for a minute.
			n.chatRelayAll(r.f)
		}
	}
}

// netLoosen takes a pack that waits in the queue apart again, so that what is
// in it can go at once in a turn after a message for several stations.
func (n *Node) netLoosen(p *port) {
	k := &n.ct.net
	if k.leading || !k.queued {
		return
	}
	i := slices.IndexFunc(p.q, func(t *txItem) bool {
		return t.f.Type == TChat && t.make != nil && t.done != nil && t.prio != prioAck
	})
	if i < 0 {
		return
	}
	p.q = slices.Delete(p.q, i, i+1)
	k.queued = false
	n.netScatter()
}

// netGather takes lines of our own that wait in the queue one by one, as they
// do beside mail, into what goes with the turns. The turns keep the queue shut,
// so that such a line waited until the chat paused.
func (n *Node) netGather(p *port) {
	k := &n.ct.net
	mine := func(t *txItem) *ChatLine {
		if t.f.Type != TChat || t.make != nil || t.turn || t.prio == prioAck || t.f.Src != n.Cfg.Call || len(t.f.Payload) < 6 || t.f.Payload[0] != chatLine {
			return nil
		}
		for _, l := range n.ct.lines {
			if l.Mine && l.Num == binary.BigEndian.Uint32(t.f.Payload[2:]) && l.net == 0 {
				return l
			}
		}
		return nil
	}
	for _, q := range [2]*[]*txItem{&p.rides, &p.q} {
		*q = slices.DeleteFunc(*q, func(t *txItem) bool {
			l := mine(t)
			if l == nil {
				return false
			}
			l.net, l.due = netWaits, false
			k.pend = append(k.pend, &packRec{l: l, src: n.Cfg.Call, line: true, at: n.L.Now()})
			return true
		})
	}
}

// netFlush puts a pack in the queue. What goes in it is settled only as it
// leaves, so all that comes while the channel is busy goes along.
func (n *Node) netFlush(p *port, since time.Time) {
	k := &n.ct.net
	own := slices.ContainsFunc(k.pend, func(r *packRec) bool { return r.l != nil })
	prio := prioBulk
	if slices.ContainsFunc(k.pend, func(r *packRec) bool { return r.line }) {
		prio = prioShort
	}
	hold := func() bool {
		w := n.L.Now().Sub(since)
		return w > chatStale || n.netFollows() && n.L.Now().Before(k.until.Add(netOpen)) || n.netMail(p) && (prio == prioBulk || own && w < chatPatient)
	}
	again := func() {
		if n.netMail(p) && !k.leading {
			k.queued = false
			n.netScatter()
			return
		}
		if n.L.Now().Sub(since) > chatStale {
			k.queued = false
			n.netBuild(nil, false, false) // drops what is stale
			return
		}
		n.after(n.jitter(2000, 5000), func() { n.netFlush(p, since) })
	}
	if n.netMail(p) && !k.leading {
		k.queued = false
		n.netScatter()
		return
	}
	if hold() {
		again()
		return
	}
	hops := byte(1)
	var lines []*ChatLine
	_, two := n.duo()
	p.enqueue(&txItem{f: &Frame{Type: TChat, Payload: []byte{chatPack}}, prio: prio, duo: two, hold: hold, again: again, make: func() *Frame {
		k.queued = false
		f := n.netBuild(nil, false, false)
		n.ct.duo.going = f != nil
		if _, two := n.duo(); len(k.pend) > 0 && !two {
			n.netFlushIn(n.jitter(300, 800))
		}
		if f != nil {
			hops = f.Hops
			for _, r := range k.out {
				if r.l.net == netSent {
					lines = append(lines, r.l)
				}
			}
			k.out = nil
		}
		return f
	}, done: func(ok bool) {
		k.queued, n.ct.duo.going = false, false
		if !ok {
			return
		}
		n.netSentOpen(p, hops, lines)
	}})
}

// netSentOpen does after a transmission that nobody gave us a turn for what
// chatTransmit does after a line.
func (n *Node) netSentOpen(p *port, hops byte, lines []*ChatLine) {
	if len(lines) == 0 {
		return // nobody is going to answer what was only passed on
	}
	if n.duoSent(lines) {
		return
	}
	c, now := &n.ct, n.L.Now()
	air := p.air(packRoom, false)
	p.chatRoom(hops)
	w := time.Duration(1+len(n.chatOthers())) * chatTurn
	if hops > 1 && n.chatCloud() {
		w += chatPassIn + air
	}
	d := chatQuiet + air
	if n.netLed() && n.netCalm() && !n.netSplit() && !n.netMail(p) {
		d, w = netWord, netWord // the leader says at once that it has it
	}
	c.clearAt = now.Add(w)
	if t := now.Add(d); t.After(p.hold) {
		p.hold = t
	}
	for _, l := range lines {
		l.went = now
		n.after(d, func() { n.chatCheck(l, l.tries > 1) })
	}
}

// ---- leading ----

func (n *Node) netStepIn(d time.Duration) {
	k, now := &n.ct.net, n.L.Now()
	at := now.Add(d)
	if k.leading && at.Before(k.until.Add(100*time.Millisecond)) {
		at = k.until.Add(100 * time.Millisecond)
	}
	if k.stepTm != nil && !k.stepTm.dead {
		return
	}
	k.stepTm = n.after(at.Sub(now), n.netStep)
}

// netStep is one round: pass on what has come, and hand out the next turns.
func (n *Node) netStep() {
	k, now := &n.ct.net, n.L.Now()
	k.stepTm = nil
	lead, wait := n.netLeads()
	if !lead {
		k.leading = false
		if k.host == n.Cfg.Call {
			k.host = None
		}
		if len(k.pend) > 0 && !(n.netFollows() && now.Before(k.until)) {
			n.netFlushIn(n.jitter(200, 800))
		}
		return
	}
	p := n.netPort()
	if k.leading && now.Before(k.until) {
		n.netStepIn(0)
		return
	}
	if p.m.Busy() || p.sending || p.waiting != nil {
		if k.leading {
			wait = 0
		}
		k.stepTm = n.after(n.jitter(200, 350)+wait, n.netStep)
		return
	}
	if k.leading && len(k.slots) > 0 {
		if k.alone++; len(k.spoke) > 0 {
			k.alone = 0
		}
		if k.alone > 1 {
			// Not one answer. Another may be leading at the very same moments,
			// so that neither is heard: break step, or give it up for a while.
			k.leading, k.slots = false, nil
			k.stepTm = n.after(wait+n.jitter(1000, 9000), n.netStep)
			if k.alone >= 3 {
				k.alone, k.rest = 0, now.Add(time.Minute)
			}
			return
		}
		if !k.shifted && len(k.spoke) > 0 && !n.netReached() {
			// Somebody spoke, and nobody has our last turns. Most likely
			// another leads at the very same moments and the rounds are of one
			// length, so that they would go on meeting (with the real modem,
			// 2 Jan 2027: three rounds running). One of us must be heard.
			k.shifted = true
			k.stepTm = n.after(n.jitter(200, 4000), n.netStep)
			return
		}
		k.shifted = false
	}
	if !k.leading {
		for a := range k.silent {
			delete(k.silent, a)
		}
	}
	if k.garbled > 0 && slices.ContainsFunc(k.slots, func(s netSlot) bool { return s.a == None && !s.long }) && k.rolled < netRollMost {
		k.roll, k.rollAt = true, time.Time{} // answers to the roll met
	}
	n.netGather(p)
	n.netMissing()
	over := len(k.pend) == 0
	calm := n.netCalm() && !k.called && k.budget == 0
	called := k.called
	k.called = false
	ask := k.ask
	if k.ask = false; ask && (over && k.round1() || len(k.pend) > 0) || n.netRolls() || k.garbled > 0 && !n.netAll() {
		over, calm = false, false
	} else if over && called && !k.leading {
		calm = true // just our word that we have nothing
	} else if over && (!k.leading || n.netAll() || !k.round1() && !slices.ContainsFunc(n.netNear(), n.netOwes)) {
		k.leading = false
		return
	}
	if k.host != n.Cfg.Call {
		n.netNewHost()
		k.recs, k.acked = nil, map[Addr]map[byte]time.Time{}
	}
	first := !k.leading
	k.leading, k.host, k.hostAt = true, n.Cfg.Call, now
	var slots []netSlot
	start := now
	p.enqueue(&txItem{f: &Frame{Type: TChat, Payload: []byte{chatPack}}, prio: prioAck, first: first, again: func() {
		n.netStepIn(500 * time.Millisecond)
	}, hold: func() bool {
		// Another may have taken the lead while this waited. Its numbers are
		// not ours: a line would be told as received with one of them.
		return k.host != n.Cfg.Call || n.L.Now().Sub(start) > 8*time.Second
	}, make: func() *Frame {
		if n.netAll() {
			for _, r := range k.pend {
				r.brief = r.named || r.l == nil && r.sent == 0
			}
		}
		k.mine++ // never a number of ours again, whoever has led meanwhile
		k.num = k.mine
		if calm = calm && n.netCalm(); calm {
			over = true
		} else {
			slots = n.netSlots()
		}
		turns := n.netTurns(slots)
		f := n.netBuild(turns, true, over)
		if f == nil {
			slots, turns = nil, n.netTurns(nil)
			f = n.netBuild(turns, true, over)
		}
		if f != nil && slots != nil && slices.ContainsFunc(k.pend, func(r *packRec) bool { return r.sent == 0 && n.L.Now().Sub(r.at) > 15*time.Second }) {
			// More is waiting than fits: another goes at once.
			slots = nil
			f.Payload = n.netNoTurns(f.Payload)
		}
		k.spoke = map[Addr]bool{}
		if len(slots) > 0 {
			k.more = map[Addr]bool{}
		}
		return f
	}, done: func(ok bool) {
		if !ok {
			k.leading = false
			return
		}
		now := n.L.Now()
		if over {
			k.leading, k.slots, k.until = false, nil, now
			if !n.netAll() && n.isRepeater() {
				n.netWatch(p, now.Add(12*time.Second))
			}
			n.netPeerSure(0)
			if num := k.num; !n.netAsks() {
				n.after(netSure, func() { n.netSureOf(num, now, 0) })
			}
			if calm && (n.netAsks() || n.netTells()) {
				// Where not all hear each other, receipts that nobody asks for
				// would meet. So a pause brings turns. Elsewhere each says by
				// itself what it has, and only who has said nothing is asked:
				// one that was sending when the line came knows of none.
				d := netAsk
				if !n.netAsks() {
					d = netIdle + time.Duration(len(n.chatOthers()))*netTell + 3*time.Second
				}
				n.after(d, func() {
					if k.host == n.Cfg.Call && !k.leading && !k.talkAt.After(now) && !k.hostAt.After(now) && slices.ContainsFunc(n.netNear(), n.netMute) {
						k.ask = true
						for _, r := range k.recs {
							if !n.netAsks() && r.line && !r.named && r.sent < 3 && slices.Contains(r.packs, k.num) && !slices.Contains(k.pend, r) {
								r.brief = false
								k.pend = append(k.pend, r) // along with the turns, which saves a round
							}
						}
						n.netStepIn(0)
					}
				})
			}
			return
		}
		k.slots, k.away = slots, false
		d := netLag
		for _, s := range slots {
			d += s.dur()
		}
		if slots == nil {
			d = 300 * time.Millisecond
		} else {
			k.round++
			if k.round%4 == 0 {
				d += netOpen + 2*time.Second // a moment for anything else that waits for the channel
			}
		}
		if peers := n.netPeers(); slots != nil && len(peers) > 0 && peers[0].String() < n.Cfg.Call.String() {
			d += netLong // two clouds at the very same moments would not hear each other, round after round
		}
		k.until = now.Add(d)
		p.setNav(k.until)
		if slots != nil && !n.netAll() && n.isRepeater() {
			n.netWatch(p, k.until)
		}
		n.netStepIn(d)
	}})
}

// netReached says whether anybody has the last turns that we gave out.
func (n *Node) netReached() bool {
	k := &n.ct.net
	for _, got := range k.acked {
		if n.netFresh(got[k.num]) {
			return true
		}
	}
	return false
}

// netTells says whether the chat is small enough for receipts in a pause.
func (n *Node) netTells() bool {
	o := len(n.chatOthers())
	return o <= chatFew || o <= netMany && n.netAll()
}

// netAsks says whether the leader asks for receipts after a pause, as those who
// send them do not all hear each other and would meet.
func (n *Node) netAsks() bool {
	o := len(n.chatOthers())
	return o > 1 && o <= chatFew && n.netSplit()
}

// netSureOf sends a line of the leader's own again when nobody has said that it
// came. For the others' lines its packs are the answer, for its own there is
// none but this. Once somebody has spoken, whoever lacks it will say so.
func (n *Node) netSureOf(num byte, sent time.Time, looks int) {
	k := &n.ct.net
	i := slices.IndexFunc(k.recs, func(r *packRec) bool { return r.l != nil && slices.Contains(r.packs, num) })
	if i < 0 || k.host != n.Cfg.Call || k.leading || k.talkAt.After(sent) || slices.ContainsFunc(n.chatOthers(), func(a Addr) bool { return n.netFresh(k.acked[a][num]) }) {
		return
	}
	r, p := k.recs[i], n.netPort()
	if p == nil || r.sent >= 3 || r.sent >= 2 && !n.netTells() || slices.Contains(k.pend, r) {
		return
	}
	if (p.m.Busy() || n.netMail(p)) && looks < 20 { // that may be it
		n.after(n.jitter(1500, 2500), func() { n.netSureOf(num, sent, looks+1) })
		return
	}
	r.brief = false
	k.pend = append(k.pend, r)
	n.netStepIn(0)
}

// netOwnLost looks after a line of the leader's own when mail has begun
// meanwhile: then there are no more turns in which someone would say what is
// missing, and it goes again as any other line does beside mail.
func (n *Node) netOwnLost(l *ChatLine) {
	p := n.netPort()
	if p == nil || l.net != netTaken || len(l.Heard) > 0 || l.Passed != None || n.L.Now().Sub(l.wrote) > chatStale {
		return
	}
	if n.ct.net.leading || !n.netMail(p) {
		n.after(netLost/2, func() { n.netOwnLost(l) })
		return
	}
	l.net = 0
	n.chatTransmit(l, true)
}

// netCalm says whether people speak one at a time, as in most chats. Turns
// would only make them wait then: a word from the leader that it has the line
// is enough, and receipts wait for a pause.
func (n *Node) netCalm() bool {
	k, now := &n.ct.net, n.L.Now()
	rush := netRush
	if !n.netAll() && n.chatLately() < 3 {
		rush = netBrief
	}
	if !k.met.IsZero() && now.Sub(k.met) < rush || len(k.more) > 0 {
		return false
	}
	lines := 0
	for _, r := range k.pend {
		if r.line || r.l != nil {
			lines++
		}
	}
	return lines <= 1
}

// round1 says whether the last round had anything in it that needs telling.
func (k *chatNet) round1() bool {
	for _, r := range k.recs {
		if slices.Contains(r.packs, k.num) {
			return true
		}
	}
	return false
}

func (s netSlot) dur() time.Duration {
	if s.long {
		return netLong
	}
	return netShort
}

// netPeers lists the other clouds in reach that share the channel with this
// one. Each has stations that the other does not hear, and where one cloud
// could not hear everybody nobody gave any turns: with two clouds and three
// stations each, nine lines in ten missed someone. So each gives turns to its
// own, and leaves the next cloud a part of every round to do the same. To its
// own that is the other's turn, so they keep still.
func (n *Node) netPeers() (out []Addr) {
	if !n.isRepeater() || n.ct.net.off {
		return nil
	}
	for a := range n.ct.net.shares { // it says so itself, and its signed call may be long in coming
		if n.netHears(a) {
			out = append(out, a)
		}
	}
	slices.SortFunc(out, func(a, b Addr) int { return strings.Compare(a.String(), b.String()) })
	return out
}

// netNear lists those to whom this station gives turns when it leads.
func (n *Node) netNear() []Addr {
	o, peers := n.chatOthers(), n.netPeers()
	if len(peers) == 0 {
		return o
	}
	return slices.DeleteFunc(o, func(a Addr) bool {
		nb := n.nb[a]
		return slices.Contains(peers, a) || !n.netHears(a) || nb != nil && nb.Home != n.Cfg.Call && slices.Contains(peers, nb.Home)
	})
}

// netPeerSure sends again what another cloud has not been heard to pass on.
func (n *Node) netPeerSure(looks int) {
	if len(n.netPeers()) == 0 || looks > 8 {
		return
	}
	n.after(n.jitter(9000, 14000), func() {
		k, p := &n.ct.net, n.netPort()
		if p == nil || k.leading {
			return
		}
		if p.m.Busy() || n.L.Now().Before(k.until) {
			n.netPeerSure(looks + 1)
			return
		}
		for _, r := range k.recs {
			if r.sent < 4 && len(r.over) > 0 && slices.ContainsFunc(n.netPeers(), func(a Addr) bool { return r.over[a] }) && !slices.Contains(k.pend, r) {
				r.brief = false
				k.pend = append(k.pend, r)
			}
		}
		if len(k.pend) > 0 {
			n.netStepIn(0)
		}
	})
}

// netPeerPack is called when another cloud has given turns to its own. What
// we sent it and it does not pass on goes again, and our own round comes when
// it has left us room.
func (n *Node) netPeerPack(p *port, f *Frame, slots []netSlot, over bool, lines map[chatRef]bool, names map[uint32]bool) {
	k, now := &n.ct.net, n.L.Now()
	began := now.Add(-p.air(packRoom, false) - time.Second)
	for _, r := range k.recs {
		if !r.over[f.Prev] {
			continue
		}
		num := r.num
		if r.l != nil {
			num = r.l.Num
		}
		if lines[chatRef{r.src, num}] || names[r.id] {
			delete(r.over, f.Prev)
		} else if r.last.After(began) {
			continue
		} else if r.lacks++; r.lacks < 2 && !over {
			continue // it may have more waiting than fitted in
		} else if r.sent < 5 && now.Sub(r.at) < chatLate && !slices.Contains(k.pend, r) {
			r.brief = false
			k.pend = append(k.pend, r)
		}
	}
	at, mine, end := now.Add(50*time.Millisecond), time.Time{}, now
	k.budget = 0
	for _, s := range slots {
		if s.a == n.Cfg.Call {
			if k.budget++; mine.IsZero() {
				mine = at
			}
		}
		at = at.Add(s.dur())
		end = at
	}
	k.away = true
	k.stepTm.Stop()
	k.stepTm = nil
	switch {
	case !mine.IsZero():
		k.until, k.called = mine, true
		p.setNav(mine)
		n.netStepIn(mine.Sub(now))
	case len(slots) > 0:
		k.until = end
		p.setNav(end)
		n.netStepIn(end.Sub(now))
	case !over: // more of it follows at once
		k.until = now.Add(5 * time.Second)
		p.setNav(k.until)
		n.netStepIn(5 * time.Second)
	case k.leading:
		k.until = now // it needs no more of what we left it
		n.netStepIn(0)
	case len(k.pend) > 0:
		n.netStepIn(n.jitter(150, 500))
	}
}

// netSlots puts those known to have something first.
func (n *Node) netSlots() []netSlot {
	k := &n.ct.net
	out := n.netOwnSlots()
	peers := n.netPeers()
	if k.budget > 0 {
		out = out[:min(len(out), max(k.budget-1, 1))]
	}
	k.budget = 0
	if len(peers) == 0 {
		return out
	}
	i := slices.Index(peers, k.lastTo) + 1
	k.lastTo = peers[i%len(peers)]
	for range netCell {
		out = append(out, netSlot{a: k.lastTo, long: true})
	}
	return out
}

func (n *Node) netOwnSlots() []netSlot {
	k := &n.ct.net
	var out []netSlot
	if n.netRolls() {
		known := n.netNear()
		for _, a := range known {
			if k.more[a] || !k.frees[a] {
				out = append(out, netSlot{a: a, long: true})
			}
		}
		for i := range max(netRollOf-k.rolled-len(out), 3) {
			s := netSlot{}
			if i < len(known) {
				s.have = shortName(known[len(known)-1-i])
			}
			out = append(out, s)
		}
		k.roll, k.rollAt, k.rolled = false, n.L.Now(), k.rolled+1
		return out
	}
	// A line begun in a short slot holds up those who hear it. Where some do
	// not, every slot has to hold a whole line.
	deaf := !n.netAll()
	others, now := n.netNear(), n.L.Now()
	rest, free := map[Addr]bool{}, 0
	if deaf && n.netNewcomers() {
		free = 1
	}
	if deaf && (len(others) > netTwo || k.garbled > 0) {
		rest = n.netRest(others, netTwo)
		if len(rest) > 0 {
			free = max(free, 1)
		}
	}
	k.garbled = 0
	for _, a := range others {
		if rest[a] || k.silent[a] >= 6 && k.round%4 != 0 {
			continue // gone, most likely, or its turn comes in a later round
		}
		k.given[a] = now
		s := netSlot{a: a, long: k.more[a] || deaf}
		for i := 0; i < 16; i++ {
			if n.netFresh(k.acked[a][k.num-1-byte(i)]) {
				s.have |= 1 << i
			}
		}
		out = append(out, s)
	}
	slices.SortStableFunc(out, func(a, b netSlot) int {
		switch {
		case a.long == b.long:
			return 0
		case a.long:
			return -1
		}
		return 1
	})
	out = out[:min(len(out), 12)]
	for range free {
		out = append(out, netSlot{a: None, long: true})
	}
	return out
}

// netRolls says whether this cloud is to call the roll: to give a number of
// short slots for anyone, in which those who chat say that they are here, with
// the short names of those it knows in place of what they have. Just
// after a cloud has started it knows nobody, and where they hear only the cloud
// all their greetings, calls and receipts met for minutes.
func (n *Node) netRolls() bool {
	k := &n.ct.net
	return k.roll && n.isRepeater() && n.netPort() != nil && n.L.Now().Sub(k.rollAt) > 15*time.Second
}

// netRollSoon has this cloud call the roll, in place of everyone's greetings.
func (n *Node) netRollSoon(d time.Duration) {
	k := &n.ct.net
	if k.off || !n.isRepeater() || n.netPort() == nil || k.rolled >= netRollMost {
		return
	}
	k.roll = true
	n.after(d, func() {
		if k.roll && !k.leading && (k.stepTm == nil || k.stepTm.dead) {
			n.netStepIn(0)
		}
	})
}

// netCrowd is how many others there may be in the chat: those we know, or as
// many as our cloud says it knows, or a few if it has said nothing yet. Those
// who hear the cloud and not each other do not know of each other at first.
func (n *Node) netCrowd() int {
	o := len(n.chatOthers())
	if n.isRepeater() || n.home == None || !n.up(n.home) {
		return o
	}
	if v, ok := n.ct.net.able[n.home]; ok && v&127 > 0 {
		return max(o, int(v&127))
	}
	return max(o, 4)
}

// netWatch looks for lines that met, after the leader's pack number num and
// until then. The channel was taken, and nothing could be read: two who do not
// hear each other have spoken at once. They would try again blindly, and meet
// others. So they are given turns without delay.
func (n *Node) netWatch(p *port, until time.Time) {
	k := &n.ct.net
	if !slices.ContainsFunc(k.slots, func(s netSlot) bool { return s.a == None }) {
		return
	}
	num, from := k.num, time.Time{}
	k.watchTm.Stop()
	var look func()
	look = func() {
		now := n.L.Now()
		if k.host != n.Cfg.Call || k.num != num || p.sending {
			return
		}
		busy := p.m.Busy()
		switch {
		case busy && from.IsZero():
			from = now
		case !busy && !from.IsZero():
			if d := now.Sub(from); p.lastAir.Before(from) && d < 9*time.Second {
				k.garbled++
			}
			from = time.Time{}
		}
		if now.Before(until) || busy && now.Before(until.Add(5*time.Second)) {
			k.watchTm = n.after(100*time.Millisecond, look)
		}
	}
	k.watchTm = n.after(100*time.Millisecond, look)
}

// netRest lists those who have no slot of their own in this round. Where not
// all hear each other a slot holds a whole line, and with five of them a round
// took 25 seconds, most of it for receipts. So two at a time give theirs, and
// whoever has a line meanwhile speaks in the slot for anyone.
func (n *Node) netRest(others []Addr, two int) map[Addr]bool {
	k := &n.ct.net
	rest := map[Addr]bool{}
	var can []Addr
	for _, a := range others {
		if k.frees[a] && !k.more[a] {
			can = append(can, a)
		}
	}
	slices.SortStableFunc(can, func(a, b Addr) int {
		if x, y := n.netOwes(a), n.netOwes(b); x != y {
			if x {
				return -1
			}
			return 1
		}
		return k.given[a].Compare(k.given[b])
	})
	for _, a := range can[min(two, len(can)):] {
		rest[a] = true
	}
	return rest
}

// netMute says whether a station has not said that it has the last lines, or
// that it lacks them.
func (n *Node) netMute(a Addr) bool {
	k := &n.ct.net
	return k.silent[a] < 3 && slices.ContainsFunc(k.recs, func(r *packRec) bool {
		return r.src != a && !r.named && slices.Contains(r.packs, k.num) &&
			!slices.ContainsFunc(r.packs, func(p byte) bool { return n.netFresh(k.acked[a][p]) })
	})
}

// netOwes says whether a station has had no slot since a line went out that it
// has not said to have.
func (n *Node) netOwes(a Addr) bool {
	k := &n.ct.net
	if k.silent[a] >= 3 {
		return false
	}
	return slices.ContainsFunc(k.recs, func(r *packRec) bool {
		return r.src != a && !r.named && len(r.packs) > 0 && r.last.After(k.given[a]) &&
			!slices.ContainsFunc(r.packs, func(p byte) bool { return n.netFresh(k.acked[a][p]) })
	})
}

// netNewcomers says whether this round should have a slot for anyone who is not
// named in it. Where some hear only the cloud, one whose first line met another
// was given no turn, as the cloud did not know of it. It had to find a gap
// between the rounds, and there is none: lines waited minutes for it, or for
// good. Versions before this one let such a slot pass.
func (n *Node) netNewcomers() bool {
	c, now := &n.ct, n.L.Now()
	if now.Sub(c.since) < netNew {
		return true
	}
	for _, w := range c.who {
		if now.Sub(w.came) < netNew {
			return true
		}
	}
	return c.net.round%3 == 0
}

// netMine says whether a slot is for this station, by its place among all.
func (n *Node) netMine(i int, s netSlot) bool {
	return s.a == n.Cfg.Call || s.a == None && n.ct.net.free && n.ct.net.freeAt == i
}

// netTakeFree decides whether this station, which the leader has not named,
// speaks in the slot for anyone. Others may want it too, and they may not hear
// each other, so after each time in vain it is less likely to.
func (n *Node) netTakeFree(slots []netSlot) bool {
	k, now := &n.ct.net, n.L.Now()
	used := k.free
	if slices.ContainsFunc(slots, func(s netSlot) bool { return s.a == n.Cfg.Call }) {
		k.unnamed, k.namedAt = 0, now
		return false
	}
	var open []int
	for i, s := range slots {
		if s.a == None {
			open = append(open, i)
		}
	}
	if len(open) == 0 {
		return false
	}
	k.freeAt = open[n.rng.Intn(len(open))]
	if !slots[k.freeAt].long { // the roll is called
		me := shortName(n.Cfg.Call)
		if !n.netListens() || slices.ContainsFunc(slots, func(s netSlot) bool { return s.a == None && s.have == me }) {
			return false
		}
		k.owe, k.unnamed = true, 0
		return true
	}
	odds := 1
	if i := slices.IndexFunc(k.pend, func(r *packRec) bool { return r.l != nil }); i >= 0 {
		if used && k.pend[i].l.tries > 0 {
			k.unnamed = min(k.unnamed+1, 3)
		} else if k.pend[i].l.tries == 0 {
			k.unnamed = 0
		}
		if len(open) == 1 {
			odds += k.unnamed
		}
	} else {
		if !n.netListens() || now.Sub(k.namedAt) < netNew {
			return false
		}
		if used {
			k.unnamed = min(k.unnamed+1, 4)
		}
		k.owe = true // so that the leader knows of us, if nobody has a line
		odds = 2 * (1 + k.unnamed)
	}
	return n.rng.Intn(odds) == 0
}

func (n *Node) netTurns(slots []netSlot) []byte {
	b := []byte{n.ct.net.num, byte(netLong / (100 * time.Millisecond)), byte(netShort / (100 * time.Millisecond)), byte(len(slots))}
	for _, s := range slots {
		b = append(b, s.a[:]...)
		if s.long {
			b = append(b, 1)
		} else {
			b = append(b, 0)
		}
		b = binary.BigEndian.AppendUint16(b, s.have)
	}
	return b
}

// netNoTurns takes the turns out of a pack again.
func (n *Node) netNoTurns(b []byte) []byte {
	k := int(b[6])
	out := append([]byte(nil), b[:6]...)
	out = append(out, 0)
	return append(out, b[7+10*k:]...)
}

// netMissing puts back what somebody has not got.
func (n *Node) netMissing() {
	k, now := &n.ct.net, n.L.Now()
	k.recs = slices.DeleteFunc(k.recs, func(r *packRec) bool { return now.Sub(r.at) > chatLate || r.sent >= 5 })
	quiet, peers := map[Addr]bool{}, n.netPeers()
	for _, r := range k.recs {
		if r.named || slices.Contains(k.pend, r) {
			continue
		}
		missing := false
		for _, s := range k.slots {
			if s.a == None || s.a == r.src || k.silent[s.a] >= 3 || slices.Contains(peers, s.a) {
				continue
			}
			has := false
			for _, p := range r.packs {
				has = has || n.netFresh(k.acked[s.a][p])
			}
			if !has {
				missing = true
				if !k.spoke[s.a] {
					quiet[s.a] = true
				}
			}
		}
		if missing {
			r.brief = false
			k.pend = append(k.pend, r)
		}
	}
	for a := range quiet {
		k.silent[a]++
	}
}

// netReceipt reads the marks that stand among the receipts of a line.
func (n *Node) netReceipt(p *port, f *Frame, a Addr, v uint32) bool {
	k := &n.ct.net
	if k.off || v < markSelf {
		return false
	}
	if v < markHave {
		if a == f.Src {
			k.reads(a, true)
			n.readWord(p, a, byte(v>>8))
			k.able[a] = byte(v & 127)
			k.frees[a] = v&selfFree != 0
			if v&selfAll != 0 {
				k.able[a] |= 128
			}
			if v&selfMore != 0 {
				k.more[a] = true
			}
			if v&selfOnce != 0 {
				k.met = n.L.Now()
			}
		}
		return true
	}
	num := byte(v >> 16)
	if a != n.Cfg.Call && v&1 != 0 && !n.netFresh(k.have[num]) {
		n.chatUnheard()
	}
	n.netMissed(f.Src, a, num, uint16(v))
	for i := 0; i < 16; i++ {
		if v&(1<<i) == 0 {
			continue
		}
		if a == n.Cfg.Call {
			if k.acked[f.Src] == nil {
				k.acked[f.Src] = map[byte]time.Time{}
			}
			k.acked[f.Src][num-byte(i)] = n.L.Now()
		}
		n.netTold(f.Src, a, num-byte(i))
	}
	if a == n.Cfg.Call {
		k.silent[f.Src] = 0
		if !k.leading && k.host == a && v&0xFFFF != 0 {
			for _, r := range k.recs { // what it misses goes again
				if !r.named && r.src != f.Src && r.sent < 4 && !slices.Contains(k.pend, r) && !slices.ContainsFunc(r.packs, func(p byte) bool { return num-p > 15 || n.netFresh(k.acked[f.Src][p]) }) {
					r.brief = false
					k.pend = append(k.pend, r)
				}
			}
			if len(k.pend) > 0 {
				n.netStepIn(n.jitter(200, 500))
			}
		}
	}
	return true
}

// netMissed sends a line of our own again that the leader only named, when one
// who hears us has missed it. Any other the leader would send.
func (n *Node) netMissed(who, host Addr, num byte, have uint16) {
	k, now := &n.ct.net, n.L.Now()
	if host != k.host || host == n.Cfg.Call || n.ct.who[who] == nil || !n.netHears(who) {
		return
	}
	for _, l := range n.ct.lines {
		if !l.Mine || !l.named || l.net != netTaken || l.tries >= 3 || len(l.packs) == 0 || now.Sub(l.wrote) > chatLate || slices.Contains(l.Heard, who) {
			continue
		}
		if i := num - l.packs[len(l.packs)-1]; i > 15 || have&(1<<i) != 0 {
			continue
		}
		l.net = netWaits
		k.pend = append(k.pend, &packRec{l: l, src: n.Cfg.Call, line: true, at: now})
		if now.Before(k.until.Add(netOpen)) {
			n.netOpenIn()
		} else {
			n.netFlushIn(n.jitter(300, 1500))
		}
	}
}

// netTold notes that a station has a pack of the leader's, and so a line of ours in it.
func (n *Node) netTold(who, host Addr, num byte) {
	if who == n.Cfg.Call || host != n.ct.net.host {
		return
	}
	for _, l := range n.ct.lines {
		if l.Mine && slices.Contains(l.packs, num) && n.L.Now().Sub(l.wrote) < chatLate {
			if l.named && !n.netHears(who) {
				continue // it was told of the line, which the leader does not pass on, and cannot have heard it
			}
			n.chatTaken(who, l.Num)
		}
	}
}

// ---- following ----

// netHeard keeps time by every chat frame that comes in: one who began in a
// short slot has pushed back those after it.
func (n *Node) netHeard(p *port, f *Frame) {
	k, now := &n.ct.net, n.L.Now()
	if k.off || p != n.netPort() {
		return
	}
	k.direct[f.Prev] = now
	if f.Type == TChat && len(f.Payload) > 0 && f.Payload[0] != chatGot {
		k.talkAt = now
		if k.tellTm != nil && !k.tellTm.dead || k.telling {
			n.netTellIn(netIdle) // not in the middle of a talk
		}
	}
	k.spoke[f.Prev] = true
	i := slices.IndexFunc(k.slots, func(s netSlot) bool { return s.a == f.Prev })
	if i < 0 {
		i = slices.IndexFunc(k.slots, func(s netSlot) bool { return s.a == None && s.long })
	}
	if i < 0 || k.away || !now.Before(k.until.Add(netLong)) {
		return
	}
	end, mine, past := now, time.Time{}, false
	for j, s := range k.slots[i+1:] {
		if n.netMine(i+1+j, s) {
			mine = end.Add(50 * time.Millisecond)
			past = true
		}
		end = end.Add(s.dur())
	}
	if past && (mine.After(k.slotAt) || k.skipped) && !k.slotAt.IsZero() {
		n.netSlotAt(p, mine)
	}
	if end.After(k.until) {
		k.until = end
		p.setNav(end)
	}
	if k.leading {
		k.stepTm.Stop()
		k.stepTm = nil
		n.netStepIn(0)
	}
}

func (n *Node) netSlotAt(p *port, at time.Time) {
	k := &n.ct.net
	k.slotAt, k.skipped = at, false
	looks := 0
	var start func()
	k.slotTm.Stop()
	start = func() {
		own := slices.ContainsFunc(k.pend, func(r *packRec) bool { return r.line || r.l != nil })
		if !own && !(k.owe && n.netListens()) {
			k.slotAt = time.Time{}
			return
		}
		if p.m.Busy() && looks < 4 {
			looks++ // most likely the one before is still letting go
			k.slotTm = n.after(150*time.Millisecond, start)
			return
		}
		if p.m.Busy() {
			k.skipped = true // whoever it is, the turns go on from its end
			return
		}
		k.slotAt = time.Time{}
		began := n.L.Now()
		p.enqueue(&txItem{f: &Frame{Type: TChat, Payload: []byte{chatPack}}, prio: prioAck, again: func() {},
			hold: func() bool { return n.L.Now().Sub(began) > 700*time.Millisecond }, make: func() *Frame {
				if !k.free || len(k.slots) <= k.freeAt || k.slots[k.freeAt].long {
					if f := n.netBuild(nil, false, false); f != nil {
						return f
					}
				}
				return n.netGot()
			}})
	}
	k.slotTm = n.after(at.Sub(n.L.Now()), start)
}

// netTellIn has this station say what it has got once the talk pauses, each
// in its turn. What it has not got it says at once.
func (n *Node) netTellIn(d time.Duration) {
	k := &n.ct.net
	k.tellTm.Stop()
	k.telling = false
	pause := d >= netIdle
	if o := len(n.chatOthers()); pause && !k.lacks && (!n.netTells() || o > 1 && n.netSplit()) {
		return // along with our own next line only
	}
	for _, a := range n.chatOthers() {
		if a != k.host && a.String() < n.Cfg.Call.String() {
			d += netTell
		}
	}
	looks, late := 0, 0
	var tell func()
	tell = func() {
		p, now := n.netPort(), n.L.Now()
		if p == nil || !k.owe || k.host == None || k.host == n.Cfg.Call || now.Sub(k.hostAt) > time.Minute || !n.netListens() || n.netMail(p) || now.Before(k.until) {
			return
		}
		if p.m.Busy() {
			if looks++; looks < 8 {
				k.tellTm = n.after(n.jitter(300, 900), tell)
			}
			return
		}
		// Someone may have begun to speak just before, unheard as yet: then
		// this waits for the next pause, and leaves the leader its answer.
		k.telling = pause
		mine := k.tellTm
		p.enqueue(&txItem{f: &Frame{Type: TChat, Payload: []byte{chatPack}}, prio: prioBulk, again: func() {
			// It waited too long behind another frame, such as a call (with the
			// real modem, 2 Jan 2027: the writer never heard that the line had
			// come). It is tried again, but not for ever.
			if late++; late <= 2 && k.owe && k.tellTm == mine && !mine.dead && !(pause && k.talkAt.After(now)) {
				k.tellTm = n.after(n.jitter(300, 1500), tell)
			}
		},
			hold: func() bool {
				return !k.owe || n.L.Now().Sub(now) > 4*time.Second || pause && k.talkAt.After(now)
			}, make: n.netGot})
	}
	k.tellTm = n.after(d, tell)
}

// netGot is a receipt by itself.
func (n *Node) netGot() *Frame {
	more := byte(0)
	if slices.ContainsFunc(n.ct.net.pend, func(r *packRec) bool { return r.l != nil }) {
		more = gotMore
	}
	f := &Frame{Type: TChat, Hops: 1, Next: Everyone, Src: n.Cfg.Call, Dst: Everyone, ID: n.newID(), Payload: append(append(n.chatHead(chatGot, 1), n.netHave()...), 1|gotFree|more|n.saysBrief(gotBrief)|n.chatIdle(), n.chatWord())}
	n.sealWith(f, false)
	n.ct.net.owe, n.ct.net.telling, n.ct.net.lacks = false, false, false
	return f
}

func (n *Node) netListens() bool { return n.chatSays() || n.isRepeater() }

// netOpenIn speaks without a turn when the leader has given none: it has
// closed the net, or has gone.
func (n *Node) netOpenIn() {
	k, now := &n.ct.net, n.L.Now()
	k.openTm.Stop()
	d := max(0, k.until.Sub(now)) + netOpen + n.jitter(0, 3000)
	k.openTm = n.after(d, func() {
		for _, r := range k.out { // sent, and the leader never said so
			if r.l.net == netSent && r.l.tries < 4 {
				r.l.net = netWaits
				k.pend = append(k.pend, r)
			}
		}
		k.out = nil
		if len(k.pend) == 0 {
			return
		}
		if p := n.netPort(); p != nil && p.m.Busy() && k.guess < 2 && len(k.slots) > 0 {
			// Most likely the leader, and we are missing its turns. Ours
			// would be somewhere in them, so wait for the next.
			k.guess++
			d := netLong
			for _, s := range k.slots {
				d += s.dur()
			}
			k.until = n.L.Now().Add(d)
			p.setNav(k.until)
			n.netOpenIn()
			return
		}
		n.netFlushIn(0)
	})
}

func (n *Node) onPack(p *port, f *Frame) {
	c, k, now := &n.ct, &n.ct.net, n.L.Now()
	if k.off || len(f.Payload) < 3 {
		return
	}
	k.reads(f.Prev, true)
	flags := f.Payload[2]
	if flags&packShare != 0 {
		k.shares[f.Prev] = true
	}
	r := reader{b: f.Payload[3:]}
	num := byte(0)
	var slots []netSlot
	if flags&packTurns != 0 {
		num = r.u8()
		r.u8()
		r.u8()
		for i := int(r.u8()); i > 0 && !r.bad; i-- {
			s := netSlot{a: r.addr()}
			s.long = r.u8()&1 != 0
			s.have = r.u16()
			slots = append(slots, s)
		}
	}
	whole, others := true, false
	names := map[uint32]bool{}
	type rec struct {
		g  *Frame
		id uint32
	}
	var recs []rec
	for len(r.b) > 0 && !r.bad {
		g := &Frame{Type: TChat, Prev: f.Prev, Next: Everyone, Dst: Everyone, Signed: true}
		g.Src, g.ID, g.Hops = r.addr(), r.u32(), r.u8()
		g.Payload = append([]byte(nil), r.take(int(r.u16()))...)
		if r.bad || !g.Src.Valid() {
			return
		}
		recs = append(recs, rec{g, g.ID})
		names[g.ID] = true
		if g.Src != n.Cfg.Call {
			others = others || len(g.Payload) == 0 || g.Payload[0] == chatLine
			if _, ok := k.got[g.ID]; !ok && len(g.Payload) == 0 && (g.Hops != recNamed || n.netHears(g.Src)) {
				whole = false
			}
		}
	}
	if r.bad {
		return
	}
	peer := n.isRepeater() && flags&packTurns != 0 && p == n.netPort() && slices.Contains(n.netPeers(), f.Prev)
	elsewhere := !n.isRepeater() && f.Prev != n.home && k.host == n.home && n.netLed() && flags&packShare != 0
	lead := flags&packTurns != 0 && !peer && !elsewhere && p == n.netPort() && !(k.leading && n.Cfg.Call.String() < f.Prev.String() && (n.isRepeater() || n.nb[f.Prev] == nil || n.nb[f.Prev].Role == Client))
	if lead {
		if k.host != f.Prev {
			n.netNewHost()
			k.leading = false
			k.stepTm.Stop()
			k.stepTm = nil
		}
		k.host, k.hostAt, k.num = f.Prev, now, num
		k.unled, k.guess = 0, 0
		k.led[f.Prev] = true
		k.owe = k.owe || others || !n.netFresh(k.have[num-1]) && len(k.have) > 0
		delete(k.have, num)
		if whole {
			k.have[num] = now
		}
		k.until = now // the slots follow below
		for _, s := range slots {
			for i := 0; i < 16; i++ {
				if s.have&(1<<i) != 0 {
					n.netTold(s.a, f.Prev, num-1-byte(i))
				}
			}
		}
	}
	for _, x := range recs {
		if x.g.Src == n.Cfg.Call {
			for _, l := range c.lines {
				if !l.Mine || len(x.g.Payload) == 0 && l.id != x.id {
					continue
				}
				if len(x.g.Payload) >= 6 && (x.g.Payload[0] != chatLine || binary.BigEndian.Uint32(x.g.Payload[2:]) != l.Num) {
					continue
				}
				named := len(x.g.Payload) == 0 && x.g.Hops == recNamed
				if lead {
					l.net = netTaken
					if l.named = named; named {
						l.packs = nil // it may have gone again since, for someone who missed it
					}
					l.packs = append(l.packs, num)
					k.pend = slices.DeleteFunc(k.pend, func(r *packRec) bool { return r.l == l })
				}
				if l.Passed == None && !named {
					l.Passed, c.noRelay = f.Prev, 0
				}
				if c.who[f.Prev] != nil {
					n.chatTaken(f.Prev, l.Num)
				}
			}
			continue
		}
		if len(x.g.Payload) == 0 {
			continue
		}
		key := seenKey(x.g.Src, x.g.ID)
		_, dup := n.seen[key]
		n.seen[key] = now
		k.got[x.id] = now
		n.chatEcho(x.g)
		if !dup {
			n.onChat(p, x.g)
		}
	}
	if peer {
		lines := map[chatRef]bool{}
		for _, x := range recs {
			if b := x.g.Payload; len(b) >= 6 && b[0] == chatLine {
				lines[chatRef{x.g.Src, binary.BigEndian.Uint32(b[2:])}] = true
			}
		}
		n.netPeerPack(p, f, slots, flags&packOver != 0, lines, names)
	}
	if elsewhere && len(slots) > 0 { // another cloud's round, which we can hear
		end := now
		for _, s := range slots {
			end = end.Add(s.dur())
		}
		p.setNav(end)
	}
	if !lead {
		return
	}
	// What the leader carries need not be passed on by another cloud as well.
	k.pend = slices.DeleteFunc(k.pend, func(r *packRec) bool { return r.l == nil && (names[r.id] || !r.line) })
	for _, r := range k.out {
		if r.l.net == netSent && r.l.tries < 5 {
			r.l.net = netWaits // it did not reach the leader
			k.pend = append(k.pend, r)
		}
	}
	k.out = nil
	n.netGather(p)
	for _, l := range c.lines {
		if !l.Mine || l.due || len(l.packs) > 0 || l.Passed != None {
			continue
		}
		unheard := (l.net == 0 || l.net == netSent) && l.tries > 0 && l.tries < 5 && len(l.Heard) == 0 && p.lastGroup.After(l.wrote) && now.Sub(l.wrote) < chatStale &&
			!slices.ContainsFunc(k.pend, func(r *packRec) bool { return r.l == l }) // it met another each time, when a message for several had ended
		if unheard || l.net == 0 && l.Status == "sent" && now.Sub(l.wrote) < 20*time.Second {
			l.net = netWaits
			k.pend = append(k.pend, &packRec{l: l, src: n.Cfg.Call, line: true, at: l.wrote})
		}
	}
	// The turns take the place of the receipts.
	c.owed = map[chatRef]chatOwed{}
	c.owedTm.Stop()
	c.clearAt, c.turnAt = time.Time{}, time.Time{}
	k.flushTm.Stop()
	k.flushTm = nil
	k.slots = slots
	k.slotTm.Stop()
	k.slotAt = time.Time{}
	if flags&packOver != 0 || len(slots) == 0 {
		k.slots = nil
		if flags&packOver != 0 {
			k.until = now.Add(-netOpen) // anyone may speak
			if whole && (len(k.have) == 1 || n.netFresh(k.have[num-1])) {
				n.netTellIn(netIdle)
			} else {
				k.lacks = true
				n.netTellIn(n.jitter(100, 1200))
			}
		}
		if flags&packOver == 0 {
			k.until = now.Add(4 * time.Second) // another pack follows at once
			p.setNav(k.until)
		}
	} else {
		at := now.Add(50 * time.Millisecond)
		k.free = n.netTakeFree(slots)
		for i, s := range slots {
			if n.netMine(i, s) {
				n.netSlotAt(p, at)
			}
			at = at.Add(s.dur())
		}
		k.until = at
		p.setNav(at.Add(netOpen)) // and the leader goes first then
	}
	k.openTm.Stop()
	if len(k.pend) > 0 {
		n.netOpenIn()
	}
}

// PackLines lists the lines in a chat frame, as writer and number: for tests.
func PackLines(f *Frame) (out []struct {
	From Addr
	Num  uint32
}) {
	add := func(a Addr, b []byte) {
		if len(b) >= 6 && b[0] == chatLine {
			out = append(out, struct {
				From Addr
				Num  uint32
			}{a, binary.BigEndian.Uint32(b[2:])})
		}
	}
	if len(f.Payload) < 3 || f.Payload[0] != chatPack || f.Signed {
		add(f.Src, f.Payload)
		return
	}
	r := reader{b: f.Payload[3:]}
	if f.Payload[2]&packTurns != 0 {
		r.take(3)
		r.take(10 * int(r.u8()))
	}
	for len(r.b) > 0 && !r.bad {
		a := r.addr()
		r.take(5)
		add(a, r.take(int(r.u16())))
	}
	return
}
