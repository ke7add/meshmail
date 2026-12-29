package sim

import (
	"bufio"
	"encoding/json"
	"errors"
	"net"
	"sync"
	"time"

	"meshmail/core"
)

// Two or more computers can share one practice channel. One hosts it; the
// others send their frames to it over the local network.

const Port = "7373"
const protocol = 1

type msg struct {
	T     string  `json:"t"`
	Ver   int     `json:"ver,omitempty"`
	Call  string  `json:"call,omitempty"`
	Role  int     `json:"role,omitempty"`
	Place int     `json:"place,omitempty"`
	Band  int     `json:"band,omitempty"`
	Data  []byte  `json:"data,omitempty"`
	Wide  bool    `json:"wide,omitempty"`
	SNR   float64 `json:"snr,omitempty"`
	N     int     `json:"n,omitempty"`
	Speed float64 `json:"speed,omitempty"`
	Busy  bool    `json:"busy,omitempty"`
	Err   string  `json:"err,omitempty"`
}

// Bands lists the simulated radios a station of this kind has.
func Bands(r core.Role) []string {
	switch r {
	case core.Client:
		return []string{Local}
	case core.Area:
		return []string{Local, Trunk}
	}
	return []string{Trunk}
}

type wire struct {
	c    net.Conn
	out  chan msg
	once sync.Once
	gone chan struct{}
}

func newWire(c net.Conn) *wire {
	w := &wire{c: c, out: make(chan msg, 256), gone: make(chan struct{})}
	go func() {
		e := json.NewEncoder(c)
		tick := time.NewTicker(4 * time.Second)
		defer tick.Stop()
		for {
			var m msg
			select {
			case m = <-w.out:
			case <-tick.C:
				m = msg{T: "ping"}
			case <-w.gone:
				return
			}
			c.SetWriteDeadline(time.Now().Add(8 * time.Second))
			if e.Encode(m) != nil {
				w.close()
				return
			}
			if m.T == "refuse" {
				w.close()
				return
			}
		}
	}()
	return w
}

func (w *wire) close() { w.once.Do(func() { close(w.gone); w.c.Close() }) }

// send never blocks the loop. A peer that cannot keep up is dropped.
func (w *wire) send(m msg) {
	select {
	case w.out <- m:
	case <-w.gone:
	default:
		w.close()
	}
}

func (w *wire) read(f func(msg) bool) {
	s := bufio.NewScanner(w.c)
	s.Buffer(nil, 16<<10)
	for {
		w.c.SetReadDeadline(time.Now().Add(15 * time.Second))
		if !s.Scan() {
			return
		}
		var m msg
		if json.Unmarshal(s.Bytes(), &m) != nil {
			return
		}
		if m.T != "ping" && !f(m) {
			return
		}
	}
}

// Host shares an Air with other computers.
type Host struct {
	ln    net.Listener
	air   *Air
	Taken func(call string) bool // callsigns already used on this channel; runs on the loop
	peers map[*wire]string       // loop only
}

func NewHost(a *Air, addr string, taken func(string) bool) (*Host, error) {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, err
	}
	h := &Host{ln: ln, air: a, Taken: taken, peers: map[*wire]string{}}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go h.serve(c)
		}
	}()
	return h, nil
}

func (h *Host) Addr() string { return h.ln.Addr().String() }

// Peers lists the callsigns of joined computers. Loop only.
func (h *Host) Peers() []string {
	var out []string
	for _, c := range h.peers {
		out = append(out, c)
	}
	return out
}

func (h *Host) SetSpeed(s float64) {
	for w := range h.peers {
		w.send(msg{T: "speed", Speed: s})
	}
}

// Close must run on the loop.
func (h *Host) Close() {
	h.ln.Close()
	for w := range h.peers {
		w.close()
	}
}

func (h *Host) serve(c net.Conn) {
	w := newWire(c)
	defer w.close()
	var radios []*Radio
	joined := false
	defer func() {
		h.air.L.Post(func() {
			for _, r := range radios {
				r.Close()
			}
			delete(h.peers, w)
		})
	}()
	w.read(func(m msg) bool {
		if !joined {
			a, err := core.ParseAddr(m.Call)
			if m.T != "join" || err != nil || m.Place < 0 || m.Place >= len(Places) || m.Role < 0 || m.Role > 2 {
				return false
			}
			joined = true
			if m.Ver != protocol {
				w.send(msg{T: "refuse", Err: "The two computers run different versions of the app."})
				time.Sleep(time.Second)
				return false
			}
			ok := false
			h.air.L.Do(func() {
				if len(h.peers) >= 20 || h.Taken(a.String()) {
					return
				}
				for _, c := range h.peers {
					if c == a.String() {
						return
					}
				}
				ok = true
				h.peers[w] = a.String()
				w.send(msg{T: "welcome", Speed: h.air.L.Speed()})
				p := Places[m.Place]
				for i, b := range Bands(core.Role(m.Role)) {
					r := h.air.Radio(b, Site{p.X, p.Y, m.Role}, true)
					r.SetReceiver(func(rx core.Rx) {
						w.send(msg{T: "rx", Band: i, Data: rx.Data, SNR: rx.SNR, Wide: rx.Wide})
					})
					r.OnBusy = func(b bool) { w.send(msg{T: "busy", Band: i, Busy: b}) }
					radios = append(radios, r)
				}
			})
			if !ok {
				w.send(msg{T: "refuse", Err: "The callsign " + a.String() + " is already in use on that practice channel."})
				time.Sleep(time.Second)
			}
			return ok
		}
		if m.T == "tx" && m.Band >= 0 && m.Band < len(radios) && len(m.Data) <= core.LongFrame {
			h.air.L.Post(func() {
				radios[m.Band].Send(m.Data, m.Wide, func() { w.send(msg{T: "done", N: m.N, Band: m.Band}) })
			})
		}
		return true
	})
}

