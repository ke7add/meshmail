package main

import (
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"

	"meshmail/aprs"
	"meshmail/core"
	"meshmail/gps"
)

// aprsSettings is how this station shares its position, and whether it
// passes positions on to the internet. The passcode is not here, because the
// screens are sent every setting: it has a file of its own.
type aprsSettings struct {
	Share    bool    `json:"share"`
	Lat      float64 `json:"lat"`
	Lon      float64 `json:"lon"`
	Symbol   string  `json:"symbol"`
	Comment  string  `json:"comment"`
	MeshOnly bool    `json:"meshOnly"` // asks gateways not to pass it on
	Minutes  int     `json:"minutes"`
	Hops     int     `json:"hops"`
	Gate     bool    `json:"gate"`
	Messages bool    `json:"messages"` // the iGate passes messages too, both ways
	Block    string  `json:"block"`    // callsigns on APRS to take no messages from
	Login    string  `json:"login"`    // empty for the station's own callsign
	Server   string  `json:"server"`   // empty for the usual one
	GPS      string  `json:"gps"`      // where the place comes from; empty for the one typed in
	Follow   bool    `json:"follow"`   // with a GPS: report more often while on the move
}

var aprsDefaults = aprsSettings{Symbol: "\\(", Minutes: int(core.PosEvery / time.Minute), Hops: core.PosHops, Follow: true}

func (s aprsSettings) position() core.Position {
	return core.Position{Lat: s.Lat, Lon: s.Lon, Symbol: s.Symbol, Comment: s.Comment, Private: s.MeshOnly}
}

func (s aprsSettings) login(call string) string {
	if s.Login != "" {
		return s.Login
	}
	return call
}

// blocked lists the callsigns in Block.
func (s aprsSettings) blocked() []string {
	return strings.FieldsFunc(strings.ToUpper(s.Block), func(r rune) bool { return r == ',' || r == ';' || r == ' ' || r == '\n' })
}

// check tidies the settings and says what is wrong with them.
func (s *aprsSettings) check(a *App, call string) error {
	s.Comment = strings.TrimSpace(s.Comment)
	s.Login = strings.ToUpper(strings.TrimSpace(s.Login))
	s.Server = strings.TrimSpace(s.Server)
	if s.Minutes < int(core.MinPosEvery/time.Minute) || s.Minutes > 240 {
		return errors.New("Share the position every 10 to 240 minutes.")
	}
	if s.Hops < 1 || s.Hops > core.MaxPosHops {
		return errors.New("The hop limit for positions must be 1 to 4.")
	}
	p := s.position()
	if s.GPS != "" && p.Lat == 0 && p.Lon == 0 {
		p.Lat = 1 // none has to be typed in, but the rest is checked all the same
	}
	if s.Share || p.Lat != 0 || p.Lon != 0 {
		if err := p.Check(); err != nil {
			return fmt.Errorf("Check the position: %w.", err)
		}
	}
	if _, err := aprs.CheckServer(s.Server); err != nil {
		return err
	}
	if s.Login != "" {
		if _, err := core.ParseAddr(s.Login); err != nil {
			return fmt.Errorf("Check the APRS-IS login: %w.", err)
		}
	}
	for _, c := range s.blocked() {
		if aprs.CheckCall(c) != nil {
			return fmt.Errorf("Check the blocked callsigns: %.20q is not one.", c)
		}
	}
	s.Block = strings.Join(s.blocked(), " ")
	if len(s.Block) > 2000 {
		return errors.New("That is too many blocked callsigns.")
	}
	if s.Gate {
		if err := aprs.CheckCall(s.login(call)); err != nil {
			return fmt.Errorf("Check the APRS-IS login: %w.", err)
		}
		if a.passcode() == "" {
			return errors.New("Save your APRS-IS passcode first.")
		}
	}
	return nil
}

func (a *App) passFile() string { return filepath.Join(a.dir, "aprs-passcode") }

func (a *App) passcode() aprs.Passcode {
	b, err := os.ReadFile(a.passFile())
	if err != nil {
		return ""
	}
	p, _ := aprs.ParsePasscode(string(b))
	return p
}

// SetPasscode saves the passcode in a file only this user can read. An empty
// one removes it and switches the gateway off.
func (a *App) SetPasscode(s string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if strings.TrimSpace(s) == "" {
		if err := os.Remove(a.passFile()); err != nil && !os.IsNotExist(err) {
			return errors.New("The passcode could not be removed.")
		}
		a.set.APRS.Gate = false
		a.startGate()
		return a.save()
	}
	p, err := aprs.ParsePasscode(s)
	if err != nil {
		return err
	}
	if err := core.WriteFile(a.passFile(), []byte(p)); err != nil { // made readable by its owner alone
		return errors.New("The passcode could not be saved on this computer.")
	}
	a.startGate()
	return nil
}

// keyPorts are the serial ports that key the radios, which the GPS must leave
// alone: opening a port can key whatever hangs on it.
func (s *Settings) keyPorts() (out []string) {
	for _, r := range s.radios() {
		if (r.PTT == "com" || r.PTT == "cat") && r.ComPort != "" {
			out = append(out, r.ComPort)
		}
	}
	return out
}

