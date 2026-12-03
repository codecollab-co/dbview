package cli_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/codecollab-co/dbview/internal/cli"
)

// homeRun runs the CLI with a temporary user home, so skill commands touch nothing real.
func homeRun(t *testing.T, home string, wantCode int, args ...string) string {
	t.Helper()
	var out, errb bytes.Buffer
	n := 0
	env := cli.Env{
		In: strings.NewReader(""), Out: &out, Err: &errb, IDs: fixedIDs{}, OS: "testos", Arch: "testarch", GoVer: "go-test",
		Now:      func() time.Time { n++; return time.Date(2026, 12, 2, 10, 0, n, 0, time.UTC) },
		UserHome: home, Home: filepath.Join(home, ".dbview"),
	}
	code := cli.Execute(context.Background(), args, env)
	if code != wantCode {
		t.Fatalf("%v: exit %d, want %d\nstdout: %s\nstderr: %s", args, code, wantCode, out.String(), errb.String())
	}
	return out.String() + errb.String()
}

type skillOut struct {
	OK    bool
	Data  struct{ Status, TargetPath, BackupPath string }
	Error struct{ Code, NextAction string }
}

func skillJSON(t *testing.T, home string, wantCode int, args ...string) skillOut {
	t.Helper()
	var o skillOut
	if err := json.Unmarshal([]byte(homeRun(t, home, wantCode, append(args, "--json")...)), &o); err != nil {
		t.Fatal(err)
	}
	return o
}

