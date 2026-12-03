// Package tunnel opens network paths to databases that are not directly
// reachable (SSH, AWS Session Manager, Azure Bastion, Google IAP and Cloud SQL,
// OCI Bastion) and fetches short-lived database tokens from the cloud CLIs.
// Access adapts it to the core's conn.CloudAccess port.
package tunnel

import (
	"context"
	"sync"
	"time"

	"github.com/codecollab-co/dbview/core/errs"
)

// State is the health of a tunnel.
type State string

// The tunnel states. A failed or closed tunnel never comes back.
const (
	StateUp       State = "up"
	StateDegraded State = "degraded" // lost; restarting
	StateFailed   State = "failed"
	StateClosed   State = "closed"
)

// Health is a snapshot of a tunnel.
type Health struct {
	State    State
	Message  string   // why it is degraded or failed
	Restarts int      // restarts since it opened
	Log      []string // recent output of the helper process, secrets masked
}

// Tunnel is an open path. Connect to LocalAddr (127.0.0.1, random port) instead of the real host.
type Tunnel interface {
	LocalAddr() string
	Health() Health
	Close() error
}

// Step is one stage of opening a tunnel, as shown by "Test connection".
type Step struct {
	Name     string
	OK       bool
	Message  string
	Duration time.Duration
}

// Spec says how to reach Target. It is one of SSHSpec, AWSSSMSpec,
// AzureBastionSpec, GCPIAPSpec, GCPCloudSQLSpec or OCIBastionSpec.
type Spec interface {
	// target is where the tunnel leads, as seen from the far end.
	target() Target
	kind() string
}

// Target is the database host and port at the far end of a tunnel.
type Target struct {
	Host string
	Port int
}

func (t Target) target() Target { return t }

// HostKey identifies an SSH server that is not yet in the known-hosts file.
type HostKey struct {
	Host        string // host:port as dialled
	Type        string // for example ssh-ed25519
	Fingerprint string // SHA256:...
}

// Option changes how Open works.
type Option func(*config)

type config struct {
	runner   Runner
	progress func(Step)
	trust    func(ctx context.Context, k HostKey) (bool, error)
	timing   Timing
}

// Timing holds the intervals of tunnel supervision; tests shorten them.
type Timing struct {
	Ready    time.Duration // how long a helper may take to become ready
	Health   time.Duration // between health checks and SSH keepalives
	Backoff  time.Duration // first restart delay; doubles each try
	KillWait time.Duration // between SIGTERM and SIGKILL
	Restarts int           // restarts before the tunnel is failed
}

// DefaultTiming is what the app uses: 30 s to become ready, a check every 15 s, 3 restarts.
var DefaultTiming = Timing{Ready: 30 * time.Second, Health: 15 * time.Second, Backoff: time.Second, KillWait: 3 * time.Second, Restarts: 3}

// WithRunner replaces the command runner (tests use fake CLIs).
func WithRunner(r Runner) Option { return func(c *config) { c.runner = r } }

// WithProgress receives each stage as it finishes.
func WithProgress(fn func(Step)) Option { return func(c *config) { c.progress = fn } }

// WithTrust is asked whether to trust an SSH server seen for the first time. Without
// it an unknown server is refused with a NextAction of "trust_host_key".
func WithTrust(fn func(ctx context.Context, k HostKey) (bool, error)) Option {
	return func(c *config) { c.trust = fn }
}

// WithTiming replaces DefaultTiming.
func WithTiming(t Timing) Option { return func(c *config) { c.timing = t } }

func newConfig(opts []Option) *config {
	c := &config{timing: DefaultTiming, progress: func(Step) {}}
	for _, o := range opts {
		o(c)
	}
	if c.runner == nil {
		c.runner = ExecRunner{}
	}
	return c
}

// stage runs fn as one named step and reports it.
func (c *config) stage(name string, fn func() (string, error)) error {
	start := time.Now()
	msg, err := fn()
	st := Step{Name: name, OK: err == nil, Message: msg, Duration: time.Since(start)}
	if err != nil {
		st.Message = errs.From(err).Message
	}
	c.progress(st)
	return err
}

// Open opens the tunnel described by spec. Every failure is a TUNNEL_FAILED (or
// INVALID_ARGUMENT) error with a hint. The caller closes the tunnel.
func Open(ctx context.Context, spec Spec, opts ...Option) (Tunnel, error) {
	c := newConfig(opts)
	switch s := spec.(type) {
	case SSHSpec:
		return openSSH(ctx, s, c)
	case OCIBastionSpec:
		return openOCI(ctx, s, c)
	case cliSpec:
		return openCLI(ctx, s, c)
	}
	return nil, errs.Newf(errs.InvalidArgument, "Unknown tunnel kind %q.", spec.kind())
}

// closeOnce makes Close idempotent for the tunnel types.
type closeOnce struct {
	once sync.Once
	err  error
}

func (c *closeOnce) do(fn func() error) error {
	c.once.Do(func() { c.err = fn() })
	return c.err
}

// stateBox is a mutex-guarded Health.
type stateBox struct {
	mu sync.Mutex
	h  Health
}

func (b *stateBox) set(s State, msg string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.h.State == StateClosed || b.h.State == StateFailed {
		return
	}
	b.h.State, b.h.Message = s, msg
}

func (b *stateBox) closed() {
	b.mu.Lock()
	b.h.State, b.h.Message = StateClosed, ""
	b.mu.Unlock()
}

func (b *stateBox) restarted() {
	b.mu.Lock()
	b.h.Restarts++
	b.mu.Unlock()
}

func (b *stateBox) get(log []string) Health {
	b.mu.Lock()
	defer b.mu.Unlock()
	h := b.h
	h.Log = log
	return h
}
