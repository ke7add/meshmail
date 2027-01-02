package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"meshmail/core"
)

func TestChatInPractice(t *testing.T) {
	dir := t.TempDir()
	a := newApp(t, dir, `{"call":"W7AAA","speed":20}`)
	wait(t, "home", 20*time.Second, func() bool { return a.State("").Me.Home.String() != "" })
	if c := a.State("").Chat; c.In || len(c.Lines) != 0 || a.set.Chat.Hops != core.ChatHops {
		t.Fatalf("%+v", c)
	}
	if err := a.Chat("join", ""); err != nil {
		t.Fatal(err)
	}
	wait(t, "someone is there", 40*time.Second, func() bool { return len(a.State("").Chat.Who) > 0 })
	if err := a.Chat("say", "Hello there"); err != nil {
		t.Fatal(err)
	}
	wait(t, "an answer", 40*time.Second, func() bool {
		l := a.State("").Chat.Lines
		return len(l) == 2 && len(l[0].Heard) == 1 && l[1].Key == "" && strings.Contains(l[1].Text, "Hello W7AAA")
	})
	// A change that restarts the station keeps the lines and the chat.
	if err := a.Change([]byte(`{"place":3,"chat":{"hops":3}}`)); err != nil {
		t.Fatal(err)
	}
	if c := a.State("").Chat; !c.In || len(c.Lines) != 2 || a.set.Chat.Hops != 3 {
		t.Errorf("after a restart: %+v", c)
	}
	if a.Change([]byte(`{"chat":{"hops":9}}`)) == nil {
		t.Error("took 9 hops")
	}
	a.Change([]byte(`{"txOff":true}`))
	if a.Chat("say", "Anyone?") == nil {
		t.Error("took a line with transmit off")
	}
	a.Chat("clear", "")
	a.Chat("leave", "")
	if c := a.State("").Chat; c.In || len(c.Lines) != 0 {
		t.Errorf("%+v", c)
	}
}

// A hop limit of 2 that was saved before is the old default, and a line then
// stops at the first of two clouds. One that is chosen from now on stays.
func TestChatHopsMoved(t *testing.T) {
	for saved, want := range map[string]int{"": 3, `{"chat":{"hops":2}}`: 3, `{"chat":{"hops":1}}`: 1, `{"chat":{"hops":4}}`: 4, `{"chat":{"hops":2},"chatFar":true}`: 2} {
		dir := t.TempDir()
		if saved != "" {
			os.WriteFile(filepath.Join(dir, "settings.json"), []byte(saved), 0o600)
		}
		a, err := OpenApp(dir)
		if err != nil {
			t.Fatal(err)
		}
		if got := a.set.Chat.Hops; got != want || !a.set.ChatFar {
			t.Errorf("%s: %d, %v", saved, got, a.set.ChatFar)
		}
	}
}
