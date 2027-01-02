package core

import "slices"

// On HF a frame may wait for many minutes, longer than the station that waits
// for the answer to its mail has patience. So it asks again, by sending the last
// piece once more, and each time it is answered again. In simulation (2 Jan
// 2027) answers about one message stood in the queue of an HF radio up to
// twelve times, ahead of all mail. That made the wait longer still, so that
// more was asked and answered: up to 171 answers in one queue.
//
// None of these twins tells anyone anything new. So of each only one waits.

// samePiece says whether two frames are the same piece of the same message, on
// its way from and to the same stations.
func samePiece(a, b *Frame) bool {
	return a.Type == TData && b.Type == TData && !a.NoAck && !b.NoAck && a.Src == b.Src && a.Dst == b.Dst && string(a.Payload) == string(b.Payload)
}

// sameAnswer says whether two frames are answers of one station to another
// about the same message.
func sameAnswer(a, b *Frame) bool {
	return a.Type == TStatus && b.Type == TStatus && !a.NoAck && !b.NoAck && a.Src == b.Src && a.Dst == b.Dst &&
		len(a.Payload) > 8 && len(b.Payload) > 8 && string(a.Payload[:8]) == string(b.Payload[:8])
}

// joinTwin lets a frame go as one with a twin that waits on this radio already
// or is out and not answered yet. It says whether it did: then there is nothing
// to add to the queue. The one that waits keeps its place, and an answer takes
// over what the newer of the two says. An answer sent in place of an
// acknowledgement is never joined, since it is one.
func (p *port) joinTwin(t *txItem) bool {
	if t.prio == prioAck || t.f.Type != TData && t.f.Type != TStatus {
		return false
	}
	if o := p.waiting; o != nil && o != t && o.prio != prioAck &&
		(samePiece(o.f, t.f) || sameAnswer(o.f, t.f) && string(o.f.Payload) == string(t.f.Payload)) {
		// It arrives, or is tried again, or its failure is seen to.
		p.hearBoth(o, t)
		return true
	}
	i := slices.IndexFunc(p.q, func(o *txItem) bool {
		return o.prio != prioAck && (samePiece(o.f, t.f) || sameAnswer(o.f, t.f))
	})
	if i < 0 {
		return false
	}
	o := p.q[i]
	if t.tries == 0 && t.f.Type == TStatus && (o.f.Payload[8] != stAccepted || t.f.Payload[8] == stAccepted) {
		// What goes is the newer one, under its own number and by the way
		// that is known now.
		o.f = t.f
		if t.f.Src != p.n.Cfg.Call {
			o.done = t.done // which gives this frame another way if it fails
		}
	}
	o.tries = max(o.tries, t.tries) // a link that is gone must still be found out
	p.hearBoth(o, t)
	return true
}

// hearBoth lets whoever waits for the end of t hear of it when o ends. Only
// what this station sends itself has someone who waits. What it passes on is
// given another way, or reported to its sender, when o fails.
func (p *port) hearBoth(o, t *txItem) {
	a, b := o.done, t.done
	if b == nil || t.f.Src != p.n.Cfg.Call {
		return
	}
	o.done = func(ok bool) {
		if a != nil {
			a(ok)
		}
		b(ok)
	}
}

// offeredTo notes that a message has been on its way to a station.
func (it *Item) offeredTo(a Addr) {
	if it.offered == nil {
		it.offered = map[Addr]bool{}
	}
	it.offered[a] = true
}

// vouch notes that a mailbox with a copy of its own has been told that this one
// keeps the message, and will let go of its copy. Two mailboxes that hold the
// same message may offer it to each other. If each then took the other's word,
// nobody would have it. Those that it came by are not meant: it is never offered
// to them.
func (n *Node) vouch(it *Item, to Addr) {
	if it == nil || it.Box != Held || slices.Contains(it.Trail, to) || to == it.Mail.From {
		return
	}
	if it.vouched == nil {
		it.vouched = map[Addr]bool{}
	}
	it.vouched[to] = true
}

// lateAccept takes the word that a station has the whole of a message when this
// one has given up waiting for it, or tries elsewhere by now. By HF such answers
// are often late. They were thrown away, and the message went out again after a
// while, to be answered late once more.
func (n *Node) lateAccept(from Addr, id MailID, r reader) {
	it, x := n.Store.Items[id], n.xfers[id]
	if it == nil || !it.pending() || !it.offered[from] || n.gr.busy[id] {
		return
	}
	last := from == it.Mail.To
	switch {
	case it.Box == Held && last && n.receiptKey(it, r) == nil:
		return // the addressee signs for it
	case it.Box == Sent && (last || x != nil):
		return // see lateReceipt; and if it is going straight there now, let it
	case it.Box == Held && !last && len(it.vouched) > 0:
		return // that word may be older than ours, and rest on it
	}
	if x != nil {
		x.end()
	}
	if it.Box == Sent {
		n.atMailbox(it, from)
		return
	}
	if last {
		n.logf("Delivered held mail to %s", from)
		n.Store.markDone(id, n.L.Now())
	} else {
		n.logf("Passed mail for %s to %s", it.Mail.To, from)
	}
	n.Store.Remove(id)
}

// atMailbox notes that a mailbox has taken a message of ours over.
func (n *Node) atMailbox(it *Item, at Addr) {
	it.Status, it.HeldAt = AtMailbox, at
	n.step(it, "Waiting in the mailbox at "+at.String()+", which keeps trying "+it.Mail.To.String())
	n.Store.Save(it)
}
