//go:build windows

package cli

import "os"

// processAlive: on Windows FindProcess opens the process, so it fails when the process is gone.
func processAlive(pid int) bool {
	p, err := os.FindProcess(pid)
	if err != nil {
		return false
	}
	_ = p.Release()
	return true
}

// processCommand is not read on Windows; the saved id is trusted (best effort).
func processCommand(int) string { return "" }

// terminateProcess ends the process. Windows has no SIGTERM for a GUI program, so this is a hard stop (best effort).
func terminateProcess(pid int, _ bool) error {
	p, err := os.FindProcess(pid)
	if err != nil {
		return err
	}
	return p.Kill()
}
