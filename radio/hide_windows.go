package radio

import (
	"os/exec"
	"sync"
	"syscall"
	"unsafe"
)

// hide keeps the modem from opening a console window of its own.
func hide(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000} // CREATE_NO_WINDOW
}

var (
	jobOnce sync.Once
	job     uintptr
	k32     = syscall.NewLazyDLL("kernel32.dll")
)

// tie makes Windows stop the modem when Meshmail itself ends for any reason,
// so a modem is never left holding the sound card. It works through a job
// object that closes with this process. If any step fails the modem simply
// runs untied, as it would have.
func tie(cmd *exec.Cmd) {
	if cmd == nil || cmd.Process == nil {
		return
	}
	jobOnce.Do(func() {
		h, _, _ := k32.NewProc("CreateJobObjectW").Call(0, 0)
		if h == 0 {
			return
		}
		// JOBOBJECT_EXTENDED_LIMIT_INFORMATION is 144 bytes on 64-bit Windows,
		// with LimitFlags 16 bytes in. KILL_ON_JOB_CLOSE is 0x2000.
		var info [144]byte
		*(*uint32)(unsafe.Pointer(&info[16])) = 0x2000
		const extendedLimitInformation = 9
		if ok, _, _ := k32.NewProc("SetInformationJobObject").Call(h, extendedLimitInformation, uintptr(unsafe.Pointer(&info[0])), uintptr(len(info))); ok == 0 {
			syscall.CloseHandle(syscall.Handle(h))
			return
		}
		job = h
	})
	if job == 0 {
		return
	}
	const setQuota, terminate = 0x0100, 0x0001
	p, err := syscall.OpenProcess(setQuota|terminate, false, uint32(cmd.Process.Pid))
	if err != nil {
		return
	}
	k32.NewProc("AssignProcessToJobObject").Call(job, uintptr(p))
	syscall.CloseHandle(p)
}