// Guest is a computer that has joined someone else's channel.
type Guest struct {
	l       *core.Loop
	addr    string
	hello   msg
	mu      sync.Mutex
	status  string
	ok      bool
	stopped bool
	w       *wire
	Radios  []*guestRadio
}

type guestRadio struct {
	g    *Guest
	i    int
	rx   func(core.Rx)
	busy bool
	n    int
	done func()
}

func Join(l *core.Loop, addr, call string, role core.Role, place int) *Guest {
	if _, _, err := net.SplitHostPort(addr); err != nil {
		addr = net.JoinHostPort(addr, Port)
	}
	g := &Guest{l: l, addr: addr, status: "Connecting to " + addr,
		hello: msg{T: "join", Ver: protocol, Call: call, Role: int(role), Place: place}}
	for i := range Bands(role) {
		g.Radios = append(g.Radios, &guestRadio{g: g, i: i})
	}
	return g
}

// Status says whether the channel is reachable, in words for the screen.
func (g *Guest) Status() (string, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.status, g.ok
}

func (g *Guest) set(s string, ok bool) {
	g.mu.Lock()
	g.status, g.ok = s, ok
	g.mu.Unlock()
}

func (g *Guest) Stop() {
	g.mu.Lock()
	g.stopped = true
	w := g.w
	g.mu.Unlock()
	if w != nil {
		w.close()
	}
}

// Run connects, and keeps reconnecting, until Stop. onUp runs on the loop.
func (g *Guest) Run(onUp func()) {
	for {
		err := g.once(onUp)
		g.mu.Lock()
		stop := g.stopped
		g.w = nil
		g.mu.Unlock()
		if stop {
			return
		}
		g.set(err.Error(), false)
		time.Sleep(3 * time.Second)
	}
}

func (g *Guest) once(onUp func()) error {
	c, err := net.DialTimeout("tcp", g.addr, 5*time.Second)
	if err != nil {
		return errors.New("Cannot reach the practice channel at " + g.addr + ". Trying again.")
	}
	w := newWire(c)
	defer w.close()
	g.mu.Lock()
	g.w = w
	stop := g.stopped
	g.mu.Unlock()
	if stop {
		return errors.New("stopped")
	}
	w.send(g.hello)
	res := errors.New("Lost the connection to " + g.addr + ". Trying again.")
	w.read(func(m msg) bool {
		switch m.T {
		case "refuse":
			res = errors.New(m.Err)
			return false
		case "welcome":
			g.l.SetSpeed(clampSpeed(m.Speed))
			g.set("Connected to the practice channel at "+g.addr, true)
			g.l.Post(onUp)
		case "speed":
			g.l.SetSpeed(clampSpeed(m.Speed))
		case "rx", "busy", "done":
			if m.Band < 0 || m.Band >= len(g.Radios) {
				return false
			}
			r := g.Radios[m.Band]
			g.l.Post(func() { r.on(m) })
		}
		return true
	})
	g.l.Post(func() {
		for _, r := range g.Radios {
			r.busy = false
		}
	})
	return res
}

func clampSpeed(s float64) float64 { return max(1, min(60, s)) }

func (r *guestRadio) on(m msg) {
	switch m.T {
	case "rx":
		if r.rx != nil {
			r.rx(core.Rx{Data: m.Data, SNR: m.SNR, Wide: m.Wide})
		}
	case "busy":
		r.busy = m.Busy
	case "done":
		r.finish(m.N)
	}
}

func (r *guestRadio) finish(n int) {
	if r.done != nil && r.n == n {
		d := r.done
		r.done = nil
		d()
	}
}

func (r *guestRadio) CanWide() bool               { return true }
func (r *guestRadio) SetReceiver(f func(core.Rx)) { r.rx = f }
func (r *guestRadio) Busy() bool                  { return r.busy || r.done != nil }
func (r *guestRadio) Send(data []byte, wide bool, done func()) {
	r.n++
	n := r.n
	r.done = done
	g := r.g
	g.mu.Lock()
	w := g.w
	g.mu.Unlock()
	if w != nil {
		w.send(msg{T: "tx", Band: r.i, Data: data, Wide: wide, N: n})
	}
	// If the network drops, the frame is simply lost, as on the air.
	g.l.After(core.Airtime(len(data), wide)+3*time.Second, func() { r.finish(n) })
}
