package aprs

import (
	"bufio"
	"fmt"
	"net"
	"strings"
	"testing"
	"time"
)

// standIn is a pretend APRS-IS server on this computer. No test goes near the
// real one.
type standIn struct {
	ln    net.Listener
	lines chan string // everything clients send
	conns chan net.Conn
}

func newStandIn(t *testing.T, pass string) *standIn {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := &standIn{ln, make(chan string, 100), make(chan net.Conn, 10)}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				fmt.Fprint(c, "# aprsc 2.1.19\r\n")
				sc := bufio.NewScanner(c)
				for n := 0; sc.Scan(); n++ {
					s.lines <- sc.Text()
					if n > 0 {
						continue
					}
					w, ok := strings.Fields(sc.Text()), "unverified"
					if w[3] == pass {
						ok = "verified"
					}
					fmt.Fprintf(c, "# logresp %s %s, server STANDIN\r\n", w[1], ok)
					fmt.Fprint(c, "W7XYZ>APRS,TCPIP*,qAC,STANDIN::W7AAA    :to be ignored\r\n")
					s.conns <- c
				}
			}()
		}
	}()
	return s
}

func (s *standIn) line(t *testing.T) string {
	t.Helper()
	select {
	case l := <-s.lines:
		return l
	case <-time.After(5 * time.Second):
		t.Fatal("nothing reached the server")
	}
	return ""
}

func (s *standIn) quiet(t *testing.T) {
	t.Helper()
	select {
	case l := <-s.lines:
		t.Fatal("sent what it should not have: ", l)
	case <-time.After(150 * time.Millisecond):
	}
}

func report(call string) Report {
	return Report{Call: call, Lat: 44.0582, Lon: -121.3153, Symbol: "/-", Comment: "hello", Fix: time.Now()}
}

func start(t *testing.T, s *standIn, pass string) *Gate {
	g := Start(Config{Server: s.ln.Addr().String(), Login: "W7AAA", Pass: Passcode(pass), Version: "0.0"})
	t.Cleanup(func() {
		select {
		case <-g.quit:
		default:
			g.Stop()
		}
	})
	return g
}

func TestGate(t *testing.T) {
	s := newStandIn(t, "12345")
	g := start(t, s, "12345")
	if l := s.line(t); l != "user W7AAA pass 12345 vers SkyHop73 0.0" {
		t.Fatal(l)
	}
	g.Offer(report("W7BBB-9"))
	if l := s.line(t); l != "W7BBB-9>APZMSH,qAO,W7AAA:!4403.49N/12118.91W-hello!w3j!" {
		t.Fatal(l)
	}
	g.Offer(report("W7AAA")) // the gateway's own place
	if l := s.line(t); l != "W7AAA>APZMSH,TCPIP*:!4403.49N/12118.91W-hello!w3j!" {
		t.Fatal(l)
	}
	// None of these may go: too soon, too old, from the future, a callsign
	// APRS-IS does not take, and a second line hidden in a comment.
	g.Offer(report("W7BBB-9"))
	for _, f := range []func(*Report){
		func(r *Report) { r.Fix = time.Now().Add(-time.Hour) }, func(r *Report) { r.Fix = time.Now().Add(time.Hour) },
		func(r *Report) { r.Call = "W7LONGCAL-15" }, func(r *Report) { r.Comment = "x\r\nW7EVIL>APRS:!" },
	} {
		r := report("W7CCC")
		f(&r)
		g.Offer(r)
	}
	s.quiet(t)
	v := g.View()
	if !v.OK || v.Sent != 2 || v.Late != 2 {
		t.Errorf("%+v", v)
	}
	if strings.Contains(fmt.Sprintf("%+v %#v %v", v, g.cfg, g.cfg), "12345") {
		t.Error("the passcode can be printed")
	}
	g.Stop()
	g.Offer(report("W7DDD")) // after the end: no harm
}

func TestGateReconnects(t *testing.T) {
	defer func(d time.Duration) { firstWait = d }(firstWait)
	firstWait = 20 * time.Millisecond
	s := newStandIn(t, "12345")
	g := start(t, s, "12345")
	s.line(t)
	(<-s.conns).Close()
	if l := s.line(t); !strings.HasPrefix(l, "user W7AAA") {
		t.Fatal(l)
	}
	<-s.conns
	g.Offer(report("W7BBB"))
	if l := s.line(t); !strings.HasPrefix(l, "W7BBB>") {
		t.Fatal(l)
	}
	g.Stop() // before firstWait is put back
}

func TestGateRefused(t *testing.T) {
	defer func(d time.Duration) { firstWait = d }(firstWait)
	firstWait = 20 * time.Millisecond
	s := newStandIn(t, "12345")
	g := start(t, s, "999")
	s.line(t)
	g.Offer(report("W7BBB"))
	s.quiet(t) // sends nothing and does not try again
	if v := g.View(); v.OK || !strings.Contains(v.Status, "did not accept") || strings.Contains(v.Status, "999") {
		t.Errorf("%+v", v)
	}
	g.Stop()
}

func TestFormat(t *testing.T) {
	for _, c := range []struct {
		v    float64
		w    int
		ends string
		want string
	}{
		{44.99999, 2, "NS", "4459.99Nw"}, {-0.5, 2, "NS", "0030.00S!"}, {-121.3153, 3, "EW", "12118.91Wj"}, {180, 3, "EW", "18000.00E!"}, {5, 3, "EW", "00500.00E!"}, {44.05823, 2, "NS", "4403.49ND"},
	} {
		s, more := degrees(c.v, c.w, c.ends)
		if got := s + string(more); got != c.want {
			t.Error(got, " not ", c.want)
		}
	}
	for call, ok := range map[string]bool{"KE7ADD": true, "KE7ADD-15": true, "KE7ADDX-15": false, "W7": false, "W7AAA-": false} {
		if (CheckCall(call) == nil) != ok {
			t.Error(call)
		}
	}
	for _, p := range []string{"", "-1", "0", "abc", "123456", "99999"} {
		if _, err := ParsePasscode(p); err == nil {
			t.Error("took passcode ", p)
		} else if p == "99999" && strings.Contains(err.Error(), p) {
			t.Error("the error repeats the passcode")
		}
	}
	if s, err := CheckServer("aprs.example"); err != nil || s != "aprs.example:14580" {
		t.Error(s, err)
	}
	for _, s := range []string{"a b:1", "x:0", "x:99999", ":14580", "http://x/"} {
		if _, err := CheckServer(s); err == nil {
			t.Error("took server ", s)
		}
	}
}

func TestMotion(t *testing.T) {
	r := report("W7BBB-9")
	r.Motion, r.Speed, r.Course, r.High, r.Alt = true, 18.52, 88, true, 376.1
	if l := r.packet("W7AAA", false); l != "W7BBB-9>APZMSH,qAO,W7AAA:!4403.49N/12118.91W-088/036hello/A=001234!w3j!" {
		t.Error(l)
	}
	r.Course, r.High = 359.8, false // north is 360
	if l := r.packet("W7AAA", false); !strings.Contains(l, "-360/036hello!w") {
		t.Error(l)
	}
	r.Speed, r.Course = 0, 0
	if l := r.packet("W7AAA", false); !strings.Contains(l, "-000/000hello!w") {
		t.Error(l)
	}
}
