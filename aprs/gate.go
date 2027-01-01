package aprs

import (
	"bufio"
	"errors"
	"fmt"
	"math/rand"
	"net"
	"strings"
	"sync"
	"time"
)

const (
	maxAge   = 15 * time.Minute // older reports are not passed on
	minGap   = time.Minute      // between reports for the same station
	maxLine  = 512              // APRS-IS allows no longer line, its end included
	maxQueue = 500
)

// These are variables so that tests need not wait.
var (
	firstWait = 10 * time.Second
	longWait  = 10 * time.Minute
	loginWait = 30 * time.Second
	silence   = 3 * time.Minute // servers say something about every 20 seconds
)

// Config is what a gateway needs to log in.
type Config struct {
	Server  string
	Login   string
	Pass    Passcode
	Version string

	// OnMessage is given the messages that come from APRS-IS. Without it the
	// gateway goes one way only and nothing that comes in is even read.
	// OnInternet is told of stations that are on APRS-IS themselves, and OnGate
	// of other iGates that pass messages for the same stations. They are called from the gateway's own goroutine.
	OnMessage  func(Message)
	OnInternet func(call string)
	OnGate     func(call string)
}

// View is what the screens show. It has nothing secret in it.
type View struct {
	On     bool   `json:"on"`
	OK     bool   `json:"ok"`
	Status string `json:"status"`
	Sent   int    `json:"sent"`
	Late   int    `json:"late"` // refused for a clock that is far off
}

// Gate passes positions to APRS-IS, and messages both ways if it is asked to.
// Its methods may be called from anywhere and, except for Stop, never wait.
type Gate struct {
	cfg  Config
	quit chan struct{}
	done chan struct{}
	wake chan struct{}

	mu      sync.Mutex
	conn    net.Conn
	view    View
	waiting map[string]Report    // the newest of each station
	sent    map[string]time.Time // when each last went
	say     []string             // messages to put on APRS
	filter  string               // what to ask the server for
}

// Start connects, and stays connected until Stop.
func Start(c Config) *Gate {
	g := &Gate{cfg: c, quit: make(chan struct{}), done: make(chan struct{}), wake: make(chan struct{}, 1),
		waiting: map[string]Report{}, sent: map[string]time.Time{}, view: View{On: true, Status: "Connecting to " + c.Server + "."}}
	go g.run()
	return g
}

// Stop hangs up. Reports still waiting are dropped.
func (g *Gate) Stop() {
	close(g.quit)
	g.mu.Lock()
	if g.conn != nil {
		g.conn.Close()
	}
	g.mu.Unlock()
	<-g.done
}

func (g *Gate) View() View { g.mu.Lock(); defer g.mu.Unlock(); return g.view }

