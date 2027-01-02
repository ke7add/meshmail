package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"net"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

var sentMu sync.Mutex

// channel stands in for two radios with modems: what one sends, the other
// hears. It counts what each has sent.
func channel(t *testing.T, sent *[2]int32) (addr [2]string) {
	var ends [2]chan net.Conn
	for i := range ends {
		ends[i] = make(chan net.Conn, 1)
		ln := listen(t)
		addr[i] = ln.Addr().String()
		go func() {
			if c, err := ln.Accept(); err == nil {
				ends[i] <- c
			}
		}()
	}
	go func() {
		a, b := <-ends[0], <-ends[1]
		for i, p := range [2][2]net.Conn{{a, b}, {b, a}} {
			go func() {
				buf := make([]byte, 65536)
				for {
					n, err := p[0].Read(buf)
					if err != nil {
						return
					}
					sentMu.Lock()
					sent[i]++
					sentMu.Unlock()
					p[1].Write(buf[:n])
				}
			}()
		}
	}()
	return addr
}

// Two whole stations, a stand-in radio channel between them, and a stand-in
// APRS-IS: the office, KE7ADD-3, is the iGate, the house is KE7ADD-2, and the
// phone on APRS is KE7ADD-4. Nothing here leaves this computer.
func TestAPRSMessages(t *testing.T) {
	server := listen(t)
	lines, say := make(chan string, 200), make(chan string, 20)
	go func() {
		for {
			c, err := server.Accept()
			if err != nil {
				return
			}
			go func() {
				fmt.Fprint(c, "# stand-in\r\n")
				sc := bufio.NewScanner(c)
				for sc.Scan() {
					if strings.HasPrefix(sc.Text(), "user ") {
						fmt.Fprint(c, "# logresp KE7ADD-3 verified, server STANDIN\r\n")
						go func() {
							for l := range say {
								fmt.Fprint(c, l+"\r\n")
							}
						}()
					}
					lines <- sc.Text()
				}
			}()
		}
	}()
	// heard waits for a line to the server that has all of these in it.
	heard := func(parts ...string) string {
		t.Helper()
		for end := time.After(60 * time.Second); ; {
			select {
			case l := <-lines:
				ok := true
				for _, p := range parts {
					ok = ok && strings.Contains(l, p)
				}
				if ok {
					return l
				}
			case <-end:
				t.Fatal("the server did not get ", parts)
			}
		}
	}
	var sent [2]int32
	radios := channel(t, &sent)
	office, house := newApp(t, t.TempDir(), `{"call":"KE7ADD-3","role":1}`), newApp(t, t.TempDir(), `{"call":"KE7ADD-2"}`)
	for i, a := range []*App{office, house} {
		if err := a.Change([]byte(`{"mode":"radio","radio":{"kind":"kiss","addr":"` + radios[i] + `"}}`)); err != nil {
			t.Fatal(err)
		}
	}
	if err := office.SetPasscode("23456"); err != nil {
		t.Fatal(err)
	}
	if err := office.Change([]byte(`{"aprs":{"gate":true,"messages":true,"block":"w7bad, w7sel-2","server":"` + server.Addr().String() + `"}}`)); err != nil {
		t.Fatal(err)
	}
	if office.set.APRS.Block != "W7BAD W7SEL-2" || office.Change([]byte(`{"aprs":{"block":"not!a call"}}`)) == nil {
		t.Error("blocked callsigns: ", office.set.APRS.Block)
	}
	heard("#filter g/KE7ADD-3")

	// Transmit is off at both: a message for the office's owner arrives, and
	// nothing keys the radio.
	say <- "KE7ADD-4>APDR16,TCPIP*,qAC,T2::KE7ADD-3 :For the office{1"
	heard("KE7ADD-3>APZMSH,TCPIP*::KE7ADD-4 :ack1")
	sentMu.Lock()
	if sent != [2]int32{} {
		t.Error("something was sent with transmit off: ", sent)
	}
	sentMu.Unlock()
	for _, a := range []*App{office, house} {
		if err := a.Change([]byte(`{"txOff":false}`)); err != nil {
			t.Fatal(err)
		}
	}
	heard("#filter g/KE7ADD-2/KE7ADD-3")
	say <- "KE7ADD-4>APDR16,TCPIP*,qAC,T2::KE7ADD-2 :Home yet?{2"
	heard("KE7ADD-2>APZMSH,qAR,KE7ADD-3::KE7ADD-4 :ack2")
	if _, err := house.SendAPRS("KE7ADD-4", "KE7ADD-3", "Just now"); err != nil {
		t.Fatal(err)
	}
	l := heard("KE7ADD-2>APZMSH,qAR,KE7ADD-3::KE7ADD-4 :Just now{")
	say <- "KE7ADD-4>APDR16,TCPIP*,qAC,T2::KE7ADD-2 :ack" + l[strings.LastIndex(l, "{")+1:]

	var s struct {
		Mail map[string][]*mailView
		APRS aprsView
	}
	look := func(a *App) {
		w := httptest.NewRecorder()
		guard(a.routes(), "").ServeHTTP(w, httptest.NewRequest("GET", "http://127.0.0.1/api/state", nil))
		if strings.Contains(w.Body.String(), "23456") {
			t.Error("the passcode is on a screen")
		}
		s.Mail = nil
		if err := json.Unmarshal(w.Body.Bytes(), &s); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 300; i++ {
		look(house)
		if s.Mail["sent"][0].APRS.State == "confirmed" {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	in, out := s.Mail["inbox"], s.Mail["sent"]
	if len(in) != 1 || in[0].Body != "Home yet?" || in[0].APRS == nil || !in[0].APRS.From || in[0].APRS.Call != "KE7ADD-4" {
		t.Errorf("the house got %+v", in)
	}
	if len(out) != 1 || out[0].Body != "Just now" || out[0].APRS.State != "confirmed" {
		t.Errorf("the house sent %+v %+v", out[0], out[0].APRS)
	}
	look(office)
	if len(s.Mail["inbox"]) != 1 || len(s.Mail["sent"]) != 0 || len(s.APRS.Messages.Log) != 3 {
		t.Errorf("the office shows %d in, %d sent, and %+v", len(s.Mail["inbox"]), len(s.Mail["sent"]), s.APRS.Messages)
	}

	// A new start goes back to transmit off, and practice passes nothing on.
	if err := office.Change([]byte(`{"mode":"practice"}`)); err != nil {
		t.Fatal(err)
	}
	if office.eng.gate != nil || office.eng.node.Outside().On {
		t.Error("the practice channel passes messages on")
	}
	if err := office.Change([]byte(`{"mode":"radio"}`)); err != nil {
		t.Fatal(err)
	}
	if office.set.APRS.Messages || office.set.APRS.Gate || !office.set.TxOff {
		t.Error("messages, the iGate or transmit stayed on when going on a real radio")
	}
}
