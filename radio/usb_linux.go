package radio

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// Linux numbers sound cards and keying chips in the order it finds them, so
// with two interfaces the numbers can change places when the computer starts,
// and with them the radios. The USB socket an interface is in does not change.
// "usb:1-1.2" in place of a chip means the one in that socket, and
// "usb:1-1.2/plughw:CARD=@,DEV=0" the sound card there, "@" standing for
// whatever it is called now.

var sysClass = "/sys/class" // tests move it

var usbSocket = regexp.MustCompile(`^\d+-\d+(\.\d+)*$`)

// socketOf gives the USB socket of a device below /sys/class, or "".
func socketOf(dev string) string {
	p, err := filepath.EvalSymlinks(filepath.Join(sysClass, dev))
	if err != nil {
		return ""
	}
	for ; len(p) > 1; p = filepath.Dir(p) {
		if b := filepath.Base(p); usbSocket.MatchString(b) {
			return b
		}
	}
	return ""
}

var cardID = regexp.MustCompile(`^(?:plug)?hw:CARD=([A-Za-z0-9_]+)(?:,.*)?$`)

// steady gives the lasting name of a sound card, or id itself if it has none.
func steady(id string) string {
	m := cardID.FindStringSubmatchIndex(id)
	if m == nil {
		return id
	}
	card := id[m[2]:m[3]]
	dirs, _ := filepath.Glob(filepath.Join(sysClass, "sound", "card*"))
	for _, d := range dirs {
		n := strings.TrimPrefix(filepath.Base(d), "card")
		if n == card || readLine(filepath.Join(d, "id")) == card {
			if s := socketOf("sound/card" + n); s != "" {
				return "usb:" + s + "/" + id[:m[2]] + "@" + id[m[3]:]
			}
		}
	}
	return id
}

// steadyChip is the same for a keying chip, which the modem lists by path.
func steadyChip(path string) string {
	if s := socketOf("hidraw/" + filepath.Base(path)); strings.HasPrefix(path, "/dev/hidraw") && s != "" {
		return "usb:" + s
	}
	return path
}

// cardNow finds the sound card that is in a socket now.
func cardNow(id string) (string, error) {
	s, ok := strings.CutPrefix(id, "usb:")
	if !ok {
		return id, nil
	}
	s, how, _ := strings.Cut(s, "/")
	dirs, _ := filepath.Glob(filepath.Join(sysClass, "sound", "card*"))
	for _, d := range dirs {
		n := strings.TrimPrefix(filepath.Base(d), "card")
		if socketOf("sound/card"+n) == s {
			return strings.Replace(how, "@", readLine(filepath.Join(d, "id")), 1), nil
		}
	}
	return "", errors.New("The sound interface for this radio is not in its USB socket (" + s + "). Plug it in there, or choose it again below.")
}

// chipNow finds the keying chip that is in a socket now.
func chipNow(id string) (string, error) {
	s, ok := strings.CutPrefix(id, "usb:")
	if !ok {
		return id, nil
	}
	dirs, _ := filepath.Glob(filepath.Join(sysClass, "hidraw", "hidraw*"))
	for _, d := range dirs {
		if socketOf("hidraw/"+filepath.Base(d)) == s {
			return "/dev/" + filepath.Base(d), nil
		}
	}
	return "", errors.New("The keying chip for this radio is not in its USB socket (" + s + "). Plug it in there, or choose it again below.")
}

func readLine(path string) string {
	b, _ := os.ReadFile(path)
	return strings.TrimSpace(string(b))
}
