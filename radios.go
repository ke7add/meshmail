package main

import (
	"fmt"
	"os"
	"slices"
	"strings"

	"meshmail/core"
	"meshmail/gps"
	"meshmail/radio"
	"meshmail/sim"
)

// A station can have several radios. The first is kept in the settings where
// it always was, so that a version from before 0.3.25 still finds it there,
// and the others in a list beside it.

const maxRadios = 6

// radios lists them all, the first one first.
func (s *Settings) radios() []radio.Config {
	return append([]radio.Config{s.Radio}, s.More...)
}

func (s *Settings) setRadio(i int, c radio.Config) {
	if i == 0 {
		s.Radio = c
		return
	}
	s.More = slices.Clone(s.More) // a page may be reading the old one
	s.More[i-1] = c
}

// radioNames gives what each is called on the screens and in the log. A lone
// radio is "radio", as it was before there could be others.
func radioNames(rs []radio.Config) []string {
	if len(rs) == 1 {
		return []string{"radio"}
	}
	out := make([]string, len(rs))
	for i, r := range rs {
		if out[i] = strings.TrimSpace(r.Name); out[i] == "" {
			out[i] = fmt.Sprintf("Radio %d", i+1)
		}
	}
	return out
}

// wire is a radio's configuration as the modem gets it.
func (s *Settings) wire(i int, call string) radio.Config {
	c := s.radios()[i]
	c.Defaults()
	c.Call, c.Slot, c.Alone = call, i, len(s.More) == 0
	// Tests only: audio over TCP in place of sound cards, one for each radio.
	if v := strings.Split(os.Getenv("MESHMAIL_RADIO_AUDIO"), ","); i < len(v) {
		c.Audio = v[i]
	}
	return c
}

// checkRadios fills in and checks the radios of new settings, and keeps those
// that have just been added, or just been set to HF, from transmitting until
// their owner says so.
func (s *Settings) checkRadios(old *Settings) error {
	was := old.radios()
	rs := s.radios()
	if len(rs) > maxRadios {
		return fmt.Errorf("A station can have %d radios at most.", maxRadios)
	}
	for i := range rs {
		c := &rs[i]
		c.Defaults()
		c.Name = strings.TrimSpace(c.Name)
		prev := radio.Config{}
		if i < len(was) {
			prev = was[i]
		}
		if len(rs) >= len(was) && i >= len(was) || c.Band == "hf" && prev.Band != "hf" {
			c.Mute = true
		}
		if len(rs) > 1 {
			c.Settle(prev)
		} else if c.In != prev.In || c.Out != prev.Out {
			c.InAt, c.OutAt = "", ""
		}
		s.setRadio(i, *c)
	}
	names := radioNames(rs)
	for i := range rs {
		err := rs[i].Check()
		if err == nil && rs[i].Kind == "builtin" && !radio.HasBuiltin() {
			err = fmt.Errorf("This build of SkyHop73 has no built-in modem for this kind of computer. Choose “Another modem” and give its address.")
		}
		if err != nil && len(rs) > 1 {
			return fmt.Errorf("%s: %w", names[i], err)
		} else if err != nil {
			return err
		}
		for j := 0; j < i; j++ {
			if strings.EqualFold(names[i], names[j]) {
				return fmt.Errorf("Two radios are called %s. Give each a name of its own.", names[i])
			}
			if rs[i].Off || rs[j].Off {
				continue // they are not in use together
			}
			if what := s.wire(i, "").Clash(s.wire(j, ""), gps.SamePort); what != "" {
				return fmt.Errorf("%s and %s are set to %s.", names[j], names[i], what)
			}
		}
	}
	return nil
}

// sameModems says whether the radios differ at most in what can change while
// their modems run: the level, the name, the band, and the two switches.
func sameModems(a, b []radio.Config) bool {
	plain := func(c radio.Config) radio.Config {
		c.TxLevel, c.Name, c.Group, c.Mute, c.Off = 0, "", "", false, false
		return c
	}
	return slices.EqualFunc(a, b, func(x, y radio.Config) bool { return plain(x) == plain(y) })
}

// applyRadios puts such changes into effect. It is false if a modem did not
// take its new level, and then the station must be restarted.
func (e *engine) applyRadios(old, next []radio.Config) bool {
	ok := true
	names := radioNames(next)
	for i, k := range e.links {
		r := next[i]
		if r.TxLevel != old[i].TxLevel {
			ok = (k.SetLevel(r.TxLevel) || r.Off) && ok
			e.loop.Do(func() { e.node.LevelChangedOn(i) })
		}
		if r.Off != old[i].Off {
			k.Rest(r.Off)
		}
		e.loop.Do(func() {
			e.node.SetPortName(i, names[i])
			e.node.SetPortBand(i, bandOf(r))
			e.node.SetPortTx(i, !r.Mute)
		})
	}
	return ok
}

// bandOf is where a radio comes in the order of bands. HF shows by its modem.
func bandOf(c radio.Config) core.Band {
	switch c.Group {
	case "uhf":
		return core.BandUHF
	case "low":
		return core.BandLow
	}
	return core.BandHigh
}

// startLinks makes a modem link for each radio.
func (a *App) startLinks(e *engine, call string) ([]core.Port, error) {
	s := &a.set
	rs := s.radios()
	names := radioNames(rs)
	var ports []core.Port
	bin := ""
	for i := range rs {
		rc := s.wire(i, call)
		if rc.Kind == "builtin" && bin == "" {
			var err error
			if bin, err = radio.Unpack(a.modemDir()); err != nil {
				return nil, err
			}
		}
		k := radio.New(e.loop, rc, bin)
		e.links = append(e.links, k)
		ports = append(ports, core.Port{Name: names[i], Modem: k, Band: bandOf(rc), TxOff: rc.Mute, Turns: rc.Turns})
	}
	return ports, nil
}

// runLinks starts them. The station starts when the first is ready.
func (e *engine) runLinks() {
	up := false
	for i, k := range e.links {
		go k.Run(func() {
			switch {
			case !up:
				up = true
				e.node.Start()
			case len(e.links) == 1:
				e.node.Reconnected()
			default:
				e.node.PortUp(i)
			}
		})
	}
}

// radioViews is what the screens show of each radio.
func (e *engine) radioViews(s *Settings) (out []radioView) {
	rs := s.radios()
	names := radioNames(rs)
	for i, k := range e.links {
		r := radioView{Name: names[i], On: true, Off: rs[i].Off}
		r.Status, r.OK = k.Status()
		r.Lines, r.Level, r.Keyed = k.Detail()
		r.Live, r.Now, r.Quiet, r.Stuck = k.Sense()
		r.Open, r.Idle, r.Hiss = k.Squelch()
		out = append(out, r)
	}
	return out
}

// linkWords sums the radios up in a line.
func linkWords(rs []radioView) (string, bool) {
	if len(rs) == 1 {
		return rs[0].Status, rs[0].OK
	}
	running := 0
	for _, r := range rs {
		if r.OK {
			running++
		} else if !r.Off {
			return r.Name + ": " + r.Status, false
		}
	}
	if running == 0 {
		return "All radios are switched off.", false
	}
	return fmt.Sprintf("%d of %d radios in use", running, len(rs)), true
}

// simBand does the same for the practice radios.
func simBand(name string) core.Band {
	if name == sim.Trunk {
		return core.BandUHF
	}
	return core.BandHigh
}
