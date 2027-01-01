package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"meshmail/aprs"
	"meshmail/core"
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
	Login    string  `json:"login"`  // empty for the station's own callsign
	Server   string  `json:"server"` // empty for the usual one
}

var aprsDefaults = aprsSettings{Symbol: "\\(", Minutes: int(core.PosEvery / time.Minute), Hops: core.PosHops}

func (s aprsSettings) position() core.Position {
	return core.Position{Lat: s.Lat, Lon: s.Lon, Symbol: s.Symbol, Comment: s.Comment, Private: s.MeshOnly}
}

func (s aprsSettings) login(call string) string {
	if s.Login != "" {
		return s.Login
	}
	return call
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
	if s.Share || s.Lat != 0 || s.Lon != 0 {
		if err := s.position().Check(); err != nil {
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

// sharePosition gives the running station its position settings. A GPS
// receiver would go in here, in place of the position typed in by hand.
func (a *App) sharePosition(n *core.Node) {
	s := a.set.APRS
	c := core.PositionConfig{Every: time.Duration(s.Minutes) * time.Minute, Hops: s.Hops}
	if s.Share {
		c.Source = core.Fixed(s.position())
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
	if !s.Gate || a.set.Mode != "radio" || pass == "" {
		return
	}
	server, err := aprs.CheckServer(s.Server)
	login := s.login(a.set.Call)
	if err != nil || aprs.CheckCall(login) != nil {
		return
	}
	g := aprs.Start(aprs.Config{Server: server, Login: login, Pass: pass, Version: version})
	e.gate = g
	e.loop.Do(func() {
		e.node.OnPosition = func(from core.Addr, p core.Position) {
			if !p.Private {
				g.Offer(aprs.Report{Call: from.String(), Lat: p.Lat, Lon: p.Lon, Symbol: p.Symbol, Comment: p.Comment, Fix: p.Fix})
			}
		}
		e.node.TellPositions()
	})
}

// aprsView is what the Positions screen shows besides the settings.
type aprsView struct {
	Positions []core.PositionView `json:"positions"`
	HaveCode  bool                `json:"haveCode"` // a passcode is saved; never the passcode
	Server    string              `json:"server"`   // the usual one
	Gate      aprs.View           `json:"gate"`
}

func (a *App) aprsView(e *engine) aprsView {
	v := aprsView{Positions: e.node.Positions(), HaveCode: a.passcode() != "", Server: aprs.Server}
	switch {
	case e.gate != nil:
		v.Gate = e.gate.View()
	case a.set.APRS.Gate && a.set.Mode != "radio":
		v.Gate.Status = "Waiting for a real radio. Nothing from the practice channel ever goes to the internet."
	}
	return v
}
