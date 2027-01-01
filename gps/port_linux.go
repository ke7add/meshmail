package gps

import (
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"unsafe"
)

const hasLocation = false

func (r *Receiver) location() error {
	return errors.New("Only Windows has a location service SkyHop73 can use.")
}

// Places that tests move.
var sysTTY, byID = "/sys/class/tty", "/dev/serial/by-id"

// allPorts lists serial ports from what the kernel says of them.
func allPorts() []Port {
	links := map[string]string{} // ttyACM0 to a name that stays the same when it is plugged in again
	ids, _ := filepath.Glob(filepath.Join(byID, "*"))
	for _, l := range ids {
		if to, err := os.Readlink(l); err == nil {
			links[filepath.Base(to)] = l
		}
	}
	all, _ := os.ReadDir(sysTTY)
	pins := ""
	if to, err := filepath.EvalSymlinks("/dev/serial0"); err == nil {
		pins = filepath.Base(to)
	}
	var out []Port
	for _, e := range all {
		name := e.Name()
		dir := filepath.Join(sysTTY, name)
		dev, err := filepath.EvalSymlinks(filepath.Join(dir, "device"))
		if err != nil || strings.HasPrefix(name, "ttyS") && read(dir, "type") == "0" {
			continue // no such port in this computer
		}
		p := Port{Path: "/dev/" + name, Label: name}
		for up := dev; len(up) > 1; up = filepath.Dir(up) {
			if v := read(up, "idVendor"); v != "" {
				what := strings.TrimSpace(read(up, "manufacturer") + " " + read(up, "product"))
				p.GPS = isGPS(v, read(up, "idProduct"), what)
				p.garmin = v == garminVendor && read(up, "idProduct") == garminProduct
				if what != "" {
					p.Label = what + " (" + name + ")"
				}
				break
			}
		}
		if l := links[name]; l != "" {
			p.Path = l
		} else if name == pins {
			p.Path, p.Label = "/dev/serial0", "The serial pins of this Raspberry Pi"
		}
		out = append(out, p)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Label < out[j].Label })
	return out
}

func read(dir, name string) string {
	b, _ := os.ReadFile(filepath.Join(dir, name))
	return strings.TrimSpace(string(b))
}

func goodPort(s string) bool { return strings.HasPrefix(s, "/dev/") && filepath.Clean(s) == s }

// SamePort tells whether two names mean one port.
func SamePort(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	real := func(s string) string {
		if t, err := filepath.EvalSymlinks(s); err == nil {
			return t
		}
		return s
	}
	return real(a) == real(b)
}

type tty struct{ fd int }

func openPort(path string) (serialPort, error) { return openTTY(path, syscall.O_RDONLY) }

func openTTY(path string, how int) (*tty, error) {
	// NONBLOCK, or a port without carrier keeps open from returning.
	fd, err := syscall.Open(path, how|syscall.O_NOCTTY|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
	switch {
	case err == syscall.EACCES || err == syscall.EPERM:
		return nil, errors.New("SkyHop73 may not use the port " + path + ". Add your user to the group “dialout”, then log in again.")
	case err == syscall.EBUSY:
		return nil, errors.New("Another program is using the GPS. Close it, or choose gpsd if that is the one.")
	case err != nil:
		return nil, errors.New("The port " + path + " is not there. Is the GPS plugged in?")
	}
	// Opening raises both lines, and a radio on this port would be keyed by
	// them. A GPS does not need them.
	lines := int32(syscall.TIOCM_DTR | syscall.TIOCM_RTS)
	ioctl(fd, syscall.TIOCMBIC, unsafe.Pointer(&lines))
	if err := flock(fd); err != nil {
		syscall.Close(fd)
		return nil, errors.New("Another program is using the GPS.")
	}
	return &tty{fd}, nil
}

func flock(fd int) error { return syscall.Flock(fd, syscall.LOCK_EX|syscall.LOCK_NB) }

func ioctl(fd int, req uintptr, p unsafe.Pointer) error {
	if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, uintptr(fd), req, uintptr(p)); e != 0 {
		return e
	}
	return nil
}

var speeds = map[int]uint32{4800: syscall.B4800, 9600: syscall.B9600, 19200: syscall.B19200, 38400: syscall.B38400,
	57600: syscall.B57600, 115200: syscall.B115200, 230400: syscall.B230400, 460800: syscall.B460800}

func (t *tty) Speed(baud int) error {
	s := speeds[baud]
	c := syscall.Termios{Cflag: syscall.CS8 | syscall.CREAD | syscall.CLOCAL | s, Ispeed: s, Ospeed: s}
	c.Cc[syscall.VMIN], c.Cc[syscall.VTIME] = 0, 2 // tenths of a second
	if err := ioctl(t.fd, syscall.TCSETS, unsafe.Pointer(&c)); err != nil {
		return err
	}
	const flush, input = 0x540B, 0 // TCFLSH, TCIFLUSH
	syscall.Syscall(syscall.SYS_IOCTL, uintptr(t.fd), flush, input)
	return syscall.SetNonblock(t.fd, false)
}

func (t *tty) Read(b []byte) (int, error) {
	n, err := syscall.Read(t.fd, b)
	switch {
	case err == syscall.EINTR || err == syscall.EAGAIN:
		return 0, nil
	case err != nil:
		return 0, err
	case n == 0:
		// Nothing came, or the port has gone: only asking tells which.
		var c syscall.Termios
		if err := ioctl(t.fd, syscall.TCGETS, unsafe.Pointer(&c)); err != nil {
			return 0, err
		}
	}
	return n, nil
}

func (t *tty) Close() error { return syscall.Close(t.fd) }
