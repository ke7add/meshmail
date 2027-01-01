package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"
)

// How patient a download is. There is no limit on the whole of it, because a
// slow connection may need an hour, only on how long nothing at all comes.
var (
	stillFor  = 45 * time.Second // a connection silent for this long is given up
	stallWait = 5 * time.Second  // before the first new try, longer before each further one
)

const stallTries = 8 // new tries in a row that bring nothing

// watched ends a connection that has gone silent.
type watched struct {
	io.ReadCloser
	t    *time.Timer
	stop context.CancelFunc
}

func (w *watched) Read(b []byte) (int, error) {
	n, err := w.ReadCloser.Read(b)
	w.t.Reset(stillFor)
	return n, err
}

func (w *watched) Close() error { w.t.Stop(); w.stop(); return w.ReadCloser.Close() }

// download reads one file of a release. When the connection drops it carries
// on from where it was. What arrives is checked afterwards, as a whole,
// against the signed list, so it does not matter how the pieces came.
type download struct {
	u          *Updater
	base, name string
	size, at   int64
	body       io.ReadCloser
	fails      int
}

func (d *download) Read(b []byte) (int, error) {
	for {
		if d.at >= d.size {
			return 0, io.EOF
		}
		var err error
		if d.body == nil {
			d.body, err = d.u.getFrom(d.base, d.name, d.at)
			var lost unreachable
			if err != nil && (!errors.As(err, &lost) || d.at == 0 && d.fails == 0) {
				return 0, err // the site answered, and said no; or there is no connection to begin with
			}
		}
		if d.body != nil {
			var n int
			n, err = d.body.Read(b[:min(int64(len(b)), d.size-d.at)])
			if n > 0 {
				d.at += int64(n)
				d.fails = 0
				d.u.change(func(v *UpdateView) { v.Got, v.Size = d.at, d.size })
				return n, nil
			}
			if err == nil {
				continue
			}
			d.Close()
		}
		if d.fails++; d.fails > stallTries {
			return 0, fmt.Errorf("The download stopped at %.1f of %.1f MB, and the release site could not be reached again. Check the internet connection, then try again. You can also install from a file.", float64(d.at)/1e6, float64(d.size)/1e6)
		}
		time.Sleep(time.Duration(d.fails) * stallWait)
	}
}

func (d *download) Close() error {
	if d.body != nil {
		d.body.Close()
		d.body = nil
	}
	return nil
}
