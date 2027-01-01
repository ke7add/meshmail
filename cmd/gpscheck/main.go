// Gpscheck shows what a Garmin USB receiver says, without a station. It opens
// that receiver and nothing else: no serial port, no sound card, no network.
package main

import (
	"fmt"
	"os"
	"os/signal"
	"strings"
	"time"

	"meshmail/gps"
)

func main() {
	fmt.Println("SkyHop73 GPS check 2, for Garmin USB receivers such as the GPS 18x USB")
	fmt.Println("It only reads the GPS. Nothing is sent anywhere or saved.")
	fmt.Println("Close this window, or press Ctrl+C, to stop.")
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt)
	// The first steps, and then only now and then, so the window stays readable.
	steps := 0
	gps.Trace = func(s string) {
		if steps++; steps <= 60 || steps%200 == 0 {
			fmt.Println("   ", time.Now().Format("15:04:05"), s)
		}
	}
	r := gps.Start(gps.Garmin, "")
	last, found := "", ""
	tick := time.NewTicker(time.Second)
	for {
		if f := strings.Join(gps.GarminReport(), "\n  "); f != found {
			found = f
			fmt.Printf("\nWhat this computer says:\n  %s\n\n", f)
		}
		v := r.View()
		s := v.Status
		if v.OK {
			s = fmt.Sprintf("WORKING. %.5f, %.5f, %d satellites", v.Lat, v.Lon, v.Sats)
			if v.Speed >= 1.4 {
				s += fmt.Sprintf(", %.0f mph", v.Speed*2.237)
			}
		}
		if s != last {
			last = s
			fmt.Println(time.Now().Format("15:04:05"), s)
		}
		select {
		case <-stop:
			r.Stop()
			return
		case <-tick.C:
		}
	}
}
