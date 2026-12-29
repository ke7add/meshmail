package main

import (
	"testing"
	"time"
)

// Time is sped up, so the host's clock runs ahead. Restarting it puts the
// clock back. Mail must still flow both ways, in order.
func TestClockGoesBack(t *testing.T) {
	dir := t.TempDir()
	host := newApp(t, dir, `{"call":"W7AAA","speed":60,"share":true}`)
	if h := host.State(""); h.Error != "" || !h.LinkOK {
		t.Skip("port in use: ", h.Link)
	}
	guest := newApp(t, t.TempDir(), `{"call":"W7BBB","place":3,"mode":"join","join":"127.0.0.1"}`)
	swap := func(n int) {
		t.Helper()
		host.Send("W7BBB", "to guest", "x")
		guest.Send("W7AAA", "to host", "x")
		wait(t, "mail both ways", 60*time.Second, func() bool {
			h, g := host.State(""), guest.State("")
			return len(h.Mail["inbox"]) == n && len(g.Mail["inbox"]) == n &&
				h.Mail["sent"][0].Status == "delivered" && g.Mail["sent"][0].Status == "delivered"
		})
	}
	wait(t, "guest linked", 20*time.Second, func() bool { g := guest.State(""); return g.LinkOK && g.Me.Home != [7]byte{} })
	swap(1)
	wait(t, "clock well ahead", 30*time.Second, func() bool { return host.State("").Now-time.Now().Unix() > 600 })
	swap(2)
	first := host.State("").Mail["sent"][0].ID
	host.mu.Lock()
	host.stop()
	host.mu.Unlock()
	host = newApp(t, dir, "")
	if d := host.State("").Now - time.Now().Unix(); d > 60 {
		t.Fatal("the clock is still ahead by ", d)
	}
	wait(t, "guest linked again", 30*time.Second, func() bool { return guest.State("").LinkOK })
	swap(3)
	s := host.State("").Mail["sent"]
	if s[0].Time >= s[1].Time {
		t.Fatal("this run did not put the clock back")
	}
	if s[1].ID != first {
		t.Fatal("wrong order")
	}
	t.Logf("newest is stamped %d s before the older one, and still listed first", s[1].Time-s[0].Time)
}
