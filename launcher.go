package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"syscall"
	"time"

	"meshmail/core"
	"meshmail/exe"
	"meshmail/release"
)

// The program the person installed is the launcher. It runs a second process,
// either itself or a newer version from one of two slots, and goes back to the
// version before if a new one does not prove itself. Mail lives outside.

const (
	exitRestart = 75
	childEnv    = "MESHMAIL_CHILD"    // the file a version on trial writes when it is well
	launcherEnv = "MESHMAIL_LAUNCHER" // the launcher's own version
	trialTime   = 60 * time.Second
	quickCrash  = time.Minute
)

type Build struct {
	Slot    string `json:"slot"` // a or b; empty means the installed program
	Version string `json:"version"`
	SHA256  string `json:"sha256"`
}

type Slots struct {
	Active   Build    `json:"active"`
	Previous Build    `json:"previous"`
	Trial    *Build   `json:"trial"`
	Tries    int      `json:"tries"` // starts of the trial, counting any cut short by a power cut
	Bad      []string `json:"bad"`   // fingerprints that failed and are not tried again
	Note     string   `json:"note"`  // what happened last, for the Updates screen
}

func programDir(data string) string { return filepath.Join(data, "program") }

func readSlots(data string) Slots {
	var s Slots
	b, err := os.ReadFile(filepath.Join(programDir(data), "slots.json"))
	if err == nil && json.Unmarshal(b, &s) != nil {
		s = Slots{Note: "The record of installed updates was damaged, so the installed version is running."}
	}
	return s
}

func (s *Slots) save(data string) error {
	if err := os.MkdirAll(programDir(data), 0o700); err != nil {
		return err
	}
	b, _ := json.MarshalIndent(s, "", " ")
	return core.WriteFile(filepath.Join(programDir(data), "slots.json"), b)
}

func (b Build) path(data string) string {
	name := "meshmail"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	return filepath.Join(programDir(data), "slot-"+b.Slot, name)
}

func fingerprint(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return ""
	}
	return hex.EncodeToString(h.Sum(nil))
}

func (b Build) usable(data string) bool {
	return (b.Slot == "a" || b.Slot == "b") && release.Newer(b.Version, version) && fingerprint(b.path(data)) == b.SHA256
}

func launch(data string, args []string) int {
	self, err := os.Executable()
	if err != nil {
		log.Print(err)
		return 1
	}
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	crashes := 0
	for first := true; ; first = false {
		s := readSlots(data)
		run, trial := Build{Version: version}, false
		switch {
		case s.Trial != nil && s.Tries < 2 && s.Trial.usable(data):
			run, trial = *s.Trial, true
			s.Tries++
			if s.save(data) != nil {
				run, trial = Build{Version: version}, false
			}
		case s.Trial != nil:
			s.reject(*s.Trial, "did not start properly")
			s.save(data)
		}
		if !trial {
			if s.Active.usable(data) {
				run = s.Active
			} else if s.Previous.usable(data) {
				run = s.Previous
			}
		}
		path := self
		if run.Slot != "" {
			path = run.path(data)
		}
		a := args
		if !first {
			a = append([]string{"-no-browser"}, args...) // the page is open already
		}
		began := time.Now()
		code, well, stopped := runChild(path, a, data, trial, stop)
		if stopped {
			return 0
		}
		s = readSlots(data)
		if trial {
			if !well {
				why := "did not pass its self-check"
				if notStarted != "" {
					why = "could not be started on this computer (" + notStarted + ")"
				}
				s.reject(run, why)
				s.save(data)
				continue
			}
		}
		if code == exitRestart {
			crashes = 0
			continue
		}
		if code == 0 || run.Slot == "" {
			return code
		}
		// An update that keeps falling over is dropped as well.
		if time.Since(began) > quickCrash {
			crashes = 0
		}
		if crashes++; crashes >= 3 {
			crashes = 0
			s.reject(run, "kept stopping")
			s.save(data)
		}
		time.Sleep(time.Second)
	}
}

func (s *Slots) reject(b Build, why string) {
	s.Trial, s.Tries = nil, 0
	s.Bad = append(s.Bad, b.SHA256)
	if s.Active == b {
		s.Active, s.Previous = s.Previous, Build{}
	}
	now := s.Active.Version
	if !release.Newer(now, version) {
		now = version
	}
	s.Note = fmt.Sprintf("Version %s %s, so version %s is running again. Your mail is not affected.", b.Version, why, now)
}

// accept makes the version on trial the one to keep.
func (s *Slots) accept() {
	if s.Trial == nil {
		return
	}
	s.Previous, s.Active = s.Active, *s.Trial
	s.Trial, s.Tries = nil, 0
	s.Note = "Updated to version " + s.Active.Version + "."
	if release.Newer(s.Previous.Version, s.Active.Version) {
		s.Note = "Went back to version " + s.Active.Version + "."
	}
}

// notStarted is why the last program could not be started at all, or "".
var notStarted string

func runChild(path string, args []string, data string, trial bool, stop chan os.Signal) (code int, well, stopped bool) {
	mark := filepath.Join(programDir(data), "well")
	os.Remove(mark)
	notStarted = ""
	var in io.WriteCloser
	c, err := exe.Start(path, func(p string) *exec.Cmd {
		if in != nil {
			in.Close()
		}
		c := exec.Command(p, args...)
		c.Env = append(os.Environ(), childEnv+"="+mark, launcherEnv+"="+version)
		c.Stdout, c.Stderr = os.Stdout, os.Stderr
		in, _ = c.StdinPipe() // closes if the launcher dies, which stops the child
		return c
	})
	if in != nil {
		defer in.Close()
	}
	if err != nil {
		log.Print(err)
		notStarted = err.Error()
		return 1, false, false
	}
	done := make(chan struct{})
	go func() { c.Wait(); close(done) }()
	tick := time.NewTicker(200 * time.Millisecond)
	defer tick.Stop()
	end := time.Now().Add(trialTime)
	for {
		select {
		case <-stop:
			in.Close()
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				c.Process.Kill()
				<-done
			}
			return 0, well, true
		case <-done:
			return c.ProcessState.ExitCode(), well, false
		case <-tick.C:
			if !trial || well {
				continue
			}
			if _, err := os.Stat(mark); err == nil {
				well = true
				s := readSlots(data)
				s.accept()
				if err := s.save(data); err != nil {
					log.Print(err)
				}
			} else if time.Now().After(end) {
				c.Process.Kill()
				<-done
				return 1, false, false
			}
		}
	}
}

// child sets up the running half. It stops when the launcher goes away.
func child(stop func()) {
	go func() {
		io.Copy(io.Discard, os.Stdin)
		stop()
		os.Exit(0)
	}()
}
