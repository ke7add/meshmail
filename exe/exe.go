// Package exe starts programs that Meshmail keeps in its own data folder:
// a newer Meshmail in an update slot, and the built-in modem.
//
// Some systems do not let anything run from that folder. Newer versions of
// systemd give a service with DynamicUser=yes its state directory mounted
// "noexec", which is how Meshmail's Linux package runs. There, starting a
// program by its path fails with "permission denied". On Linux, Start then
// loads the program into memory and runs it from there, which no mount
// option stands in the way of.
package exe

import (
	"errors"
	"io/fs"
	"os/exec"
)

// Start runs the program at path. make builds the command for the path it
// is given; it may be called a second time with a different path, and must
// set up the command afresh each time.
func Start(path string, make func(path string) *exec.Cmd) (*exec.Cmd, error) {
	c := make(path)
	err := c.Start()
	if err == nil || !errors.Is(err, fs.ErrPermission) {
		return c, err
	}
	mem, done, merr := inMemory(path)
	if merr != nil {
		return c, err // the first error is the one worth reporting
	}
	defer done()
	c = make(mem)
	if err2 := c.Start(); err2 != nil {
		return c, err
	}
	return c, nil
}
