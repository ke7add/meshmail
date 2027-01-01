package main

import (
	"os"
	"strings"
	"testing"
	"time"

	"meshmail/radio"
	"meshmail/radio/airtest"
)

func TestBestLevel(t *testing.T) {
	// The readings of 29 December 2026, laptop to office, by hand: 5 and 8 are good.
	air := []tuneStep{{5, 2, 2, 19.7}, {8, 2, 2, 19.6}, {15, 2, 2, 12.0}, {30, 2, 2, 7.7}, {60, 2, 2, 6.6}, {100, 2, 2, 6.0}}
	if l, ok := bestLevel(air); !ok || l != 8 {
		t.Errorf("chose %d, want 8", l)
	}
	// The office station's own test that night: silent while too quiet to
	// key its VOX, then 20, 28 and 40 good, then falling off.
	office := []tuneStep{{5, 2, 0, 0}, {7, 2, 0, 0}, {10, 2, 0, 0}, {14, 2, 0, 0}, {20, 2, 2, 27.3}, {28, 2, 2, 27.8}, {40, 2, 2, 27.0}, {57, 2, 2, 21.0}, {80, 2, 2, 14.8}, {100, 2, 2, 12.0}}
	if l, ok := bestLevel(office); !ok || l != 28 {
		t.Errorf("chose %d, want 28, the middle of the good levels", l)
	}
	// A level that got one frame through is never chosen, however good its
	// reading, and does not join the good levels on either side of it.
	if l, _ := bestLevel([]tuneStep{{5, 2, 2, 9}, {10, 4, 1, 30}, {20, 3, 2, 8.5}}); l != 5 {
		t.Errorf("chose %d, want 5", l)
	}
	if _, ok := bestLevel([]tuneStep{{5, 4, 0, 0}, {10, 4, 1, 12}}); ok {
		t.Error("chose a level when none answered two frames")
	}
}

// Two stations on radios that distort loud audio: one starts far too loud,
// runs the test with the other, and ends up heard well.
func TestLevelTest(t *testing.T) {
	if !radio.HasBuiltin() {
		t.Skip("no modem73 for this computer in this build")
	}
	if testing.Short() {
		t.Skip("takes a few minutes")
	}
	w := airtest.New(t, 30)
	w.Over, w.Gain = 1500, 0.4
	t.Setenv("MESHMAIL_RADIO_AUDIO", w.Addr())
	start := func(call string) *App {
		a := newApp(t, t.TempDir(), `{"call":"`+call+`"}`)
		if err := a.Change([]byte(`{"mode":"radio"}`)); err != nil {
			t.Fatal(err)
		}
		wait(t, call+" modem running", 30*time.Second, func() bool { return a.State("").Radio.OK })
		return a
	}
	a, b := start("W7AAA"), start("W7BBB")
	if err := a.LevelTest(0, "W7BBB"); err == nil {
		t.Fatal("the test started with transmit off")
	}
	// The far station is set well; ours is at the default, which overdrives.
	if err := b.Change([]byte(`{"txOff":false,"radio":{"txLevel":8}}`)); err != nil {
		t.Fatal(err)
	}
	if err := a.Change([]byte(`{"txOff":false}`)); err != nil {
		t.Fatal(err)
	}
	their := func() (float64, bool) {
		for _, n := range a.State("").Me.Neighbors {
			if n.Call.String() == "W7BBB" && !n.Down {
				return n.Their, n.Said
			}
		}
		return 0, false
	}
	wait(t, "the stations hear each other", 4*time.Minute, func() bool {
		for _, n := range a.State("").Me.Neighbors {
			if n.Call.String() == "W7BBB" {
				return true
			}
		}
		return false
	})
	if err := a.LevelTest(0, "W7BBB"); err != nil {
		t.Fatal(err)
	}
	if err := a.Change([]byte(`{"radio":{"txLevel":50}}`)); err == nil {
		t.Error("the level could be changed by hand during the test")
	}
	if err := a.LevelTest(0, "W7BBB"); err == nil {
		t.Error("a second test started during the first")
	}
	wait(t, "the level test ends", 6*time.Minute, func() bool { return !a.State("").Radio.Tune.Running })
	s := a.State("")
	tu := s.Radio.Tune
	for _, st := range tu.Steps {
		t.Logf("level %3d: %d of %d answered, heard at %.1f dB", st.Level, st.Heard, st.Sent, st.SNR)
	}
	t.Log(tu.Note)
	if os.Getenv("TUNE_DEBUG") != "" {
		for _, x := range []*App{a, b} {
			st := x.State("")
			for _, l := range st.Me.Log {
				t.Logf("%s log %ds ago: %s", st.Settings.Call, l.Ago, l.Text)
			}
			for _, l := range st.Radio.Lines {
				if strings.HasPrefix(l, "RX:") || strings.HasPrefix(l, "TX:") || strings.Contains(l, "rror") || strings.Contains(l, "Frame decoded") || strings.Contains(l, "CRC") || strings.Contains(l, "fail") {
					t.Logf("%s modem: %s", st.Settings.Call, l)
				}
			}
		}
	}
	if tu.Best == 0 || tu.Best >= 60 || s.Settings.Radio.TxLevel != tu.Best {
		t.Fatalf("no better level was kept: best %d, setting %d", tu.Best, s.Settings.Radio.TxLevel)
	}
	var atBest, atLoud float64
	for _, st := range tu.Steps {
		if st.Level == tu.Best {
			atBest = st.SNR
		}
		if st.Level == 57 {
			atLoud = st.SNR
		}
	}
	if atBest < atLoud+5 {
		t.Errorf("the chosen level reads %.1f dB against %.1f dB near the old one", atBest, atLoud)
	}
	// The setting survives, and mail now reports the better reading.
	if _, err := a.Send("W7BBB", "after", "A message after the level test."); err != nil {
		t.Fatal(err)
	}
	wait(t, "mail is delivered at the new level", 2*time.Minute, func() bool {
		for _, m := range a.State("").Mail["sent"] {
			if m.Status == "delivered" {
				return true
			}
		}
		return false
	})
	if v, said := their(); !said || v < atLoud+5 {
		t.Errorf("after the test the far station reports %.1f dB (said %v)", v, said)
	}
}
