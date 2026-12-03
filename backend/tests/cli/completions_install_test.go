package cli_test

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/codecollab-co/dbview/internal/cli"
)

func runUser(t *testing.T, userHome, stdin string, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	var out, errb bytes.Buffer
	code = cli.Execute(context.Background(), args, cli.Env{
		In: strings.NewReader(stdin), Out: &out, Err: &errb, IDs: fixedIDs{}, UserHome: userHome, Now: time.Now,
	})
	return out.String(), errb.String(), code
}

func TestCompletionsPrintPathWritesNothing(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", "")
	t.Setenv("XDG_CONFIG_HOME", "")
	home := t.TempDir()
	want := map[string]string{
		"bash":       filepath.Join(home, ".local/share/bash-completion/completions/dbview"),
		"zsh":        filepath.Join(home, ".zfunc/_dbview"),
		"fish":       filepath.Join(home, ".config/fish/completions/dbview.fish"),
		"powershell": filepath.Join(home, ".config/dbview/completions/dbview.ps1"),
	}
	for shell, path := range want {
		out, _, code := runUser(t, home, "", "completions", shell, "--print-path")
		if code != 0 || strings.TrimSpace(out) != path {
			t.Errorf("%s: code %d, path %q, want %q", shell, code, out, path)
		}
	}
	if entries, _ := os.ReadDir(home); len(entries) != 0 {
		t.Fatalf("--print-path wrote files: %v", entries)
	}
	t.Setenv("SHELL", "/bin/zsh") // no argument: the shell comes from $SHELL
	if out, _, _ := runUser(t, home, "", "completions", "--print-path"); strings.TrimSpace(out) != want["zsh"] {
		t.Fatalf("default shell: %q", out)
	}
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, "xdg"))
	if out, _, _ := runUser(t, home, "", "completions", "bash", "--print-path"); !strings.HasPrefix(out, filepath.Join(home, "xdg")) {
		t.Fatalf("XDG_DATA_HOME ignored: %q", out)
	}
}

func TestCompletionsInstallAsksFirstAndNeverTouchesProfiles(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", "")
	t.Setenv("XDG_CONFIG_HOME", "")
	home := t.TempDir()
	zshrc := filepath.Join(home, ".zshrc")
	if err := os.WriteFile(zshrc, []byte("# mine\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(home, ".zfunc", "_dbview")

	// no: nothing is written, exit 4
	_, errOut, code := runUser(t, home, "n\n", "completions", "zsh", "--install")
	if code != 4 || !strings.Contains(errOut, target) || !strings.Contains(errOut, "[y/N]") {
		t.Fatalf("answer no: code %d stderr %q", code, errOut)
	}
	if _, err := os.Stat(target); err == nil {
		t.Fatal("the script was written after a no")
	}
	// no input at all (a script, a pipe): also refused
	if _, _, code := runUser(t, home, "", "completions", "zsh", "--install"); code != 4 {
		t.Fatalf("no answer: code %d, want 4", code)
	}
	// --json never prompts
	out, _, code := runUser(t, home, "y\n", "completions", "zsh", "--install", "--json")
	if _, ec := envData(t, out); code != 4 || ec != "NEEDS_APPROVAL" {
		t.Fatalf("--json without --yes: %d %s", code, out)
	}

	// yes
	out, errOut, code = runUser(t, home, "y\n", "completions", "zsh", "--install")
	if code != 0 || !strings.Contains(errOut, target) || !strings.Contains(out, "fpath=(") {
		t.Fatalf("answer yes: code %d stdout %q stderr %q", code, out, errOut)
	}
	if b, err := readFile(target); err != nil || !strings.Contains(string(b), "dbview") {
		t.Fatalf("script not written: %v", err)
	}
	// again with --yes: unchanged
	out, _, code = runUser(t, home, "", "completions", "zsh", "--install", "--yes", "--json")
	if d, _ := envData(t, out); code != 0 || d["unchanged"] != true || d["path"] != target {
		t.Fatalf("second install: %d %s", code, out)
	}
	if b, _ := readFile(zshrc); string(b) != "# mine\n" {
		t.Fatalf("the shell profile was edited: %q", b)
	}
}

func TestCompletionsInstallEveryShellAndBadUse(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", "")
	t.Setenv("XDG_CONFIG_HOME", "")
	home := t.TempDir()
	for _, shell := range []string{"bash", "fish", "powershell"} {
		out, _, code := runUser(t, home, "", "completions", shell, "--install", "--yes", "--json")
		d, _ := envData(t, out)
		path, _ := d["path"].(string)
		if b, err := readFile(path); code != 0 || err != nil || len(b) < 100 {
			t.Errorf("%s: code %d, err %v, %s", shell, code, err, out)
		}
	}
	if _, _, code := runUser(t, home, "", "completions", "zsh", "--install", "--print-path"); code != 2 {
		t.Fatalf("both flags: %d, want 2", code)
	}
	if _, _, code := runUser(t, "", "", "completions", "bash", "--install", "--yes"); code != 1 {
		t.Fatalf("no home folder: %d, want 1", code)
	}
	if _, _, code := runUser(t, home, "", "completions", "tcsh", "--print-path"); code != 2 {
		t.Fatalf("unknown shell: %d, want 2", code)
	}
}
