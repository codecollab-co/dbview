//go:build unix

package cli_test

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/codecollab-co/dbview/internal/cli"
)

// shortHome makes a data folder with a short path (a socket path is limited to about 100 characters).
func shortHome(t *testing.T) string {
	t.Helper()
	d, err := os.MkdirTemp("", "dbv")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(d) })
	return d
}

// runHome runs one command with a data folder and returns stdout, stderr and the exit code.
func runHome(t *testing.T, home string, args ...string) (string, string, int) {
	t.Helper()
	var out, errb bytes.Buffer
	code := cli.Execute(context.Background(), args, cli.Env{
		In: strings.NewReader(""), Out: &out, Err: &errb, IDs: fixedIDs{}, Home: home, OS: "testos", Arch: "testarch", GoVer: "go-test",
		Now: time.Now,
	})
	return out.String(), errb.String(), code
}

func envData(t *testing.T, out string) (map[string]any, string) {
	t.Helper()
	var env struct {
		Data  map[string]any `json:"data"`
		Error *struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal([]byte(out), &env); err != nil {
		t.Fatalf("not one JSON document: %v\n%s", err, out)
	}
	code := ""
	if env.Error != nil {
		code = env.Error.Code
	}
	return env.Data, code
}

const fakeAppScript = `#!/bin/sh
mkdir -p "$DBVIEW_HOME/logs"
echo "level=INFO msg=started home=$DBVIEW_HOME" >> "$DBVIEW_HOME/logs/dbview.log"
trap 'echo "level=INFO msg=stopping" >> "$DBVIEW_HOME/logs/dbview.log"; exit 0' TERM INT
while :; do sleep 0.05; done
`

func writeApp(t *testing.T, script string) string {
	t.Helper()
	p := filepath.Join(shortHome(t), "dbview-app")
	if err := os.WriteFile(p, []byte(script), 0o700); err != nil { //nolint:gosec // a test script must be executable
		t.Fatal(err)
	}
	t.Setenv("DBVIEW_APP", p)
	return p
}

func stopAtEnd(t *testing.T, home string) {
	t.Cleanup(func() { runHome(t, home, "app", "stop", "--force", "--json") })
}

func TestAppLifecycleWithAFakeApp(t *testing.T) {
	home := shortHome(t)
	bin := writeApp(t, fakeAppScript)
	stopAtEnd(t, home)

	out, _, code := runHome(t, home, "app", "status", "--json")
	d, _ := envData(t, out)
	if code != 0 || d["installed"] != true || d["running"] != false || d["binary"] != bin {
		t.Fatalf("status before start: %d %v", code, d)
	}

	out, errOut, code := runHome(t, home, "app", "start", "--json", "--timeout", "10s")
	d, _ = envData(t, out)
	if code != 0 || d["running"] != true || d["started"] != true {
		t.Fatalf("start: %d %v stderr %q", code, d, errOut)
	}
	pid := d["pid"]
	if pid == nil {
		t.Fatalf("no pid: %v", d)
	}

	// the app got the data folder and wrote its ready line
	if b, _ := readFile(filepath.Join(home, "logs", "dbview.log")); !strings.Contains(string(b), "msg=started home="+home) {
		t.Fatalf("the app did not get DBVIEW_HOME: %s", b)
	}

	// starting again changes nothing
	out, _, code = runHome(t, home, "app", "start", "--json")
	d, _ = envData(t, out)
	if code != 0 || d["running"] != true || d["started"] == true || d["pid"] != pid {
		t.Fatalf("second start: %d %v", code, d)
	}

	// status of dbview shows the app
	out, _, _ = runHome(t, home, "status", "--json")
	st, _ := envData(t, out)
	if a, _ := st["app"].(map[string]any); a["running"] != true || a["pid"] != pid {
		t.Fatalf("status.app = %v", st["app"])
	}
	if out, _, _ := runHome(t, home, "status"); !strings.Contains(out, "app: running") {
		t.Fatalf("human status: %s", out)
	}

	// restart gives a new process
	out, errOut, code = runHome(t, home, "app", "restart", "--json", "--timeout", "10s")
	d, _ = envData(t, out)
	if code != 0 || d["running"] != true || d["pid"] == pid {
		t.Fatalf("restart: %d %v stderr %q", code, d, errOut)
	}

	// stop is graceful: the app's own handler ran
	out, _, code = runHome(t, home, "app", "stop", "--json")
	d, _ = envData(t, out)
	if code != 0 || d["stopped"] != true || d["running"] != false {
		t.Fatalf("stop: %d %v", code, d)
	}
	if b, _ := readFile(filepath.Join(home, "logs", "dbview.log")); !strings.Contains(string(b), "msg=stopping") {
		t.Fatalf("the app was killed, not asked to quit: %s", b)
	}
	// stop twice is fine
	out, _, code = runHome(t, home, "app", "stop", "--json")
	d, _ = envData(t, out)
	if code != 0 || d["stopped"] == true || d["running"] != false {
		t.Fatalf("second stop: %d %v", code, d)
	}
}

func TestAppStopNeedsForceForAnAppThatIgnoresTheSignal(t *testing.T) {
	home := shortHome(t)
	writeApp(t, strings.Replace(fakeAppScript, "trap 'echo", "trap '' TERM INT; trap_unused='echo", 1))
	stopAtEnd(t, home)
	if _, _, code := runHome(t, home, "app", "start", "--json", "--timeout", "10s"); code != 0 {
		t.Fatalf("start exit %d", code)
	}
	out, _, code := runHome(t, home, "app", "stop", "--json", "--timeout", "300ms")
	if _, ec := envData(t, out); code != 6 || ec != "TIMEOUT" {
		t.Fatalf("stubborn stop: %d %s", code, out)
	}
	out, _, code = runHome(t, home, "app", "stop", "--json", "--timeout", "300ms", "--force")
	if d, _ := envData(t, out); code != 0 || d["stopped"] != true {
		t.Fatalf("forced stop: %d %s", code, out)
	}
}

func TestAppStartErrors(t *testing.T) {
	home := shortHome(t)

	t.Setenv("DBVIEW_APP", "")
	out, _, code := runHome(t, home, "app", "start", "--json")
	if _, ec := envData(t, out); code != 5 || ec != "NOT_FOUND" || !strings.Contains(out, "make app") {
		t.Fatalf("missing app: %d %s", code, out)
	}
	out, _, code = runHome(t, home, "app", "status", "--json")
	if d, _ := envData(t, out); code != 0 || d["installed"] != false || d["running"] != false {
		t.Fatalf("status without app: %d %s", code, out)
	}
	golden(t, "app_start_missing_json", func() string { o, _, _ := runHome(t, home, "app", "start", "--json"); return normalizeMeta(o) }())

	t.Setenv("DBVIEW_APP", filepath.Join(home, "nope"))
	if out, _, code := runHome(t, home, "app", "start", "--json"); code != 5 {
		t.Fatalf("DBVIEW_APP to nothing: %d %s", code, out)
	}

	writeApp(t, "#!/bin/sh\necho boom >&2\nexit 3\n")
	out, _, code = runHome(t, home, "app", "start", "--json", "--timeout", "10s")
	if _, ec := envData(t, out); code != 1 || ec != "INTERNAL" || !strings.Contains(out, "boom") {
		t.Fatalf("app that exits: %d %s", code, out)
	}
	if out, _, _ := runHome(t, home, "app", "status", "--json"); strings.Contains(out, `"running":true`) {
		t.Fatalf("a crashed app is reported as running: %s", out)
	}

	writeApp(t, "#!/bin/sh\nwhile :; do sleep 0.05; done\n") // never says it started
	stopAtEnd(t, home)
	out, _, code = runHome(t, home, "app", "start", "--json", "--timeout", "300ms")
	if _, ec := envData(t, out); code != 6 || ec != "TIMEOUT" {
		t.Fatalf("app that never reports: %d %s", code, out)
	}
	// the timeout stops the app it launched: nothing is left to report or to stop
	if out, _, code := runHome(t, home, "app", "status", "--json"); code != 0 || !strings.Contains(out, `"running":false`) {
		t.Fatalf("status after timeout: %d %s", code, out)
	}
	if out, _, code := runHome(t, home, "app", "stop", "--json", "--force"); code != 0 || strings.Contains(out, `"stopped":true`) {
		t.Fatalf("stop after timeout: %d %s", code, out)
	}
}

// A start that times out must not leave the app, or a helper process it started, running (audit bug B1).
func TestAppStartTimeoutKillsTheAppAndItsHelpers(t *testing.T) {
	home := shortHome(t)
	writeApp(t, "#!/bin/sh\nsleep 600 &\necho $! > \"$DBVIEW_HOME/helper.pid\"\nwait\n") // never says it started
	stopAtEnd(t, home)
	out, _, code := runHome(t, home, "app", "start", "--json", "--timeout", "500ms")
	if _, ec := envData(t, out); code != 6 || ec != "TIMEOUT" {
		t.Fatalf("start: %d %s", code, out)
	}
	raw, err := readFile(filepath.Join(home, "helper.pid"))
	if err != nil {
		t.Fatalf("the fake app did not start its helper: %v", err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for syscall.Kill(pid, 0) == nil && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
	}
	if syscall.Kill(pid, 0) == nil {
		_ = syscall.Kill(pid, syscall.SIGKILL)
		t.Fatalf("helper process %d is still running after the start timed out", pid)
	}
	if _, err := os.Stat(filepath.Join(home, "app", "app.json")); err == nil {
		t.Fatal("the record of the killed app was kept")
	}
}

// normalizeMeta keeps goldens free of timings and ids.
func normalizeMeta(s string) string { return durationRe.ReplaceAllString(s, `"durationMs":0`) }

var durationRe = regexp.MustCompile(`"durationMs":\d+`)

// Ctrl-C while `app start` waits: the command ends with CANCELLED (exit 6); the app it launched keeps its record, so `app stop` works.
func TestAppStartWaitIsCancelledByCtrlC(t *testing.T) {
	home := shortHome(t)
	writeApp(t, "#!/bin/sh\nwhile :; do sleep 0.05; done\n") // never says it started
	stopAtEnd(t, home)
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(300*time.Millisecond, cancel)
	var out, errb bytes.Buffer
	code := cli.Execute(ctx, []string{"app", "start", "--json", "--timeout", "30s"}, cli.Env{
		In: strings.NewReader(""), Out: &out, Err: &errb, IDs: fixedIDs{}, Home: home, Now: time.Now,
	})
	if _, ec := envData(t, out.String()); code != 6 || ec != "CANCELLED" {
		t.Fatalf("exit %d\n%s", code, out.String())
	}
	if out, _, code := runHome(t, home, "app", "stop", "--json", "--force"); code != 0 || !strings.Contains(out, `"stopped":true`) {
		t.Fatalf("stop after Ctrl-C: %d %s", code, out)
	}
}
