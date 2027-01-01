package gps

import (
	"errors"
	"fmt"
	"math"
	"runtime"
	"syscall"
	"time"
	"unsafe"
)

const hasLocation = true

// Windows' location service, Windows.Devices.Geolocation, is how a receiver
// inside a tablet or laptop is reached, and a USB one that Windows has taken
// for itself. It also guesses places from Wi-Fi and the internet address. Those
// can be far off, so only what comes from satellites is taken.

var (
	combase          = syscall.NewLazyDLL("combase.dll")
	procRoInit       = combase.NewProc("RoInitialize")
	procRoUninit     = combase.NewProc("RoUninitialize")
	procRoActivate   = combase.NewProc("RoActivateInstance")
	procCreateString = combase.NewProc("WindowsCreateString")
	procDeleteString = combase.NewProc("WindowsDeleteString")

	iidGeolocator   = syscall.GUID{Data1: 0xa9c3bf62, Data2: 0x4524, Data3: 0x4989, Data4: [8]byte{0x8a, 0xa9, 0xde, 0x01, 0x9d, 0x2e, 0x55, 0x1f}}
	iidAsyncInfo    = syscall.GUID{Data1: 0x00000036, Data4: [8]byte{0xc0, 0, 0, 0, 0, 0, 0, 0x46}}
	iidPositionData = syscall.GUID{Data1: 0x95e634be, Data2: 0xdbd6, Data3: 0x40ac, Data4: [8]byte{0xb8, 0xf2, 0xa6, 0x5c, 0x03, 0x40, 0xd9, 0xa6}}
)

// object is a COM object: a pointer to a table of its methods. The first three
// are IUnknown's, the next three IInspectable's.
type object struct{ vtbl *[32]uintptr }

type hresult uint32

func (h hresult) Error() string { return fmt.Sprintf("error %08X", uint32(h)) }

// call runs a method. The directive keeps what the arguments point at from
// moving meanwhile.
//
//go:uintptrescapes
func (o *object) call(method int, args ...uintptr) error {
	r, _, _ := syscall.SyscallN(o.vtbl[method], append([]uintptr{uintptr(unsafe.Pointer(o))}, args...)...)
	if int32(r) < 0 {
		return hresult(r)
	}
	return nil
}

func (o *object) get(method int) (*object, error) {
	var out *object
	err := o.call(method, uintptr(unsafe.Pointer(&out)))
	if err == nil && out == nil {
		err = errors.New("nothing there")
	}
	return out, err
}

func (o *object) as(iid *syscall.GUID) (*object, error) {
	var out *object
	err := o.call(0, uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(&out)))
	return out, err
}

func (o *object) release() {
	if o != nil {
		o.call(2)
	}
}

func (o *object) number(method int) float64 {
	v := math.NaN()
	if o.call(method, uintptr(unsafe.Pointer(&v))) != nil {
		return math.NaN()
	}
	return v
}

// maybe reads a number that may be missing, an IReference<double>.
func (o *object) maybe(method int, none float64) float64 {
	ref, err := o.get(method)
	if err != nil {
		return none
	}
	defer ref.release()
	if v := ref.number(6); !math.IsNaN(v) {
		return v
	}
	return none
}

func geolocator() (*object, error) {
	if procRoActivate.Find() != nil {
		return nil, errors.New("too old")
	}
	name, _ := syscall.UTF16FromString("Windows.Devices.Geolocation.Geolocator")
	var s uintptr
	if r, _, _ := procCreateString.Call(uintptr(unsafe.Pointer(&name[0])), uintptr(len(name)-1), uintptr(unsafe.Pointer(&s))); int32(r) < 0 {
		return nil, hresult(r)
	}
	defer procDeleteString.Call(s)
	var o *object
	if r, _, _ := procRoActivate.Call(s, uintptr(unsafe.Pointer(&o))); int32(r) < 0 {
		return nil, hresult(r)
	}
	defer o.release()
	return o.as(&iidGeolocator)
}

var errLocationOff = errors.New("Windows keeps its location to itself. In Windows Settings, under Privacy and security, Location, switch on “Location services” and “Let desktop apps access your location”.")