// startGPS starts, restarts or stops the GPS to match the settings. It runs
// whether or not the place is shared, so its owner can see it work first and
// have the map follow.
func (a *App) startGPS() {
	a.stopGPS()
	if a.set.APRS.GPS != "" {
		a.gps = gps.Start(a.set.APRS.GPS, a.set.keyPorts()...)
	}
}

func (a *App) stopGPS() {
	if a.gps != nil {
		a.gps.Stop()
		a.gps = nil
	}
}

// GPSChoices lists what the GPS could be on this computer.
func (a *App) GPSChoices() []gps.Choice {
	a.mu.Lock()
	avoid := a.set.keyPorts()
	a.mu.Unlock()
	return gps.Choices(avoid...)
}

// gpsSource hands the GPS's place to the station, with the symbol and comment
// its owner chose.
type gpsSource struct {
	r *gps.Receiver
	p core.Position
}

func (g gpsSource) Position(now time.Time) (core.Position, bool) {
	f, ok := g.r.Fix()
	if !ok {
		return core.Position{}, false
	}
	p := g.p
	p.Lat, p.Lon, p.Fix = f.Lat, f.Lon, now.Add(-time.Since(f.At))
	if f.Speed >= 0 {
		// A receiver that hardly moves has no course, and may send none.
		p.Motion, p.Speed, p.Course = true, f.Speed, max(0, f.Course)
	}
	if !math.IsNaN(f.Alt) {
		p.High, p.Alt = true, f.Alt
	}
	return p, true
}

// sharePosition gives the running station its position settings.
func (a *App) sharePosition(n *core.Node) {
	s := a.set.APRS
	c := core.PositionConfig{Every: time.Duration(s.Minutes) * time.Minute, Hops: s.Hops}
	if s.Share {
		c.Source = core.Fixed(s.position())
		if a.gps != nil {
			c.Source, c.Follow = gpsSource{a.gps, s.position()}, s.Follow
		}
	}
	n.SharePosition(c)
}

// startGate starts, restarts or stops the gateway to match the settings. It
// runs only with a real radio: made-up stations, and people trying things out
// on the practice channel, must never appear on a public map.
func (a *App) startGate() {
	e := a.eng
	if e == nil {
		return
	}
	if e.gate != nil {
		e.loop.Do(func() { e.node.OnPosition = nil })
		e.gate.Stop()
		e.gate = nil
	}
	s, pass := a.set.APRS, a.passcode()
	server, err := aprs.CheckServer(s.Server)
	login := s.login(a.set.Call)
	if !s.Gate || a.set.Mode != "radio" || pass == "" || err != nil || aprs.CheckCall(login) != nil {
		e.loop.Do(func() { e.node.SetOutside(core.OutsideConfig{Quiet: a.set.Mode != "radio"}) })
		return
	}
	c := aprs.Config{Server: server, Login: login, Pass: pass, Version: version}
	if s.Messages {
		n := e.node
		c.OnInternet = func(call string) { e.loop.Post(func() { n.OnInternet(call) }) }
		c.OnGate = func(call string) { e.loop.Post(func() { n.OtherGate(call) }) }
		c.OnMessage = func(m aprs.Message) {
			e.loop.Post(func() {
				if m.Ack || m.Rej {
					n.OutsideAck(m.From, m.To, m.No, m.Rej)
				} else {
					n.FromOutside(m.From, m.To, m.Text, m.No)
				}
			})
		}
	}
	g := aprs.Start(c)
	e.gate = g
	e.loop.Do(func() {
		out := core.OutsideConfig{}
		if c.OnMessage != nil {
			out = core.OutsideConfig{On: true, Block: s.blocked(), Serve: g.Serve,
				Send: func(from core.Addr, to, text, no string) bool {
					return g.Say(aprs.Message{From: from.String(), To: to, Text: text, No: no})
				},
				Ack: func(by core.Addr, to, no string) bool {
					return g.Say(aprs.Message{From: by.String(), To: to, No: no, Ack: true})
				}}
		}
		e.node.SetOutside(out)
		e.node.OnPosition = func(from core.Addr, p core.Position) {
			if !p.Private {
				g.Offer(aprs.Report{Call: from.String(), Lat: p.Lat, Lon: p.Lon, Symbol: p.Symbol, Comment: p.Comment, Fix: p.Fix,
					Motion: p.Motion, Speed: p.Speed, Course: p.Course, High: p.High, Alt: p.Alt})
			}
		}
		e.node.TellPositions()
	})
}

// aprsView is what the Stations and My position screens show besides the settings.
type aprsView struct {
	Positions []core.PositionView `json:"positions"`
	HaveCode  bool                `json:"haveCode"` // a passcode is saved; never the passcode
	Server    string              `json:"server"`   // the usual one
	Gate      aprs.View           `json:"gate"`
	GPS       gps.View            `json:"gps"`
	Messages  core.OutsideView    `json:"messages"`
}

func (a *App) aprsView(e *engine) aprsView {
	v := aprsView{Positions: e.node.Positions(), HaveCode: a.passcode() != "", Server: aprs.Server, Messages: e.node.Outside()}
	if a.gps != nil {
		v.GPS = a.gps.View()
	}
	switch {
	case e.gate != nil:
		v.Gate = e.gate.View()
	case a.set.APRS.Gate && a.set.Mode != "radio":
		v.Gate.Status = "Waiting for a real radio. Nothing from the practice channel ever goes to the internet."
	}
	return v
}
