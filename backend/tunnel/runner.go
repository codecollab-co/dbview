package tunnel

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"
)

// Cmd is one external command. Env is added to the minimal environment the runner builds.
type Cmd struct {
	Name string
	Args []string
	Env  []string
}

// Result is the output of a command that ran to the end.
type Result struct {
	Stdout   string
	Stderr   string
	ExitCode int
}

// Proc is a running helper process.
type Proc interface {
	// Lines carries stdout and stderr lines; it closes when the process ends.
	Lines() <-chan string
	// Done closes when the process has ended.
	Done() <-chan struct{}
	// Stop ends the process and everything it started: SIGTERM, then SIGKILL after grace.
	Stop(grace time.Duration)
}

// Runner is the port to external programs. Tests use fake scripts through ExecRunner.PATH.
type Runner interface {
	LookPath(name string) (string, error)
	// Run waits for the command. err is set only when it could not start or ctx ended;
	// a non-zero exit is Result.ExitCode.
	Run(ctx context.Context, c Cmd) (Result, error)
	// Start launches a long-running helper in its own process group.
	Start(c Cmd) (Proc, error)
}

// ExecRunner runs real programs with a minimal environment: PATH, HOME and the
// variables the cloud CLIs read to find their sign-in (AWS_*, AZURE_*, CLOUDSDK_*,
// GOOGLE_*, OCI_*). Nothing else of DBView's environment leaks to them.
type ExecRunner struct {
	// PATH and HOME replace the real ones when set (tests point them at fakes).
	PATH, HOME string
}

var passEnv = []string{"AWS_", "AZURE_", "CLOUDSDK_", "GOOGLE_", "OCI_", "SSL_CERT", "HTTPS_PROXY", "HTTP_PROXY", "NO_PROXY", "LANG", "TMPDIR", "USERPROFILE", "APPDATA", "SYSTEMROOT"}

func (r ExecRunner) env(extra []string) []string {
	path, home := r.PATH, r.HOME
	if path == "" {
		path = os.Getenv("PATH")
	}
	if home == "" {
		home = os.Getenv("HOME")
	}
	env := []string{"PATH=" + path, "HOME=" + home}
	for _, kv := range os.Environ() {
		for _, p := range passEnv {
			if strings.HasPrefix(kv, p) {
				env = append(env, kv)
				break
			}
		}
	}
	return append(env, extra...)
}

func (r ExecRunner) command(c Cmd) (*exec.Cmd, error) {
	path, err := r.lookPath(c.Name)
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(path, c.Args...) // #nosec G204 -- name and flags come from this package's provider tables
	cmd.Env = r.env(c.Env)
	return cmd, nil
}

// LookPath searches the runner's PATH.
func (r ExecRunner) LookPath(name string) (string, error) { return r.lookPath(name) }

func (r ExecRunner) lookPath(name string) (string, error) {
	if r.PATH == "" {
		return exec.LookPath(name)
	}
	for _, dir := range strings.Split(r.PATH, string(os.PathListSeparator)) {
		p := dir + string(os.PathSeparator) + name
		if st, err := os.Stat(p); err == nil && !st.IsDir() && st.Mode()&0o111 != 0 {
			return p, nil
		}
	}
	return "", exec.ErrNotFound
}

// Run implements Runner.
func (r ExecRunner) Run(ctx context.Context, c Cmd) (Result, error) {
	cmd, err := r.command(c)
	if err != nil {
		return Result{}, err
	}
	var out, errb strings.Builder
	cmd.Stdout, cmd.Stderr = &out, &errb
	cmd.WaitDelay = 200 * time.Millisecond
	setProcAttr(cmd)
	if err := cmd.Start(); err != nil {
		return Result{}, err
	}
	waited := make(chan error, 1)
	go func() { waited <- cmd.Wait() }()
	select {
	case err = <-waited:
	case <-ctx.Done():
		killGroup(cmd.Process, false)
		return Result{}, errors.Join(ctx.Err(), <-waited) // waits for the killed process to be reaped
	}
	res := Result{Stdout: out.String(), Stderr: errb.String()}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		res.ExitCode = ee.ExitCode()
		return res, nil
	}
	return res, err
}

// Start implements Runner.
func (r ExecRunner) Start(c Cmd) (Proc, error) {
	cmd, err := r.command(c)
	if err != nil {
		return nil, err
	}
	setProcAttr(cmd)
	p := &execProc{cmd: cmd, lines: make(chan string, 256), done: make(chan struct{})}
	w := &lineWriter{out: p.lines}
	cmd.Stdout, cmd.Stderr = w, w
	// A child that outlives the helper may keep the pipes open; do not wait for it forever.
	cmd.WaitDelay = 200 * time.Millisecond
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	go func() {
		_ = cmd.Wait()
		w.flush()
		close(p.lines)
		close(p.done)
	}()
	return p, nil
}

// lineWriter splits what a process prints into lines.
type lineWriter struct {
	mu  sync.Mutex
	buf []byte
	out chan<- string
}

func (w *lineWriter) Write(b []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.buf = append(w.buf, b...)
	for {
		i := bytes.IndexByte(w.buf, '\n')
		if i < 0 {
			break
		}
		w.out <- strings.TrimRight(string(w.buf[:i]), "\r")
		w.buf = w.buf[i+1:]
	}
	return len(b), nil
}

func (w *lineWriter) flush() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.buf) > 0 {
		w.out <- string(w.buf)
		w.buf = nil
	}
}

type execProc struct {
	cmd   *exec.Cmd
	lines chan string
	done  chan struct{}
}

func (p *execProc) Lines() <-chan string  { return p.lines }
func (p *execProc) Done() <-chan struct{} { return p.done }
func (p *execProc) Stop(grace time.Duration) {
	select {
	case <-p.done: // the leader is gone; end what it left behind
		killGroup(p.cmd.Process, true)
		return
	default:
	}
	killGroup(p.cmd.Process, false)
	select {
	case <-p.done:
	case <-time.After(grace):
	}
	killGroup(p.cmd.Process, true)
	<-p.done
}
