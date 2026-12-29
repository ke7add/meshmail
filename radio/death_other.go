//go:build !windows && !linux

package radio

import "os/exec"

func setDeath(cmd *exec.Cmd) {}
