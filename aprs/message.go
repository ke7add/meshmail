package aprs

import (
	"fmt"
	"strings"
)

// Message is one message on APRS, or the answer to one.
type Message struct {
	From, To string
	Text     string
	No       string // the number its sender gave it; for an answer, the number answered
	Ack, Rej bool   // it is such an answer
	Internet bool   // its sender is on APRS-IS itself, not passed on by an iGate
}

// via is the iGate that put a SkyHop73 station's packet on APRS-IS, if it is
// one that passes messages too.
func via(line string) string {
	head, _, _ := strings.Cut(line, ":")
	_, path, _ := strings.Cut(head, ">")
	if hops := strings.Split(path, ","); len(hops) >= 3 && hops[0] == tocall && hops[len(hops)-2] == "qAR" {
		return hops[len(hops)-1]
	}
	return ""
}

// parse reads a line from APRS-IS. call is who sent it and internet whether
// that station is on APRS-IS itself. ok says that m is a message that may be
// put on the air. Everything else is for the caller to throw away.
func parse(line, login string) (call string, internet bool, m Message, ok bool) {
	head, body, found := strings.Cut(strings.TrimRight(line, "\r\n"), ":")
	call, path, sep := strings.Cut(head, ">")
	if !found || !sep || call == "" || len(call) > 9 || line[0] == '#' {
		return "", false, m, false
	}
	hops := strings.Split(path, ",")
	// A SkyHop73 station with internet may pass on positions alone, and then
	// still needs its messages by radio.
	ours, bad := hops[0] == tocall, false
	for i, h := range hops[1:] {
		switch strings.TrimSuffix(h, "*") {
		case "TCPIP":
			internet = !ours
		case "TCPXX", "qAX": // its sender has not shown a passcode
			internet, bad = true, true
		case "NOGATE", "RFONLY":
			bad = true
		}
		if strings.HasPrefix(h, "qA") && i+2 < len(hops) && hops[i+2] == login {
			return "", false, m, false // what this iGate sent itself
		}
	}
	// :ADDRESSEE:text{number
	if bad || len(body) < 11 || body[0] != ':' || body[10] != ':' {
		return call, internet, m, false
	}
	m = Message{From: call, To: strings.TrimRight(body[1:10], " "), Text: body[11:], Internet: internet}
	if t := strings.TrimRight(m.Text, " "); len(t) > 3 && (t[:3] == "ack" || t[:3] == "rej") && number(t[3:]) {
		m.Ack, m.Rej, m.No, m.Text = t[:3] == "ack", t[:3] == "rej", bare(t[3:]), ""
		return call, internet, m, true
	}
	if i := strings.LastIndexByte(m.Text, '{'); i >= 0 {
		// Newer programs write {MM}AA, where AA answers an earlier message.
		// All of it is given back, as programs that know only numbers do.
		if t := strings.TrimRight(m.Text[i+1:], " "); number(t) {
			m.Text, m.No = m.Text[:i], t
		}
	}
	return call, internet, m, true
}

// number says whether s can be the number of a message: up to five letters
// and digits, or the newer two, a brace and two.
func number(s string) bool {
	if len(s) < 1 || len(s) > 5 {
		return false
	}
	for i, c := range s {
		if (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') && (c < '0' || c > '9') && !(c == '}' && i == 2) {
			return false
		}
	}
	return true
}

// bare is the number in an answer without what follows the brace.
func bare(s string) string { s, _, _ = strings.Cut(s, "}"); return s }

// line writes a message as APRS-IS wants it, from a station on the mesh.
// qAR is the mark of an iGate that can also pass messages back.
func (m Message) line(login string) string {
	path := "qAR," + login
	if m.From == login {
		path = "TCPIP*"
	}
	text := m.Text
	switch {
	case m.Ack:
		text = "ack" + m.No
	case m.No != "":
		text += "{" + m.No
	}
	return fmt.Sprintf("%s>%s,%s::%-9s:%s", m.From, tocall, path, m.To, text)
}

// maxServed is how many stations fit in a filter: the line must stay short.
const maxServed = 20

// filter asks the server for the messages to these stations, and for what
// they send themselves, which shows that they are on APRS too or that another
// iGate has answered for them.
func filter(calls []string) string {
	if len(calls) > maxServed {
		calls = calls[:maxServed]
	}
	if len(calls) == 0 {
		return ""
	}
	l := strings.Join(calls, "/")
	return "filter g/" + l + " b/" + l
}

// Serve says which stations' messages to ask for.
func (g *Gate) Serve(calls []string) {
	f := filter(calls)
	g.mu.Lock()
	same := g.filter == f
	g.filter = f
	g.mu.Unlock()
	if !same {
		g.poke()
	}
}

// Say puts a message on APRS, and says whether it could: it never waits for a
// connection, because what it passes on is tried again by the station.
func (g *Gate) Say(m Message) bool {
	if CheckCall(m.From) != nil || len(m.To) > 9 || m.To == "" || strings.ContainsAny(m.To+m.Text+m.No, "\r\n\x00") || len(m.line(g.cfg.Login))+2 > maxLine {
		return false
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.view.OK || len(g.say) >= 100 {
		return false
	}
	g.say = append(g.say, m.line(g.cfg.Login))
	g.poke()
	return true
}

func (g *Gate) poke() {
	select {
	case g.wake <- struct{}{}:
	default:
	}
}

// words takes out the lines that are to go now: a new filter, if it has
// changed since sent, and the messages waiting.
func (g *Gate) words(sent *string) []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	var out []string
	if g.cfg.OnMessage != nil && g.filter != *sent {
		*sent = g.filter
		out = append(out, "#"+g.filter)
	}
	out = append(out, g.say...)
	g.say = nil
	return out
}

// read takes what the server sends. Without OnMessage all of it is thrown away.
func (g *Gate) read(line string) {
	if g.cfg.OnMessage == nil || line == "" {
		return
	}
	call, internet, m, ok := parse(line, g.cfg.Login)
	if internet && g.cfg.OnInternet != nil && call != "" {
		g.cfg.OnInternet(call)
	}
	if v := via(line); v != "" && v != g.cfg.Login && g.cfg.OnGate != nil {
		g.cfg.OnGate(v)
	}
	if ok {
		g.cfg.OnMessage(m)
	}
}
