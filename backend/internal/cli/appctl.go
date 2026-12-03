package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/codecollab-co/dbview/core/errs"
)

// homeEnv is the variable that points the app and the CLI at one data folder (the same name internal/app uses).
const homeEnv = "DBVIEW_HOME"

// appEnv names the desktop program when it is not next to dbview.
const appEnv = "DBVIEW_APP"

// appReadyMarker is what the app logs once it is up (`msg=started` in <data folder>/logs/dbview.log).
// The app has no control socket yet, so this line is its health signal.
const appReadyMarker = "msg=started"

// appRecord is what `app start` remembers about the program it launched.
type appRecord struct {
	PID       int       `json:"pid"`
	Exe       string    `json:"exe"`
	StartedAt time.Time `json:"startedAt"`
}

type appData struct {
	Installed bool       `json:"installed"`
	Binary    string     `json:"binary,omitempty"`
	Running   bool       `json:"running"`
	Started   bool       `json:"started,omitempty"`
	Stopped   bool       `json:"stopped,omitempty"`
	PID       int        `json:"pid,omitempty"`
	StartedAt *time.Time `json:"startedAt,omitempty"`
	Log       string     `json:"log,omitempty"`
}

func (d appData) human() string {
	switch {
	case d.Running:
		return fmt.Sprintf("The app is running (pid %d, since %s).\nprogram: %s", d.PID, d.StartedAt.UTC().Format(time.RFC3339), d.Binary)
	case d.Installed:
		return "The app is not running.\nprogram: " + d.Binary
	}
	return "The app is not installed: " + appMissingHint
}

const appMissingHint = "dbview-app was not found next to dbview. Build it with `make app`, or set DBVIEW_APP to its path."

func (a *app) appDir() string        { return filepath.Join(a.env.Home, "app") }
func (a *app) appRecordPath() string { return filepath.Join(a.appDir(), "app.json") }

// appBinary finds the desktop program: DBVIEW_APP, else dbview-app next to this program. "" means none.
func appBinary() (string, error) {
	if p := os.Getenv(appEnv); p != "" {
		if fi, err := os.Stat(p); err != nil || fi.IsDir() { //nolint:gosec // the path the user named in DBVIEW_APP
			return "", errs.Newf(errs.NotFound, "%s points to %s, which is not a file.", appEnv, p).WithHint("Fix the path or unset " + appEnv + ".")
		}
		return p, nil
	}
	self, err := os.Executable()
	if err != nil {
		return "", nil //nolint:nilerr // no way to find our own folder means no neighbour to look for
	}
	if real, err := filepath.EvalSymlinks(self); err == nil {
		self = real
	}
	name := "dbview-app"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	p := filepath.Join(filepath.Dir(self), name)
	if fi, err := os.Stat(p); err == nil && !fi.IsDir() {
		return p, nil
	}
	return "", nil
}

func (a *app) needHome() error {
	if a.env.Home == "" {
		return errs.New(errs.Internal, "There is no data folder, so the app launcher has nowhere to keep its state.").
			WithHint("Set " + homeEnv + " to a folder DBView may use.")
	}
	return nil
}

// appRunning reads the saved record and checks that the process is still the one we started.
func (a *app) appRunning() (appRecord, bool) {
	raw, err := os.ReadFile(a.appRecordPath())
	if err != nil {
		return appRecord{}, false
	}
	var r appRecord
	if json.Unmarshal(raw, &r) != nil || r.PID <= 0 || !processAlive(r.PID) {
		_ = os.Remove(a.appRecordPath())
		return appRecord{}, false
	}
	if cmd := processCommand(r.PID); cmd != "" && !strings.Contains(cmd, filepath.Base(r.Exe)) {
		_ = os.Remove(a.appRecordPath()) // the id was reused by another program
		return appRecord{}, false
	}
	return r, true
}

func (a *app) appState() (appData, error) {
	d := appData{}
	bin, err := appBinary()
	if err != nil {
		return d, err
	}
	d.Installed, d.Binary = bin != "", bin
	if a.env.Home == "" {
		return d, nil
	}
	if r, ok := a.appRunning(); ok {
		d.Running, d.PID, d.Binary = true, r.PID, r.Exe
		started := r.StartedAt
		d.StartedAt = &started
	}
	return d, nil
}

func (a *app) appCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "app",
		Short: "Start, stop and check the desktop app",
		Long: "Control the DBView desktop program (dbview-app). It is found next to dbview, or at the path in DBVIEW_APP.\n" +
			"The CLI never starts the app on its own: commands run without it.",
	}
	cmd.AddCommand(a.appStartCmd(), a.appStopCmd(), a.appRestartCmd(), a.appStatusCmd())
	return cmd
}

