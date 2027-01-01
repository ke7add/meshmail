package radio

import (
	"errors"
	"io"
	"syscall"
	"unsafe"
)

var (
	catK32      = syscall.NewLazyDLL("kernel32.dll")
	catState    = catK32.NewProc("SetCommState")
	catTimeouts = catK32.NewProc("SetCommTimeouts")
	catPurge    = catK32.NewProc("PurgeComm")
)

type catPort struct{ h syscall.Handle }

// catDCB is the start of Windows' DCB; the rest stays zero.
type catDCB struct {
	length, baud, flags    uint32
	_, xonLim, xoffLim     uint16
	size, parity, stopBits byte
	chars                  [5]byte
	_                      uint16
}

// openCat opens a radio's command port, with both keying lines down: on some
// radios they key the transmitter.
func openCat(path string, baud int) (io.ReadWriteCloser, error) {
	p, err := syscall.UTF16PtrFromString(`\\.\` + path)
	if err != nil {
		return nil, err
	}
	h, err := syscall.CreateFile(p, syscall.GENERIC_READ|syscall.GENERIC_WRITE, 0, nil, syscall.OPEN_EXISTING, 0, 0)
	if err == syscall.ERROR_ACCESS_DENIED {
		return nil, errors.New(busyPort(path))
	} else if err != nil {
		return nil, errors.New("The port " + path + " is not there. Is the radio on, and its USB cable plugged in?")
	}
	// Only the "binary" flag: both lines stay down.
	d := catDCB{baud: uint32(baud), flags: 1, size: 8}
	d.length = uint32(unsafe.Sizeof(d))
	// A read returns with what has come, or after a tenth of a second; a
	// write gives up after a second.
	const most = 0xFFFFFFFF
	t := [5]uint32{most, most, 100, 0, 1000}
	ok, _, _ := catState.Call(uintptr(h), uintptr(unsafe.Pointer(&d)))
	ok2, _, _ := catTimeouts.Call(uintptr(h), uintptr(unsafe.Pointer(&t)))
	if ok == 0 || ok2 == 0 {
		syscall.CloseHandle(h)
		return nil, errors.New("The port " + path + " does not work as a serial port.")
	}
	return &catPort{h}, nil
}

func (p *catPort) Read(b []byte) (int, error) {
	var n uint32
	err := syscall.ReadFile(p.h, b, &n, nil)
	return int(n), err
}

func (p *catPort) Write(b []byte) (int, error) {
	const clearInput = 8
	catPurge.Call(uintptr(p.h), clearInput)
	var n uint32
	err := syscall.WriteFile(p.h, b, &n, nil)
	return int(n), err
}

func (p *catPort) Close() error { return syscall.CloseHandle(p.h) }
