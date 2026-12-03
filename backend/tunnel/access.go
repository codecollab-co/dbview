package tunnel

import (
	"context"

	"github.com/codecollab-co/dbview/core/conn"
	"github.com/codecollab-co/dbview/core/domain"
)

// Access adapts this package to the core's conn.CloudAccess port.
type Access struct {
	// KnownHosts is the known_hosts file for SSH servers (default for every SSH tunnel).
	KnownHosts string
	// Trust is asked about SSH servers seen for the first time; nil refuses them.
	Trust func(ctx context.Context, k HostKey) (bool, error)
	// Options are added to every Open (tests pass a fake runner and short timings).
	Options []Option
}

var _ conn.CloudAccess = Access{}

// OpenTunnel implements conn.CloudAccess.
func (a Access) OpenTunnel(ctx context.Context, req conn.TunnelRequest, report func(conn.TestStep)) (conn.Tunnel, error) {
	spec, err := ParseSettings(req.Settings, req.Secret, req.Host, req.Port, a.KnownHosts)
	if err != nil {
		return nil, err
	}
	opts := append([]Option{WithTrust(a.Trust), WithProgress(func(s Step) { report(toTestStep(s)) })}, a.Options...)
	t, err := Open(ctx, spec, opts...)
	if err != nil {
		return nil, err
	}
	return t, nil
}

// Token implements conn.CloudAccess.
func (a Access) Token(ctx context.Context, req conn.TokenRequest, report func(conn.TestStep)) (domain.Secret, error) {
	spec, err := ParseCredential(req.Settings, req.Host, req.Port, req.User)
	if err != nil {
		return "", err
	}
	return Token(ctx, spec, append([]Option{WithProgress(func(s Step) { report(toTestStep(s)) })}, a.Options...)...)
}

func toTestStep(s Step) conn.TestStep {
	return conn.TestStep{Name: s.Name, OK: s.OK, DurationMs: s.Duration.Milliseconds(), Message: s.Message}
}
