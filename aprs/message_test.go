package aprs

import (
	"bufio"
	"fmt"
	"net"
	"strings"
	"testing"
	"time"
)

func TestParse(t *testing.T) {
	const me = "KE7ADD-3"
	for _, c := range []struct {
		line string
		want string // from|to|text|no|kind, or empty if it may not go on the air
	}{
		{"KE7ADD-4>APDR16,TCPIP*,qAC,T2X::KE7ADD-2 :Home yet?{01", "KE7ADD-4|KE7ADD-2|Home yet?|01|"},
		{"W7AAA-9>APDR16,WIDE1-1,qAR,W7BBB::KE7ADD-2 :no number", "W7AAA-9|KE7ADD-2|no number||"},
		{"W7AAA>APX,TCPIP*,qAC,T2::KE7ADD-2 :new kind{AB}CD", "W7AAA|KE7ADD-2|new kind|AB}CD|"},
		{"W7AAA>APX,TCPIP*,qAC,T2::KE7ADD-2 :new kind{AB}", "W7AAA|KE7ADD-2|new kind|AB}|"},
		{"W7AAA>APX,TCPIP*,qAC,T2::KE7ADD-2 :a {brace} in it", "W7AAA|KE7ADD-2|a {brace} in it||"},
		{"W7AAA>APX,TCPIP*,qAC,T2::KE7ADD-2 :time 12:30{5 ", "W7AAA|KE7ADD-2|time 12:30|5|"},
		{"W7AAA>APX,TCPIP*,qAC,T2::KE7ADD-2 :ack01", "W7AAA|KE7ADD-2||01|ack"},
		{"W7AAA>APX,TCPIP*,qAC,T2::KE7ADD-2 :ackAB}CD", "W7AAA|KE7ADD-2||AB|ack"},
		{"W7AAA>APX,TCPIP*,qAC,T2::KE7ADD-2 :rej01 ", "W7AAA|KE7ADD-2||01|rej"},
		{"W7AAA>APX,TCPIP*,qAC,T2::KE7ADD-2 :acknowledged, thanks", "W7AAA|KE7ADD-2|acknowledged, thanks||"},
		{"W7AAA>APX,TCPXX*,qAX,T2::KE7ADD-2 :no passcode{1", ""},
		{"W7AAA>APX,NOGATE,qAR,W7B::KE7ADD-2 :not for the air{1", ""},
		{"W7AAA>APX,RFONLY,qAR,W7B::KE7ADD-2 :not for the air{1", ""},
		{"KE7ADD-2>APZMSH,qAR,KE7ADD-3::W7AAA    :our own{1", ""},
		{"W7AAA>APX,TCPIP*,qAC,T2:!4403.49N/12118.91W-a place", ""},
		{"# a comment: with a colon>", ""},
		{"", ""}, {":", ""}, {">:", ""}, {"W7AAA>:", ""}, {"W7AAA>A::short", ""},
	} {
		got := ""
		if c.line != "" {
			if _, _, m, ok := parse(c.line, me); ok {
				kind := map[bool]string{true: "ack"}[m.Ack] + map[bool]string{true: "rej"}[m.Rej]
				got = strings.Join([]string{m.From, m.To, m.Text, m.No, kind}, "|")
			}
		}
		if got != c.want {
			t.Errorf("%q gives %q, not %q", c.line, got, c.want)
		}
	}
	if c, on, _, _ := parse("KE7ADD-4>APDR16,TCPIP*,qAC,T2:!4403.49N/12118.91W-", me); c != "KE7ADD-4" || !on {
		t.Error("a station on the internet was not noticed")
	}
	if _, on, _, _ := parse("KE7ADD-2>APZMSH,TCPIP*,qAC,T2:!4403.49N/12118.91W-", me); on {
		t.Error("another SkyHop73 station counts as on APRS")
	}
}

func TestMessageLine(t *testing.T) {
	for want, m := range map[string]Message{
		"KE7ADD-2>APZMSH,qAR,KE7ADD-3::KE7ADD-4 :Yes{ABCD": {From: "KE7ADD-2", To: "KE7ADD-4", Text: "Yes", No: "ABCD"},
		"KE7ADD-3>APZMSH,TCPIP*::W7A      :ack01":          {From: "KE7ADD-3", To: "W7A", No: "01", Ack: true},
	} {
		if got := m.line("KE7ADD-3"); got != want {
			t.Errorf("%s\nnot %s", got, want)
		}
	}
}

// Nothing the server sends may stop the gateway, and with messages off none
// of it is looked at.
func TestReadsAnything(t *testing.T) {
	for _, on := range []bool{true, false} {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer ln.Close()
		asked := make(chan string, 10)
		go func() {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			fmt.Fprint(c, "# stand-in\r\n")
			sc := bufio.NewScanner(c)
			sc.Scan()
			fmt.Fprint(c, "# logresp KE7ADD-3 verified, server STANDIN\r\n")
			fmt.Fprint(c, strings.Repeat("A>B::KE7ADD-2 :", 2000), "\r\n\x00\xff\xfe\r\n")
			fmt.Fprint(c, "W7AAA>APX,TCPIP*,qAC,T2::KE7ADD-2 :after that{1\r\n")
			for sc.Scan() {
				asked <- sc.Text()
			}
		}()
		got := make(chan Message, 10)
		cfg := Config{Server: ln.Addr().String(), Login: "KE7ADD-3", Pass: "1"}
		if on {
			cfg.OnMessage = func(m Message) { got <- m }
		}
		g := Start(cfg)
		g.Serve([]string{"KE7ADD-3", "KE7ADD-2"})
		if on {
			select {
			case m := <-got:
				if m.Text != "after that" {
					t.Error(m)
				}
			case <-time.After(5 * time.Second):
				t.Error("nothing came")
			}
			if l := <-asked; l != "#filter g/KE7ADD-3/KE7ADD-2 b/KE7ADD-3/KE7ADD-2" {
				t.Error(l)
			}
		} else {
			time.Sleep(200 * time.Millisecond)
			if len(got)+len(asked) != 0 {
				t.Error("messages are off")
			}
		}
		g.Stop()
	}
}
