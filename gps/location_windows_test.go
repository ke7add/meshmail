package gps

import (
	"math"
	"strings"
	"syscall"
	"testing"
)

// fake makes a COM object whose methods, by number, put a value where their
// last argument points. The rest fail.
func fake(as func(iid *syscall.GUID) *object, methods map[int]any) *object {
	o := &object{vtbl: new([32]uintptr)}
	for i := range o.vtbl {
		o.vtbl[i] = syscall.NewCallback(func(this uintptr) uintptr { return 0x80004001 })
	}
	o.vtbl[0] = syscall.NewCallback(func(this *object, iid *syscall.GUID, out **object) uintptr {
		if *out = as(iid); *out == nil {
			return 0x80004002
		}
		return 0
	})
	o.vtbl[2] = syscall.NewCallback(func(this *object) uintptr { return 0 })
	for i, v := range methods {
		switch v := v.(type) {
		case float64:
			o.vtbl[i] = syscall.NewCallback(func(this *object, out *float64) uintptr { *out = v; return 0 })
		case int32:
			o.vtbl[i] = syscall.NewCallback(func(this *object, out *int32) uintptr { *out = v; return 0 })
		case *object:
			o.vtbl[i] = syscall.NewCallback(func(this *object, out **object) uintptr { *out = v; return 0 })
		}
	}
	return o
}

// The answers of Windows' location service are read from the right places. The
// numbers of the methods are those in Microsoft's description of the service;
// only a Windows computer with a GPS can show that the service itself agrees.
func TestLocationAnswer(t *testing.T) {
	none := func(*syscall.GUID) *object { return nil }
	num := func(v float64) *object { return fake(none, map[int]any{6: v}) }
	data := fake(none, map[int]any{6: int32(1)})
	place := fake(func(iid *syscall.GUID) *object {
		if *iid == iidPositionData {
			return data
		}
		return nil
	}, map[int]any{6: 44.05823, 7: -121.31531, 8: num(1105), 9: 3.5, 11: num(math.NaN()), 12: num(0)})
	info := fake(none, map[int]any{7: int32(1)})
	pos := fake(none, map[int]any{6: place})
	op := fake(func(iid *syscall.GUID) *object {
		if *iid == iidAsyncInfo {
			return info
		}
		return nil
	}, map[int]any{8: pos})
	g := fake(none, nil)
	var age, wait uintptr
	g.vtbl[14] = syscall.NewCallback(func(this *object, a, w uintptr, out **object) uintptr { age, wait, *out = a, w, op; return 0 })
	r := &Receiver{quit: make(chan struct{})}
	f, source, err := r.ask(g)
	if err != nil || source != 1 || f.Lat != 44.05823 || f.Lon != -121.31531 || f.Alt != 1105 || f.HDOP != 3.5 || f.Course != -1 || f.Speed != 0 {
		t.Errorf("%+v %d %v", f, source, err)
	}
	if age != 20_000_000 || wait != 300_000_000 {
		t.Error(age, wait)
	}
	g.vtbl[14] = syscall.NewCallback(func(this *object, a, w uintptr, out **object) uintptr { return 0x80070005 })
	if _, _, err := r.ask(g); err != errLocationOff {
		t.Error(err)
	}
}

func TestPortNames(t *testing.T) {
	if !SamePort("com5", `\\.\COM5`) || SamePort("COM5", "COM50") || SamePort("", "") {
		t.Error("ports are told apart wrongly")
	}
	for s, ok := range map[string]bool{"COM5": true, "COM12": true, "COM0": false, `C:\x`: false, "": false} {
		if goodPort(s) != ok {
			t.Error(s)
		}
	}
	for _, p := range ports() {
		t.Logf("%+v", p)
	}
}

// Without a receiver there is nothing to talk to, but the calls themselves
// must be right: a wrong one would crash.
func TestGarminSearch(t *testing.T) {
	t.Log(garmins(), devicePaths(garminGUID, `USB\VID_091E&PID_0003\1`), interfaceGUIDs(`USB\VID_091E&PID_0003\1`))
	if got := several([]uint16{'a', 'b', 0, 'c', 0, 0, 'd'}); len(got) != 2 || got[0] != "ab" || got[1] != "c" {
		t.Error(got)
	}
	r := &Receiver{choice: Garmin, quit: make(chan struct{})}
	if len(garmins()) == 0 {
		if err := r.garminUSB(); err == nil {
			t.Error("found a receiver where there is none")
		}
	}
	if _, err := openGarmin(`\\?\usb#nothing`, r.quit); err == nil || !strings.Contains(err.Error(), "Windows error") {
		t.Error(err)
	}
	if _, err := openWinUSB(`\\?\usb#nothing`); err == nil {
		t.Error(err)
	}
}
