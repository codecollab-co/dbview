package cli_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/codecollab-co/dbview/driver/jdbc"
	"github.com/codecollab-co/dbview/internal/cli"
)

func runDrivers(t *testing.T, b *jdbc.Bridge, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	var out, errb bytes.Buffer
	code = cli.Execute(context.Background(), args, cli.Env{
		In: strings.NewReader(""), Out: &out, Err: &errb, IDs: fixedIDs{}, Now: time.Now, Drivers: b,
	})
	return out.String(), errb.String(), code
}

func writeJar(t *testing.T, dir, name string, content string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

const fakeJar = "PK\x03\x04 not really a jar but it starts like one"

func TestDriversUploadListDelete(t *testing.T) {
	dir := t.TempDir()
	b := jdbc.NewBridge(jdbc.Config{DriversDir: filepath.Join(dir, "drivers")})
	src := t.TempDir()
	jar := writeJar(t, src, "ojdbc17-23.jar", fakeJar)
	sum := sha256.Sum256([]byte(fakeJar))

	out, _, code := runDrivers(t, b, "drivers", "list", "--json")
	d, _ := envData(t, out)
	list, _ := d["drivers"].([]any)
	if code != 0 || len(list) != 2 || list[0].(map[string]any)["installed"] != false {
		t.Fatalf("empty list: %d %s", code, out)
	}
	golden(t, "drivers_list_empty_human", func() string {
		o, _, _ := runDrivers(t, b, "drivers", "list")
		return strings.ReplaceAll(o, dir, "<dir>")
	}())

	// needs --yes, dry run copies nothing
	if out, _, code := runDrivers(t, b, "drivers", "upload", "oracle", jar, "--json"); code != 4 || !strings.Contains(out, "NEEDS_APPROVAL") {
		t.Fatalf("upload without --yes: %d %s", code, out)
	}
	if _, _, code := runDrivers(t, b, "drivers", "upload", "oracle", jar, "--dry-run"); code != 0 {
		t.Fatalf("dry run: %d", code)
	}
	if _, err := os.Stat(filepath.Join(dir, "drivers", "oracle")); err == nil {
		t.Fatal("a dry run or a refusal created the driver folder")
	}

	out, _, code = runDrivers(t, b, "drivers", "upload", "oracle", jar, "--yes", "--json")
	if d, _ := envData(t, out); code != 0 || d["changed"] != true {
		t.Fatalf("upload: %d %s", code, out)
	}
	if got, err := readFile(filepath.Join(dir, "drivers", "oracle", "ojdbc17-23.jar")); err != nil || string(got) != fakeJar {
		t.Fatalf("jar not copied: %v", err)
	}
	// same name again: refused unless --force
	if out, _, code := runDrivers(t, b, "drivers", "upload", "oracle", jar, "--yes", "--json"); code != 1 || !strings.Contains(out, "CONFLICT") {
		t.Fatalf("second upload: %d %s", code, out)
	}
	if _, _, code := runDrivers(t, b, "drivers", "upload", "oracle", jar, "--yes", "--force"); code != 0 {
		t.Fatalf("forced upload: %d", code)
	}

	out, _, _ = runDrivers(t, b, "drivers", "list", "--json")
	if !strings.Contains(out, `"installed":true`) || !strings.Contains(out, hex.EncodeToString(sum[:])) {
		t.Fatalf("list after upload: %s", out)
	}

	// bad inputs
	text := writeJar(t, src, "readme.jar", "just text")
	for name, args := range map[string][]string{
		"not a jar":    {"drivers", "upload", "oracle", text, "--yes"},
		"wrong name":   {"drivers", "upload", "oracle", writeJar(t, src, "driver.zip", fakeJar), "--yes"},
		"unknown id":   {"drivers", "upload", "postgres", jar, "--yes"},
		"missing file": {"drivers", "upload", "oracle", filepath.Join(src, "gone.jar"), "--yes"},
	} {
		_, _, code := runDrivers(t, b, args...)
		want := 2
		if name == "missing file" {
			want = 5
		}
		if code != want {
			t.Errorf("%s: exit %d, want %d", name, code, want)
		}
	}

	// delete
	if _, _, code := runDrivers(t, b, "drivers", "delete", "oracle"); code != 4 {
		t.Fatalf("delete without --yes: %d", code)
	}
	if out, _, code := runDrivers(t, b, "drivers", "delete", "oracle", "--dry-run", "--json"); code != 0 || !strings.Contains(out, "ojdbc17-23.jar") {
		t.Fatalf("delete dry run: %d %s", code, out)
	}
	if _, _, code := runDrivers(t, b, "drivers", "delete", "oracle", "other.jar", "--yes"); code != 5 {
		t.Fatalf("delete unknown jar: %d", code)
	}
	if _, _, code := runDrivers(t, b, "drivers", "delete", "oracle", "--yes"); code != 0 {
		t.Fatalf("delete: %d", code)
	}
	if _, _, code := runDrivers(t, b, "drivers", "delete", "oracle", "--yes"); code != 5 {
		t.Fatalf("second delete: %d, want 5", code)
	}
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestDriversDownloadChecksAndRefusesWrongFiles(t *testing.T) {
	dir := t.TempDir()
	b := jdbc.NewBridge(jdbc.Config{DriversDir: dir})
	old := http.DefaultClient.Transport
	t.Cleanup(func() { http.DefaultClient.Transport = old })
	var asked string
	status, body := http.StatusNotFound, "x"
	http.DefaultClient.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		asked = r.URL.String()
		return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{}, Request: r}, nil
	})

	out, _, code := runDrivers(t, b, "drivers", "download", "oracle", "--dry-run", "--json")
	if code != 0 || !strings.Contains(out, "repo1.maven.org") || asked != "" {
		t.Fatalf("dry run: %d %s (asked %q)", code, out, asked)
	}
	if out, _, code := runDrivers(t, b, "drivers", "download", "oracle", "--json"); code != 3 || !strings.Contains(out, "CONN_FAILED") || !strings.Contains(asked, "ojdbc17") {
		t.Fatalf("404: %d %s", code, out)
	}
	status, body = http.StatusOK, "tampered"
	if out, _, code := runDrivers(t, b, "drivers", "download", "mssql", "--json"); code != 1 || !strings.Contains(out, "pinned checksum") {
		t.Fatalf("wrong checksum: %d %s", code, out)
	}
	if jars, _ := filepath.Glob(filepath.Join(dir, "*", "*")); len(jars) != 0 {
		t.Fatalf("a refused download left files: %v", jars)
	}
	// with a jar present nothing is fetched
	if err := os.MkdirAll(filepath.Join(dir, "mssql"), 0o750); err != nil {
		t.Fatal(err)
	}
	writeJar(t, filepath.Join(dir, "mssql"), "mine.jar", fakeJar)
	asked = ""
	if out, _, code := runDrivers(t, b, "drivers", "download", "mssql"); code != 0 || asked != "" || !strings.Contains(out, "already") {
		t.Fatalf("download over an installed driver: %d %q asked %q", code, out, asked)
	}
}

