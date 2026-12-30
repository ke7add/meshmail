package exe

import (
	"fmt"
	"io"
	"os"
	"syscall"
	"unsafe"
)

// inMemory copies the program into an anonymous file in memory and returns
// a path that runs it. The descriptor is left inheritable on purpose: the
// child opens "/proc/self/fd/N" at the moment it starts. done closes our copy.
func inMemory(path string) (string, func(), error) {
	if memfdCreate == 0 {
		return "", nil, fmt.Errorf("not supported on this kind of computer")
	}
	src, err := os.Open(path)
	if err != nil {
		return "", nil, err
	}
	defer src.Close()
	name, _ := syscall.BytePtrFromString("meshmail")
	fd, _, errno := syscall.Syscall(memfdCreate, uintptr(unsafe.Pointer(name)), 0, 0)
	if errno != 0 {
		return "", nil, errno
	}
	f := os.NewFile(fd, "memfd")
	if _, err := io.Copy(f, src); err != nil {
		f.Close()
		return "", nil, err
	}
	return fmt.Sprintf("/proc/self/fd/%d", fd), func() { f.Close() }, nil
}
