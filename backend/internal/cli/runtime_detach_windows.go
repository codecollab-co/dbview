//go:build windows

package cli

import (
	"os/exec"
	"syscall"
)

// detach starts the child without a console and outside this process group.
func detach(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: 0x00000200 | 0x00000008} // CREATE_NEW_PROCESS_GROUP | DETACHED_PROCESS
}
