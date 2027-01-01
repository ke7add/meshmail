//go:build !linux && !windows

package radio

import (
	"errors"
	"io"
)

func openCat(string, int) (io.ReadWriteCloser, error) {
	return nil, errors.New("SkyHop73 can key a radio by command only on Windows and Linux.")
}
