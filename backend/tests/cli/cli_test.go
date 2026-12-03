package cli_test

import (
	"bytes"
	"context"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/codecollab-co/dbview/internal/buildinfo"
	"github.com/codecollab-co/dbview/internal/cli"
)

var update = flag.Bool("update", false, "rewrite golden files")

type fixedIDs struct{}

func (fixedIDs) New() string { return "00000000-0000-7000-8000-000000000001" }

// run executes the CLI with a fake environment: fixed ids, a clock that moves
// 12 ms per reading, and a fixed platform, so output is reproducible.
func run(t *testing.T, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	return runWith(t, nil, "", args...)
}

// runWith is run with services (nil for none) and standard input.
func runWith(t *testing.T, svc *cli.Services, stdin string, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	buildinfo.Version, buildinfo.Commit, buildinfo.Date = "1.2.3", "abc123def456", "2026-12-02T00:00:00Z"

	base := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	var calls int
	now := func() time.Time { calls++; return base.Add(time.Duration(calls-1) * 12 * time.Millisecond) }

	var out, errb bytes.Buffer
	env := cli.Env{
		In: strings.NewReader(stdin), Out: &out, Err: &errb, Now: now, IDs: fixedIDs{},
		OS: "testos", Arch: "testarch", GoVer: "go-test",
	}
	if svc != nil {
		env.Open = func(context.Context) (*cli.Services, func() error, error) {
			return svc, func() error { return nil }, nil
		}
	}
	code = cli.Execute(context.Background(), args, env)
	return out.String(), errb.String(), code
}

func golden(t *testing.T, name, got string) {
	t.Helper()
	path := filepath.Join("testdata", name+".golden")
	if *update {
		if err := os.WriteFile(path, []byte(got), 0o600); err != nil { //nolint:gosec // golden path built from a test name
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path) //nolint:gosec // path is built from a test-controlled name
	if err != nil {
		t.Fatalf("missing golden file %s (run with -update): %v", path, err)
	}
	if string(want) != got {
		t.Fatalf("output differs from %s\n--- got ---\n%s\n--- want ---\n%s", path, got, want)
	}
}

func TestJSONOutputAndExitCodes(t *testing.T) {
	cases := []struct {
		name     string
		args     []string
		wantCode int
	}{
		{"version_json", []string{"version", "--json"}, 0},
		{"status_json", []string{"status", "--json"}, 0},
		{"unknown_command_json", []string{"frobnicate", "--json"}, 2},
		{"unknown_flag_json", []string{"version", "--nope", "--json"}, 2},
		{"extra_arg_json", []string{"status", "extra", "--json"}, 2},
		{"completions_bad_shell_json", []string{"completions", "tcsh", "--json"}, 2},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stdout, stderr, code := run(t, tc.args...)
			if code != tc.wantCode {
				t.Fatalf("exit code %d, want %d\nstdout: %s\nstderr: %s", code, tc.wantCode, stdout, stderr)
			}
			if stderr != "" && tc.wantCode == 0 {
				t.Fatalf("stderr must be empty on success in --json mode, got %q", stderr)
			}
			golden(t, tc.name, stdout)
		})
	}
}

func TestHumanOutput(t *testing.T) {
	stdout, stderr, code := run(t, "version")
	if code != 0 || stderr != "" {
		t.Fatalf("code %d stderr %q", code, stderr)
	}
	golden(t, "version_human", stdout)

	stdout, stderr, code = run(t, "status")
	if code != 0 || stderr != "" {
		t.Fatalf("code %d stderr %q", code, stderr)
	}
	golden(t, "status_human", stdout)
}

func TestHumanErrorGoesToStderrOnly(t *testing.T) {
	stdout, stderr, code := run(t, "frobnicate")
	if code != 2 {
		t.Fatalf("exit code %d, want 2", code)
	}
	if stdout != "" {
		t.Fatalf("stdout must stay empty on error, got %q", stdout)
	}
	if !strings.Contains(stderr, "INVALID_ARGUMENT") {
		t.Fatalf("stderr should name the code, got %q", stderr)
	}
}

func TestEveryJSONErrorIsOneDocument(t *testing.T) {
	stdout, _, _ := run(t, "frobnicate", "--json")
	if strings.Count(stdout, `"ok"`) != 1 {
		t.Fatalf("expected exactly one envelope, got %s", stdout)
	}
}

func TestCompletionsScripts(t *testing.T) {
	for _, shell := range []string{"bash", "zsh", "fish", "powershell"} {
		stdout, _, code := run(t, "completions", shell)
		if code != 0 || !strings.Contains(stdout, "dbview") {
			t.Errorf("%s: code %d, output length %d", shell, code, len(stdout))
		}
	}
}
