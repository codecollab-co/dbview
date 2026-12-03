package cli_test

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/internal/cli"
	"github.com/codecollab-co/dbview/internal/testkit"
)

func TestCompletionsForEveryShell(t *testing.T) {
	marks := map[string]string{"bash": "complete -o default", "zsh": "#compdef dbview", "fish": "complete -c dbview", "powershell": "Register-ArgumentCompleter"}
	for shell, mark := range marks {
		out, stderr, code := run(t, "completions", shell)
		if code != 0 || stderr != "" || !strings.Contains(out, mark) {
			t.Errorf("%s: exit %d, stderr %q, missing %q", shell, code, stderr, mark)
		}
	}
	// The scripts ask the program for candidates at run time, so check what it answers.
	out, errOut, code := run(t, "__complete", "")
	for _, cmd := range []string{"connections", "queries", "settings", "skill", "meta", "sql", "logs", "completions"} {
		if !strings.Contains(out+errOut, cmd+"\t") {
			t.Errorf("completion candidates (exit %d) miss %q:\n%s%s", code, cmd, out, errOut)
		}
	}
	// The script is raw text even when --json is on the line; only errors are JSON.
	if out, _, code := run(t, "completions", "bash", "--json"); code != 0 || strings.HasPrefix(strings.TrimSpace(out), "{") {
		t.Fatalf("completions with --json: exit %d, %.40s", code, out)
	}
}

func TestExitCodes(t *testing.T) {
	w := newFakeWorld(t)
	w.step(t, 0, "wrong", "connections", "create", "--name", "badpw", "--host", "h", "--password-stdin")
	w.drv.Results["SELECT slow"] = testkit.Result{Columns: []domain.Column{{Position: 1, Name: "n"}}, WaitForCancel: true}
	w.drv.Results["SELECT boom"] = testkit.Result{Err: nil}
	w.step(t, 0, "", "connections", "update", "main", "--mode", "ask", "--yes")
	cases := []struct {
		name string
		code int
		args []string
	}{
		{"ok", 0, []string{"version"}},
		{"duplicate name is a conflict", 1, []string{"connections", "create", "--name", "MAIN", "--host", "h"}},
		{"bad flag value", 2, []string{"sql", "query", "main", "--sql", "SELECT 1", "--format", "xml"}},
		{"unknown command", 2, []string{"nope"}},
		{"missing argument", 2, []string{"connections", "get"}},
		{"authentication failure", 3, []string{"connections", "test", "badpw"}},
		{"approval needed", 4, []string{"sql", "query", "main", "--sql", "DELETE FROM orders"}},
		{"deletion needs yes", 4, []string{"connections", "delete", "main"}},
		{"unknown connection", 5, []string{"meta", "databases", "ghost"}},
		{"statement timeout", 6, []string{"sql", "query", "main", "--sql", "SELECT slow", "--timeout", "30ms"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w.step(t, tc.code, "", append(tc.args, "--json")...)
		})
	}
}

func TestCtrlCCancelsTheStatementAndIsLogged(t *testing.T) {
	w := newFakeWorld(t)
	w.drv.Results["SELECT slow"] = testkit.Result{Columns: []domain.Column{{Position: 1, Name: "n"}}, WaitForCancel: true}

	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(50*time.Millisecond, cancel) // what the signal handler does on Ctrl-C
	var out, errb bytes.Buffer
	n := 0
	code := cli.Execute(ctx, []string{"sql", "query", "main", "--sql", "SELECT slow", "--json"}, cli.Env{
		In: strings.NewReader(""), Out: &out, Err: &errb, IDs: fixedIDs{}, OS: "x", Arch: "y", GoVer: "z",
		Now: func() time.Time { n++; return time.Date(2026, 12, 2, 10, 0, n, 0, time.UTC) },
		Open: func(context.Context) (*cli.Services, func() error, error) {
			return w.svc, func() error { return nil }, nil
		},
	})
	if code != 6 || !strings.Contains(out.String(), `"code":"CANCELLED"`) {
		t.Fatalf("exit %d\n%s%s", code, out.String(), errb.String())
	}
	if hist := w.step(t, 0, "", "history", "list", "--json"); !strings.Contains(hist, `"status":"cancelled"`) {
		t.Fatalf("a cancelled statement must be in the history:\n%s", hist)
	}
}