func (a *app) appStatusCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "status",
		Short:   "Show whether the app is installed and running",
		Example: "  dbview app status --json",
		Args:    cobra.NoArgs,
		RunE: a.run(func(context.Context) (Result, error) {
			if err := a.needHome(); err != nil {
				return Result{}, err
			}
			d, err := a.appState()
			if err != nil {
				return Result{}, err
			}
			return Result{Data: d, Human: d.human()}, nil
		}),
	}
}

func (a *app) appStartCmd() *cobra.Command {
	var timeout time.Duration
	var noWait bool
	cmd := &cobra.Command{
		Use:   "start",
		Short: "Start the desktop app and wait until it is ready",
		Long: "Start dbview-app in the background and wait until it reports that it started (up to --timeout). Starting an app\n" +
			"that already runs does nothing. Its output goes to <data folder>/app/app.out and its log to logs/dbview.log.",
		Example: "  dbview app start\n  DBVIEW_APP=/opt/dbview/dbview-app dbview app start --timeout 1m",
		Args:    cobra.NoArgs,
		RunE: a.run(func(ctx context.Context) (Result, error) {
			d, err := a.startApp(ctx, timeout, noWait)
			if err != nil {
				return Result{}, err
			}
			return Result{Data: d, Human: appHuman("The app started.", d)}, nil
		}),
	}
	cmd.Flags().DurationVar(&timeout, "timeout", 30*time.Second, "how long to wait for the app to report that it started")
	cmd.Flags().BoolVar(&noWait, "no-wait", false, "return as soon as the program is launched")
	return cmd
}

func appHuman(started string, d appData) string {
	if d.Started {
		return started + "\n" + d.human()
	}
	return d.human()
}

func (a *app) appStopCmd() *cobra.Command {
	var timeout time.Duration
	var force bool
	cmd := &cobra.Command{
		Use:   "stop",
		Short: "Stop the desktop app gracefully",
		Long: "Ask the app to quit (SIGTERM; Windows has no graceful signal for a window, so it ends the process) and wait up to\n" +
			"--timeout. If it does not quit, --force kills it. Stopping an app that is not running does nothing.",
		Example: "  dbview app stop\n  dbview app stop --force",
		Args:    cobra.NoArgs,
		RunE: a.run(func(ctx context.Context) (Result, error) {
			d, err := a.stopApp(ctx, timeout, force)
			if err != nil {
				return Result{}, err
			}
			human := "The app is not running."
			if d.Stopped {
				human = "The app stopped."
			}
			return Result{Data: d, Human: human}, nil
		}),
	}
	cmd.Flags().DurationVar(&timeout, "timeout", 10*time.Second, "how long to wait for a graceful exit")
	cmd.Flags().BoolVar(&force, "force", false, "kill the app if it has not quit by then")
	return cmd
}

func (a *app) appRestartCmd() *cobra.Command {
	var timeout time.Duration
	var force bool
	cmd := &cobra.Command{
		Use:     "restart",
		Short:   "Stop the desktop app, then start it again",
		Example: "  dbview app restart",
		Args:    cobra.NoArgs,
		RunE: a.run(func(ctx context.Context) (Result, error) {
			if _, err := a.stopApp(ctx, 10*time.Second, force); err != nil {
				return Result{}, err
			}
			d, err := a.startApp(ctx, timeout, false)
			if err != nil {
				return Result{}, err
			}
			return Result{Data: d, Human: appHuman("The app restarted.", d)}, nil
		}),
	}
	cmd.Flags().DurationVar(&timeout, "timeout", 30*time.Second, "how long to wait for the app to report that it started")
	cmd.Flags().BoolVar(&force, "force", false, "kill the old app if it does not quit gracefully")
	return cmd
}

