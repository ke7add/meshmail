package radio

import "time"

// An FM receiver with its squelch open hisses on an empty channel, and the
// hiss drops the moment a carrier comes: before the tone a VOX station sends
// first, and a whole second before the modem can find a frame in it. The modem
// reports the hiss above the signal's own frequencies (see
// modem/wide_apply.py), and hiss tells from it that the channel is taken.
//
// On the air on 31 December 2026 it dropped by 22 dB or more within a tenth
// of a second at both stations, from levels 26 dB apart, while the level of
// the whole audio went down at one and up at the other.
//
// Nothing has to be set. It learns how loud the hiss of the empty channel is,
// and it believes a drop only once a frame has been heard to come with one.
// With the squelch closed frames come with more sound than the silence before
// them, not less, so there it never says that the channel is taken.
type hiss struct {
	idle  float64 // the empty channel's hiss, dBFS; 0 while not known
	drop  float64 // how far a frame lowers it: the least of late
	open  bool    // frames do lower it, so the squelch is open
	taken bool    // it is low now

	since    time.Time // the level has been steady from then on
	lo, hi   float64   // within these
	sum      float64
	n        int
	deaf     time.Time // this station's own transmission and its end: not to be judged
	settle   time.Time // until then it may hiss louder than it will
	empty    time.Time // the channel last sounded empty
	frame    bool      // a frame was arriving at the last reading
	frameSum float64
	frameN   int
}

const (
	hissSteady = 3 * time.Second        // a level held this long is a state of the receiver, not a passing sound
	hissStuck  = 60 * time.Second       // low this long is no transmission: the volume or the squelch was changed
	hissAfter  = 600 * time.Millisecond // for the receiver to come back after transmitting
	hissSettle = 6 * time.Second        // some receivers hiss louder for this long after transmitting
	hissFresh  = 4 * time.Second        // a frame is judged only this soon after the empty channel was heard
	hissLeast  = 6.0                    // dB: a frame that lowers it less shows nothing
)

// hear takes one reading. frame says the modem is inside a frame, sending
// that this station transmits.
func (h *hiss) hear(now time.Time, db float64, frame, sending bool) {
	if db == 0 {
		return // this modem does not report it
	}
	if sending {
		h.deaf, h.settle = now.Add(hissAfter), now.Add(hissSettle)
	}
	if now.Before(h.deaf) {
		h.taken, h.since, h.frame, h.frameN, h.frameSum = false, time.Time{}, false, 0, 0
		return
	}

	// What a frame does to the hiss shows whether the squelch is open.
	if frame {
		if !h.frame && now.Sub(h.empty) > hissFresh {
			h.frameN = -1 << 30 // nothing to compare it with
		}
		h.frameSum, h.frameN = h.frameSum+db, h.frameN+1
	} else if h.frame && h.frameN >= 3 && h.idle != 0 {
		d := h.idle - h.frameSum/float64(h.frameN)
		switch {
		case d < hissLeast:
			h.open = false
		case !h.open || d < h.drop:
			h.open, h.drop = true, d
		default:
			h.drop += (d - h.drop) * 0.2
		}
	}
	if !frame {
		h.frameSum, h.frameN = 0, 0
	}
	h.frame = frame
	if h.idle != 0 && db > h.idle-3 && db < h.idle+3 {
		h.empty = now
	}

	// A level that holds while no frame is there may be the empty channel.
	louder := h.idle != 0 && db > h.idle+3 && now.Before(h.settle)
	if frame || louder || h.since.IsZero() || max(h.hi, db)-min(h.lo, db) > 4 {
		h.since, h.lo, h.hi, h.sum, h.n = now, db, db, 0, 0
	}
	h.lo, h.hi = min(h.lo, db), max(h.hi, db)
	h.sum, h.n = h.sum+db, h.n+1
	if held := now.Sub(h.since); held >= hissSteady {
		level := h.sum / float64(h.n)
		switch {
		case h.idle == 0 || level > h.line():
			// The first reading, a louder one, or one too little lower to be
			// a carrier.
			h.idle = level
			h.since = time.Time{}
		case held >= hissStuck:
			h.idle, h.open = level, false
			h.since = time.Time{}
		}
	}

	// Coming back over the line takes a little more than going under it.
	line := h.line()
	if h.taken {
		line += 2
	}
	h.taken = h.open && db < line
}

// line is the level below which there is a carrier: half the drop that a
// frame brings.
func (h *hiss) line() float64 { return h.idle - max(hissLeast-1, min(12, h.drop/2)) }