func TestDriversNeedABridge(t *testing.T) {
	if out, _, code := runDrivers(t, nil, "drivers", "list", "--json"); code != 1 || !strings.Contains(out, "NOT_SUPPORTED") {
		t.Fatalf("no bridge: %d %s", code, out)
	}
}

// A throwaway DBVIEW_HOME holds its own drivers folder; the old ~/.dbview/drivers is only read as a fallback (audit B6).
func TestDriversFolderFollowsDBVIEWHome(t *testing.T) {
	realHome, home := t.TempDir(), t.TempDir()
	t.Setenv("HOME", realHome)
	t.Setenv("DBVIEW_DRIVERS_DIR", "")
	t.Setenv("DBVIEW_HOME", home)
	b := jdbc.NewBridge(jdbc.Config{})
	oldDir := filepath.Join(realHome, ".dbview", "drivers", "oracle")
	if err := os.MkdirAll(oldDir, 0o750); err != nil {
		t.Fatal(err)
	}
	writeJar(t, oldDir, "ojdbc-old.jar", fakeJar)

	out, _, code := runDrivers(t, b, "drivers", "list")
	if code != 0 || !strings.Contains(out, "folder: "+filepath.Join(home, "drivers")) || !strings.Contains(out, "old folder "+oldDir) {
		t.Fatalf("list: %d\n%s", code, out)
	}
	out, _, _ = runDrivers(t, b, "drivers", "list", "--json")
	if !strings.Contains(out, `"legacy":true`) || !strings.Contains(out, "ojdbc-old.jar") {
		t.Fatalf("json list does not mark the old folder: %s", out)
	}

	// upload and delete work in the home only
	jar := writeJar(t, t.TempDir(), "ojdbc-new.jar", fakeJar)
	if _, _, code := runDrivers(t, b, "drivers", "upload", "oracle", jar, "--yes"); code != 0 {
		t.Fatalf("upload: %d", code)
	}
	if _, err := os.Stat(filepath.Join(home, "drivers", "oracle", "ojdbc-new.jar")); err != nil {
		t.Fatalf("the jar did not land in DBVIEW_HOME: %v", err)
	}
	out, _, _ = runDrivers(t, b, "drivers", "list", "--json")
	if strings.Contains(out, `"legacy":true`) || strings.Contains(out, "ojdbc-old.jar") {
		t.Fatalf("the home folder now has a jar, the old one must not show: %s", out)
	}
	if _, _, code := runDrivers(t, b, "drivers", "delete", "oracle", "--yes"); code != 0 {
		t.Fatalf("delete: %d", code)
	}
	if _, err := os.Stat(filepath.Join(oldDir, "ojdbc-old.jar")); err != nil {
		t.Fatalf("delete touched the old folder: %v", err)
	}
	if out, _, code := runDrivers(t, b, "drivers", "delete", "oracle", "--yes", "--json"); code != 5 || !strings.Contains(out, "old folder") {
		t.Fatalf("delete of a jar that is only in the old folder: %d %s", code, out)
	}
}
