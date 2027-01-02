package main

import (
	"errors"
	"os"
	"path/filepath"

	"meshmail/core"
)

// Each callsign this computer has used keeps its mail in a folder of its own.
// After a change of callsign the mailbox starts out empty, so the Mailbox page
// can show what is kept under the earlier ones. Only to read: nothing in those
// folders is changed or sent, and the callsign on the air stays as it is.

// oldBoxes lists the other callsigns that have mail here.
func (a *App) oldBoxes(now string) []string {
	out := []string{}
	names, _ := os.ReadDir(filepath.Join(a.dir, "stations"))
	for _, e := range names {
		call, err := core.ParseAddr(e.Name())
		if err != nil || call.String() != e.Name() || e.Name() == now {
			continue
		}
		for _, it := range core.ReadMail(filepath.Join(a.dir, "stations", e.Name())).Items {
			if it.Mail.Kind == core.KindMail {
				out = append(out, e.Name())
				break
			}
		}
	}
	return out
}

// OldMail gives the mail kept under an earlier callsign.
func (a *App) OldMail(name string) (map[string][]*mailView, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, c := range a.old {
		if c == name {
			return mailViews(core.ReadMail(filepath.Join(a.dir, "stations", c))), nil
		}
	}
	return nil, errors.New("No mail is kept here under that callsign.")
}

func mailViews(s *core.Store) map[string][]*mailView {
	out := map[string][]*mailView{}
	for _, box := range []core.Box{core.Inbox, core.Sent, core.Held, core.Trash} {
		l := []*mailView{}
		for _, it := range s.List(box) {
			if it.Mail.Kind != core.KindMail && box != core.Held || len(l) >= 300 {
				continue
			}
			if it.OutNotice() || box == core.Sent && it.Outside != nil && it.Outside.From {
				continue // the iGate's own doings, which its page lists
			}
			m, body := it.Mail, it.Mail.Body
			var out *aprsMail
			if o, ok := core.ParseOutside(body); ok && (o.What == "from" || o.What == "to" && it.Outside != nil) {
				out, body = &aprsMail{From: o.What == "from", Call: o.Call}, o.Text
				if !out.From {
					out.State, out.Note = it.Outside.State, it.Outside.Note
				}
			}
			group := ""
			if it.Group != nil && box != core.Held {
				group = it.Group.ID.String()
			}
			l = append(l, &mailView{m.ID.String(), m.Kind, m.From, m.To, m.Time, m.Subject, body,
				it.Status, it.HeldAt, it.Read, it.KeyState, append([]core.Step(nil), it.Steps...), out, group})
		}
		out[string(box)] = l
	}
	return out
}
