//go:build !windows

package radio

import "os/exec"

// hide: nothing to hide here, but the modem is told to stop if Meshmail dies.
func hide(cmd *exec.Cmd) { setDeath(cmd) }

// tie is done by hide on these systems, before the modem starts.
func tie(cmd *exec.Cmd) {}
