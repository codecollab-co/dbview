package cli_test

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/internal/cli"
)

type listedCommand struct {
	Path       string   `json:"path"`
	Use        string   `json:"use"`
	Short      string   `json:"short"`
	HasExample bool     `json:"hasExample"`
	Flags      []string `json:"flags"`
}

// commandTree asks the CLI for every runnable command. The tests below walk it, so a command another
// agent adds is covered without editing this file.
func commandTree(t *testing.T) []listedCommand {
	t.Helper()
	out, _, code := run(t, "commands", "--json")
	if code != 0 {
		t.Fatalf("commands: exit %d", code)
	}
	var env struct {
		Data struct {
			Commands []listedCommand `json:"commands"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(out), &env); err != nil || len(env.Data.Commands) < 40 {
		t.Fatalf("commands: %v, %d entries\n%s", err, len(env.Data.Commands), out)
	}
	return env.Data.Commands
}

// bare runs a command with no services and no data folder, so nothing can change and nothing is slow.
func bare(t *testing.T, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	var out, errb bytes.Buffer
	env := cli.Env{In: strings.NewReader(""), Out: &out, Err: &errb, Now: time.Now, IDs: fixedIDs{}, OS: "x", Arch: "y", GoVer: "z"}
	return runIn(t, env, &out, &errb, args)
}

func runIn(t *testing.T, env cli.Env, out, errb *bytes.Buffer, args []string) (string, string, int) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	code := cli.Execute(ctx, args, env)
	return out.String(), errb.String(), code
}

func words(path string) []string { return strings.Fields(path) }

func TestEveryCommandHasHelpAndExamples(t *testing.T) {
	for _, c := range commandTree(t) {
		t.Run(c.Path, func(t *testing.T) {
			if c.Short == "" {
				t.Error("no short description")
			}
			if !c.HasExample {
				t.Error("no Example in its help (add one with real flags)")
			}
			_, help, code := bare(t, append(words(c.Path), "--help")...)
			if code != 0 || !strings.Contains(help, "Usage:") || !strings.Contains(help, "Examples:") {
				t.Errorf("--help: exit %d\n%s", code, help)
			}
		})
	}
}

// consistentFlags: the same job has the same flag name and kind everywhere.
var forbiddenFlags = []string{"--db", "--dryrun", "--confirm", "--conn", "--connection-id", "--data-source-id", "--sql-file", "--fmt", "--output-format", "--y"}

func TestFlagNamesAreConsistent(t *testing.T) {
	for _, c := range commandTree(t) {
		for _, f := range c.Flags {
			for _, bad := range forbiddenFlags {
				if f == bad {
					t.Errorf("%s has %s; use the shared name", c.Path, f)
				}
			}
		}
	}
}

// Every command, whatever happens, prints exactly one envelope with --json, and its exit code is the code's.
func TestEveryCommandAnswersWithOneEnvelopeAndAMatchingExitCode(t *testing.T) {
	textOnly := map[string]bool{"completions": true, "logs": true}
	for _, c := range commandTree(t) {
		t.Run(c.Path, func(t *testing.T) {
			for _, extra := range [][]string{{"--no-such-flag"}, {}} {
				args := append(append(words(c.Path), extra...), "--json")
				out, _, code := bare(t, args...)
				if textOnly[words(c.Path)[0]] && len(extra) == 0 {
					continue // they print a script or log lines, not an envelope
				}
				env := decodeOne(t, out, args)
				if code < 0 || code > 6 {
					t.Errorf("%v: exit %d is outside 0 to 6", args, code)
				}
				if env.OK != (code == 0) {
					t.Errorf("%v: ok=%v but exit %d", args, env.OK, code)
				}
				if !env.OK {
					if env.Error == nil || env.Error.Code == "" {
						t.Fatalf("%v: no error code in %s", args, out)
					}
					if want := errs.Code(env.Error.Code).ExitCode(); want != code {
						t.Errorf("%v: error %s should exit %d, got %d", args, env.Error.Code, want, code)
					}
					if len(extra) > 0 && (code != 2 || env.Error.Code != "INVALID_ARGUMENT") {
						t.Errorf("%v: an unknown flag gave exit %d %s, want 2 INVALID_ARGUMENT", args, code, env.Error.Code)
					}
				}
			}
		})
	}
}

type oneEnvelope struct {
	OK    bool `json:"ok"`
	Error *struct {
		Code string `json:"code"`
	} `json:"error"`
}

func decodeOne(t *testing.T, out string, args []string) oneEnvelope {
	t.Helper()
	dec := json.NewDecoder(strings.NewReader(out))
	var env oneEnvelope
	if err := dec.Decode(&env); err != nil {
		t.Fatalf("%v: stdout is not a JSON envelope: %v\n%q", args, err, out)
	}
	if dec.More() {
		t.Fatalf("%v: more than one JSON document on stdout:\n%s", args, out)
	}
	return env
}

func TestJSONLayoutRule(t *testing.T) {
	compact, _, _ := run(t, "version", "--json")
	if strings.Count(strings.TrimSpace(compact), "\n") != 0 {
		t.Fatalf("not a terminal: want one line, got\n%s", compact)
	}
	pretty, _, _ := run(t, "version", "--json", "--pretty")
	if strings.Count(pretty, "\n") < 5 {
		t.Fatalf("--pretty must indent:\n%s", pretty)
	}
	forced, _, _ := run(t, "version", "--json", "--compact")
	if forced != compact {
		t.Fatalf("--compact differs from the pipe default:\n%s\n%s", forced, compact)
	}
	var a, b any
	if json.Unmarshal([]byte(compact), &a) != nil || json.Unmarshal([]byte(pretty), &b) != nil || toJSON(a) != toJSON(b) {
		t.Fatal("the two layouts carry different data")
	}
	if _, _, code := run(t, "version", "--json", "--pretty", "--compact"); code != 2 {
		t.Fatalf("both flags: exit %d, want 2", code)
	}
	// an error is laid out by the same rule
	if out, _, _ := run(t, "frobnicate", "--json", "--pretty"); strings.Count(out, "\n") < 5 {
		t.Fatalf("pretty error:\n%s", out)
	}
}

func toJSON(v any) string { b, _ := json.Marshal(v); return string(b) }

// Test passwords and URL passwords must not appear in any golden file, nor in any help text.
var secretPatterns = []*regexp.Regexp{
	regexp.MustCompile(`hunter2|newpw|wrong-|p@ss w/rd|p%40ss|p@ss%20w`),
	regexp.MustCompile(`"password":\s*"[^"]`),
	regexp.MustCompile(`://[^/\s:@"]+:[^/\s@"]+@`),
}

func TestNoSecretInGoldensOrHelp(t *testing.T) {
	files, _ := filepath.Glob("testdata/*.golden")
	if len(files) < 100 {
		t.Fatalf("only %d goldens found", len(files))
	}
	for _, f := range files {
		raw, err := os.ReadFile(f) //nolint:gosec // test data
		if err != nil {
			t.Fatal(err)
		}
		for _, re := range secretPatterns {
			if loc := re.FindString(string(raw)); loc != "" {
				t.Errorf("%s contains %q", f, loc)
			}
		}
	}
	tree := commandTree(t)
	paths := []string{""}
	for _, c := range tree {
		paths = append(paths, c.Path)
	}
	sort.Strings(paths)
	for _, p := range paths {
		_, help, _ := bare(t, append(words(p), "--help")...)
		for _, re := range secretPatterns {
			if loc := re.FindString(help); loc != "" {
				t.Errorf("help of %q contains %q", p, loc)
			}
		}
	}
}

// The shell completion is generated from the command tree: every command and every flag must be offered.
func TestCompletionOffersEveryCommandAndFlag(t *testing.T) {
	complete := func(args ...string) string {
		_, errOut, _ := bare(t, append([]string{"__complete"}, args...)...) // cobra prints this on the help stream
		return errOut
	}
	for _, c := range commandTree(t) {
		w := words(c.Path)
		offered := complete(append(append([]string{}, w[:len(w)-1]...), "")...)
		if !strings.Contains(offered, w[len(w)-1]+"\t") && !strings.Contains(offered, w[len(w)-1]+"\n") {
			t.Errorf("%q is not offered after %q:\n%s", w[len(w)-1], strings.Join(w[:len(w)-1], " "), offered)
		}
		for _, f := range c.Flags {
			flags := complete(append(append([]string{}, w...), f)...) // by prefix: cobra offers only the required flags for a bare "--"
			if !strings.Contains(flags, f+"\t") && !strings.Contains(flags, f+"\n") {
				t.Errorf("%s: %s is not offered", c.Path, f)
			}
		}
	}
}
