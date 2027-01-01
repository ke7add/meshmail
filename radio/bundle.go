package radio

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"meshmail/exe"
)

// bin holds modem73 for the computer this build is for, put there by
// build.sh from what modem/build.sh made. A build made without it still
// works with a modem at an address.
//
//go:embed all:bin
var bundled embed.FS

// Modem73 is the version of modem73 that build.sh fetches and builds.
const Modem73 = "2.5.0"

func bundleName() string {
	if runtime.GOOS == "windows" {
		return "modem73.exe"
	}
	return "modem73"
}

// HasBuiltin says whether this build carries modem73 for this computer.
func HasBuiltin() bool {
	_, err := bundled.Open("bin/" + bundleName())
	return err == nil
}

// Unpack writes the built-in modem into dir, unless the same file is already
// there, and returns its path. It returns "" when this build has none.
func Unpack(dir string) (string, error) {
	b, err := bundled.ReadFile("bin/" + bundleName())
	if err != nil {
		return "", nil
	}
	sum := sha256.Sum256(b)
	name := "modem73-" + hex.EncodeToString(sum[:6])
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	path := filepath.Join(dir, name)
	if old, err := os.ReadFile(path); err == nil && bytes.Equal(old, b) {
		return path, nil
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	// Older copies are no longer wanted. One still running cannot be removed
	// on Windows, which is fine: it goes next time.
	if old, _ := filepath.Glob(filepath.Join(dir, "modem73-*")); old != nil {
		for _, o := range old {
			os.Remove(o)
		}
	}
	tmp := path + ".new"
	if err := os.WriteFile(tmp, b, 0o700); err != nil {
		return "", errors.New("The built-in modem could not be unpacked: " + err.Error())
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return "", errors.New("The built-in modem could not be unpacked: " + err.Error())
	}
	return path, nil
}

// Devices is what the Radio screen offers to choose from.
type Devices struct {
	In    []Device `json:"in"`
	Out   []Device `json:"out"`
	CM108 []Device `json:"cm108"`
}

type Device struct {
	ID   string `json:"id"`   // what the modem is told
	Name string `json:"name"` // what the person sees
}

// ListDevices asks the built-in modem which sound cards and CM108 keying
// interfaces this computer has. It does not open or key anything.
func ListDevices(bin string) (Devices, error) {
	d := Devices{In: []Device{}, Out: []Device{}, CM108: []Device{}}
	if bin == "" {
		return d, errors.New("This build has no built-in modem.")
	}
	out, err := runQuiet(bin, "--list-audio")
	if err != nil {
		return d, errors.New("The built-in modem could not list sound cards: " + err.Error())
	}
	if in, o := parseAudio(out); in != nil && o != nil {
		d.In, d.Out = in, o
	}
	if out, err := runQuiet(bin, "--list-cm108"); err == nil {
		if l := parseCM108(out); l != nil {
			d.CM108 = l
		}
	}
	return d, nil
}

func runQuiet(bin string, arg ...string) (string, error) {
	var buf bytes.Buffer
	cmd, err := exe.Start(bin, func(p string) *exec.Cmd {
		buf.Reset()
		cmd := exec.Command(p, arg...)
		hide(cmd)
		cmd.Stdout = &buf
		return cmd
	})
	if err != nil {
		return "", err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case <-done:
	case <-time.After(15 * time.Second):
		cmd.Process.Kill()
		return "", errors.New("it took too long")
	}
	return buf.String(), nil
}

func parseAudio(out string) (in, o []Device) {
	var cur *[]Device
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimRight(line, "\r")
		switch {
		case strings.HasPrefix(line, "Input devices"):
			cur = &in
		case strings.HasPrefix(line, "Output devices"):
			cur = &o
		case cur != nil && strings.HasPrefix(line, "  ") && strings.TrimSpace(line) != "":
			name := strings.TrimSpace(line)
			id := name
			// Linux lists "id - description"; Windows lists the name alone.
			if i := strings.Index(name, " - "); i > 0 && (runtime.GOOS != "windows" || strings.HasPrefix(name, "default - ")) {
				id = name[:i]
			}
			if id == "default" {
				name = "The computer's usual sound card"
			}
			d := Device{ID: id, Name: name}
			if at := steady(id); at != id {
				d.Name += ", USB socket " + socketName(at)
			}
			*cur = append(*cur, d)
		}
	}
	return
}

func parseCM108(out string) []Device {
	var l []Device
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimRight(line, "\r")
		if strings.HasPrefix(line, "  ") && !strings.HasPrefix(line, "    ") {
			l = append(l, Device{Name: strings.TrimSpace(line)})
		} else if v, ok := strings.CutPrefix(strings.TrimSpace(line), "path:"); ok && len(l) > 0 {
			l[len(l)-1].ID = steadyChip(strings.TrimSpace(v))
		}
	}
	return l
}

// socketName is the socket in a name that steady made.
func socketName(id string) string {
	s, _, _ := strings.Cut(strings.TrimPrefix(id, "usb:"), "/")
	return s
}

// Settle notes which USB socket each sound card is in, for a station where two
// could change places. old is what this radio was set to before.
func (c *Config) Settle(old Config) {
	fix := func(now string, at *string, was, wasAt string) {
		if now == was && wasAt != "" {
			*at = wasAt
		} else if *at = ""; steady(now) != now {
			*at = steady(now)
		}
	}
	fix(c.In, &c.InAt, old.In, old.InAt)
	fix(c.Out, &c.OutAt, old.Out, old.OutAt)
}

// Refresh puts the names the cards have now into In and Out.
func (c *Config) Refresh() {
	for _, v := range []struct{ id, at *string }{{&c.In, &c.InAt}, {&c.Out, &c.OutAt}} {
		if *v.at != "" {
			if s, err := cardNow(*v.at); err == nil {
				*v.id = s
			}
		}
	}
}

// chip is the keying chip to use: the one chosen, or the one on the interface
// that the transmit sound goes to, if that is known.
func (c Config) chip() string {
	if c.Chip == "" && c.OutAt != "" {
		return "usb:" + socketName(c.OutAt)
	}
	return c.Chip
}

// Clash says what two radios of one station cannot share, or "".
func (c Config) Clash(o Config, samePort func(a, b string) bool) string {
	key := func(c Config) string {
		if c.Kind == "builtin" && (c.PTT == "com" || c.PTT == "cat" && c.Cat != "rigctld") {
			return c.ComPort
		}
		return ""
	}
	both := c.Kind == "builtin" && o.Kind == "builtin"
	switch {
	case both && c.Audio == "" && (c.In == o.In || c.Out == o.Out):
		return "the same sound card. Each needs one of its own"
	case both && samePort(key(c), key(o)):
		return "the same serial port. Each needs one of its own"
	case both && c.PTT == "cm108" && o.PTT == "cm108" && (c.chip() == o.chip() || c.chip() == "" || o.chip() == ""):
		return "the same keying chip, or none was chosen. Choose a different chip for each"
	case both && c.PTT == "cat" && o.PTT == "cat" && c.Cat == "rigctld" && o.Cat == "rigctld" && c.Addr == o.Addr:
		return "the same rigctld address. Each needs one of its own"
	case c.Kind == "kiss" && o.Kind == "kiss" && c.Addr == o.Addr:
		return "the same modem address. Each needs a modem of its own"
	}
	return ""
}
