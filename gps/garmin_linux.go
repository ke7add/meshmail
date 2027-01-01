package gps

import (
	"errors"
	"path/filepath"
	"syscall"
)

var sysUSB = "/sys/bus/usb/devices" // tests move it

const garminVendor, garminProduct = "091e", "0003"

// hasGarmin tells whether a Garmin USB receiver is plugged in.
func hasGarmin() bool {
	all, _ := filepath.Glob(filepath.Join(sysUSB, "*"))
	for _, d := range all {
		if read(d, "idVendor") == garminVendor && read(d, "idProduct") == garminProduct {
			return true
		}
	}
	return false
}

// garminTTY is its port, if the kernel has given it one.
func garminTTY() string {
	for _, p := range allPorts() {
		if p.garmin {
			return p.Path
		}
	}
	return ""
}

func (r *Receiver) garminUSB() error {
	path := garminTTY()
	if path == "" {
		return errors.New("The Garmin GPS is plugged in, but Linux needs its module for it. Type “sudo modprobe garmin_gps”, then plug it in again.")
	}
	t, err := openTTY(path, syscall.O_RDWR)
	if err != nil {
		return err
	}
	l := &ttyLink{p: t}
	defer l.Close()
	if err := t.Speed(9600); err != nil { // no wire, so any will do, but it makes the port raw
		return errors.New("The port of the Garmin GPS does not work.")
	}
	return r.garmin(l, false)
}

func (t *tty) Write(b []byte) (int, error) { return syscall.Write(t.fd, b) }

// GarminReport says what Linux makes of a receiver that is plugged in.
func GarminReport() []string {
	if !hasGarmin() {
		return []string{"No Garmin USB GPS is plugged in."}
	}
	if p := garminTTY(); p != "" {
		return []string{"Garmin USB GPS on " + p}
	}
	return []string{"Garmin USB GPS, without its module garmin_gps"}
}
