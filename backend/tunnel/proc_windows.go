//go:build windows

package tunnel

import (
	"os"
	"os/exec"
)

func setProcAttr(*exec.Cmd) {}

// shortcut: Windows has no process groups here, so only the helper itself is ended; use a job object if a helper leaves children behind.
func killGroup(p *os.Process, _ bool) { _ = p.Kill() }
