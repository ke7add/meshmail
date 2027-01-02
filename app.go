package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"meshmail/aprs"
	"meshmail/core"
	"meshmail/gps"
	"meshmail/maps"
	"meshmail/radio"
	"meshmail/sim"
)

type Settings struct {
	Call       string           `json:"call"`
	Mode       string           `json:"mode"` // practice, join or radio
	Role       int              `json:"role"`
	Place      int              `json:"place"`
	Join       string           `json:"join"`  // address of the hosting computer
	Share      bool             `json:"share"` // let other computers join
	Speed      float64          `json:"speed"`
	Loss       float64          `json:"loss"`
	TxOff      bool             `json:"txOff"`
	Narrow     bool             `json:"narrow"`
	HopLimit   int              `json:"hopLimit"`
	Hold       bool             `json:"hold"` // keep mail for other stations
	Off        map[string]bool  `json:"off"`  // simulated stations switched off
	AutoUpdate bool             `json:"autoUpdate"`
	UpdateURL  string           `json:"updateUrl"`            // empty means the built-in address
	Testing    bool             `json:"testing"`              // take testing versions too, not only stable ones
	Radio      radio.Config     `json:"radio"`                // for mode radio: the first one
	More       []radio.Config   `json:"moreRadios,omitempty"` // and any others
	APRS       aprsSettings     `json:"aprs"`
	Board      core.BoardConfig `json:"board"`            // the bulletin board, if this station is a cloud
	Chat       core.ChatConfig  `json:"chat"`             // live chat
	ChatFar    bool             `json:"chatFar"`          // saved since the usual hop limit of chat is 3; before, a 2 may be only the old default
	Groups     []callGroup      `json:"groups,omitempty"` // callsigns to write to together: see SaveGroup
	Guide      bool             `json:"guide"`            // the first setup is still going on, so the dashboard shows what is next
}

type practiceStation struct {
	sim.Sample
	node   *core.Node
	radios []*sim.Radio
	store  *core.Store
}

// engine is one running station with its channel. It is thrown away and
// rebuilt when a setting changes that a running station cannot take.
type engine struct {
	mailFrom time.Time
	loop     *core.Loop
	node     *core.Node
	air      *sim.Air
	host     *sim.Host
	hostErr  string
	guest    *sim.Guest
	links    []*radio.Link // real modems, one for each radio, in mode radio
	stations []*practiceStation
	gate     *aprs.Gate // to the internet, when the owner has switched it on
}

type App struct {
	dir   string
	trace frameTrace
	mu    sync.Mutex
	set   Settings
	eng   *engine
	err   string
	up    *Updater
	tune  tuneView // the last transmit level test
	maps  *maps.Store
	gps   *gps.Receiver // nil unless the owner has chosen one
	// chatting is whether the owner is in the live chat. It is not kept: after
	// a start they come in again themselves.
	chatting bool
	old      []string // earlier callsigns with mail on this computer
}

