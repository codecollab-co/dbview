//go:build !windows

package tunnel

import (
	"os"
	"os/exec"
	"syscall"
)

// setProcAttr puts the helper in its own process group so Stop reaches its children.
func setProcAttr(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} }

func killGroup(p *os.Process, hard bool) {
	sig := syscall.SIGTERM
	if hard {
		sig = syscall.SIGKILL
	}
	_ = syscall.Kill(-p.Pid, sig)
}
