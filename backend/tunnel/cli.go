package tunnel

import (
	"context"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/codecollab-co/dbview/core/errs"
)

// ringSize is how many lines of helper output are kept for the tunnel log.
const ringSize = 200

type ring struct {
	mu    sync.Mutex
	lines []string
}

func (r *ring) add(line string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.lines = append(r.lines, mask(line))
	if len(r.lines) > ringSize {
		r.lines = r.lines[len(r.lines)-ringSize:]
	}
}

func (r *ring) snapshot() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.lines...)
}

// cliTunnel supervises a helper process that listens on a local port (design: _architecture_docs/07 section 3).
type cliTunnel struct {
	cfg  *config
	prov cliProvider
	port int
	log  ring
	box  stateBox
	closeOnce

	cancel context.CancelFunc
	wg     sync.WaitGroup
	mu     sync.Mutex // guards proc
	proc   Proc
}

func openCLI(ctx context.Context, s cliSpec, c *config) (Tunnel, error) {
	p := s.provider()
	if err := checkCLI(ctx, c, p); err != nil {
		return nil, err
	}
	port, err := freePort()
	if err != nil {
		return nil, errs.Wrap(errs.TunnelFailed, "Could not find a free local port.", err)
	}
	t := &cliTunnel{cfg: c, prov: p, port: port}
	t.box.h.State = StateUp
	runCtx, cancel := context.WithCancel(context.Background())
	t.cancel = cancel
	if err := c.stage("open tunnel", func() (string, error) { return "", t.startAndWait(ctx) }); err != nil {
		cancel()
		return nil, err
	}
	if err := c.stage("reach target", func() (string, error) { return "", dialLocal(ctx, t.LocalAddr(), 5*time.Second) }); err != nil {
		_ = t.Close()
		return nil, err
	}
	t.wg.Add(1)
	go t.supervise(runCtx)
	return t, nil
}

// checkCLI runs the "resolve CLI" and "authenticate" stages.
func checkCLI(ctx context.Context, c *config, p cliProvider) error {
	if err := c.stage("resolve CLI", func() (string, error) {
		for _, b := range p.binaries {
			if _, err := c.runner.LookPath(b); err != nil {
				return "", missingCLI(b)
			}
		}
		return strings.Join(p.binaries, ", "), nil
	}); err != nil {
		return err
	}
	if p.auth == nil {
		return nil
	}
	return c.stage("authenticate", func() (string, error) {
		res, err := c.runner.Run(ctx, *p.auth)
		if err != nil {
			return "", errs.Wrap(errs.TunnelFailed, p.label+" sign-in check could not run.", err).WithHint("Check that the CLI works in a terminal.")
		}
		if res.ExitCode != 0 {
			return "", explain(errs.TunnelFailed, p.label, res.Stderr+"\n"+res.Stdout, p.hints)
		}
		if p.needOutput && strings.TrimSpace(res.Stdout) == "" {
			return "", explain(errs.TunnelFailed, p.label, "You do not currently have an active account selected", p.hints)
		}
		return "", nil
	})
}

func (t *cliTunnel) LocalAddr() string { return "127.0.0.1:" + itoa(t.port) }

func (t *cliTunnel) Health() Health { return t.box.get(t.log.snapshot()) }

// startAndWait starts the helper and waits until it prints its ready line.
func (t *cliTunnel) startAndWait(ctx context.Context) error {
	proc, err := t.cfg.runner.Start(t.prov.start(t.port))
	if err != nil {
		return missingCLI(t.prov.binaries[0])
	}
	t.mu.Lock()
	t.proc = proc
	t.mu.Unlock()
	ready, logged := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(logged)
		var once sync.Once
		for line := range proc.Lines() {
			t.log.add(line)
			if t.prov.ready.MatchString(line) {
				once.Do(func() { close(ready) })
			}
		}
	}()
	timer := time.NewTimer(t.cfg.timing.Ready)
	defer timer.Stop()
	select {
	case <-ready:
		return nil
	case <-proc.Done():
		<-logged // the log reader has seen every line
		proc.Stop(t.cfg.timing.KillWait)
		return explain(errs.TunnelFailed, t.prov.label, strings.Join(t.log.snapshot(), "\n"), t.prov.hints)
	case <-timer.C:
		proc.Stop(t.cfg.timing.KillWait)
		return explain(errs.Timeout, t.prov.label, strings.Join(t.log.snapshot(), "\n"), t.prov.hints).
			WithHint("The tunnel did not start in time. Check the sign-in and the instance, then try again.").AsRetryable()
	case <-ctx.Done():
		proc.Stop(t.cfg.timing.KillWait)
		return errs.From(ctx.Err())
	}
}

// supervise checks health and restarts the helper when it is lost.
func (t *cliTunnel) supervise(ctx context.Context) {
	defer t.wg.Done()
	tick := time.NewTicker(t.cfg.timing.Health)
	defer tick.Stop()
	for {
		t.mu.Lock()
		proc := t.proc
		t.mu.Unlock()
		lost := false
		for !lost {
			select {
			case <-ctx.Done():
				return
			case <-proc.Done():
				lost = true
			case <-tick.C:
				lost = dialLocal(ctx, t.LocalAddr(), time.Second) != nil
			}
		}
		t.box.set(StateDegraded, "The tunnel was lost; restarting.")
		proc.Stop(t.cfg.timing.KillWait)
		if !t.restart(ctx) {
			return
		}
	}
}

// restart tries to bring the helper back, with doubling delays. It reports whether it did.
func (t *cliTunnel) restart(ctx context.Context) bool {
	var last error
	for i := 0; i < t.cfg.timing.Restarts; i++ {
		select {
		case <-ctx.Done():
			return false
		case <-time.After(t.cfg.timing.Backoff << i):
		}
		if last = t.startAndWait(ctx); last == nil {
			t.box.restarted()
			t.box.set(StateUp, "")
			return true
		}
	}
	msg := "The tunnel could not be restarted."
	if e, ok := errs.As(last); ok {
		msg = e.Message
	}
	t.box.set(StateFailed, msg)
	return false
}

// Close ends the helper and everything it started.
func (t *cliTunnel) Close() error {
	return t.do(func() error {
		t.cancel()
		t.wg.Wait()
		t.mu.Lock()
		proc := t.proc
		t.mu.Unlock()
		if proc != nil {
			proc.Stop(t.cfg.timing.KillWait)
		}
		t.box.closed()
		return nil
	})
}

// freePort asks the system for a free port on 127.0.0.1. The CLI binds it a moment later.
func freePort() (int, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer func() { _ = ln.Close() }()
	return ln.Addr().(*net.TCPAddr).Port, nil
}

// dialLocal waits up to d for addr to accept a connection.
func dialLocal(ctx context.Context, addr string, d time.Duration) error {
	deadline := time.Now().Add(d)
	for {
		conn, err := (&net.Dialer{Timeout: time.Second}).DialContext(ctx, "tcp", addr)
		if err == nil {
			_ = conn.Close()
			return nil
		}
		if time.Now().After(deadline) || ctx.Err() != nil {
			return errs.Wrap(errs.TunnelFailed, "The local port is open but nothing answered on it.", err).
				WithHint("Check that the target host and port are right and reachable from the far end.")
		}
		time.Sleep(100 * time.Millisecond)
	}
}