func OpenApp(dir string) (*App, error) {
	a := &App{dir: dir, set: Settings{Mode: "practice", Speed: 1, HopLimit: 8, Off: map[string]bool{}, APRS: aprsDefaults, Board: core.DefaultBoard(), Chat: core.ChatConfig{Hops: core.ChatHops}}}
	for _, s := range sim.Practice {
		a.set.Off[s.Call] = s.Off
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	a.maps = maps.Open(filepath.Join(dir, "maps"), "SkyHop73/"+version)
	b, err := os.ReadFile(filepath.Join(dir, "settings.json"))
	if err == nil {
		err = json.Unmarshal(b, &a.set)
	} else if os.IsNotExist(err) {
		err = nil
	}
	if err != nil {
		return nil, fmt.Errorf("could not read settings.json: %w", err)
	}
	if !a.set.ChatFar && a.set.Chat.Hops == 2 {
		a.set.Chat.Hops = core.ChatHops // the default up to 0.3.31, with which a line stopped at the first of two clouds
	}
	a.set.ChatFar = true
	if p := &a.set.APRS; p.Symbol == "/-" && p.Lat == 0 && p.Lon == 0 {
		p.Symbol = aprsDefaults.Symbol // the default up to 0.3.23; nobody has chosen it, as no position was ever saved
	}
	if a.set.Mode == "radio" {
		// A real radio never starts keyed: after every start the owner
		// switches transmit on by hand. The one exception is the restart
		// that installs an update, which leaves transmit as the owner had
		// it: Restart left a note saying it was on.
		note := filepath.Join(dir, keepTxNote)
		if b, err := os.ReadFile(note); err != nil || time.Since(noteTime(b)) > 10*time.Minute || noCall(a.set.Call) {
			a.set.TxOff = true
		} else {
			a.set.TxOff = false
		}
		os.Remove(note)
	}
	a.startGPS()
	if a.set.Call != "" {
		if err := a.start(); err != nil {
			a.err = err.Error()
			log.Print(err)
		}
	}
	return a, nil
}

func (a *App) save() error {
	b, _ := json.MarshalIndent(&a.set, "", " ")
	return core.WriteFile(filepath.Join(a.dir, "settings.json"), b)
}

func latlon(x, y float64) (float64, float64) { return 44 + y/111, -121 + x/79.85 }

func (a *App) start() error {
	s := &a.set
	call, err := core.ParseAddr(s.Call)
	if err != nil {
		return err
	}
	store, err := core.OpenStore(filepath.Join(a.dir, "stations", call.String()))
	if err != nil {
		return err
	}
	a.old = a.oldBoxes(call.String())
	now := time.Now()
	e := &engine{}
	role := core.Role(s.Role)
	place := sim.Places[s.Place]
	cfg := core.Config{Call: call, Role: role, Wide: !s.Narrow, TxOff: s.TxOff, HopLimit: s.HopLimit, Mailbox: s.Hold}
	if s.Mode == "radio" {
		if len(s.More) == 0 {
			cfg.Trace = a.trace.add
		} else {
			cfg.TraceOn = a.trace.addOn
		}
	}
	cfg.Lat, cfg.Lon = latlon(place.X, place.Y)
	var ports []core.Port
	if s.Mode == "radio" {
		cfg.Lat, cfg.Lon = 0, 0 // a real station's position is not known yet
		e.loop = core.NewLoop(now)
		for i, rc := range s.radios() {
			rc.Refresh() // a sound card may have another name since the last start
			s.setRadio(i, rc)
		}
		if ports, err = a.startLinks(e, call.String()); err != nil {
			return err
		}
	} else if s.Mode == "join" {
		e.loop = core.NewLoop(now)
		e.guest = sim.Join(e.loop, s.Join, call.String(), role, s.Place)
		for i, r := range e.guest.Radios {
			ports = append(ports, core.Port{Name: sim.Bands(role)[i], Modem: r, Band: simBand(sim.Bands(role)[i])})
		}
	} else {
		// Let the made-up region run for a while first, so its repeaters have
		// already found each other when the person arrives.
		const warm = 40 * time.Minute
		e.loop = core.NewLoop(now.Add(-warm))
		e.mailFrom = now.Add(30 * time.Second)
		e.air = sim.NewAir(e.loop, now.UnixNano())
		for i, smp := range sim.Practice {
			st, err := core.OpenStore(filepath.Join(a.dir, "practice", smp.Call))
			if err != nil {
				return err
			}
			p := &practiceStation{Sample: smp, store: st}
			e.stations = append(e.stations, p)
			if !s.Off[smp.Call] {
				e.powerOn(p, now.UnixNano()+int64(i))
			}
		}
		e.loop.RunUntil(now)
		e.air.Loss = s.Loss
		for _, b := range sim.Bands(role) {
			ports = append(ports, core.Port{Name: b, Band: simBand(b), Modem: e.air.Radio(b, sim.Site{X: place.X, Y: place.Y, Height: s.Role}, true)})
		}
	}
	e.node = core.NewNode(e.loop, cfg, store, ports, now.UnixNano())
	e.loop.SetSpeed(s.Speed)
	if e.links != nil {
		e.loop.SetSpeed(1)
		e.runLinks()
	} else if e.guest != nil {
		up := false
		go e.guest.Run(func() {
			if !up {
				up = true
				e.node.Start()
			} else {
				e.node.Reconnected()
			}
		})
	} else {
		e.node.Start()
		if s.Share {
			e.host, err = sim.NewHost(e.air, ":"+sim.Port, e.taken)
			if err != nil {
				e.hostErr = "Could not open port " + sim.Port + " for other computers: " + err.Error()
			}
		}
	}
	a.sharePosition(e.node)
	boardErr := e.node.SetBoard(s.Board)
	a.startChat(e.node)
	go e.loop.Run()
	a.eng, a.err = e, ""
	if boardErr != nil {
		a.err = boardErr.Error()
	}
	a.startGate()
	return nil
}

func (e *engine) taken(call string) bool {
	if e.node.Cfg.Call.String() == call {
		return true
	}
	for _, p := range e.stations {
		if p.Call == call {
			return true
		}
	}
	return false
}

func (e *engine) powerOn(p *practiceStation, seed int64) {
	cfg := core.Config{Call: core.MustAddr(p.Call), Role: p.Role, Wide: true, Mailbox: p.Role != core.Client, HopLimit: 8}
	cfg.Lat, cfg.Lon = latlon(p.X, p.Y)
	// Mail kept from last time waits until the person's own station is back on
	// the air, or its receipts would find nobody there.
	cfg.MailFrom = e.mailFrom
	var ports []core.Port
	p.radios = nil
	for _, b := range sim.Bands(p.Role) {
		r := e.air.Radio(b, sim.Site{X: p.X, Y: p.Y, Height: int(p.Role)}, true)
		p.radios = append(p.radios, r)
		ports = append(ports, core.Port{Name: b, Band: simBand(b), Modem: r})
	}
	p.node = core.NewNode(e.loop, cfg, p.store, ports, seed)
	if p.Call == "QK7PAL" {
		n := p.node
		n.OnMail = func(it *core.Item) { e.answer(n, it) }
	}
	if p.Role != core.Backbone {
		// The made-up stations share made-up places, so there is something to
		// see on the Stations screen. No gateway runs on the practice channel.
		symbol := map[core.Role]string{core.Client: "/-", core.Area: "/#"}[p.Role]
		p.node.SharePosition(core.PositionConfig{Every: core.PosEvery, Hops: core.PosHops,
			Source: core.Fixed{Lat: cfg.Lat, Lon: cfg.Lon, Symbol: symbol, Comment: "made up"}})
	}
	p.node.Start()
	e.practiceBoard(p)
	e.practiceChat(p)
}

// answer makes the practice friend reply to real people, never to itself or
// the other made-up stations, so two programs cannot talk in circles.
func (e *engine) answer(n *core.Node, it *core.Item) {
	from := it.Mail.From.String()
	for _, p := range e.stations {
		if p.Call == from {
			return
		}
	}
	e.loop.After(6*time.Second, func() {
		subject := it.Mail.Subject
		if !strings.HasPrefix(subject, "Re: ") {
			subject = "Re: " + subject
		}
		for utf8.RuneCountInString(subject) > core.MaxSubject {
			_, k := utf8.DecodeLastRuneInString(subject)
			subject = subject[:len(subject)-k]
		}
		n.Compose(it.Mail.From, subject, fmt.Sprintf("Your message of %d characters arrived. This is an automatic answer from a made-up station.", utf8.RuneCountInString(it.Mail.Body)))
	})
}

func (e *engine) powerOff(p *practiceStation) {
	if p.node == nil {
		return
	}
	p.node.Stop()
	for _, r := range p.radios {
		r.Close()
	}
	p.node = nil
}

func (a *App) stop() {
	e := a.eng
	if e == nil {
		return
	}
	a.eng = nil
	if e.gate != nil {
		e.gate.Stop()
	}
	if e.guest != nil {
		e.guest.Stop()
	}
	for _, k := range e.links {
		k.Stop()
	}
	e.loop.Do(func() {
		e.node.Stop()
		for _, p := range e.stations {
			e.powerOff(p)
		}
		if e.host != nil {
			e.host.Close()
		}
	})
	e.loop.Stop()
	e.loop.Wait()
}

var errNotSetUp = errors.New("Set up your station first.")

// do runs f on the running station's loop.
func (a *App) do(f func(e *engine) error) error {
	if a.eng == nil {
		return errNotSetUp
	}
	var err error
	if !a.eng.loop.Do(func() { err = f(a.eng) }) {
		return errNotSetUp
	}
	return err
}

// AcceptKey lets a station that was set up again introduce itself with its new key.
func (a *App) AcceptKey(call string) error {
	c, err := core.ParseAddr(call)
	if err != nil {
		return fmt.Errorf("Check the callsign: %w.", err)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.do(func(e *engine) error { e.node.AcceptKey(c); return nil })
}

// trace keeps the last few hundred frames sent and heard, with times, so
// that an odd delay on the air can be looked into afterwards.
type frameTrace struct {
	mu    sync.Mutex
	lines []string
}

func (t *frameTrace) add(step string, f *core.Frame, n int) { t.addOn("", step, f, n) }

func (t *frameTrace) addOn(radio, step string, f *core.Frame, n int) {
	if step == "queued" {
		return
	}
	s := fmt.Sprintf("%s %-10s %-13s %s>%s", time.Now().Format("15:04:05.000"), step, f.Type, f.Prev, f.Next)
	if f.Src != f.Prev || f.Dst != f.Next {
		s += fmt.Sprintf(" (%s>%s)", f.Src, f.Dst)
	}
	s += fmt.Sprintf(" id %08x n %d", f.ID, n)
	if radio != "" {
		s += " on " + radio
	}
	t.mu.Lock()
	if t.lines = append(t.lines, s); len(t.lines) > 600 {
		t.lines = append([]string(nil), t.lines[len(t.lines)-400:]...)
	}
	t.mu.Unlock()
}

// Trace returns the frame trace, oldest first.
func (a *App) Trace() []string {
	a.trace.mu.Lock()
	defer a.trace.mu.Unlock()
	return append([]string{}, a.trace.lines...)
}

// Change applies new settings, restarting the station if it has to.
func (a *App) Change(b []byte) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	next := a.set
	next.Off = map[string]bool{}
	for k, v := range a.set.Off {
		next.Off[k] = v
	}
	next.More, next.Groups = nil, nil // or the new list would be read into the old one's entries
	if err := json.Unmarshal(b, &next); err != nil {
		return errors.New("Those settings could not be read.")
	}
	next.Groups = a.set.Groups // only SaveGroup changes them
	if next.More == nil {
		next.More = a.set.More
	} else if len(next.More) == 0 {
		next.More = nil
	}
	next.Join = strings.TrimSpace(next.Join)
	call, err := core.ParseAddr(next.Call)
	if err != nil {
		return fmt.Errorf("Check the callsign: %w.", err)
	}
	next.Call = call.String()
	switch {
	case next.Mode != "practice" && next.Mode != "join" && next.Mode != "radio":
		return errors.New("Choose how to connect.")
	case next.Mode == "join" && next.Join == "":
		return errors.New("Enter the address shown on the other computer.")
	case next.Role < 0 || next.Role > 2 || next.Place < 0 || next.Place >= len(sim.Places):
		return errors.New("Choose a kind of station and a place.")
	case next.HopLimit < 1 || next.HopLimit > 16:
		return errors.New("The hop limit must be 1 to 16.")
	case math.IsNaN(next.Speed) || next.Speed < 1 || next.Speed > 60 || next.Loss < 0 || next.Loss > 0.9:
		return errors.New("That practice setting is out of range.")
	}
	for _, s := range sim.Practice {
		if s.Call == next.Call {
			return errors.New("That callsign belongs to a made-up practice station. Use your own.")
		}
	}
	old := a.set
	if a.tune.Running && (!slices.Equal(next.radios(), old.radios()) || next.Mode != old.Mode || next.Call != old.Call) {
		return errors.New("A transmit level test is running. Wait for it to finish, about two minutes.")
	}
	if next.Mode == "radio" {
		// N0CALL is nobody's callsign, so it stays on the practice channel. One
		// that is on a radio already may still change everything else.
		if noCall(next.Call) && (old.Mode != "radio" || old.Call != next.Call || old.TxOff && !next.TxOff) {
			return errors.New("N0CALL is only for the practice channel. To use a real radio, enter your own callsign.")
		}
		if old.Mode != "radio" || !slices.Equal(next.radios(), old.radios()) {
			if err := next.checkRadios(&old); err != nil {
				return err
			}
		}
		next.Speed = 1
		if old.Mode != "radio" {
			next.TxOff = true // going on a real radio always starts with transmit off
			// So does everything that publishes a place, which may have been
			// switched on only to try it.
			next.APRS.Share, next.APRS.Gate, next.APRS.Messages = false, false, false
		}
	}
	// Only when it is being changed: nothing here may ever stand in the way
	// of the transmit switch.
	if next.APRS != old.APRS || next.Call != old.Call {
		if err := next.APRS.check(a, next.Call); err != nil {
			return err
		}
	}
	gpsSame := next.APRS.GPS == old.APRS.GPS && slices.Equal(next.keyPorts(), old.keyPorts())
	if !gpsSame {
		if err := gps.CheckChoice(next.APRS.GPS, next.keyPorts()...); err != nil {
			return err
		}
	}
	if old.Call == "" || old.Mode != "radio" && next.Mode == "radio" && old.Radio.Kind == "" {
		next.Guide = true // new here, or new to a real radio
	}
	next.Testing = old.Testing // only SetTesting changes it, and tells the updater
	if next.Board != old.Board {
		if err := next.Board.Check(); err != nil {
			return err
		}
	}
	if next.Chat != old.Chat {
		if err := next.Chat.Check(); err != nil {
			return err
		}
	}
	if next.Role != old.Role && next.Hold == old.Hold {
		next.Hold = next.Role != 0 // repeaters hold mail unless told not to
	}
	a.set = next
	if err := a.save(); err != nil {
		a.set = old
		return fmt.Errorf("The settings could not be saved: %w", err)
	}
	if !gpsSame {
		a.startGPS() // before the modem, which may want the port it had
	}
	// Levels, names and switches change while the modems run.
	was, now := old.radios(), next.radios()
	radioSame := slices.Equal(was, now)
	if a.eng != nil && a.eng.links != nil && !radioSame && next.Mode == "radio" && next.Call == old.Call && sameModems(was, now) {
		radioSame = a.eng.applyRadios(was, now)
	}
	if a.eng == nil || next.Call != old.Call || next.Mode != old.Mode || next.Role != old.Role || next.Place != old.Place ||
		next.Join != old.Join || next.Share != old.Share || next.Hold != old.Hold || next.Mode == "radio" && !radioSame {
		a.stop()
		// What neighbours said of this station's signal was said of the old
		// settings: start without it.
		// Each callsign has its own folder, where the station keeps them.
		if call, err := core.ParseAddr(next.Call); err == nil {
			os.Remove(filepath.Join(a.dir, "stations", call.String(), "neighbors.json"))
			if next.Mode != old.Mode || next.Join != old.Join {
				// Places stay known over a change of setup, but not those
				// of made-up stations once on a real radio.
				os.Remove(filepath.Join(a.dir, "stations", call.String(), "positions.json"))
				os.Remove(filepath.Join(a.dir, "stations", call.String(), "routes.json")) // nor made-up clouds
			}
		}
		if err := a.start(); err != nil {
			a.err = err.Error()
			return err
		}
		return nil
	}
	if next.APRS != old.APRS {
		a.startGate()
	}
	return a.do(func(e *engine) error {
		if next.APRS != old.APRS || !gpsSame {
			a.sharePosition(e.node)
		}
		if next.TxOff != old.TxOff {
			e.node.SetTx(!next.TxOff)
		}
		if next.Narrow != old.Narrow {
			e.node.SetWide(!next.Narrow)
		}
		if next.Board != old.Board {
			if err := e.node.SetBoard(next.Board); err != nil {
				return err
			}
		}
		e.node.SetChat(next.Chat)
		e.node.SetHopLimit(next.HopLimit)
		if e.air != nil {
			e.air.Loss = next.Loss
			if next.Speed != old.Speed {
				e.loop.SetSpeed(next.Speed)
				if e.host != nil {
					e.host.SetSpeed(next.Speed)
				}
			}
		}
		for _, p := range e.stations {
			if off := next.Off[p.Call]; off && p.node != nil {
				e.powerOff(p)
			} else if !off && p.node == nil {
				e.powerOn(p, time.Now().UnixNano())
			}
		}
		return nil
	})
}

// SetUpdateURL changes where updates come from. They must still be signed.
func (a *App) SetUpdateURL(s string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if err := a.up.SetURL(s); err != nil {
		return err
	}
	old := a.set.UpdateURL
	a.set.UpdateURL = ""
	if v := a.up.View(); v.Own {
		a.set.UpdateURL = v.URL
	}
	if err := a.save(); err != nil {
		a.set.UpdateURL = old
		a.up.SetURL(old)
		return fmt.Errorf("The settings could not be saved: %w", err)
	}
	return nil
}

// SetTesting chooses whether testing versions are offered, or stable ones only.
func (a *App) SetTesting(on bool) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	old := a.set.Testing
	a.set.Testing = on
	if err := a.save(); err != nil {
		a.set.Testing = old
		return fmt.Errorf("The settings could not be saved: %w", err)
	}
	a.up.SetTesting(on)
	return nil
}