func (a *app) startApp(ctx context.Context, timeout time.Duration, noWait bool) (appData, error) {
	if err := a.needHome(); err != nil {
		return appData{}, err
	}
	bin, err := appBinary()
	if err != nil {
		return appData{}, err
	}
	if bin == "" {
		return appData{}, errs.New(errs.NotFound, "The DBView app is not installed.").WithNextAction("install_app").WithHint(appMissingHint)
	}
	if r, ok := a.appRunning(); ok { // already up: report it
		st := r.StartedAt
		return appData{Installed: true, Binary: r.Exe, Running: true, PID: r.PID, StartedAt: &st}, nil
	}
	if err := os.MkdirAll(a.appDir(), 0o700); err != nil {
		return appData{}, errs.Wrap(errs.Internal, "Could not create the app state folder.", err)
	}
	logPath := filepath.Join(a.env.Home, "logs", "dbview.log")
	var offset int64
	if fi, err := os.Stat(logPath); err == nil {
		offset = fi.Size()
	}
	outPath := filepath.Join(a.appDir(), "app.out")
	out, err := os.OpenFile(outPath, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600) //nolint:gosec // path inside the data folder
	if err != nil {
		return appData{}, errs.Wrap(errs.Internal, "Could not open the app output file.", err)
	}
	defer func() { _ = out.Close() }()
	child := exec.Command(bin) //nolint:gosec // the program the user installed or named in DBVIEW_APP
	child.Env = append(os.Environ(), homeEnv+"="+a.env.Home)
	child.Stdout, child.Stderr = out, out
	detach(child)
	if err := child.Start(); err != nil {
		return appData{}, errs.Wrap(errs.Internal, "Could not start the app.", err).WithDetail(bin)
	}
	rec := appRecord{PID: child.Process.Pid, Exe: bin, StartedAt: a.env.Now().UTC()}
	raw, _ := json.Marshal(rec)
	if err := os.WriteFile(a.appRecordPath(), raw, 0o600); err != nil {
		_ = child.Process.Kill()
		return appData{}, errs.Wrap(errs.Internal, "Could not save the app state.", err)
	}
	exited := make(chan struct{})
	go func() { _ = child.Wait(); close(exited) }()

	d := appData{Installed: true, Binary: bin, Running: true, Started: true, PID: rec.PID, StartedAt: &rec.StartedAt, Log: logPath}
	if noWait {
		return d, nil
	}
	deadline := time.After(timeout)
	for {
		if logHas(logPath, offset, appReadyMarker) {
			return d, nil
		}
		select {
		case <-ctx.Done():
			return appData{}, errs.From(ctx.Err())
		case <-exited:
			_ = os.Remove(a.appRecordPath())
			return appData{}, errs.New(errs.Internal, "The app stopped right after it started.").
				WithDetail(tail(outPath)).WithHint("Its output is in " + outPath + " and its log in " + logPath + ".")
		case <-deadline:
			// Do not leave a program running that nobody reports: kill it, and keep the record only if that failed.
			killed := terminateProcess(rec.PID, true) == nil || !processAlive(rec.PID)
			if killed {
				<-exited
				_ = os.Remove(a.appRecordPath())
			}
			return appData{}, errs.Newf(errs.Timeout, "The app did not report that it started within %s, so it was stopped.", timeout).
				WithHint("Raise --timeout if the app is only slow to start. Its output is in " + outPath + " and its log in " + logPath + ".")
		case <-time.After(100 * time.Millisecond):
		}
	}
}

// logHas reports whether the file has marker after the byte offset.
func logHas(path string, offset int64, marker string) bool {
	f, err := os.Open(path) //nolint:gosec // path inside the data folder
	if err != nil {
		return false
	}
	defer func() { _ = f.Close() }()
	if _, err := f.Seek(offset, io.SeekStart); err != nil {
		return false
	}
	b, err := io.ReadAll(io.LimitReader(f, 1<<20))
	return err == nil && strings.Contains(string(b), marker)
}

func (a *app) stopApp(ctx context.Context, timeout time.Duration, force bool) (appData, error) {
	if err := a.needHome(); err != nil {
		return appData{}, err
	}
	r, ok := a.appRunning()
	if !ok {
		d, err := a.appState()
		return d, err
	}
	if err := terminateProcess(r.PID, false); err != nil && processAlive(r.PID) {
		return appData{}, errs.Wrap(errs.Internal, "Could not ask the app to quit.", err)
	}
	wait := func(limit time.Duration) (bool, error) {
		end := time.After(limit)
		for processAlive(r.PID) {
			select {
			case <-ctx.Done():
				return false, errs.From(ctx.Err())
			case <-end:
				return false, nil
			case <-time.After(50 * time.Millisecond):
			}
		}
		return true, nil
	}
	gone, err := wait(timeout)
	if err != nil {
		return appData{}, err
	}
	if !gone {
		if !force {
			return appData{}, errs.Newf(errs.Timeout, "The app did not quit within %s.", timeout).
				WithHint("Run `dbview app stop --force` to kill it.")
		}
		if err := terminateProcess(r.PID, true); err != nil && processAlive(r.PID) {
			return appData{}, errs.Wrap(errs.Internal, "Could not kill the app.", err)
		}
		if gone, err = wait(5 * time.Second); err != nil || !gone {
			return appData{}, errors.Join(err, errs.New(errs.Timeout, "The app is still running after it was killed."))
		}
	}
	_ = os.Remove(a.appRecordPath())
	d, err := a.appState()
	d.Stopped = true
	return d, err
}

func init() { registerGroup((*app).appCmd) }