func TestSkillBundleMatchesTheSourceFolder(t *testing.T) {
	// The embedded copy under internal/cli/skillbundle must equal skill/dbview; `go generate ./internal/cli` refreshes it.
	src, copyDir := filepath.Join("..", "..", "..", "skill", "dbview"), filepath.Join("..", "..", "internal", "cli", "skillbundle")
	read := func(root string) map[string]string {
		out := map[string]string{}
		err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			b, err := readFile(p)
			rel, _ := filepath.Rel(root, p)
			out[filepath.ToSlash(rel)] = string(b)
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	a, b := read(src), read(copyDir)
	if len(a) == 0 || len(a) != len(b) {
		t.Fatalf("skill/dbview has %d files, the bundle %d: run `go generate ./internal/cli`", len(a), len(b))
	}
	for rel, text := range a {
		if b[rel] != text {
			t.Fatalf("%s differs: run `go generate ./internal/cli`", rel)
		}
	}
}

func TestSkillInstallUpdateUninstallForBothClients(t *testing.T) {
	home := t.TempDir()
	for _, client := range []string{"claude-code", "codex"} {
		args := []string{"skill", "install", "--client", client}
		dry := skillJSON(t, home, 0, append(args, "--dry-run")...)
		target := dry.Data.TargetPath
		want := map[string]string{"claude-code": ".claude", "codex": ".codex"}[client]
		if !strings.HasPrefix(target, filepath.Join(home, want, "skills", "dbview")) || dry.Data.Status != "installed" {
			t.Fatalf("%s dry run: %+v", client, dry)
		}
		if _, err := os.Stat(target); err == nil {
			t.Fatal("a dry run wrote files")
		}

		if got := skillJSON(t, home, 0, args...); got.Data.Status != "installed" {
			t.Fatalf("%+v", got)
		}
		for _, f := range []string{"SKILL.md", "references/commands.md", "references/json-output.md", "references/safety.md", "references/troubleshooting.md", ".dbview-skill.json"} {
			if _, err := os.Stat(filepath.Join(target, f)); err != nil {
				t.Errorf("%s: %v", client, err)
			}
		}
		raw, _ := readFile(filepath.Join(target, ".dbview-skill.json"))
		if !strings.Contains(string(raw), `"managedBy": "dbview"`) || !strings.Contains(string(raw), `"skillVersion": "0.3.0"`) {
			t.Fatalf("manifest: %s", raw)
		}
		if fi, _ := os.Stat(target); fi.Mode().Perm() != 0o755 {
			t.Errorf("the skill folder is %v; clients must be able to read it", fi.Mode().Perm())
		}

		if got := skillJSON(t, home, 0, args...); got.Data.Status != "unchanged" { // same bundle: idempotent
			t.Fatalf("second install: %+v", got)
		}
		if got := skillJSON(t, home, 0, "skill", "update", "--client", client); got.Data.Status != "unchanged" {
			t.Fatalf("update of a current skill: %+v", got)
		}
		// Staleness: an older manifest means the files differ from this build, so update replaces them.
		old := strings.Replace(string(raw), `"skillVersion": "0.3.0"`, `"skillVersion": "0.0.1"`, 1)
		old = strings.NewReplacer(`"SKILL.md": "`, `"SKILL.md": "0`).Replace(old)
		_ = os.WriteFile(filepath.Join(target, ".dbview-skill.json"), []byte(old), 0o644) //nolint:gosec // test file
		st := homeRun(t, home, 0, "skill", "status", "--json")
		if !strings.Contains(st, `"state":"modified"`) {
			t.Fatalf("a manifest that no longer matches the files means modified: %s", st)
		}
		if got := skillJSON(t, home, 1, "skill", "update", "--client", client); got.Error.Code != "CONFLICT" {
			t.Fatalf("update over edits must conflict: %+v", got)
		}
		_ = os.WriteFile(filepath.Join(target, ".dbview-skill.json"), raw, 0o644) //nolint:gosec // test file

		if got := skillJSON(t, home, 0, "skill", "uninstall", "--client", client); got.Data.Status != "removed" {
			t.Fatalf("%+v", got)
		}
		if _, err := os.Stat(target); err == nil {
			t.Fatal("uninstall left the folder")
		}
		if got := skillJSON(t, home, 5, "skill", "uninstall", "--client", client); got.Error.Code != "NOT_FOUND" {
			t.Fatalf("%+v", got)
		}
		if got := skillJSON(t, home, 5, "skill", "update", "--client", client); got.Error.Code != "NOT_FOUND" {
			t.Fatalf("%+v", got)
		}
	}
}

func TestSkillRefusesFolderItDidNotCreate(t *testing.T) {
	home := t.TempDir()
	target := filepath.Join(home, ".claude", "skills", "dbview")
	if err := os.MkdirAll(target, 0o750); err != nil {
		t.Fatal(err)
	}
	mine := filepath.Join(target, "my-notes.md")
	if err := os.WriteFile(mine, []byte("keep me"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, op := range []string{"install", "update", "uninstall"} {
		got := skillJSON(t, home, 1, "skill", op, "--client", "claude-code")
		if got.Error.Code != "CONFLICT" {
			t.Fatalf("%s: %+v", op, got)
		}
	}
	if b, err := readFile(mine); err != nil || string(b) != "keep me" {
		t.Fatal("a foreign file was touched")
	}
	// --force alone is not enough; with --yes the old folder is moved aside, never deleted.
	if got := skillJSON(t, home, 4, "skill", "install", "--client", "claude-code", "--force"); got.Error.Code != "NEEDS_APPROVAL" {
		t.Fatalf("%+v", got)
	}
	if got := skillJSON(t, home, 0, "skill", "install", "--client", "claude-code", "--force", "--yes", "--dry-run"); got.Data.Status != "installed" {
		t.Fatalf("%+v", got)
	}
	got := skillJSON(t, home, 0, "skill", "install", "--client", "claude-code", "--force", "--yes")
	if got.Data.Status != "installed" || got.Data.BackupPath == "" {
		t.Fatalf("%+v", got)
	}
	if b, err := readFile(filepath.Join(got.Data.BackupPath, "my-notes.md")); err != nil || string(b) != "keep me" {
		t.Fatalf("the old folder must be kept: %v", err)
	}
	// A symlink at the target is foreign too.
	link := filepath.Join(home, "skills-elsewhere")
	if err := os.MkdirAll(filepath.Join(home, ".codex", "skills"), 0o750); err != nil {
		t.Fatal(err)
	}
	_ = os.MkdirAll(link, 0o750)
	if err := os.Symlink(link, filepath.Join(home, ".codex", "skills", "dbview")); err != nil {
		t.Skip("no symlinks here")
	}
	if got := skillJSON(t, home, 1, "skill", "install", "--client", "codex"); got.Error.Code != "CONFLICT" {
		t.Fatalf("symlink: %+v", got)
	}
}

func TestSkillEditedFilesAreProtected(t *testing.T) {
	home := t.TempDir()
	skillJSON(t, home, 0, "skill", "install", "--client", "codex")
	target := filepath.Join(home, ".codex", "skills", "dbview")
	if err := os.WriteFile(filepath.Join(target, "SKILL.md"), []byte("my edits"), 0o644); err != nil { //nolint:gosec // test file
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(target, "extra.md"), []byte("mine"), 0o644); err != nil { //nolint:gosec // test file
		t.Fatal(err)
	}
	if got := skillJSON(t, home, 1, "skill", "update", "--client", "codex"); got.Error.Code != "CONFLICT" {
		t.Fatalf("%+v", got)
	}
	if got := skillJSON(t, home, 1, "skill", "uninstall", "--client", "codex"); got.Error.Code != "CONFLICT" {
		t.Fatalf("%+v", got)
	}
	got := skillJSON(t, home, 0, "skill", "update", "--client", "codex", "--force", "--yes")
	if got.Data.Status != "updated" || got.Data.BackupPath == "" {
		t.Fatalf("%+v", got)
	}
	if b, _ := readFile(filepath.Join(got.Data.BackupPath, "SKILL.md")); string(b) != "my edits" {
		t.Fatal("the edited copy must be kept")
	}
	if b, _ := readFile(filepath.Join(target, "SKILL.md")); !strings.HasPrefix(string(b), "---\nname: dbview") {
		t.Fatalf("SKILL.md not restored: %.40s", b)
	}
}

func TestSkillDirAndArguments(t *testing.T) {
	home, dir := t.TempDir(), t.TempDir()
	got := skillJSON(t, home, 0, "skill", "install", "--dir", dir)
	if got.Data.TargetPath != filepath.Join(dir, "dbview") {
		t.Fatalf("%+v", got)
	}
	skillJSON(t, home, 0, "skill", "uninstall", "--dir", dir)
	for _, args := range [][]string{
		{"skill", "install"}, {"skill", "install", "--client", "vim"}, {"skill", "install", "--client", "codex", "--dir", dir},
	} {
		if got := skillJSON(t, home, 2, args...); got.Error.Code != "INVALID_ARGUMENT" {
			t.Fatalf("%v: %+v", args, got)
		}
	}
	// Without a home folder the skill needs --dir.
	var out bytes.Buffer
	env := cli.Env{Out: &out, Err: &out, IDs: fixedIDs{}, Now: time.Now}
	if code := cli.Execute(context.Background(), []string{"skill", "install", "--client", "codex", "--json"}, env); code != 2 {
		t.Fatalf("no home: exit %d\n%s", code, out.String())
	}
}

func TestStatusShowsSkillAndDataFolder(t *testing.T) {
	home := t.TempDir()
	if out := homeRun(t, home, 0, "status"); !strings.Contains(out, "skill claude-code: not-installed") || !strings.Contains(out, "created on first use") {
		t.Fatal(out)
	}
	skillJSON(t, home, 0, "skill", "install", "--client", "claude-code")
	var env struct {
		Data struct {
			Summary    string
			DataFolder struct {
				Exists bool
				Path   string
			}
			Skills []struct{ Client, State, Version string }
		}
	}
	if err := json.Unmarshal([]byte(homeRun(t, home, 0, "status", "--json")), &env); err != nil {
		t.Fatal(err)
	}
	if env.Data.Summary == "" || env.Data.DataFolder.Exists || env.Data.Skills[0].State != "installed" || env.Data.Skills[0].Version != "0.3.0" {
		t.Fatalf("%+v", env.Data)
	}
}
