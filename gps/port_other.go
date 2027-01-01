//go:build !linux && !windows

package gps

import "errors"

const hasLocation = false

var errOther = errors.New("SkyHop73 can read a GPS only on Windows and Linux.")

func (r *Receiver) location() error       { return errOther }
func allPorts() []Port                    { return nil }
func goodPort(string) bool                { return false }
func openPort(string) (serialPort, error) { return nil, errOther }

// SamePort tells whether two names mean one port.
func SamePort(a, b string) bool { return a != "" && a == b }

func hasGarmin() bool                { return false }
func (r *Receiver) garminUSB() error { return errOther }

// GarminReport says what the system makes of a receiver that is plugged in.
func GarminReport() []string { return nil }