// location reads the service until it has gone two minutes without a place
// from satellites, or for as long as it takes if the owner chose it by name.
func (r *Receiver) location() error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if procRoInit.Find() != nil {
		return errNone
	}
	const multithreaded = 1
	if h, _, _ := procRoInit.Call(multithreaded); int32(h) >= 0 {
		defer procRoUninit.Call()
	}
	g, err := geolocator()
	if err != nil {
		if r.choice == Windows {
			return errors.New("This Windows has no location service SkyHop73 can use (" + err.Error() + ").")
		}
		return errNone
	}
	defer g.release()
	const high = 1
	g.call(7, high) // DesiredAccuracy
	r.begin("Windows location")
	r.say("Asking Windows where this computer is.")
	until := time.Now().Add(2 * time.Minute)
	for !r.stopped() && (r.choice == Windows || time.Now().Before(until)) {
		if r.choice != Windows {
			if hasGarmin() {
				return errNone
			}
			for _, p := range ports() {
				if p.GPS && !SamePort(p.Path, r.avoid) {
					return errNone // one has been plugged in: go and read it
				}
			}
		}
		f, source, err := r.ask(g)
		switch {
		case r.stopped():
			return nil
		case err == errLocationOff && r.choice != Windows:
			return errors.New("No GPS was found on a port. If this computer has one built in: " + err.Error())
		case err == errLocationOff:
			return err
		case err != nil:
			r.lost("It does not know where this computer is.")
		case source != 1:
			r.lost("It has no place from satellites, only a guess from Wi-Fi or the internet, which is not exact enough. Does this computer have a GPS?")
		case f.HDOP > 50: // metres, until it is cleared below
			r.lost("The place is not exact enough yet. It needs a clear view of the sky.")
		default:
			f.HDOP = 0
			r.got(f, 1)
			until = time.Now().Add(2 * time.Minute)
		}
		r.pause(2 * time.Second)
	}
	return errNone
}

// ask waits for one answer. The number tells what it came from: 1 is
// satellites. HDOP holds the accuracy in metres here.
func (r *Receiver) ask(g *object) (Fix, int32, error) {
	const second = 10_000_000 // Windows counts in tenths of a microsecond
	var op *object
	// GetGeopositionAsync, with the greatest age and the time it may take.
	if err := g.call(14, 2*second, 30*second, uintptr(unsafe.Pointer(&op))); err != nil {
		return Fix{}, 0, denied(err)
	}
	defer op.release()
	info, err := op.as(&iidAsyncInfo)
	if err != nil {
		return Fix{}, 0, err
	}
	defer info.release()
	const started, completed = 0, 1
	status := int32(started)
	for end := time.Now().Add(40 * time.Second); ; r.pause(100 * time.Millisecond) {
		if err := info.call(7, uintptr(unsafe.Pointer(&status))); err != nil {
			return Fix{}, 0, err
		}
		if status != started {
			break
		}
		if r.stopped() || time.Now().After(end) {
			info.call(9) // Cancel
			return Fix{}, 0, errors.New("no answer")
		}
	}
	defer info.call(10) // Close
	if status != completed {
		var code uint32
		info.call(8, uintptr(unsafe.Pointer(&code)))
		return Fix{}, 0, denied(hresult(code))
	}
	pos, err := op.get(8) // GetResults
	if err != nil {
		return Fix{}, 0, denied(err)
	}
	defer pos.release()
	c, err := pos.get(6) // Coordinate
	if err != nil {
		return Fix{}, 0, err
	}
	defer c.release()
	source := int32(-1)
	if d, err := c.as(&iidPositionData); err == nil {
		d.call(6, uintptr(unsafe.Pointer(&source)))
		d.release()
	}
	f := Fix{Lat: c.number(6), Lon: c.number(7), Alt: c.maybe(8, math.NaN()), HDOP: c.number(9), Course: c.maybe(11, -1), Speed: c.maybe(12, -1), At: time.Now()}
	if math.IsNaN(f.Lat) || math.IsNaN(f.Lon) || f.Lat == 0 && f.Lon == 0 {
		return Fix{}, source, errors.New("no place")
	}
	return f, source, nil
}

func denied(err error) error {
	if h, ok := err.(hresult); ok && h == 0x80070005 {
		return errLocationOff
	}
	return err
}
