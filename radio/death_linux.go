package radio

import (
	"os/exec"
	"syscall"
)

func setDeath(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL} }
