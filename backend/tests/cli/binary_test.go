package cli_test

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"
)

// TestBinaryCtrlCCancelsARunningQuery builds the real binary, starts a slow SQLite query and sends SIGINT.
// The command must stop quickly with exit code 6 and a CANCELLED error, not hang or die from the signal.
func TestBinaryCtrlCCancelsARunningQuery(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("SIGINT is not delivered the same way on Windows")
	}
	if testing.Short() {
		t.Skip("builds the binary")
	}
	tmp := t.TempDir()
	bin := filepath.Join(tmp, "dbview")
	if out, err := exec.Command("go", "build", "-o", bin, "github.com/codecollab-co/dbview/cmd/dbview").CombinedOutput(); err != nil { //nolint:gosec // fixed arguments
		t.Fatalf("build: %v\n%s", err, out)
	}
	home := filepath.Join(tmp, "home")
	file := filepath.Join(tmp, "slow.db")
	makeSQLiteFile(t, file)
	env := append(os.Environ(), "HOME="+home, "USERPROFILE="+home, "XDG_CONFIG_HOME="+filepath.Join(home, "cfg"), "XDG_DATA_HOME="+filepath.Join(home, "data"))
	runBin := func(args ...string) (*exec.Cmd, *bytes.Buffer, *bytes.Buffer) {
		cmd := exec.Command(bin, args...) //nolint:gosec // the binary this test just built
		cmd.Env = env
		var out, errb bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &errb
		return cmd, &out, &errb
	}
	setup, so, se := runBin("connections", "create", "--name", "slow", "--type", "sqlite", "--database", file, "--headless")
	if err := setup.Run(); err != nil {
		t.Fatalf("create: %v\n%s%s", err, so, se)
	}

	// A recursive count that takes far longer than the test waits.
	const slow = "WITH RECURSIVE c(x) AS (SELECT 1 UNION ALL SELECT x+1 FROM c WHERE x < 2000000000) SELECT count(*) FROM c"
	cmd, out, errb := runBin("sql", "query", "slow", "--sql", slow, "--json", "--headless")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	time.Sleep(1500 * time.Millisecond)
	if err := cmd.Process.Signal(syscall.SIGINT); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { _ = cmd.Wait(); close(done) }() // the exit code is checked below
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		_ = cmd.Process.Kill()
		t.Fatalf("the command did not stop after Ctrl-C\n%s%s", out, errb)
	}
	if code := cmd.ProcessState.ExitCode(); code != 6 {
		t.Fatalf("exit %d, want 6\nstdout: %s\nstderr: %s", code, out, errb)
	}
	if !strings.Contains(out.String(), `"code":"CANCELLED"`) {
		t.Fatalf("stdout: %s", out)
	}
}