// Offer hands over a report. Only the newest for each station is kept.
func (g *Gate) Offer(r Report) {
	if CheckCall(r.Call) != nil || len(r.Symbol) != 2 || strings.ContainsAny(r.Symbol+r.Comment, "\r\n\x00") {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	// A recording of an old report, played back to a gateway that has not
	// heard the station before, must not put it back on the map. The price is
	// that a station whose clock is far off is not passed on.
	if d := time.Since(r.Fix); d > maxAge || d < -maxAge {
		g.view.Late++
		return
	}
	if old, ok := g.waiting[r.Call]; ok && !r.Fix.After(old.Fix) || !ok && len(g.waiting) >= maxQueue {
		return
	}
	g.waiting[r.Call] = r
	g.poke()
}

// due takes out the reports that may go now.
func (g *Gate) due() []Report {
	g.mu.Lock()
	defer g.mu.Unlock()
	now := time.Now()
	for c, t := range g.sent {
		if now.Sub(t) > minGap {
			delete(g.sent, c)
		}
	}
	var out []Report
	for c, r := range g.waiting {
		if now.Sub(r.Fix) > maxAge {
			delete(g.waiting, c)
		} else if _, soon := g.sent[c]; !soon {
			delete(g.waiting, c)
			g.sent[c] = now
			out = append(out, r)
		}
	}
	return out
}

func (g *Gate) status(ok bool, s string) {
	g.mu.Lock()
	g.view.OK, g.view.Status = ok, s
	if !ok {
		g.say = nil // the station tries them again
	}
	g.mu.Unlock()
}

var errRefused = errors.New("refused")

func (g *Gate) run() {
	defer close(g.done)
	wait := firstWait
	for {
		in, err := g.session()
		if err == errRefused {
			// Trying again with the same passcode would only bother the server.
			g.status(false, "The server did not accept this callsign and passcode. Check both, then save the passcode again.")
			<-g.quit
			return
		}
		if in {
			wait = firstWait
		}
		select {
		case <-g.quit:
			return
		default:
		}
		g.status(false, "Not connected to "+g.cfg.Server+": "+err.Error()+". Trying again soon.")
		select {
		case <-g.quit:
			return
		case <-time.After(wait/2 + time.Duration(rand.Int63n(int64(wait)))):
		}
		wait = min(wait*2, longWait)
	}
}

// session is one connection. in reports whether the login was accepted.
func (g *Gate) session() (in bool, err error) {
	conn, err := net.DialTimeout("tcp", g.cfg.Server, loginWait)
	if err != nil {
		return false, plain(err)
	}
	defer conn.Close()
	g.mu.Lock()
	g.conn = conn
	g.mu.Unlock()
	select {
	case <-g.quit: // Stop may have looked before the connection was there
		return false, errors.New("stopped")
	default:
	}
	rd := bufio.NewReaderSize(conn, 4096)
	conn.SetDeadline(time.Now().Add(loginWait))
	if _, err := rd.ReadSlice('\n'); err != nil {
		return false, plain(err)
	}
	if _, err := fmt.Fprintf(conn, "user %s pass %s vers SkyHop73 %s\r\n", g.cfg.Login, string(g.cfg.Pass), g.cfg.Version); err != nil {
		return false, plain(err)
	}
	for { // the answer: # logresp CALL verified, server NAME
		b, err := rd.ReadSlice('\n')
		if err != nil {
			return false, plain(err)
		}
		w := strings.Fields(string(b))
		if len(w) < 4 || w[0] != "#" || w[1] != "logresp" {
			continue
		}
		if strings.TrimRight(w[3], ",") != "verified" {
			return false, errRefused
		}
		break
	}
	conn.SetDeadline(time.Time{})
	g.status(true, "Connected to "+g.cfg.Server+" as "+g.cfg.Login+".")

	lost := make(chan error, 1)
	gone := make(chan struct{})
	defer func() { conn.Close(); <-gone }() // so that nothing comes in after Stop
	go func() {
		defer close(gone)
		long := false
		for {
			conn.SetReadDeadline(time.Now().Add(silence))
			b, err := rd.ReadSlice('\n')
			if err != nil && err != bufio.ErrBufferFull {
				lost <- err
				return
			}
			if err == nil && !long {
				g.read(strings.TrimRight(string(b), "\r\n"))
			}
			long = err != nil // no packet is this long: skip the rest of it too
		}
	}()
	asked := ""
	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	for {
		for _, r := range g.due() {
			line := r.packet(g.cfg.Login, g.cfg.OnMessage != nil) + "\r\n"
			if len(line) > maxLine {
				continue
			}
			conn.SetWriteDeadline(time.Now().Add(loginWait))
			if _, err := conn.Write([]byte(line)); err != nil {
				return true, plain(err)
			}
			g.mu.Lock()
			g.view.Sent++
			g.mu.Unlock()
		}
		for _, l := range g.words(&asked) {
			conn.SetWriteDeadline(time.Now().Add(loginWait))
			if _, err := conn.Write([]byte(l + "\r\n")); err != nil {
				return true, plain(err)
			}
		}
		select {
		case <-g.quit:
			return true, errors.New("stopped")
		case err := <-lost:
			return true, plain(err)
		case <-g.wake:
		case <-tick.C:
		}
	}
}

// plain puts a network error in a few words.
func plain(err error) error {
	var t net.Error
	var d *net.DNSError
	switch {
	case errors.As(err, &d):
		return errors.New("its address was not found")
	case errors.As(err, &t) && t.Timeout():
		return errors.New("it did not answer")
	}
	return errors.New("the connection failed or was closed")
}
