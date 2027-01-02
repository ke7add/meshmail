package core

import (
	"crypto/sha256"
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

// Messages to and from people on APRS. They travel over the mesh as ordinary
// mail between a station and an iGate, a station whose owner passes messages
// on to the internet. The first line of the text says what the mail is:
//
//	@aprs KE7ADD-4                  to the iGate: pass the rest on to KE7ADD-4
//	@from aprs KE7ADD-4 01A         from the iGate: KE7ADD-4 wrote the rest, number 01A
//	@status aprs confirmed 1122...  from the iGate: what became of a message
//
// Older versions show such mail as it is. The iGate signs what comes from
// APRS, so the signature says which iGate passed it on and nothing about who
// wrote it. Nothing here answers by itself, so two iGates cannot talk in
// circles.

// MaxOutside is the longest text of an APRS message.
const MaxOutside = 67

// Gateway is the box for messages of others that this iGate has to pass on to
// APRS, or has passed on. They are not mail for its owner.
const Gateway Box = "gateway"

// What has become of a message to or from APRS.
const (
	OutWaiting   = "waiting"
	OutConfirmed = "confirmed"
	OutFailed    = "failed"
	OutOwed      = "owed" // from APRS, delivered, and its sender not told yet
	OutDone      = "done" // from APRS, delivered, and its sender told if they asked
	OutStopped   = "stopped"
)

// OutState is kept with a message that this station wrote to APRS or passes
// on, in either direction.
type OutState struct {
	From  bool      `json:"from,omitempty"` // it came from APRS
	State string    `json:"state"`
	Note  string    `json:"note,omitempty"`
	Tries int       `json:"tries,omitempty"`
	Next  time.Time `json:"next,omitempty"`
}

// OutMail is what the first line of a message says.
type OutMail struct {
	What  string // to, from or status
	Call  string // on APRS
	No    string // from: the number its sender gave it, or empty
	State string // status: confirmed or failed
	ID    MailID // status: the message it is about
	Text  string
}

// ParseOutside reads a message to or from APRS.
func ParseOutside(body string) (o OutMail, ok bool) {
	line, text, _ := strings.Cut(body, "\n")
	w := strings.Split(line, " ")
	o.Text = text
	switch {
	case len(w) == 2 && w[0] == "@aprs":
		o.What, o.Call = "to", w[1]
	case (len(w) == 3 || len(w) == 4) && w[0] == "@from" && w[1] == "aprs":
		o.What, o.Call = "from", w[2]
		if len(w) == 4 {
			o.No = w[3]
		}
	case len(w) == 4 && w[0] == "@status" && w[1] == "aprs" && (w[2] == OutConfirmed || w[2] == OutFailed) && o.ID.Parse(w[3]) == nil:
		o.What, o.State = "status", w[2]
		return o, true
	default:
		return OutMail{}, false
	}
	return o, outCall(o.Call)
}

// outCall says whether a callsign can be one on APRS: 3 to 9 characters. The
// part after the dash may be letters there.
func outCall(c string) bool {
	base, ssid, dash := strings.Cut(c, "-")
	if len(c) > 9 || len(base) < 3 || dash && (len(ssid) < 1 || len(ssid) > 2) {
		return false
	}
	digit := false
	for _, r := range base + ssid {
		if (r < 'A' || r > 'Z') && (r < '0' || r > '9') {
			return false
		}
	}
	for _, r := range base {
		digit = digit || r >= '0' && r <= '9'
	}
	return digit // every callsign has one, and names such as SERVER have none
}

// cleanOutside makes text fit for APRS: one line, without the characters that
// mean something there.
func cleanOutside(s string) string {
	s = strings.Map(func(r rune) rune {
		switch {
		case r == '\n' || r == '\r' || r == '\t':
			return ' '
		case r < ' ' || r == 0x7f || r >= 0x80 && r < 0xa0 || r == utf8.RuneError:
			return -1
		}
		return r
	}, strings.ToValidUTF8(s, "?"))
	return strings.TrimSpace(s)
}

// CheckOutside says what is wrong with a message to APRS, and gives it tidied.
func CheckOutside(call, text string) (string, string, error) {
	call, text = strings.ToUpper(strings.TrimSpace(call)), cleanOutside(text)
	switch {
	case !outCall(call):
		return "", "", fmt.Errorf("Enter the callsign on APRS, such as KE7XYZ-7.")
	case text == "":
		return "", "", fmt.Errorf("Write a message first.")
	case strings.ContainsAny(text, "|~{"):
		return "", "", fmt.Errorf("An APRS message cannot have the characters | ~ or {.")
	case len(text) > MaxOutside:
		return "", "", fmt.Errorf("An APRS message can be %d characters. This one is %d.", MaxOutside, len(text))
	}
	return call, text, nil
}

// OutsideConfig switches the passing on of messages on, and says how. Both
// functions are called on the Loop, must not wait, and say whether the message
// went out.
type OutsideConfig struct {
	On    bool
	Quiet bool     // tell nobody of a switch to off: this is not the real channel
	Block []string // callsigns on APRS to take nothing from; without a number, all its numbers
	Send  func(from Addr, to, text, no string) bool
	Ack   func(by Addr, to, no string) bool
	Serve func(calls []string) // told which stations to ask for, when that may have changed
}

// Limits on what comes in from APRS, so that the internet cannot fill the
// channel. A message over a limit is not confirmed, so its sender's program
// tries it again a little later.
const (
	outGap     = time.Minute // between two for one station
	outStation = 10          // an hour, for one station
	outSender  = 10          // an hour, from one sender
	outAll     = 30          // an hour
	outWriter  = 20          // an hour, from one station to APRS
	outLife    = 24 * time.Hour
	outKeep    = 30 * 24 * time.Hour
	outRecent  = 24 * time.Hour
)

// outAgain is how long to wait after each time a message has gone to APRS
// unconfirmed. After the last it has failed.
var outAgain = []time.Duration{30 * time.Second, time.Minute, 2 * time.Minute, 4 * time.Minute, 8 * time.Minute, 5 * time.Minute}

type outPass struct {
	at       time.Time
	from, to string
}

type outLater struct {
	t            *Timer
	from, to, no string
}

type outside struct {
	cfg     OutsideConfig
	timer   *Timer
	passed  []outPass            // let in during the last hour
	onNet   map[string]time.Time // stations of ours seen on the internet themselves
	later   map[MailID]outLater  // left to another iGate first
	refused map[MailID]time.Time
	other   time.Time // when another iGate was last seen passing messages for our stations
	count   int       // refused since the start
}

// SetOutside starts or stops passing messages to and from APRS. What is still
// on its way from APRS is stopped when its sender is blocked or all is off.
func (n *Node) SetOutside(c OutsideConfig) {
	o := &n.out
	o.cfg = c
	o.timer.Stop()
	if o.onNet == nil {
		o.onNet, o.later, o.refused = map[string]time.Time{}, map[MailID]outLater{}, map[MailID]time.Time{}
	}
	for id, l := range o.later {
		l.t.Stop()
		delete(o.later, id)
	}
	for _, it := range n.Store.Items {
		if s := it.Outside; !c.On && !c.Quiet && s != nil && !s.From && s.State == OutWaiting && n.passes(it) {
			n.outcome(it, OutFailed, n.Cfg.Call.String()+" no longer passes messages to APRS")
			continue
		}
		if it.Outside == nil || !it.Outside.From || it.Box != Sent || it.Status == Delivered || it.Status == Expired {
			continue
		}
		m, _ := ParseOutside(it.Mail.Body)
		if !c.On {
			n.stopOutside(it, "Stopped: passing on messages from APRS was switched off")
		} else if n.blocked(m.Call) {
			n.stopOutside(it, "Stopped: "+m.Call+" was blocked")
		}
	}
	if c.On {
		o.timer = n.after(time.Second, n.outsideTick)
	}
}

// passes says whether a message to APRS is this station's to put there.
func (n *Node) passes(it *Item) bool {
	return it.Box == Gateway || it.Box == Sent && it.Mail.To == n.Cfg.Call
}

// fromOutside says whether a message came from APRS, wherever it is now.
func (it *Item) fromOutside() bool {
	if it.Mail.Kind != KindMail || it.Box == Sent && it.Outside == nil {
		return false
	}
	m, ok := ParseOutside(it.Mail.Body)
	return ok && m.What == "from"
}

// outsidePiece says whether a piece of a message that is passed on is the
// start of one from APRS. Such a message is nearly always a single piece.
func outsidePiece(b []byte) bool {
	r := reader{b: b}
	r.take(8)
	if r.u8() != 0 {
		return false
	}
	r.u8()
	r.take(7 * int(r.u8()))
	if h := r.take(3); h[0] != 'M' || h[1] != version || h[2] != KindMail {
		return false
	}
	r.take(8 + 7 + 7 + 4)
	r.take(int(r.u8()))
	r.u16()
	return !r.bad && strings.HasPrefix(string(r.b), "@from aprs ")
}

func (n *Node) stopOutside(it *Item, why string) {
	if x := n.xfers[it.Mail.ID]; x != nil {
		x.end()
	}
	it.retry.Stop()
	it.Status, it.Outside.State, it.Outside.Note = Expired, OutStopped, why
	n.step(it, why)
	n.Store.Save(it)
}

func (n *Node) blocked(call string) bool {
	base, _, _ := strings.Cut(call, "-")
	for _, b := range n.out.cfg.Block {
		if b == call || b == base {
			return true
		}
	}
	return false
}

// ComposeOutside sends a message to somebody on APRS through an iGate, which
// may be this station.
func (n *Node) ComposeOutside(via Addr, call, text string) (*Item, error) {
	call, text, err := CheckOutside(call, text)
	switch {
	case err != nil:
		return nil, err
	case call == n.Cfg.Call.String():
		return nil, fmt.Errorf("That is your own callsign. On APRS, use another number after the dash.")
	case !via.Valid():
		return nil, fmt.Errorf("Enter the callsign of the iGate to send it through.")
	case via == n.Cfg.Call && !n.out.cfg.On:
		return nil, fmt.Errorf("This station does not pass messages to APRS. Switch that on in Setup, under iGate, or enter another iGate.")
	case len(n.Cfg.Call.String()) > 9:
		return nil, fmt.Errorf("Your callsign is too long for APRS, which takes 9 characters.")
	}
	m := &Mail{Kind: KindMail, To: via, Subject: "APRS to " + call, Body: "@aprs " + call + "\n" + text}
	st := &OutState{State: OutWaiting}
	if via != n.Cfg.Call {
		return n.postItem(m, st)
	}
	if err := n.sign(m); err != nil {
		return nil, err
	}
	it := &Item{Mail: m, Box: Sent, Status: Delivered, Since: n.L.Stamp(), Read: true, Outside: st}
	n.step(it, "Signed and saved on this computer")
	if err := n.Store.Save(it); err != nil {
		return nil, fmt.Errorf("The message could not be saved, so it was not sent: %w", err)
	}
	n.passOutside(it)
	return it, nil
}

// outsideMail takes mail for this station that is about APRS, and says
// whether it was that and is dealt with. What came from APRS is left to the
// inbox, like any other mail.
func (n *Node) outsideMail(from Addr, m *Mail, trail []Addr) bool {
	o, ok := ParseOutside(m.Body)
	if !ok || m.Kind != KindMail || o.What == "from" {
		return false
	}
	if o.What == "status" {
		it := n.Store.Items[o.ID]
		n.takeQuietly(from, m)
		if it != nil && it.Outside != nil && !it.Outside.From && it.Mail.To == m.From && n.checkKey(m.From, m.Key) != "changed" {
			n.outcome(it, o.State, cleanOutside(o.Text))
		}
		return true
	}
	key := n.checkKey(m.From, m.Key)
	_, _, err := CheckOutside(o.Call, o.Text)
	why := ""
	switch {
	case !n.out.cfg.On:
		why = n.Cfg.Call.String() + " does not pass messages to APRS"
	case key == "changed":
		why = "it was signed with a different key than before, so " + n.Cfg.Call.String() + " did not pass it on"
	case err != nil || len(m.From.String()) > 9 || m.From.String() == o.Call:
		why = "APRS cannot carry it"
	case n.writes(m.From) >= outWriter:
		why = "too many messages to APRS from this station in the last hour"
	}
	it := &Item{Mail: m, Box: Gateway, Status: Received, Trail: trail, Since: n.L.Stamp(), Read: true, KeyState: key, Outside: &OutState{State: OutWaiting}}
	n.step(it, "Taken from "+from.String()+" to pass on to APRS")
	if n.Store.Save(it) != nil {
		n.sendStatus(from, m.ID, stNoRoom, nil)
		return true
	}
	n.Store.markDone(m.ID, n.L.Now())
	n.accept(from, m.ID)
	n.receipt(it, from)
	if why != "" {
		n.outcome(it, OutFailed, why)
		return true
	}
	n.passOutside(it)
	return true
}

func (n *Node) takeQuietly(from Addr, m *Mail) {
	n.Store.markDone(m.ID, n.L.Now())
	n.accept(from, m.ID)
	if from != m.From {
		n.post(&Mail{Kind: KindReceipt, To: m.From, Ref: m.ID})
	}
}

// writes counts the messages a station has had passed to APRS in the last hour.
func (n *Node) writes(a Addr) (k int) {
	for _, it := range n.Store.Items {
		if it.Box == Gateway && it.Mail.From == a && n.L.Stamp().Sub(it.Since) < time.Hour {
			k++
		}
	}
	return k
}

// outNo is the number a message of ours has on APRS. It comes from the
// message itself, so it stays the same over a restart.
func outNo(id MailID) string {
	const c = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	h := sha256.Sum256(append([]byte("aprs number "), id[:]...))
	return string([]byte{c[h[0]%24], c[h[1]%32], c[h[2]%32], c[h[3]%32]})
}

// passOutside puts a message on APRS, again and again until it is confirmed.
func (n *Node) passOutside(it *Item) {
	s, now := it.Outside, n.L.Stamp()
	m, _ := ParseOutside(it.Mail.Body)
	switch {
	case s.Tries >= len(outAgain):
		n.outcome(it, OutFailed, "it may have arrived, but "+m.Call+"'s program sent no confirmation")
		return
	case now.Sub(it.Since) > outLife:
		n.outcome(it, OutFailed, "the iGate had no internet for a day")
		return
	case !n.out.cfg.Send(it.Mail.From, m.Call, m.Text, outNo(it.Mail.ID)):
		s.Next = now.Add(30 * time.Second) // not connected
	default:
		n.step(it, "Put on APRS for "+m.Call)
		s.Next = now.Add(outAgain[s.Tries])
		s.Tries++
	}
	n.Store.Save(it)
}

// outcome notes how a message to APRS ended, and tells its writer.
func (n *Node) outcome(it *Item, state, note string) {
	if it.Outside.State == state || it.Outside.State == OutConfirmed {
		return
	}
	m, _ := ParseOutside(it.Mail.Body)
	it.Outside.State, it.Outside.Note = state, note
	if state == OutConfirmed {
		n.step(it, m.Call+" confirmed it on APRS")
	} else {
		n.step(it, "Not confirmed on APRS: "+note)
	}
	n.Store.Save(it)
	if it.Box == Gateway && it.Mail.From != n.Cfg.Call {
		n.postItem(&Mail{Kind: KindMail, To: it.Mail.From, Body: "@status aprs " + state + " " + it.Mail.ID.String() + "\n" + note}, &OutState{State: OutDone})
	}
}

// OutNotice says whether an item is only an iGate's word to a writer of what
// became of a message.
func (it *Item) OutNotice() bool {
	return it.Outside != nil && !it.Outside.From && it.Box == Sent && it.Outside.State == OutDone
}

// barred says whether a message from APRS would leave by HF, where the rules
// for a station that sends by itself are stricter: it waits for another way.
func (x *xfer) barred() bool {
	if !x.it.fromOutside() {
		return false
	}
	_, p, ok := x.n.nextHop(x.target, None)
	if !ok || !p.longRange() {
		return false
	}
	x.end()
	x.it.Status = Waiting
	x.n.step(x.it, "Waiting: messages from APRS are not sent on by HF")
	x.n.startIn(x.it, 5*time.Minute)
	return true
}

// serves says whether messages from APRS for a station are this iGate's to
// pass on: 2 if the station uses it as its home cloud or wrote to APRS through
// it, 1 if it is only known here, so that another iGate, if there is one, goes first, and 0 if not.
func (n *Node) serves(a Addr) int {
	now := n.L.Now()
	if a == n.Cfg.Call {
		return 2
	}
	if t, ok := n.out.onNet[a.String()]; ok && now.Sub(t) < outRecent || len(a.String()) > 9 {
		return 0 // it is on APRS itself, so it gets its messages there
	}
	r, ok := n.dir[a]
	if ok && r.Home == n.Cfg.Call && now.Sub(r.At) < 7*outRecent {
		return 2
	}
	for _, it := range n.Store.Items {
		if it.Box == Gateway && it.Mail.From == a && n.L.Stamp().Sub(it.Since) < outRecent {
			return 2
		}
	}
	if nb := n.nb[a]; nb != nil {
		if nb.Home == n.Cfg.Call {
			return 2
		}
		for _, lk := range nb.Links {
			if lk != nil && now.Sub(lk.Heard) < outRecent {
				return 1
			}
		}
	}
	if ok && now.Sub(r.At) < outRecent {
		return 1
	}
	return 0
}

// Served lists the stations this iGate takes messages from APRS for, those
// it is most sure of first.
func (n *Node) Served() []string {
	all := map[Addr]bool{n.Cfg.Call: true}
	for a := range n.dir {
		all[a] = true
	}
	for a := range n.nb {
		all[a] = true
	}
	for _, it := range n.Store.Items {
		if it.Box == Gateway {
			all[it.Mail.From] = true
		}
	}
	var by [3][]string
	for a := range all {
		k := n.serves(a)
		by[k] = append(by[k], a.String())
	}
	sort.Strings(by[1])
	sort.Strings(by[2])
	return append(by[2], by[1]...)
}

// OnInternet notes that a station is on APRS through the internet itself.
func (n *Node) OnInternet(call string) {
	if n.out.cfg.On && call != n.Cfg.Call.String() {
		n.out.onNet[call] = n.L.Now()
	}
}

// OtherGate notes that another iGate passes messages for stations known here.
func (n *Node) OtherGate(string) { n.out.other = n.L.Now() }

// outsideID numbers a message from APRS by what it says, so that it has the
// same number here at each iGate that passes it on. Stations and mailboxes
// then take it once, whatever version they run.
func outsideID(from, to, text, no string, now time.Time) (id MailID) {
	when := now.Unix() / 86400
	if no == "" {
		when = now.Unix() / 300 // nothing tells it from the same words written later
	}
	no, _, _ = strings.Cut(no, "}") // what follows it may differ from one try to the next
	h := sha256.Sum256([]byte(fmt.Sprintf("from aprs\n%s\n%s\n%s\n%s\n%d", from, to, no, text, when)))
	copy(id[:], h[:])
	return id
}

// FromOutside takes a message from APRS. no is the number its sender gave it,
// empty when no confirmation is asked for.
func (n *Node) FromOutside(from, to, text, no string) {
	a, err := ParseAddr(to)
	text = cleanOutside(text)
	if !n.out.cfg.On || err != nil || a.String() != to || !outCall(from) || from == to || text == "" || len(text) > 2*MaxOutside || strings.ContainsAny(no, " \n") || len(no) > 5 {
		return
	}
	if strings.HasPrefix(text, "?APRS") || strings.HasPrefix(text, "?PING") {
		return // questions for programs, not people
	}
	serve := n.serves(a)
	id := outsideID(from, to, text, no, n.L.Stamp())
	if it := n.Store.Items[id]; it != nil {
		if it.Outside != nil && it.Outside.State == OutDone && no != "" {
			it.Outside.State = OutOwed // asked again, so the confirmation was lost
			n.ackOutside(it)
		}
		return
	}
	_, gone := n.Store.State.Refused[id.String()]
	if serve == 0 || gone || n.Store.isDone(id) || n.out.later[id].t != nil {
		return
	}
	if serve == 1 && !n.out.other.IsZero() && n.L.Now().Sub(n.out.other) < outRecent {
		// The other iGate may be nearer to it. This one goes on only if the
		// station has not confirmed the message by then.
		n.out.later[id] = outLater{from: from, to: to, no: no, t: n.after(n.jitter(90000, 150000), func() {
			delete(n.out.later, id)
			if n.Store.Items[id] == nil {
				n.letIn(id, from, a, text, no)
			}
		})}
		return
	}
	n.letIn(id, from, a, text, no)
}

func (n *Node) letIn(id MailID, from string, to Addr, text, no string) {
	o, now := &n.out, n.L.Now()
	self := to == n.Cfg.Call // this station's owner: nothing goes on the air
	k := 0
	station, sender, soon := 0, 0, false
	for _, p := range o.passed {
		if now.Sub(p.at) >= time.Hour {
			continue
		}
		o.passed[k] = p
		k++
		if p.to == to.String() {
			station++
			soon = soon || now.Sub(p.at) < outGap
		}
		if p.from == from {
			sender++
		}
	}
	o.passed = o.passed[:k]
	if n.blocked(from) || !self && (soon || station >= outStation || sender >= outSender || k >= outAll) {
		if _, old := o.refused[id]; !old {
			o.count++
			o.refused[id] = now
		}
		return
	}
	head := "@from aprs " + from
	if no != "" {
		head += " " + no
	}
	m := &Mail{ID: id, Kind: KindMail, To: to, Subject: "APRS, not verified: " + from, Body: head + "\n" + text}
	s := &OutState{From: true, State: OutWaiting}
	if !self {
		if _, err := n.postItem(m, s); err == nil {
			o.passed = append(o.passed, outPass{now, from, to.String()})
			n.logf("Passing on a message from %s on APRS to %s", from, to)
		}
		return
	}
	if n.sign(m) != nil {
		return
	}
	it := &Item{Mail: m, Box: Inbox, Status: Received, Since: n.L.Stamp(), Outside: s}
	n.step(it, "Came from APRS by internet")
	if n.Store.Save(it) != nil {
		return
	}
	n.Store.markDone(id, now)
	s.State = OutOwed
	n.ackOutside(it)
	if n.OnMail != nil {
		n.OnMail(it)
	}
}

// outsideDelivered is told of every message that has reached its station.
// Only then is its sender on APRS told that it arrived.
func (n *Node) outsideDelivered(it *Item) {
	if it.OutNotice() {
		n.Store.Remove(it.Mail.ID)
		return
	}
	if it.Outside != nil && it.Outside.From && it.Outside.State != OutDone {
		it.Outside.State = OutOwed
		n.ackOutside(it)
	}
}

func (n *Node) ackOutside(it *Item) {
	m, _ := ParseOutside(it.Mail.Body)
	if m.No == "" || n.out.cfg.On && n.out.cfg.Ack(it.Mail.To, m.Call, m.No) {
		it.Outside.State = OutDone
	}
	n.Store.Save(it)
}

// OutsideAck takes a confirmation, or a refusal, seen on APRS. It may be for a
// message of ours, or one that another iGate sends for a station known here.
func (n *Node) OutsideAck(from, to, no string, refused bool) {
	if !n.out.cfg.On {
		return
	}
	for _, it := range n.Store.Items {
		s := it.Outside
		if s == nil || s.From || it.Mail.From.String() != to || it.Box != Gateway && it.Mail.To != n.Cfg.Call {
			continue
		}
		if m, ok := ParseOutside(it.Mail.Body); ok && m.What == "to" && m.Call == from && outNo(it.Mail.ID) == strings.ToUpper(no) {
			if refused {
				n.outcome(it, OutFailed, from+" refused it")
			} else {
				n.outcome(it, OutConfirmed, "")
			}
			return
		}
	}
	// from is one of ours, and another iGate has told the sender that it has
	// the message.
	for _, it := range n.Store.Items {
		if it.Outside != nil && it.Outside.From && it.Box == Sent && it.Status != Delivered && it.Status != Expired && it.Mail.To.String() == from {
			if m, _ := ParseOutside(it.Mail.Body); m.Call == to && m.No != "" && (m.No == no || strings.HasPrefix(m.No, no+"}")) {
				n.stopOutside(it, "Another iGate has delivered it")
			}
		}
	}
	for id, l := range n.out.later {
		if l.from == to && l.to == from && (l.no == no || strings.HasPrefix(l.no, no+"}")) {
			l.t.Stop()
			delete(n.out.later, id)
		}
	}
}

func (n *Node) outsideTick() {
	o := &n.out
	o.timer = n.after(5*time.Second, n.outsideTick)
	if o.cfg.Serve != nil {
		o.cfg.Serve(n.Served())
	}
	now := n.L.Stamp()
	for _, it := range n.Store.Items {
		s := it.Outside
		if s == nil {
			continue
		}
		old := now.Sub(it.Since)
		switch {
		case s.From && s.State == OutOwed:
			n.ackOutside(it)
		case s.From && it.Box == Sent && it.pending() && old > outLife:
			n.stopOutside(it, "Not delivered within a day")
		case old > outKeep && (it.Box == Gateway || it.Box == Sent && (s.From || it.OutNotice())):
			n.Store.Remove(it.Mail.ID)
		case !s.From && s.State == OutWaiting && n.passes(it) && !now.Before(s.Next):
			n.passOutside(it)
		}
	}
	for id, t := range o.refused {
		if n.L.Now().Sub(t) > time.Hour {
			delete(o.refused, id)
		}
	}
}

// OutsideView is what the iGate screen shows of the messages passed on.
type OutsideView struct {
	On      bool          `json:"on"`
	Served  []string      `json:"served"`
	In      int           `json:"in"`  // from APRS, delivered
	Out     int           `json:"out"` // to APRS, confirmed
	Refused int           `json:"refused"`
	Log     []OutsideLine `json:"log"`
}

type OutsideLine struct {
	At     time.Time `json:"at"`
	FromIt bool      `json:"fromAprs"`
	From   string    `json:"from"`
	To     string    `json:"to"`
	Text   string    `json:"text"`
	State  string    `json:"state"`
	Note   string    `json:"note"`
}

// Outside gives the last messages passed on, newest first.
func (n *Node) Outside() OutsideView {
	v := OutsideView{On: n.out.cfg.On, Served: []string{}, Log: []OutsideLine{}, Refused: n.out.count}
	if v.On {
		v.Served = n.Served()
	}
	var all []*Item
	for _, it := range n.Store.Items {
		if it.Outside != nil && (it.Outside.From || it.Box == Gateway || it.Mail.To == n.Cfg.Call) {
			all = append(all, it)
		}
	}
	sort.Slice(all, func(i, j int) bool { return all[i].N > all[j].N })
	for _, it := range all {
		m, _ := ParseOutside(it.Mail.Body)
		l := OutsideLine{At: it.Since, FromIt: it.Outside.From, From: it.Mail.From.String(), To: m.Call, Text: m.Text, State: it.Outside.State, Note: it.Outside.Note}
		if l.FromIt {
			l.From, l.To = m.Call, it.Mail.To.String()
			if l.State == OutOwed || l.State == OutDone {
				v.In++
			}
		} else if l.State == OutConfirmed {
			v.Out++
		}
		if len(v.Log) < 50 {
			v.Log = append(v.Log, l)
		}
	}
	return v
}
