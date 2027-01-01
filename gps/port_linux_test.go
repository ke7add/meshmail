package gps

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

// wire is a pair of pseudo terminals: what is written to the one comes out of
// the other, which is a serial port as far as the receiver can tell.
func wire(t *testing.T) (*os.File, string) {
	m, err := os.OpenFile("/dev/ptmx", os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Skip("no pseudo terminals here: ", err)
	}
	t.Cleanup(func() { m.Close() })
	var no, n int32
	if ioctl(int(m.Fd()), syscall.TIOCSPTLCK, unsafe.Pointer(&no)) != nil || ioctl(int(m.Fd()), syscall.TIOCGPTN, unsafe.Pointer(&n)) != nil {
		t.Skip("no pseudo terminals here")
	}
	return m, "/dev/pts/" + strconv.Itoa(int(n))
}

func baudOf(t *testing.T, m *os.File) uint32 {
	var c syscall.Termios
	if err := ioctl(int(m.Fd()), syscall.TCGETS, unsafe.Pointer(&c)); err != nil {
		t.Fatal(err)
	}
	return c.Cflag & 0x100F
}

func TestSerial(t *testing.T) {
	quick(t)
	m, path := wire(t)
	quit := make(chan struct{})
	lines := make(chan string, 1)
	lines <- say("GPRMC,123519,V,,,,,,,010127,,,N")
	go func() {
		s := <-lines
		for {
			select {
			case <-quit:
				return
			case s = <-lines:
			case <-time.After(20 * time.Millisecond):
			}
			// A receiver at 4800 baud is noise at any other speed.
			if baudOf(t, m) == syscall.B4800 {
				m.WriteString(s)
			} else {
				m.WriteString("\x9f\xe0\x03\r\xfe")
			}
		}
	}()
	defer close(quit)
	r := Start("port:"+path, "")
	wait(t, r, "looking for satellites", func(v View) bool { return !v.OK && strings.Contains(v.Status, "satellites") })
	lines <- say("GPGGA,123519,4403.4938,N,12118.9186,W,1,09,1.1,1105,M,,M,,") + say("GPRMC,123519,A,4403.4938,N,12118.9186,W,30.0,90.0,010127,,,A")
	if v := wait(t, r, "placed", func(v View) bool { return v.OK }); !near(v.Lat, 44.05823, 1e-6) || v.Sats != 9 {
		t.Errorf("%+v", v)
	}
	// Two programs cannot have it at once.
	if _, err := openPort(path); err == nil {
		t.Error("opened twice")
	}
	r.Stop()
	if p, err := openPort(path); err != nil {
		t.Error("still held after Stop: ", err)
	} else {
		p.Close()
	}
}

func TestUnplugged(t *testing.T) {
	quick(t)
	m, path := wire(t)
	r := Start("port:"+path, "")
	defer r.Stop()
	for i := 0; i < 20; i++ {
		m.WriteString(say("GPRMC,123519,A,4403.4938,N,12118.9186,W,0.0,,010127,,,A"))
		time.Sleep(10 * time.Millisecond)
	}
	wait(t, r, "placed", func(v View) bool { return v.OK })
	m.Close()
	wait(t, r, "missed", func(v View) bool { return strings.Contains(v.Status, "not there") })
}

// The port that keys the radio is never opened, under any of its names.
func TestKeyingPort(t *testing.T) {
	quick(t)
	_, path := wire(t)
	link := filepath.Join(t.TempDir(), "by-id")
	if err := os.Symlink(path, link); err != nil {
		t.Fatal(err)
	}
	if CheckChoice("port:"+path, link) == nil {
		t.Error("took the keying port")
	}
	r := Start("port:"+path, link)
	wait(t, r, "refused", func(v View) bool { return strings.Contains(v.Status, "keys the radio") })
	p, err := openPort(path)
	if err != nil {
		t.Error("it was opened: ", err)
	} else {
		p.Close()
	}
	r.Stop()
	for _, s := range []string{"port:/etc/passwd", "port:/dev/../etc/passwd", "port:", "x", "port:COM5"} {
		if CheckChoice(s, "") == nil {
			t.Error("took ", s)
		}
	}
}

func TestPortList(t *testing.T) {
	dir := t.TempDir()
	defer func(a, b string) { sysTTY, byID = a, b }(sysTTY, byID)
	sysTTY, byID = filepath.Join(dir, "tty"), filepath.Join(dir, "by-id")
	put := func(name, text string) {
		p := filepath.Join(dir, name)
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(text+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	port := func(tty, dev string) {
		os.MkdirAll(filepath.Join(dir, dev, "if0"), 0o755)
		os.MkdirAll(filepath.Join(sysTTY, tty), 0o755)
		os.Symlink(filepath.Join(dir, dev, "if0"), filepath.Join(sysTTY, tty, "device"))
	}
	port("ttyACM0", "usb1")
	put("usb1/idVendor", "1546")
	put("usb1/idProduct", "01a8")
	put("usb1/manufacturer", "u-blox AG - www.u-blox.com")
	put("usb1/product", "u-blox GNSS receiver")
	port("ttyUSB0", "usb2")
	put("usb2/idVendor", "067b")
	put("usb2/idProduct", "2303")
	put("usb2/product", "USB-Serial Controller")
	port("ttyS0", "serial8250")
	put("tty/ttyS0/type", "0")
	os.MkdirAll(filepath.Join(sysTTY, "tty1"), 0o755) // a console
	os.MkdirAll(byID, 0o755)
	os.Symlink("../../ttyACM0", filepath.Join(byID, "usb-u-blox-if00"))
	got := ports()
	if len(got) != 2 || got[0].GPS || got[0].Path != "/dev/ttyUSB0" || !got[1].GPS || got[1].Path != filepath.Join(byID, "usb-u-blox-if00") || !strings.Contains(got[1].Label, "GNSS") {
		t.Errorf("%+v", got)
	}
}
