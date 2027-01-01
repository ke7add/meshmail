package main

import (
	"errors"
	"fmt"
	"sort"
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
	Radio   int        `json:"radio"` // which one, from 0
	With    string     `json:"with"`
	Running bool       `json:"running"`
	Steps   []tuneStep `json:"steps"`
	Before  int        `json:"before"`
	Best    int        `json:"best"` // 0 until the test has chosen
	Note    string     `json:"note"`
}

// bestLevel picks from finished steps. The good levels are the run of
// neighbouring levels around the best reading that two test frames got
// through at and that read within 1 dB of it. The middle of that run is
// chosen, the louder one when there are two: at its loud edge the reading
// is about to fall off as the radio starts to distort, and at its quiet edge
// a VOX interface may stop keying.
func bestLevel(steps []tuneStep) (level int, ok bool) {
	top, at := -1000.0, -1
	for i, s := range steps {
		if s.Heard >= tuneNeed && s.SNR > top {
			top, at = s.SNR, i
		}
	}
	if at < 0 {
		return 0, false
	}
	good := func(i int) bool {
		return i >= 0 && i < len(steps) && steps[i].Heard >= tuneNeed && steps[i].SNR >= top-1
	}
	lo, hi := at, at
	for good(lo - 1) {
		lo--
	}
	for good(hi + 1) {
		hi++
	}
	return steps[lo+(hi-lo+1)/2].Level, true
}

// LevelTest starts the test with one neighbour. It returns at once; the
// screens follow it through State.
func (a *App) LevelTest(i int, with string) error {
	to, err := core.ParseAddr(with)
	if err != nil {
		return errors.New("Choose a station to test with.")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	e := a.eng
	switch {
	case e == nil || i < 0 || i >= len(e.links) || a.set.Mode != "radio":
		return errors.New("The level test needs a real radio.")
	case a.set.radios()[i].Kind != "builtin":
		return errors.New("The level test works with the built-in modem only.")
	case a.set.TxOff:
		return errors.New("Transmit is off. Switch it on first: the test sends twenty or more short frames.")
	case a.set.radios()[i].Mute:
		return errors.New("This radio only listens. Let it transmit first: the test sends twenty or more short frames.")
	case a.tune.Running:
		return errors.New("A level test is already running.")
	}
	known, name := false, radioNames(a.set.radios())[i]
	e.loop.Do(func() {
		for _, nb := range e.node.Snapshot().Neighbors {
			known = known || nb.Call == to && nb.Band == name && !nb.Down
		}
	})
	if !known {
		return fmt.Errorf("%s is not in reach on the radio right now. Choose a station from the Stations screen.", to)
	}
	a.tune = tuneView{Radio: i, With: to.String(), Running: true, Before: e.links[i].Level(), Steps: []tuneStep{}}
	go a.runTune(e, i, to)
	return nil
}

func (a *App) runTune(e *engine, i int, to core.Addr) {
	link := e.links[i]
	before := link.Level()
	finish := func(level int, note string) {
		link.SetLevel(level)
		e.loop.Do(func() { e.node.LevelChangedOn(i) })
		a.mu.Lock()
		defer a.mu.Unlock()
		a.tune.Running, a.tune.Note = false, note
		if a.eng != e {
			return // the station was restarted meanwhile; its settings stand
		}
		if level != before {
			a.tune.Best = level
			c := a.set.radios()[i]
			c.TxLevel = level
			a.set.setRadio(i, c)
			if err := a.save(); err != nil {
				a.tune.Note += " The new level could not be saved: " + err.Error()
			}
		}
	}
	type result struct {
		ok, said bool
		snr      float64
	}
	// Every second level first, then the two beside the best of those: seven
	// levels instead of ten find the same answer in two thirds of the time.
	silent, anyHeard := 0, false
	done := map[int]bool{}
	try := func(level int) (stop bool) {
		done[level] = true
		if !link.SetLevel(level) {
			finish(before, "The modem did not take the new level, so the test stopped and the level is as before.")
			return true
		}
		time.Sleep(300 * time.Millisecond)
		step := tuneStep{Level: level}
		sum := 0.0
		// Until some level has been answered, two silent tries are enough to
		// move on: an interface that keys from the audio stays silent at the
		// quietest levels, and each try costs several seconds.
		tries := tuneTries
		if !anyHeard {
			tries = tuneNeed
		}
		for n := 0; n < tries && step.Heard < tuneNeed; n++ {
			ch := make(chan result, 1)
			if !e.loop.Do(func() {
				e.node.MeasureOn(i, to, 110, func(ok, said bool, snr float64) { ch <- result{ok, said, snr} })
			}) {
				finish(before, "SkyHop73 was stopped during the test. The level is as before.")
				return true
			}
			var r result
			select {
			case r = <-ch:
			case <-time.After(90 * time.Second):
			}
			step.Sent++
			if r.ok && !r.said {
				finish(before, fmt.Sprintf("%s answered but did not say how well it heard. It needs SkyHop73 0.3.4 or later. The level is as before.", to))
				return true
			}
			if r.ok {
				step.Heard++
				sum += r.snr
			}
		}
		if step.Heard > 0 {
			step.SNR = sum / float64(step.Heard)
			silent, anyHeard = 0, true
		} else {
			silent++
		}
		a.mu.Lock()
		stopped := a.eng != e
		a.tune.Steps = append(a.tune.Steps, step)
		sort.Slice(a.tune.Steps, func(i, j int) bool { return a.tune.Steps[i].Level < a.tune.Steps[j].Level })
		a.mu.Unlock()
		if stopped {
			finish(before, "SkyHop73 was restarted during the test. The level is as before.")
			return true
		}
		return false
	}
	soFar := func() []tuneStep {
		a.mu.Lock()
		defer a.mu.Unlock()
		return append([]tuneStep(nil), a.tune.Steps...)
	}
	for i := 0; i < len(tuneLevels); i += 2 {
		if try(tuneLevels[i]) {
			return
		}
		if _, any := bestLevel(soFar()); any && silent >= 2 {
			break // well past the best level: louder only fails
		}
	}
	// The best of those, by what was heard, and its two neighbours.
	top, coarse := -1e9, -1
	for _, st := range soFar() {
		if st.Heard >= tuneNeed && st.SNR > top {
			top, coarse = st.SNR, st.Level
		}
	}
	for i, l := range tuneLevels {
		if l != coarse {
			continue
		}
		for _, k := range []int{i - 1, i + 1} {
			if k >= 0 && k < len(tuneLevels) && !done[tuneLevels[k]] {
				if try(tuneLevels[k]) {
					return
				}
			}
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
