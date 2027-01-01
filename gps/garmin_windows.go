package gps

import (
	"encoding/binary"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

// On Windows a Garmin USB receiver is reached through Garmin's own driver, or
// through WinUSB, the one that comes with Windows, if its owner has given it
// that. Garmin's is from 2015, and some Windows refuse old drivers.

var (
	cfgmgr             = syscall.NewLazyDLL("cfgmgr32.dll")
	procDeviceIDSize   = cfgmgr.NewProc("CM_Get_Device_ID_List_SizeW")
	procDeviceIDs      = cfgmgr.NewProc("CM_Get_Device_ID_ListW")
	procInterfaceSize  = cfgmgr.NewProc("CM_Get_Device_Interface_List_SizeW")
	procInterfaces     = cfgmgr.NewProc("CM_Get_Device_Interface_ListW")
	procCancelIo       = k32.NewProc("CancelIoEx")
	winusb             = syscall.NewLazyDLL("winusb.dll")
	procWinUsbInit     = winusb.NewProc("WinUsb_Initialize")
	procWinUsbFree     = winusb.NewProc("WinUsb_Free")
	procWinUsbPipe     = winusb.NewProc("WinUsb_QueryPipe")
	procWinUsbPolicy   = winusb.NewProc("WinUsb_SetPipePolicy")
	procWinUsbRead     = winusb.NewProc("WinUsb_ReadPipe")
	procWinUsbWrite    = winusb.NewProc("WinUsb_WritePipe")
	ole32              = syscall.NewLazyDLL("ole32.dll")
	procGUIDFromString = ole32.NewProc("CLSIDFromString")
	errGarminDriver    = errors.New("The Garmin GPS is plugged in, but Windows has no working driver for it. Install “USB Drivers” from Garmin's support site, then plug it in again. If Windows refuses that one, the README says what to do.")
	errGarminBusy      = errors.New("Another program is using the Garmin GPS, such as Spanner, GpsGate or Google Earth. Close it.")
)

const (
	garminID   = `USB\VID_091E&PID_0003`
	garminGUID = "{2C9C45C2-8E7D-4C08-A12D-816BBAE722C0}"
	// As far as we know, the interface WinUSB gets when it is picked by hand in
	// Device Manager. What the registry says of the device goes first.
	winusbGUID = "{DEE824EF-729B-4A0E-9C14-B7117D33A817}"
)

// several splits a list of strings that ends with an empty one.
func several(b []uint16) (out []string) {
	for len(b) > 0 && b[0] != 0 {
		n := 0
		for n < len(b) && b[n] != 0 {
			n++
		}
		out = append(out, syscall.UTF16ToString(b[:n]))
		b = b[min(n+1, len(b)):]
	}
	return out
}

// garmins lists the receivers plugged in now.
func garmins() []string {
	if procDeviceIDs.Find() != nil {
		return nil
	}
	const byEnumerator, present = 1, 0x100
	f, _ := syscall.UTF16PtrFromString(garminID)
	var n uint32
	if r, _, _ := procDeviceIDSize.Call(uintptr(unsafe.Pointer(&n)), uintptr(unsafe.Pointer(f)), byEnumerator|present); r != 0 || n < 2 {
		return nil
	}
	b := make([]uint16, n)
	if r, _, _ := procDeviceIDs.Call(uintptr(unsafe.Pointer(f)), uintptr(unsafe.Pointer(&b[0])), uintptr(n), byEnumerator|present); r != 0 {
		return nil
	}
	return several(b)
}

func hasGarmin() bool { return len(garmins()) > 0 }

// devicePaths gives the names under which a device can be opened through one
// kind of driver.
func devicePaths(guid, device string) []string {
	g, err := syscall.UTF16PtrFromString(guid)
	d, err2 := syscall.UTF16PtrFromString(device)
	var id syscall.GUID
	if err != nil || err2 != nil {
		return nil
	}
	if r, _, _ := procGUIDFromString.Call(uintptr(unsafe.Pointer(g)), uintptr(unsafe.Pointer(&id))); r != 0 {
		return nil
	}
	var n uint32
	if r, _, _ := procInterfaceSize.Call(uintptr(unsafe.Pointer(&n)), uintptr(unsafe.Pointer(&id)), uintptr(unsafe.Pointer(d)), 0); r != 0 || n < 2 {
		return nil
	}
	b := make([]uint16, n)
	if r, _, _ := procInterfaces.Call(uintptr(unsafe.Pointer(&id)), uintptr(unsafe.Pointer(d)), uintptr(unsafe.Pointer(&b[0])), uintptr(n), 0); r != 0 {
		return nil
	}
	return several(b)
}

// interfaceGUIDs is what the registry says of a device that WinUSB runs.
func interfaceGUIDs(device string) []string {
	k, ok := openKey(syscall.HKEY_LOCAL_MACHINE, `SYSTEM\CurrentControlSet\Enum\`+device+`\Device Parameters`)
	if !ok {
		return nil
	}
	defer syscall.RegCloseKey(k)
	var out []string
	for _, name := range []string{"DeviceInterfaceGUIDs", "DeviceInterfaceGUID"} {
		p, _ := syscall.UTF16PtrFromString(name)
		b := make([]uint16, 1024)
		n := uint32(len(b)*2 - 4)
		if syscall.RegQueryValueEx(k, p, nil, nil, (*byte)(unsafe.Pointer(&b[0])), &n) == nil {
			out = append(out, several(b)...)
		}
	}
	return out
}

func (r *Receiver) garminUSB() error {
	found := garmins()
	if len(found) == 0 {
		if r.choice == Garmin {
			return errors.New("The Garmin GPS is not plugged in.")
		}
		return errNone
	}
	for _, d := range found {
		for _, path := range devicePaths(garminGUID, d) {
			p, err := openGarmin(path, r.quit)
			if err != nil {
				return err
			}
			return r.converse(p)
		}
		for _, g := range append(interfaceGUIDs(d), winusbGUID) {
			for _, path := range devicePaths(g, d) {
				p, err := openWinUSB(path)
				if err == errGarminBusy {
					return err
				} else if err == nil {
					return r.converse(p)
				}
			}
		}
	}
	return errGarminDriver
}

// converse keeps a driver that hangs from holding up the whole program.
func (r *Receiver) converse(p pipes) error {
	done := make(chan error, 1)
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		err := r.garmin(&usbLink{pipes: p}, true)
		p.Close()
		done <- err
	}()
	select {
	case err := <-done:
		return err
	case <-r.quit:
	}
	select {
	case <-done:
	case <-time.After(2 * time.Second):
	}
	return nil
}

func openDevice(path string, flags uint32) (syscall.Handle, error) {
	p, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return 0, err
	}
	h, err := syscall.CreateFile(p, syscall.GENERIC_READ|syscall.GENERIC_WRITE, 0, nil, syscall.OPEN_EXISTING, flags, 0)
	trace("Open: %v", told(err))
	if err != nil {
		const shared = syscall.FILE_SHARE_READ | syscall.FILE_SHARE_WRITE
		if h2, err2 := syscall.CreateFile(p, syscall.GENERIC_READ|syscall.GENERIC_WRITE, shared, nil, syscall.OPEN_EXISTING, flags, 0); err2 == nil {
			trace("Open, shared: worked")
			h, err = h2, nil
		} else {
			trace("Open, shared: %v", told(err2))
		}
	}
	const sharing = syscall.Errno(32)
	if err == syscall.ERROR_ACCESS_DENIED || err == sharing {
		return 0, errGarminBusy
	} else if err != nil {
		return 0, fmt.Errorf("The Garmin GPS is plugged in and has a driver, but Windows would not open it (%v). Unplug it, wait a few seconds and plug it in again. If that does not help, restart the computer.", told(err))
	}
	return h, nil
}

// garminPipes goes through Garmin's driver. The numbers are in section 3.2.4 of
// its specification.
type garminPipes struct {
	h    syscall.Handle
	most uint32
	over chan struct{}
	once sync.Once
}

const (
	ioctlInterrupt  = 0x22<<16 | 0x850<<2
	ioctlPacketSize = 0x22<<16 | 0x851<<2
	garminChunk     = 64 // the driver takes no smaller buffer
	errAborted      = syscall.Errno(995)
	errTimedOut     = syscall.Errno(121)
)

func openGarmin(path string, quit chan struct{}) (pipes, error) {
	h, err := openDevice(path, 0)
	if err != nil {
		return nil, err
	}
	p := &garminPipes{h: h, over: make(chan struct{})}
	p.most = packetSize(h)
	go func() { // a read waits for as long as nothing comes; this ends it at Stop
		select {
		case <-p.over:
			return
		case <-quit:
		}
		for {
			select {
			case <-p.over:
				return
			case <-time.After(50 * time.Millisecond):
				procCancelIo.Call(uintptr(h), 0)
			}
		}
	}()
	return p, nil
}

// packetSize asks how many bytes go to a packet. Programs ask this in different
// ways, and a driver may take only one of them. If none works it is taken for
// 64, which full-speed USB has: it matters only for messages of just that size.
// A GPS 18x USB with Garmin's driver 2.3.1.2 answers in 2 bytes, not 4.
func packetSize(h syscall.Handle) uint32 {
	for _, size := range []uint32{4, garminChunk} {
		for _, in := range []uint32{0, 4} {
			b := make([]byte, garminChunk)
			var n uint32
			from := &b[0]
			if in == 0 {
				from = nil
			}
			err := syscall.DeviceIoControl(h, ioctlPacketSize, from, in, &b[0], size, &n, nil)
			v := binary.LittleEndian.Uint32(b)
			trace("Packet size, asked with %d and %d bytes: %v, %d bytes back, %d", in, size, told(err), n, v)
			if err == nil && v >= 8 && v <= 1024 {
				return v
			}
		}
	}
	return garminChunk
}

// told puts a Windows error with its number, which the words alone may hide.
func told(err error) string {
	if e, ok := err.(syscall.Errno); ok {
		return fmt.Sprintf("Windows error %d: %s", uint32(e), strings.TrimSpace(e.Error()))
	} else if err != nil {
		return err.Error()
	}
	return "worked"
}

func quiet(err error) error {
	if err == errAborted || err == errTimedOut {
		return errQuiet
	}
	return err
}

// limit ends a read that has waited three seconds.
func (p *garminPipes) limit() *time.Timer {
	return time.AfterFunc(3*time.Second, func() { procCancelIo.Call(uintptr(p.h), 0) })
}

func (p *garminPipes) Most() int { return int(p.most) }

func (p *garminPipes) Write(b []byte) error {
	var n uint32
	defer p.limit().Stop()
	err := syscall.WriteFile(p.h, b, &n, nil)
	trace("Write %d bytes: %s, %d written", len(b), told(err), n)
	return quiet(err)
}

func (p *garminPipes) Interrupt(b []byte) (int, error) {
	var n uint32
	defer p.limit().Stop()
	err := syscall.DeviceIoControl(p.h, ioctlInterrupt, nil, 0, &b[0], garminChunk, &n, nil)
	trace("Interrupt read: %s, %d bytes", told(err), n)
	return int(n), quiet(err)
}

func (p *garminPipes) Bulk(b []byte) (int, error) {
	var n uint32
	defer p.limit().Stop()
	err := syscall.ReadFile(p.h, b, &n, nil)
	trace("Bulk read: %s, %d bytes", told(err), n)
	return int(n), quiet(err)
}

func (p *garminPipes) Close() {
	p.once.Do(func() { close(p.over); syscall.CloseHandle(p.h) })
}

type winusbPipes struct {
	h                  syscall.Handle
	u                  uintptr
	interrupt, in, out byte
	most               int
}

func openWinUSB(path string) (pipes, error) {
	if procWinUsbInit.Find() != nil {
		return nil, errGarminDriver
	}
	h, err := openDevice(path, syscall.FILE_FLAG_OVERLAPPED)
	if err != nil {
		return nil, err
	}
	p := &winusbPipes{h: h}
	if ok, _, _ := procWinUsbInit.Call(uintptr(h), uintptr(unsafe.Pointer(&p.u))); ok == 0 {
		syscall.CloseHandle(h)
		return nil, errGarminDriver
	}
	for i := uintptr(0); i < 16; i++ {
		var q struct {
			kind     int32
			id       byte
			most     uint16
			interval byte
		}
		if ok, _, _ := procWinUsbPipe.Call(p.u, 0, i, uintptr(unsafe.Pointer(&q))); ok == 0 {
			break
		}
		const bulk, interrupt = 2, 3
		switch into := q.id&0x80 != 0; {
		case q.kind == interrupt && into:
			p.interrupt = q.id
		case q.kind == bulk && into:
			p.in = q.id
		case q.kind == bulk:
			p.out, p.most = q.id, int(q.most)
		}
	}
	if p.interrupt == 0 || p.in == 0 || p.out == 0 {
		p.Close()
		return nil, errGarminDriver
	}
	for _, id := range []byte{p.interrupt, p.in, p.out} {
		const timeout = 3
		ms := uint32(1000)
		procWinUsbPolicy.Call(p.u, uintptr(id), timeout, 4, uintptr(unsafe.Pointer(&ms)))
	}
	return p, nil
}

func (p *winusbPipes) move(f *syscall.LazyProc, id byte, b []byte) (int, error) {
	var n uint32
	if ok, _, err := f.Call(p.u, uintptr(id), uintptr(unsafe.Pointer(unsafe.SliceData(b))), uintptr(len(b)), uintptr(unsafe.Pointer(&n)), 0); ok == 0 {
		return 0, quiet(err)
	}
	return int(n), nil
}

func (p *winusbPipes) Most() int                       { return p.most }
func (p *winusbPipes) Write(b []byte) error            { _, err := p.move(procWinUsbWrite, p.out, b); return err }
func (p *winusbPipes) Interrupt(b []byte) (int, error) { return p.move(procWinUsbRead, p.interrupt, b) }
func (p *winusbPipes) Bulk(b []byte) (int, error)      { return p.move(procWinUsbRead, p.in, b) }
func (p *winusbPipes) Close()                          { procWinUsbFree.Call(p.u); syscall.CloseHandle(p.h) }

var (
	procLocate = cfgmgr.NewProc("CM_Locate_DevNodeW")
	procStatus = cfgmgr.NewProc("CM_Get_DevNode_Status")
)

// GarminReport says in a few lines what Windows makes of the receivers plugged
// in, for finding out why one does not work. It opens nothing.
func GarminReport() []string {
	found := garmins()
	if len(found) == 0 {
		return []string{"No Garmin USB GPS is plugged in."}
	}
	var out []string
	for _, d := range found {
		out = append(out, "Garmin USB GPS: "+d)
		driver := ""
		if k, ok := openKey(syscall.HKEY_LOCAL_MACHINE, `SYSTEM\CurrentControlSet\Enum\`+d); ok {
			driver = keyText(k, "Service")
			syscall.RegCloseKey(k)
		}
		if driver == "" {
			driver = "none"
		}
		out = append(out, "Driver: "+driver)
		p, _ := syscall.UTF16PtrFromString(d)
		var node, status, problem uint32
		if r, _, _ := procLocate.Call(uintptr(unsafe.Pointer(&node)), uintptr(unsafe.Pointer(p)), 0); r == 0 {
			if r, _, _ := procStatus.Call(uintptr(unsafe.Pointer(&status)), uintptr(unsafe.Pointer(&problem)), uintptr(node), 0); r == 0 {
				switch problem {
				case 0:
					out = append(out, "Windows reports no problem with it.")
				case 28:
					out = append(out, "Problem code 28: no driver is installed.")
				default:
					out = append(out, fmt.Sprintf("Problem code %d, as Device Manager shows it.", problem))
				}
			}
		}
		ways := len(devicePaths(garminGUID, d))
		other := 0
		for _, g := range append(interfaceGUIDs(d), winusbGUID) {
			other += len(devicePaths(g, d))
		}
		out = append(out, fmt.Sprintf("Ways to open it: %d through Garmin's driver, %d through WinUSB.", ways, other))
	}
	return out
}