// callsigns takes apart what was typed as the addressee: one callsign, or
// several with commas, semicolons or spaces between them.
func callsigns(to string) []string {
	return strings.FieldsFunc(to, func(r rune) bool { return r == ',' || r == ';' || unicode.IsSpace(r) })
}

func (a *App) Send(to, subject, body string) (string, error) {
	var addrs []core.Addr
	for _, c := range callsigns(to) {
		addr, err := core.ParseAddr(c)
		if err != nil {
			return "", fmt.Errorf("Check the callsign %.20q: %w.", c, err)
		}
		addrs = append(addrs, addr)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	id := ""
	err := a.do(func(e *engine) error {
		its, err := e.node.ComposeGroup(addrs, subject, body)
		if err == nil {
			id = its[0].Mail.ID.String()
		}
		return err
	})
	return id, err
}

// SendAPRS sends a message to one or more callsigns on APRS, through an iGate.
func (a *App) SendAPRS(to, via, text string) (string, error) {
	addr, err := core.ParseAddr(via)
	if err != nil {
		return "", fmt.Errorf("Check the callsign of the iGate: %w.", err)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	id := ""
	err = a.do(func(e *engine) error {
		its, err := e.node.ComposeOutsideGroup(addr, callsigns(to), text)
		if err == nil {
			id = its[0].Mail.ID.String()
		}
		return err
	})
	return id, err
}

func (a *App) Mail(action, id string) error {
	var m core.MailID
	if err := m.Parse(id); err != nil {
		return err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.do(func(e *engine) error {
		switch action {
		case "delete":
			return e.node.Delete(m)
		case "restore":
			return e.node.Restore(m)
		case "read":
			it := e.node.Store.Items[m]
			if it == nil || it.Read {
				return nil
			}
			it.Read = true
			return e.node.Store.Save(it)
		}
		return errors.New("Unknown action.")
	})
}

type mailView struct {
	ID       string      `json:"id"`
	Kind     byte        `json:"kind"`
	From     core.Addr   `json:"from"`
	To       core.Addr   `json:"to"`
	Time     int64       `json:"time"`
	Subject  string      `json:"subject"`
	Body     string      `json:"body"`
	Status   core.Status `json:"status"`
	HeldAt   core.Addr   `json:"heldAt"`
	Read     bool        `json:"read"`
	KeyState string      `json:"keyState"`
	Steps    []core.Step `json:"steps"`
	APRS     *aprsMail   `json:"aprs,omitempty"`  // it is to or from somebody on APRS
	Group    string      `json:"group,omitempty"` // the same for all that were sent as one message for several
}

// aprsMail is what the screens show of a message to or from APRS, in place of
// its first line. What is from APRS is never to be shown as signed by them.
type aprsMail struct {
	From  bool   `json:"from"`
	Call  string `json:"call"`
	State string `json:"state"` // of one to APRS: waiting, confirmed or failed
	Note  string `json:"note"`
}

type siteView struct {
	Call  string  `json:"call"`
	Role  string  `json:"role"`
	Note  string  `json:"note"`
	Lat   float64 `json:"lat"`
	Lon   float64 `json:"lon"`
	Off   bool    `json:"off"`
	Held  int     `json:"held"`
	Inbox int     `json:"inbox"`
}

type State struct {
	Version  string                 `json:"version"`
	Ready    bool                   `json:"ready"`
	Error    string                 `json:"error"`
	Settings Settings               `json:"settings"`
	Places   []sim.Place            `json:"places"`
	Now      int64                  `json:"now"`
	Me       *core.Snapshot         `json:"me"`
	Lat      float64                `json:"lat"`
	Lon      float64                `json:"lon"`
	Mail     map[string][]*mailView `json:"mail"`
	Sites    []siteView             `json:"sites"`
	View     *core.Snapshot         `json:"view"`
	Peers    []string               `json:"peers"`
	Address  []string               `json:"address"`
	Link     string                 `json:"link"`
	LinkOK   bool                   `json:"linkOk"`
	Update   UpdateView             `json:"update"`
	Radio    radioView              `json:"radio"`  // the first
	Radios   []radioView            `json:"radios"` // all of them, in mode radio
	APRS     aprsView               `json:"aprs"`
	Map      mapView                `json:"map"`
	Boards   *core.BoardsView       `json:"boards"`
	Chat     *core.ChatView         `json:"chat"`
	Boxes    []string               `json:"boxes"` // earlier callsigns with mail here
}

// radioView is what the screens show about a real modem.
type radioView struct {
	Name    string   `json:"name"`
	Off     bool     `json:"off"`     // its owner has switched it off, so that other programs can use it
	Builtin bool     `json:"builtin"` // this build carries modem73 for this computer
	Modem73 string   `json:"modem73"` // its version
	On      bool     `json:"on"`      // a real modem is in use
	Status  string   `json:"status"`
	OK      bool     `json:"ok"`
	Keyed   bool     `json:"keyed"` // the radio is transmitting right now
	Level   float64  `json:"level"` // receive audio of the last frame heard, dBFS
	Live    bool     `json:"live"`  // the modem reports the channel's sound
	Now     float64  `json:"now"`   // receive audio right now, dBFS
	Quiet   int      `json:"quiet"` // ms since anything was heard
	Stuck   bool     `json:"stuck"` // sound never stops: the squelch is open
	Open    bool     `json:"open"`  // frames silence the receiver's hiss: the squelch is open, and that is used
	Idle    float64  `json:"idle"`  // the hiss of an empty channel, dBFS; 0 if not known
	Hiss    float64  `json:"hiss"`  // and now
	Lines   []string `json:"lines"` // the modem's own last words
	Tune    tuneView `json:"tune"`  // the last transmit level test
}

// State gathers everything the screens show. view names a practice station
// whose tables to include.
func (a *App) State(view string) *State {
	a.mu.Lock()
	defer a.mu.Unlock()
	s := &State{Version: version, Settings: a.set, Places: sim.Places, Error: a.err, Mail: map[string][]*mailView{}, LinkOK: true}
	if a.up != nil {
		s.Update = a.up.View()
	}
	s.Radio.Builtin, s.Radio.Modem73 = radio.HasBuiltin(), radio.Modem73
	s.Radio.Tune = a.tune
	s.Radio.Tune.Steps = append([]tuneStep{}, a.tune.Steps...)
	a.do(func(e *engine) error {
		s.Ready = true
		s.Now = e.loop.Stamp().Unix()
		me := e.node.Snapshot()
		s.Me = &me
		s.Lat, s.Lon = e.node.Cfg.Lat, e.node.Cfg.Lon
		s.APRS = a.aprsView(e)
		s.Map = a.here(s.Lat, s.Lon)
		b := e.node.Boards()
		s.Boards = &b
		e.node.ChatLook() // the screens ask once a second while one is open
		c := e.node.Chat()
		s.Chat = &c
		if err := e.node.Store.Err; err != nil {
			s.Error = "Messages cannot be saved on this computer: " + err.Error()
		}
		s.Mail, s.Boxes = mailViews(e.node.Store), a.old
		for _, p := range e.stations {
			v := siteView{Call: p.Call, Role: p.Role.String(), Note: p.Note, Off: p.node == nil,
				Held: len(p.store.List(core.Held)), Inbox: len(p.store.List(core.Inbox))}
			v.Lat, v.Lon = latlon(p.X, p.Y)
			s.Sites = append(s.Sites, v)
			if p.Call == view && p.node != nil {
				n := p.node.Snapshot()
				s.View = &n
			}
		}
		if e.host != nil {
			s.Peers = e.host.Peers()
			sort.Strings(s.Peers)
			s.Address = localAddresses()
		}
		s.Link = e.hostErr
		s.LinkOK = e.hostErr == ""
		if e.guest != nil {
			s.Link, s.LinkOK = e.guest.Status()
			s.Settings.Speed = e.loop.Speed()
		}
		if e.links != nil {
			s.Radios = e.radioViews(&a.set)
			first := s.Radios[0]
			first.Builtin, first.Modem73, first.Tune = s.Radio.Builtin, s.Radio.Modem73, s.Radio.Tune
			s.Radio = first
			s.Link, s.LinkOK = linkWords(s.Radios)
		}
		return nil
	})
	return s
}

func localAddresses() []string {
	var out []string
	as, _ := net.InterfaceAddrs()
	for _, a := range as {
		if n, ok := a.(*net.IPNet); ok && n.IP.To4() != nil && n.IP.IsPrivate() {
			out = append(out, n.IP.String())
		}
	}
	return out
}

// Devices lists the sound cards and keying interfaces the built-in modem can
// see. Nothing is opened or keyed.
func (a *App) Devices() (radio.Devices, error) {
	bin, err := radio.Unpack(a.modemDir())
	if err != nil {
		return radio.Devices{}, err
	}
	return radio.ListDevices(bin)
}

// Close stops the station. Everything it needs is already on disk.
func (a *App) Close() { a.maps.Close(); a.mu.Lock(); a.stop(); a.stopGPS(); a.mu.Unlock() }

// Restart lets messages in progress finish, for up to two minutes, and hands
// over to the launcher.
func (a *App) Restart() {
	time.Sleep(time.Second) // let the page hear that it worked
	for end := time.Now().Add(2 * time.Minute); time.Now().Before(end); time.Sleep(time.Second) {
		busy := false
		a.mu.Lock()
		a.do(func(e *engine) error { busy = e.node.Sending(); return nil })
		a.mu.Unlock()
		if !busy {
			break
		}
	}
	a.mu.Lock()
	on := a.set.txAfter(a.up != nil && a.up.older.Load())
	a.mu.Unlock()
	if on {
		os.WriteFile(filepath.Join(a.dir, keepTxNote), []byte(time.Now().UTC().Format(time.RFC3339)), 0o600)
	}
	a.Close()
	os.Exit(exitRestart)
}

// txAfter says whether transmit stays on over the restart to another version.
// Versions before 0.3.25 know only the station's own switch and only FM: going
// back to one, a first radio that only listens, or is on HF, must not send.
func (s *Settings) txAfter(older bool) bool {
	return s.Mode == "radio" && !s.TxOff && !(older && (s.Radio.Mute || s.Radio.Band == "hf"))
}

// keepTxNote is a file Restart leaves when transmit was on, so that the new
// version starts with it on. It is believed for ten minutes only: a start
// long after, or a note that cannot be read, starts with transmit off.
const keepTxNote = "transmit-was-on"

func noteTime(b []byte) time.Time {
	t, _ := time.Parse(time.RFC3339, strings.TrimSpace(string(b)))
	return t
}

// SelfCheck is what a new version must pass: mailbox open, router running,
// modem answering without transmitting, and screens reachable.
func (a *App) SelfCheck(url, password string) error {
	a.mu.Lock()
	err := error(nil)
	if a.set.Call != "" {
		if a.err != "" {
			err = errors.New(a.err)
		} else {
			err = a.do(func(e *engine) error { e.node.Snapshot(); return e.node.CheckModem() })
		}
	}
	a.mu.Unlock()
	if err != nil {
		return err
	}
	for i := 0; ; i++ {
		q, _ := http.NewRequest("GET", url+"api/state", nil)
		q.SetBasicAuth("meshmail", password)
		c := http.Client{Timeout: 5 * time.Second}
		r, err := c.Do(q)
		if err == nil {
			r.Body.Close()
			if r.StatusCode == 200 {
				return nil
			}
			err = errors.New(r.Status)
		}
		if i == 10 {
			return err
		}
		time.Sleep(500 * time.Millisecond)
	}
}

func (a *App) modemDir() string { return filepath.Join(a.dir, "modem") }

// Record saves the last 40 seconds of the radio's receive audio and gives the file.
func (a *App) Record(i int) (string, error) {
	a.mu.Lock()
	e := a.eng
	a.mu.Unlock()
	if e == nil || i < 0 || i >= len(e.links) {
		return "", errors.New("This needs a real radio with the built-in modem.")
	}
	return e.links[i].Record()
}

// noCall says whether a callsign is N0CALL, which belongs to nobody.
func noCall(c string) bool {
	c, _, _ = strings.Cut(c, "-")
	return c == "N0CALL"
}
