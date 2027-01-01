package gps

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// What Linux's garmin_gps module does, from its source: it acknowledges the
// request, and sends each next packet only when the last was acknowledged.
func TestGarminLinux(t *testing.T) {
	quick(t)
	dir := t.TempDir()
	defer func(a, b, c string) { sysTTY, byID, sysUSB = a, b, c }(sysTTY, byID, sysUSB)
	sysTTY, byID, sysUSB = filepath.Join(dir, "tty"), filepath.Join(dir, "by-id"), filepath.Join(dir, "usb")
	dev := filepath.Join(sysUSB, "1-1")
	os.MkdirAll(filepath.Join(dev, "if0"), 0o755)
	os.WriteFile(filepath.Join(dev, "idVendor"), []byte("091e\n"), 0o644)
	os.WriteFile(filepath.Join(dev, "idProduct"), []byte("0003\n"), 0o644)

	r := Start(Auto, "")
	wait(t, r, "told of the module", func(v View) bool { return strings.Contains(v.Status, "modprobe garmin_gps") })
	r.Stop()

	m, path := wire(t)
	os.MkdirAll(byID, 0o755)
	os.MkdirAll(filepath.Join(sysTTY, "ttyUSB0"), 0o755)
	os.Symlink(filepath.Join(dev, "if0"), filepath.Join(sysTTY, "ttyUSB0", "device"))
	real := filepath.Join(dir, "ttyUSB0")
	os.Symlink(path, real)
	os.Symlink(real, filepath.Join(byID, "usb-Garmin")) // leads to the wire, and is found by its name

	if c := Choices(""); len(c) == 0 || c[0].ID != Garmin {
		t.Error(c)
	}
	for _, p := range ports() {
		t.Error("a Garmin taken for an NMEA port: ", p)
	}
	acks := make(chan byte, 100)
	go func() {
		b, in := make([]byte, 100), []byte{}
		for {
			n, err := m.Read(b)
			if err != nil {
				return
			}
			in = append(in, b[:n]...)
			for {
				i := bytes.Index(in, []byte{dle, etx})
				if i < 0 {
					break
				}
				if p := in[:i]; bytes.Equal(in[:i+2], garminWrap(10, []byte{49, 0})) {
					acks <- 10
				} else if len(p) > 3 && p[1] == ack {
					acks <- p[3]
				} else {
					t.Errorf("sent % x", p)
				}
				in = in[i+2:]
			}
		}
	}()
	go func() {
		if <-acks != 10 {
			t.Error("did not ask for places first")
		}
		m.Write(garminWrap(ack, []byte{10, 0}))
		for i := 0; i < 20; i++ {
			for _, p := range []struct {
				id   byte
				data []byte
			}{{51, pvt(4, 44.05823, -121.31531, 1000, 105, 16, 0, 3)}, {114, sats()}} {
				if i == 2 { // one spoiled on the way
					bad := garminWrap(p.id, p.data)
					bad[10]++
					m.Write(bad)
				}
				m.Write(garminWrap(p.id, p.data))
				select {
				case id := <-acks:
					if id != p.id {
						t.Error("acknowledged ", id, " not ", p.id)
					}
				case <-time.After(time.Second):
					return
				}
			}
		}
	}()
	r = Start(Auto, "")
	v := wait(t, r, "placed", func(v View) bool { return v.OK })
	if !near(v.Lat, 44.05823, 1e-7) || v.Sats != 9 || !near(v.Speed, 16, .01) || !near(v.Course, 90, .01) {
		t.Errorf("%+v", v)
	}
	r.Stop()
}
