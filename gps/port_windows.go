package gps

import (
	"errors"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"unsafe"
)

var (
	k32    = syscall.NewLazyDLL("kernel32.dll")
	advapi = syscall.NewLazyDLL("advapi32.dll")

	procSetCommState    = k32.NewProc("SetCommState")
	procSetCommTimeouts = k32.NewProc("SetCommTimeouts")
	procPurgeComm       = k32.NewProc("PurgeComm")
	procEnumValue       = advapi.NewProc("RegEnumValueW")
)

func openKey(k syscall.Handle, path string) (syscall.Handle, bool) {
	p, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return 0, false
	}
	var h syscall.Handle
	return h, syscall.RegOpenKeyEx(k, p, 0, syscall.KEY_READ, &h) == nil
}

func keyText(k syscall.Handle, name string) string {
	p, _ := syscall.UTF16PtrFromString(name)
	var b [512]uint16
	var typ uint32
	n := uint32(len(b) * 2)
	if syscall.RegQueryValueEx(k, p, nil, &typ, (*byte)(unsafe.Pointer(&b[0])), &n) != nil || typ != syscall.REG_SZ {
		return ""
	}
	return syscall.UTF16ToString(b[:n/2])
}

func subkeys(k syscall.Handle) (out []string) {
	for i := uint32(0); ; i++ {
		var b [256]uint16
		n := uint32(len(b))
		if syscall.RegEnumKeyEx(k, i, &b[0], &n, nil, nil, nil, nil) != nil {
			return out
		}
		out = append(out, syscall.UTF16ToString(b[:n]))
	}
}

var usbIDs = regexp.MustCompile(`(?i)VID_([0-9A-F]{4})[&+]PID_([0-9A-F]{4})`)

// allPorts lists the ports there are now, and looks up what each one is among
// the devices Windows remembers.
func allPorts() []Port {
	k, ok := openKey(syscall.HKEY_LOCAL_MACHINE, `HARDWARE\DEVICEMAP\SERIALCOMM`)
	if !ok {
		return nil
	}
	defer syscall.RegCloseKey(k)
	found := map[string]*Port{}
	for i := uintptr(0); ; i++ {
		var name, data [256]uint16
		n, size, typ := uint32(len(name)), uint32(len(data)*2), uint32(0)
		if e, _, _ := procEnumValue.Call(uintptr(k), i, uintptr(unsafe.Pointer(&name[0])), uintptr(unsafe.Pointer(&n)), 0,
			uintptr(unsafe.Pointer(&typ)), uintptr(unsafe.Pointer(&data[0])), uintptr(unsafe.Pointer(&size))); e != 0 {
			break
		}
		if s := syscall.UTF16ToString(data[:]); goodPort(s) {
			found[strings.ToUpper(s)] = &Port{Path: strings.ToUpper(s), Label: strings.ToUpper(s)}
		}
	}
	// Enum\USB\VID_1546&PID_01A8\5&2c...\Device Parameters, PortName
	if len(found) > 0 {
		describe(found)
	}
	out := []Port{}
	for _, p := range found {
		out = append(out, *p)
	}
	num := func(p Port) int { n, _ := strconv.Atoi(p.Path[3:]); return n }
	sort.Slice(out, func(i, j int) bool { return num(out[i]) < num(out[j]) })
	return out
}

func describe(found map[string]*Port) {
	const enum = `SYSTEM\CurrentControlSet\Enum`
	root, ok := openKey(syscall.HKEY_LOCAL_MACHINE, enum)
	if !ok {
		return
	}
	defer syscall.RegCloseKey(root)
	for _, bus := range subkeys(root) {
		b, ok := openKey(root, bus)
		if !ok {
			continue
		}
		for _, dev := range subkeys(b) {
			d, ok := openKey(b, dev)
			if !ok {
				continue
			}
			for _, inst := range subkeys(d) {
				par, ok := openKey(d, inst+`\Device Parameters`)
				if !ok {
					continue
				}
				p := found[strings.ToUpper(keyText(par, "PortName"))]
				syscall.RegCloseKey(par)
				if p == nil {
					continue
				}
				i, ok := openKey(d, inst)
				if !ok {
					continue
				}
				name := keyText(i, "FriendlyName") // it has the port's number in it
				syscall.RegCloseKey(i)
				ids := usbIDs.FindStringSubmatch(dev)
				if ids == nil {
					ids = []string{"", "", ""}
				}
				// Windows keeps devices that were on this port before. A
				// receiver among them settles nothing: it may be a radio's
				// cable now. So all of them must say GPS.
				gps := isGPS(ids[1], ids[2], name)
				if p.Label == p.Path {
					p.GPS = gps
				} else {
					p.GPS = p.GPS && gps
				}
				if name != "" {
					p.Label = name
				}
				if gps && !strings.Contains(strings.ToUpper(p.Label), "GPS") {
					p.Label = "GPS: " + p.Label
				}
			}
			syscall.RegCloseKey(d)
		}
		syscall.RegCloseKey(b)
	}
}

var comName = regexp.MustCompile(`(?i)^COM[1-9][0-9]{0,3}$`)

func goodPort(s string) bool { return comName.MatchString(s) }

// SamePort tells whether two names mean one port.
func SamePort(a, b string) bool {
	trim := func(s string) string { return strings.TrimPrefix(strings.TrimSpace(s), `\\.\`) }
	return trim(a) != "" && strings.EqualFold(trim(a), trim(b))
}

type com struct{ h syscall.Handle }

func openPort(path string) (serialPort, error) {
	p, err := syscall.UTF16PtrFromString(`\\.\` + path)
	if err != nil {
		return nil, err
	}
	h, err := syscall.CreateFile(p, syscall.GENERIC_READ, 0, nil, syscall.OPEN_EXISTING, 0, 0)
	if err == syscall.ERROR_ACCESS_DENIED {
		return nil, errors.New("Another program, or Windows itself, is using " + path + ". Close it, or choose Windows location if Windows has taken the GPS for itself.")
	} else if err != nil {
		return nil, errors.New("The port " + path + " is not there. Is the GPS plugged in?")
	}
	// A read returns with what has come, or after a fifth of a second.
	const most = 0xFFFFFFFF
	t := [5]uint32{most, most, 200, 0, 0}
	if ok, _, _ := procSetCommTimeouts.Call(uintptr(h), uintptr(unsafe.Pointer(&t))); ok == 0 {
		syscall.CloseHandle(h)
		return nil, errors.New("The port " + path + " does not work as a serial port.")
	}
	return &com{h}, nil
}

// dcb is the start of Windows' DCB; the rest stays zero.
type dcb struct {
	length, baud, flags    uint32
	_, xonLim, xoffLim     uint16
	size, parity, stopBits byte
	chars                  [5]byte
	_                      uint16
}

func (c *com) Speed(baud int) error {
	// Only the "binary" flag: both keying lines are down, in case a radio hangs
	// on this port after all.
	d := dcb{baud: uint32(baud), flags: 1, size: 8}
	d.length = uint32(unsafe.Sizeof(d))
	if ok, _, err := procSetCommState.Call(uintptr(c.h), uintptr(unsafe.Pointer(&d))); ok == 0 {
		return err
	}
	const clearInput = 8
	procPurgeComm.Call(uintptr(c.h), clearInput)
	return nil
}

func (c *com) Read(b []byte) (int, error) {
	var n uint32
	err := syscall.ReadFile(c.h, b, &n, nil)
	return int(n), err
}

func (c *com) Close() error { return syscall.CloseHandle(c.h) }
