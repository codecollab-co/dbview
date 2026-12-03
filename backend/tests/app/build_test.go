package app_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func goRun(t *testing.T, args ...string) (string, error) {
	t.Helper()
	cmd := exec.Command("go", args...) //nolint:gosec // test runs the go tool
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// The production binaries must not contain the HTTP adapter.
func TestProductionBinariesExcludeE2E(t *testing.T) {
	// 1. Without the tag the adapter does not build at all.
	out, err := goRun(t, "build", "-o", filepath.Join(t.TempDir(), "x"), "github.com/codecollab-co/dbview/cmd/dbview-e2e")
	if err == nil || !strings.Contains(out, "build constraints exclude all Go files") {
		t.Fatalf("dbview-e2e built without -tags e2e: %v\n%s", err, out)
	}
	// 2. No production main imports it, with or without the desktop tag.
	for _, tags := range []string{"", "desktop"} {
		for _, pkg := range []string{"github.com/codecollab-co/dbview/cmd/dbview", "github.com/codecollab-co/dbview/cmd/dbview-app"} {
			args := []string{"list", "-deps"}
			if tags != "" {
				args = append(args, "-tags", tags)
			}
			deps, err := goRun(t, append(args, pkg)...)
			if err != nil {
				if pkg == "github.com/codecollab-co/dbview/cmd/dbview-app" && tags == "" {
					continue // the app is desktop-only; it has no files without the tag
				}
				t.Fatalf("go list %s (tags %q): %v\n%s", pkg, tags, err, deps)
			}
			if strings.Contains(deps, "cmd/dbview-e2e") {
				t.Fatalf("%s (tags %q) depends on the e2e adapter", pkg, tags)
			}
		}
	}
	// 3. The built CLI has no adapter symbols or routes.
	bin := filepath.Join(t.TempDir(), "dbview")
	if out, err := goRun(t, "build", "-o", bin, "github.com/codecollab-co/dbview/cmd/dbview"); err != nil {
		t.Fatalf("building the CLI: %v\n%s", err, out)
	}
	raw, err := os.ReadFile(bin) //nolint:gosec // bin is a temp file the test built
	if err != nil {
		t.Fatal(err)
	}
	for _, needle := range []string{"dbview-e2e", "/e2e/reset", "POST /rpc/"} {
		if strings.Contains(string(raw), needle) {
			t.Fatalf("the production CLI contains %q", needle)
		}
	}
}

// Every event name constant of internal/app must be registered for the generated bindings.
func TestEveryEventIsRegisteredForBindings(t *testing.T) {
	files, err := filepath.Glob("../../internal/app/*.go")
	if err != nil {
		t.Fatal(err)
	}
	reg, err := os.ReadFile("../../cmd/dbview-app/events.go")
	if err != nil {
		t.Fatal(err)
	}
	re := regexp.MustCompile(`(Event\w+)\s+= "[a-z]+\.[a-z]+"`)
	n := 0
	for _, f := range files {
		src, err := os.ReadFile(f) //nolint:gosec // repo file found by Glob
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range re.FindAllStringSubmatch(string(src), -1) {
			n++
			if !strings.Contains(string(reg), "app."+c[1]+")") {
				t.Errorf("%s is not registered in cmd/dbview-app/events.go", c[1])
			}
		}
	}
	if n < 16 {
		t.Fatalf("found only %d event names", n)
	}
}
