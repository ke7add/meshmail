package core

import "time"

// Identer is an extra a real modem offers: sending this station's callsign in
// Morse, so that anyone listening can tell whose transmissions these are.
// Every frame carries the callsign as data, so this is a courtesy, and off
// unless the owner has switched it on.
type Identer interface {
	HasID() bool
	IDAirtime() time.Duration
	SendID(done func())
}

const (
	// The Morse comes right behind a transmission if the last was this long
	// ago. A call goes out every 10 minutes give or take half a minute, so on
	// a quiet day each one brings it.
	idEvery = 9 * time.Minute
	// And no transmission waits longer than this for it, but for the wait
	// until the channel is free.
	idWithin = 10 * time.Minute
	// It waits for a lull, since while it is being sent this station hears
	// nothing. Answers to a call come within 14 seconds.
	idLull = 15 * time.Second
	// On a busy channel a shorter one must do after a while.
	idLullLeast = 4 * time.Second
	idPatience  = 2 * time.Minute
)

// sentOne is called after each of this station's transmissions.
func (p *port) sentOne() {
	m, ok := p.m.(Identer)
	now := p.n.L.Now()
	switch {
	case !ok || !m.HasID() || p.idWait:
	case p.idAt.IsZero() || now.Sub(p.idAt) >= idEvery:
		p.startID()
	case p.idTm == nil:
		p.idTm = p.n.after(idWithin, p.startID)
	}
}

func (p *port) startID() {
	p.idTm.Stop()
	p.idTm = nil
	p.idWait, p.idSince = true, p.n.L.Now()
	p.n.after(idLullLeast, p.tryID)
}

// tryID sends the callsign in Morse if the channel is free and no mail is on
// its way, and otherwise looks again shortly. It never holds anything up.
func (p *port) tryID() {
	n := p.n
	m := p.m.(Identer)
	now := n.L.Now()
	if p.mute() || !m.HasID() {
		p.idWait = false // the next transmission, if there is one, brings it back
		return
	}
	lull := idLull
	if now.Sub(p.idSince) > idPatience {
		lull = idLullLeast
	}
	if !p.idle() || n.mailMoving(p) || now.Sub(p.lastAir) < lull || now.Before(p.nav) || now.Before(p.quiet) || p.m.Busy() || p.mustWait(false, now) {
		n.after(n.jitter(800, 2500), p.tryID)
		return
	}
	p.idWait = false
	p.idAt = now
	p.sending = true
	p.used(m.IDAirtime())
	m.SendID(func() {
		if n.stopped {
			return
		}
		p.sending = false
		p.lastAir = n.L.Now()
		n.logf("Sent our callsign in Morse on %s", p.name)
		p.kick()
	})
}
