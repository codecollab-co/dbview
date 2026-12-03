//go:build unix

package cli

import (
	"errors"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
)

// processAlive reports whether a process with this id exists (a process of another user counts: EPERM).
func processAlive(pid int) bool {
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}

// processCommand returns the command line of a process, or "" when it cannot be read. It guards against a
// recycled process id: the saved id must still belong to the program that was started.
func processCommand(pid int) string {
	out, err := exec.Command("ps", "-p", strconv.Itoa(pid), "-o", "command=").Output() //nolint:gosec // fixed program, numeric argument
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// terminateProcess asks the process to end (SIGTERM, which the app handles as a graceful shutdown); force kills it.
// The app runs in its own session (see detach), so its process id is also its group id: a kill reaches the helpers
// it started, which would otherwise stay behind.
func terminateProcess(pid int, force bool) error {
	sig := syscall.SIGTERM
	if force {
		sig = syscall.SIGKILL
	}
	if err := syscall.Kill(-pid, sig); err == nil {
		return nil
	}
	p, err := os.FindProcess(pid)
	if err != nil {
		return err
	}
	return p.Signal(sig)
}
