package radio

import "time"

// HF. An FM channel is loud and steady or not there at all. On HF the signal
// fades within seconds and comes by several paths at once, which the modes
// used on VHF do not stand: in a simulation of such paths at 12 dB (Dec 2026)
// 64-QAM 2/3 got nothing through and 8PSK 2/3 less than half. modem73 has a
// second family made for it ("robust", its RDM modes), and a radio set to HF
// uses only that. Its signal is at most 2.6 kHz wide, inside the 2.8 kHz that
// FCC rule 97.307(f)(3) allows, and it is always centred on 1500 Hz, the
// middle of what an SSB transmitter passes.
//
// Every frame carries two bytes of length inside the mode's 172 or 512.
var (
	hfSureS = mode{"RDM-600 short", 6, 170, 0, 3650 * time.Millisecond}
	hfSure  = mode{"RDM-600", 1, 510, 0, 7050 * time.Millisecond}
	hfFastS = mode{"RDM-1200 short", 5, 170, 0, 1950 * time.Millisecond}
	hfFast  = mode{"RDM-1200", 0, 510, 0, 3650 * time.Millisecond}
)

// hfNeed is the report from the far station that RDM-1200 waits for. It was 12
// until 0.3.29, a guess. In a simulation of five HF paths with the real modem
// (Jan 2027) 5 made a long message 30 to 40 % quicker wherever the signal had
// a few dB to spare, and slower nowhere. The modem's own reading takes care of
// the paths that RDM-1200 does not stand: the more the signal fades and the
// further apart its paths arrive, the further the reading falls below the
// true average. At a true 12 dB it says 12 on a steady path, 9 on a fading
// one and 4 where the paths are 7 ms apart.
var hfNeed = 5.0 // a variable for the tests

func (c *Config) hf() bool { return c.Band == "hf" && c.Kind == "builtin" }

// LongRange tells the mesh that this radio is on HF.
func (k *Link) LongRange() bool { return k.cfg.Band == "hf" }

// pick chooses the mode for a frame that is not a full-size piece at a step.
func (k *Link) pick(n int, fast bool) mode {
	if !k.cfg.hf() {
		return pick(n, fast)
	}
	switch {
	case fast && n <= hfFastS.room:
		return hfFastS
	case fast:
		return hfFast
	case n <= hfSureS.room:
		return hfSureS
	}
	return hfSure
}

// stepMode is the mode for a full-size piece at a step, if it fits one.
func (k *Link) stepMode(n, step int) (mode, bool) {
	if !k.cfg.hf() {
		return stepMode(n, step)
	}
	m := k.pick(n, true)
	return m, step >= 1 && n <= m.room
}

// longest is how long after its start the longest frame in use still arrives.
func (k *Link) longest() time.Duration {
	if k.cfg.hf() {
		return hfSure.fixed + 500*time.Millisecond
	}
	return longestFrame
}
