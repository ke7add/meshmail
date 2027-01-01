package radio

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Keying by command. Most HF radios take "transmit" and "receive" as commands
// on their USB or serial port, the one that other programs set the frequency
// with. modem73 can have a radio keyed by Hamlib's rigctld over TCP. For the
// common radios SkyHop73 stands in for rigctld here, so that nothing more has
// to be installed: it listens on this computer only, and passes the two
// commands on in the radio's own language.

// keyLimit is the longest the radio is left keyed. No transmission lasts that
// long; it is for a modem that has hung.
const keyLimit = 3 * time.Minute

// catLang is how a make of radio is spoken to.
type catLang struct {
	baud    int
	on, off []byte
	ask     []byte                         // a question every such radio answers
	answer  func(b []byte) (ok, done bool) // whether b holds the answer
	refused func(b []byte) bool            // the radio said no to a command
}

func text(baud int, on, off string) catLang {
	return catLang{baud: baud, on: []byte(on), off: []byte(off), ask: []byte("ID;"),
		answer: func(b []byte) (bool, bool) {
			i := bytes.Index(b, []byte("ID"))
			return i >= 0 && bytes.IndexByte(b[i:], ';') > 2, i >= 0 && bytes.IndexByte(b[i:], ';') > 2
		},
		refused: func(b []byte) bool { return bytes.Contains(b, []byte("?;")) }}
}

// ICOM's commands are FE FE, the radio's address, ours (E0), the command, FD.
func icom(addr byte) catLang {
	msg := func(b ...byte) []byte { return append(append([]byte{0xFE, 0xFE, addr, 0xE0}, b...), 0xFD) }
	from := []byte{0xFE, 0xFE, 0xE0, addr} // what the radio says to us; anything else is our own echo
	return catLang{baud: 19200, on: msg(0x1C, 0x00, 0x01), off: msg(0x1C, 0x00, 0x00), ask: msg(0x1C, 0x00),
		answer: func(b []byte) (bool, bool) {
			i := bytes.Index(b, from)
			ok := i >= 0 && bytes.IndexByte(b[i:], 0xFD) > 0
			return ok, ok
		},
		refused: func(b []byte) bool { return bytes.Contains(b, append(append([]byte{}, from...), 0xFA, 0xFD)) }}
}

func (c *Config) lang() catLang {
	var l catLang
	switch c.Cat {
	case "icom":
		a, _ := strconv.ParseUint(c.CatAddr, 16, 8)
		l = icom(byte(a))
	case "kenwood":
		l = text(9600, "TX1;", "RX;") // TX1: with the sound from the data input, not the microphone
	default:
		l = text(38400, "TX1;", "TX0;")
	}
	if c.CatBaud != 0 {
		l.baud = c.CatBaud
	}
	return l
}

// keyer holds the radio's command port and answers modem73 as rigctld would.
type keyer struct {
	ln    net.Listener
	l     catLang
	note  func(string)
	mu    sync.Mutex
	port  io.ReadWriteCloser
	keyed bool
	limit *time.Timer
}

// startKeyer opens the radio's port and makes sure the radio answers.
func startKeyer(c Config, note func(string)) (*keyer, error) {
	l := c.lang()
	port, err := openCat(c.ComPort, l.baud)
	if err != nil {
		return nil, err
	}
	k := &keyer{l: l, port: port, note: note}
	// First of all, in case an earlier run was cut off with the radio keyed.
	k.say(l.off)
	if b, ok := k.hear(l.ask, 1500*time.Millisecond); !ok {
		port.Close()
		heard := "nothing came back"
		if len(b) > 0 {
			heard = "what came back made no sense"
		}
		return nil, fmt.Errorf("The radio did not answer on %s at %d baud: %s. Check that it is on, that this is the port for its commands, and that the speed is the same in the radio's menu.", c.ComPort, l.baud, heard)
	}
	if k.ln, err = net.Listen("tcp", "127.0.0.1:0"); err != nil {
		port.Close()
		return nil, err
	}
	go k.serve()
	return k, nil
}

func (k *keyer) addr() string { return k.ln.Addr().String() }

// Close lets the radio go back to receive, whatever it was doing.
func (k *keyer) Close() {
	k.ln.Close()
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.port != nil {
		k.say(k.l.off)
		if k.keyed {
			time.Sleep(50 * time.Millisecond)
			k.say(k.l.off)
		}
		k.port.Close()
		k.port = nil
	}
	if k.limit != nil {
		k.limit.Stop()
	}
}

func (k *keyer) say(b []byte) error { _, err := k.port.Write(b); return err }

// hear sends a question and gathers what comes back until it is the answer.
func (k *keyer) hear(ask []byte, wait time.Duration) ([]byte, bool) {
	var got []byte
	for try := 0; try < 2; try++ {
		if k.say(ask) != nil {
			return got, false
		}
		for end := time.Now().Add(wait / 2); time.Now().Before(end); {
			b := make([]byte, 256)
			n, err := k.port.Read(b)
			if err != nil {
				return got, false
			}
			got = append(got, b[:n]...)
			if ok, _ := k.l.answer(got); ok {
				return got, true
			}
		}
	}
	return got, false
}

// key turns the transmitter on or off.
func (k *keyer) key(on bool) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.port == nil {
		return errors.New("closed")
	}
	cmd := k.l.off
	if on {
		cmd = k.l.on
	}
	err := k.say(cmd)
	if k.limit != nil {
		k.limit.Stop()
		k.limit = nil
	}
	k.keyed = on
	if on {
		k.limit = time.AfterFunc(keyLimit, func() {
			k.note("(!) The radio was still keyed after three minutes and was set back to receive.")
			k.key(false)
		})
	}
	return err
}

func (k *keyer) serve() {
	for {
		c, err := k.ln.Accept()
		if err != nil {
			return
		}
		func() {
			defer c.Close()
			defer k.key(false) // the modem has gone: never leave the radio keyed
			s := bufio.NewScanner(c)
			for s.Scan() {
				var err error
				switch f := strings.Fields(s.Text()); {
				case len(f) == 2 && (f[0] == "T" || f[0] == `\set_ptt`):
					if err = k.key(f[1] != "0"); err != nil {
						k.note("(!) error: the radio's command port does not take commands: " + err.Error())
					}
				case len(f) == 1 && f[0] == "q":
					return
				default:
					err = errors.New("not needed here")
				}
				if err != nil {
					fmt.Fprint(c, "RPRT -11\n")
				} else {
					fmt.Fprint(c, "RPRT 0\n")
				}
			}
		}()
	}
}

// busyPort is said when another program has the radio's port open.
func busyPort(path string) string {
	return "Another program, such as Winlink, is using " + path + ". Close it there, or switch this radio off here while the other program has it."
}