func TestLogsAreRecordedWithoutArgumentsAndShown(t *testing.T) {
	home := t.TempDir()
	homeRun(t, home, 0, "version")
	homeRun(t, home, 2, "sql", "query", "ghost", "--sql", "SELECT secret_marker_value FROM t", "--password", "hunter2")
	log, err := readFile(filepath.Join(home, ".dbview", "logs", "cli.log"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(log)
	if !strings.Contains(text, "exit=0 dbview version") || !strings.Contains(text, "exit=2 dbview sql query INVALID_ARGUMENT") ||
		strings.Contains(text, "secret_marker_value") || strings.Contains(text, "hunter2") || strings.Contains(text, "ghost") {
		t.Fatalf("log:\n%s", text)
	}

	out := homeRun(t, home, 0, "logs")
	if strings.Count(out, "\n") != 2 || strings.Contains(out, "dbview logs") {
		t.Fatalf("logs prints the lines and does not log itself:\n%s", out)
	}
	if one := homeRun(t, home, 0, "logs", "-n", "1"); strings.Count(one, "\n") != 1 || !strings.Contains(one, "sql query") {
		t.Fatalf("-n 1: %q", one)
	}
	// --json does not change a raw-text command.
	if raw := homeRun(t, home, 0, "logs", "--json"); strings.HasPrefix(raw, "{") {
		t.Fatalf("logs is never JSON: %s", raw)
	}
	homeRun(t, home, 5, "logs", "app")
	homeRun(t, home, 2, "logs", "nope")
	homeRun(t, home, 2, "logs", "-n", "0")
}

func TestLogsFollowPrintsNewLinesUntilInterrupted(t *testing.T) {
	home := t.TempDir()
	homeRun(t, home, 0, "version")
	path := filepath.Join(home, ".dbview", "logs", "cli.log")

	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()
	var mu sync.Mutex
	var out bytes.Buffer
	go func() {
		time.Sleep(400 * time.Millisecond)
		f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o600) //nolint:gosec // test path
		if err == nil {
			_, _ = f.WriteString("2026-12-02T10:00:00Z exit=0 dbview appended-line\n")
			_ = f.Close()
		}
	}()
	code := cli.Execute(ctx, []string{"logs", "--follow"}, cli.Env{
		Out: lockedWriter{&mu, &out}, Err: &bytes.Buffer{}, IDs: fixedIDs{}, Now: time.Now, Home: filepath.Join(home, ".dbview"),
	})
	mu.Lock()
	defer mu.Unlock()
	if code != 0 || !strings.Contains(out.String(), "dbview version") || !strings.Contains(out.String(), "appended-line") {
		t.Fatalf("exit %d\n%s", code, out.String())
	}
}

type lockedWriter struct {
	mu *sync.Mutex
	w  *bytes.Buffer
}

func (l lockedWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.w.Write(p)
}

func TestLogRotates(t *testing.T) {
	home := t.TempDir()
	path := filepath.Join(home, ".dbview", "logs", "cli.log")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, bytes.Repeat([]byte("old line\n"), 130_000), 0o600); err != nil { // just over 1 MiB
		t.Fatal(err)
	}
	homeRun(t, home, 0, "version")
	if _, err := os.Stat(path + ".1"); err != nil {
		t.Fatal("a log over 1 MiB must move to cli.log.1")
	}
	b, _ := readFile(path)
	if strings.Count(string(b), "\n") != 1 {
		t.Fatalf("the new log has only the new line: %d lines", strings.Count(string(b), "\n"))
	}
}

func TestNoCommandPrintsAPasswordOrLogsIt(t *testing.T) {
	const pw = "s3cr3t-sentinel-pw"
	home := t.TempDir()
	w := newFakeWorld(t)
	w.drv.Password = pw
	var all strings.Builder
	runIt := func(code int, stdin string, args ...string) {
		t.Helper()
		var out, errb bytes.Buffer
		n := 0
		got := cli.Execute(context.Background(), args, cli.Env{
			In: strings.NewReader(stdin), Out: &out, Err: &errb, IDs: fixedIDs{}, OS: "x", Arch: "y", GoVer: "z", Home: filepath.Join(home, ".dbview"),
			Now: func() time.Time { n++; return time.Date(2026, 12, 2, 10, 0, n, 0, time.UTC) },
			Open: func(context.Context) (*cli.Services, func() error, error) {
				return w.svc, func() error { return nil }, nil
			},
		})
		if got != code {
			t.Fatalf("%v: exit %d, want %d\n%s%s", args, got, code, out.String(), errb.String())
		}
		all.WriteString(out.String() + errb.String())
	}
	runIt(0, pw, "connections", "create", "--name", "pwtest", "--host", "h", "--password-stdin", "--json")
	runIt(0, "", "connections", "list", "--json")
	runIt(0, "", "connections", "get", "pwtest", "--json")
	runIt(0, "", "connections", "test", "pwtest", "--json")
	runIt(3, "wrong-"+pw, "connections", "test", "--host", "h", "--password-stdin", "--json")
	runIt(0, pw, "connections", "test", "--host", "h", "--password-stdin")
	runIt(0, "", "connections", "export")
	runIt(0, "", "connections", "update", "pwtest", "--dry-run", "--json")
	runIt(0, "", "history", "list", "--json")
	runIt(0, "", "status", "--json")
	runIt(0, "", "logs")
	if strings.Contains(all.String(), pw) {
		t.Fatalf("the password appears in output")
	}
	b, _ := readFile(filepath.Join(home, ".dbview", "logs", "cli.log"))
	if strings.Contains(string(b), pw) || len(b) == 0 {
		t.Fatalf("log: %q", b)
	}
	// Validate that stdout stays one JSON document in --json mode, even for failures with data.
	stdout, _, code := runWith(t, w.svc, "wrong", "connections", "test", "--host", "h", "--password-stdin", "--json")
	var env map[string]any
	if code != 3 || json.Unmarshal([]byte(stdout), &env) != nil {
		t.Fatalf("exit %d: %s", code, stdout)
	}
}

// readFile reads a file in a test's temporary folder.
func readFile(path string) ([]byte, error) { return os.ReadFile(path) } //nolint:gosec // test paths

func TestDashVIsVersion(t *testing.T) {
	want, _, _ := run(t, "version")
	for _, flag := range []string{"-v", "--version"} {
		if got, _, code := run(t, flag); code != 0 || got != want {
			t.Errorf("%s: exit %d, %q != %q", flag, code, got, want)
		}
	}
	if got, _, code := run(t, "-v", "--json"); code != 0 || !strings.Contains(got, `"ok":true`) {
		t.Errorf("-v --json: exit %d %s", code, got)
	}
}
