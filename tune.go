package main

import (
	"errors"
	"fmt"
	"time"

	"meshmail/core"
)

// The level test: this station sends short test frames to a neighbour at a
// row of transmit levels, reads how well the neighbour says it heard each,
// and keeps the best level. Too loud is as bad as too quiet: on the first
// night on the air a radio was overdriven at the default level and was heard
// at 6 dB, and at a seventh of that level it was heard at 20 dB.

var tuneLevels = []int{5, 7, 10, 14, 20, 28, 40, 57, 80, 100}

// At each level frames are sent until two are answered, four at most: one
// may be lost to another station transmitting at the same moment.
const (
	tuneNeed  = 2
	tuneTries = 4
)

type tuneStep struct {
	Level int     `json:"level"`
	Sent  int     `json:"sent"`
	Heard int     `json:"heard"`
	SNR   float64 `json:"snr"` // the neighbour's reading, averaged over the frames it heard
}

type tuneView struct {
	With    string     `json:"with"`
	Running bool       `json:"running"`
	Steps   []tuneStep `json:"steps"`
	Before  int        `json:"before"`
	Best    int        `json:"best"` // 0 until the test has chosen
	Note    string     `json:"note"`
}

// bestLevel picks from finished steps: the loudest level that two test
// frames got through at and that is within 1 dB of the best reading. Loud
// enough matters on a weak path; louder than that only distorts.
func bestLevel(steps []tuneStep) (level int, ok bool) {
	top := -1000.0
	for _, s := range steps {
		if s.Heard >= tuneNeed && s.SNR > top {
			top = s.SNR
		}
	}
	for _, s := range steps {
		if s.Heard >= tuneNeed && s.SNR >= top-1 && s.Level > level {
			level = s.Level
		}
	}
	return level, level > 0
}

// LevelTest starts the test with one neighbour. It returns at once; the
// screens follow it through State.
func (a *App) LevelTest(with string) error {
	to, err := core.ParseAddr(with)
	if err != nil {
		return errors.New("Choose a station to test with.")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	e := a.eng
	switch {
	case e == nil || e.link == nil || a.set.Mode != "radio":
		return errors.New("The level test needs a real radio.")
	case a.set.Radio.Kind != "builtin":
		return errors.New("The level test works with the built-in modem only.")
	case a.set.TxOff:
		return errors.New("Transmit is off. Switch it on first: the test sends twenty or more short frames.")
	case a.tune.Running:
		return errors.New("A level test is already running.")
	}
	known := false
	e.loop.Do(func() {
		for _, nb := range e.node.Snapshot().Neighbors {
			known = known || nb.Call == to && !nb.Down
		}
	})
	if !known {
		return fmt.Errorf("%s is not in reach on the radio right now. Choose a station from the Stations screen.", to)
	}
	a.tune = tuneView{With: to.String(), Running: true, Before: e.link.Level(), Steps: []tuneStep{}}
	go a.runTune(e, to)
	return nil
}

func (a *App) runTune(e *engine, to core.Addr) {
	before := e.link.Level()
	finish := func(level int, note string) {
		e.link.SetLevel(level)
		a.mu.Lock()
		defer a.mu.Unlock()
		a.tune.Running, a.tune.Note = false, note
		if a.eng != e {
			return // the station was restarted meanwhile; its settings stand
		}
		if level != before {
			a.tune.Best = level
			a.set.Radio.TxLevel = level
			if err := a.save(); err != nil {
				a.tune.Note += " The new level could not be saved: " + err.Error()
			}
		}
	}
	type result struct {
		ok, said bool
		snr      float64
	}
	silent := 0
	for _, level := range tuneLevels {
		if !e.link.SetLevel(level) {
			finish(before, "The modem did not take the new level, so the test stopped and the level is as before.")
			return
		}
		time.Sleep(300 * time.Millisecond)
		step := tuneStep{Level: level}
		sum := 0.0
		for i := 0; i < tuneTries && step.Heard < tuneNeed; i++ {
			ch := make(chan result, 1)
			if !e.loop.Do(func() {
				e.node.Probe(to, 110, func(ok, said bool, snr float64) { ch <- result{ok, said, snr} })
			}) {
				finish(before, "Meshmail was stopped during the test. The level is as before.")
				return
			}
			var r result
			select {
			case r = <-ch:
			case <-time.After(90 * time.Second):
			}
			step.Sent++
			if r.ok && !r.said {
				finish(before, fmt.Sprintf("%s answered but did not say how well it heard. It needs Meshmail 0.3.4 or later. The level is as before.", to))
				return
			}
			if r.ok {
				step.Heard++
				sum += r.snr
			}
		}
		if step.Heard > 0 {
			step.SNR = sum / float64(step.Heard)
			silent = 0
		} else {
			silent++
		}
		a.mu.Lock()
		stopped := a.eng != e
		a.tune.Steps = append(a.tune.Steps, step)
		steps := append([]tuneStep(nil), a.tune.Steps...)
		a.mu.Unlock()
		if stopped {
			finish(before, "Meshmail was restarted during the test. The level is as before.")
			return
		}
		if _, any := bestLevel(steps); any && silent >= 2 {
			break // well past the best level: louder only fails
		}
	}
	a.mu.Lock()
	steps := append([]tuneStep(nil), a.tune.Steps...)
	a.mu.Unlock()
	best, ok := bestLevel(steps)
	if !ok {
		finish(before, fmt.Sprintf("%s did not answer two test frames at any level, so nothing was changed. Check that it is on the air and in reach.", to))
		return
	}
	var at float64
	for _, s := range steps {
		if s.Level == best {
			at = s.SNR
		}
	}
	if best == before {
		finish(best, fmt.Sprintf("The level was already right: %d. %s hears this station at %.0f dB.", best, to, at))
		return
	}
	finish(best, fmt.Sprintf("Transmit level changed from %d to %d. %s now hears this station at %.0f dB.", before, best, to, at))
}
