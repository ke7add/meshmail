package radio

import (
	"errors"
	"io"
	"syscall"
	"unsafe"
)

type catPort struct{ fd int }

var catSpeeds = map[int]uint32{4800: syscall.B4800, 9600: syscall.B9600, 19200: syscall.B19200, 38400: syscall.B38400,
	57600: syscall.B57600, 115200: syscall.B115200}

// openCat opens a radio's command port, with both keying lines down: on some
// radios they key the transmitter.
func openCat(path string, baud int) (io.ReadWriteCloser, error) {
	fd, err := syscall.Open(path, syscall.O_RDWR|syscall.O_NOCTTY|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
	switch {
	case err == syscall.EACCES || err == syscall.EPERM:
		return nil, errors.New("SkyHop73 may not use the port " + path + ". Add your user to the group “dialout”, then log in again.")
	case err == syscall.EBUSY:
		return nil, errors.New(busyPort(path))
	case err != nil:
		return nil, errors.New("The port " + path + " is not there. Is the radio on, and its USB cable plugged in?")
	}
	call := func(req uintptr, p unsafe.Pointer) error {
		if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, uintptr(fd), req, uintptr(p)); e != 0 {
			return e
		}
		return nil
	}
	lines := int32(syscall.TIOCM_DTR | syscall.TIOCM_RTS)
	call(syscall.TIOCMBIC, unsafe.Pointer(&lines))
	if syscall.Flock(fd, syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		syscall.Close(fd)
		return nil, errors.New(busyPort(path))
	}
	call(syscall.TIOCEXCL, nil) // other programs are told that it is taken
	s := catSpeeds[baud]
	c := syscall.Termios{Cflag: syscall.CS8 | syscall.CREAD | syscall.CLOCAL | s, Ispeed: s, Ospeed: s}
	c.Cc[syscall.VMIN], c.Cc[syscall.VTIME] = 0, 1
	if err := call(syscall.TCSETS, unsafe.Pointer(&c)); err != nil {
		syscall.Close(fd)
		return nil, errors.New("The port " + path + " does not work as a serial port.")
	}
	syscall.SetNonblock(fd, false)
	return &catPort{fd}, nil
}

func (p *catPort) Read(b []byte) (int, error) {
	n, err := syscall.Read(p.fd, b)
	if err == syscall.EINTR || err == syscall.EAGAIN {
		return 0, nil
	}
	return max(n, 0), err
}

func (p *catPort) Write(b []byte) (int, error) {
	// What the radio has said since is of no interest now, and left unread it
	// would fill the buffer.
	const flush, input = 0x540B, 0 // TCFLSH, TCIFLUSH
	syscall.Syscall(syscall.SYS_IOCTL, uintptr(p.fd), flush, input)
	return syscall.Write(p.fd, b)
}

func (p *catPort) Close() error { return syscall.Close(p.fd) }
