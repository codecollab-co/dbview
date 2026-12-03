package conn

import (
	"context"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/driver"
)

// Tunnel and cloud-credential settings live in Connection.Options under these
// keys (see _architecture_docs/07-tunnel-architecture.md):
//
//	tunnel.kind        ssh | aws-ssm | azure-bastion | gcp-iap | gcp-cloudsql | oci-bastion
//	tunnel.<kind>.*    settings of that kind (host, profile, region, ...)
//	credential.kind    password (default) | aws-rds-iam | azure-entra
//	credential.*       settings of that kind
//
// The tunnel secret (SSH password or key passphrase) is stored under tunnelSecretRef.
const (
	tunnelPrefix     = "tunnel."
	credentialPrefix = "credential." // #nosec G101 -- an option key prefix, not a credential
	// TunnelKindKey and CredentialKindKey are the option keys that switch the features on.
	TunnelKindKey     = tunnelPrefix + "kind"
	CredentialKindKey = credentialPrefix + "kind"
	// TLSServerNameKey carries the real host name to a driver when it connects through a
	// tunnel, so certificate checks can still use it.
	TLSServerNameKey = "tls.serverName"
)

// tunnelOpenTimeout bounds opening a tunnel, which may wait for a CLI to sign in.
const tunnelOpenTimeout = 45 * time.Second

// CloudAccess is the port to tunnels and short-lived database credentials. The
// adapter lives in dbview/tunnel (core cannot import it).
type CloudAccess interface {
	// OpenTunnel opens the network path to req.Host:req.Port. It reports each stage
	// through report as it finishes and returns a failure with a hint when one stage fails.
	OpenTunnel(ctx context.Context, req TunnelRequest, report func(TestStep)) (Tunnel, error)
	// Token returns a short-lived database password for req.
	Token(ctx context.Context, req TokenRequest, report func(TestStep)) (domain.Secret, error)
}

// TunnelRequest asks for a path to a database host. Settings holds the options with
// the "tunnel." prefix removed; Secret is the SSH password or key passphrase.
type TunnelRequest struct {
	Settings map[string]string
	Secret   domain.Secret
	Host     string
	Port     int
}

// TokenRequest asks for a database token. Settings holds the options with the
// "credential." prefix removed.
type TokenRequest struct {
	Settings map[string]string
	Host     string
	Port     int
	User     string
}

// Tunnel is an open network path. LocalAddr is a host:port on 127.0.0.1.
type Tunnel interface {
	LocalAddr() string
	Close() error
}

// WithCloudAccess enables tunnels and cloud credentials. It returns s for chaining.
func (s *Service) WithCloudAccess(a CloudAccess) *Service {
	s.cloud = a
	return s
}

// SetTunnelSecret stores or (for an empty secret) removes the SSH password or key
// passphrase of a connection.
func (s *Service) SetTunnelSecret(ctx context.Context, id domain.ConnectionID, v domain.Secret) error {
	if _, err := s.repo.Get(ctx, id); err != nil {
		return err
	}
	if v.Empty() {
		return s.deleteTunnelSecret(id)
	}
	if err := s.secrets.Set(tunnelSecretRef(id), v); err != nil {
		return secretError("save the tunnel password", err)
	}
	return nil
}

func tunnelSecretRef(id domain.ConnectionID) string { return "connection/" + string(id) + "/tunnel" }

func (s *Service) deleteTunnelSecret(id domain.ConnectionID) error {
	if err := s.secrets.Delete(tunnelSecretRef(id)); err != nil {
		return secretError("remove the tunnel password", err)
	}
	return nil
}

// settingsWith returns the options that start with prefix, without the prefix.
func settingsWith(opts map[string]string, prefix string) map[string]string {
	out := map[string]string{}
	for k, v := range opts {
		if rest, ok := strings.CutPrefix(k, prefix); ok {
			out[rest] = v
		}
	}
	return out
}

type tunnelSecretKey struct{}

// WithTunnelSecret makes Open use v for the SSH password or key passphrase instead of the saved one. The
// connection test uses it for a secret that was typed but not saved.
func WithTunnelSecret(ctx context.Context, v domain.Secret) context.Context {
	return context.WithValue(ctx, tunnelSecretKey{}, v)
}

type reporterKey struct{}

// withReporter makes Open send its tunnel stages to fn; Test uses it.
func withReporter(ctx context.Context, fn func(TestStep)) context.Context {
	return context.WithValue(ctx, reporterKey{}, fn)
}

func reportTo(ctx context.Context) func(TestStep) {
	if fn, ok := ctx.Value(reporterKey{}).(func(TestStep)); ok {
		return fn
	}
	return func(TestStep) {}
}

// applyAccess routes cfg through the connection's tunnel and swaps in a cloud
// token when the connection asks for them. release closes the tunnel; it is never nil.
func (s *Service) applyAccess(ctx context.Context, c domain.Connection, cfg driver.OpenConfig) (driver.OpenConfig, func() error, error) {
	noop := func() error { return nil }
	tunnelKind, credKind := c.Options[TunnelKindKey], c.Options[CredentialKindKey]
	hasTunnel := tunnelKind != "" && tunnelKind != "none"
	hasCred := credKind != "" && credKind != "password"
	// The driver gets no tunnel or credential settings: they are not connection parameters.
	cfg.Options = nil
	for k, v := range c.Options {
		if !strings.HasPrefix(k, tunnelPrefix) && !strings.HasPrefix(k, credentialPrefix) {
			if cfg.Options == nil {
				cfg.Options = map[string]string{}
			}
			cfg.Options[k] = v
		}
	}
	if !hasTunnel && !hasCred {
		return cfg, noop, nil
	}
	if s.cloud == nil {
		return cfg, noop, errs.New(errs.NotSupported, "Tunnels and cloud sign-in are not available in this build.").
			WithHint("Remove the tunnel or credential settings from the connection.")
	}
	ctx, cancel := context.WithTimeout(ctx, tunnelOpenTimeout)
	defer cancel()
	report := reportTo(ctx)

	release := noop
	if hasCred {
		tok, err := s.cloud.Token(ctx, TokenRequest{Settings: settingsWith(c.Options, credentialPrefix), Host: c.Host, Port: c.Port, User: c.User}, report)
		if err != nil {
			return cfg, noop, err
		}
		cfg.Secret = tok
	}
	if hasTunnel {
		var secret domain.Secret
		if v, ok := ctx.Value(tunnelSecretKey{}).(domain.Secret); ok {
			secret = v
		} else if v, err := s.secrets.Get(tunnelSecretRef(c.ID)); err == nil {
			secret = v
		} else if errs.CodeOf(err) != errs.NotFound {
			return cfg, noop, secretError("read the tunnel password", err)
		}
		t, err := s.cloud.OpenTunnel(ctx, TunnelRequest{Settings: settingsWith(c.Options, tunnelPrefix), Secret: secret, Host: c.Host, Port: c.Port}, report)
		if err != nil {
			return cfg, noop, err
		}
		host, port, err := splitLocal(t.LocalAddr())
		if err != nil {
			_ = t.Close()
			return cfg, noop, err
		}
		if cfg.Options == nil {
			cfg.Options = map[string]string{}
		}
		cfg.Options[TLSServerNameKey] = cfg.Host
		cfg.Host, cfg.Port = host, port
		release = t.Close
	}
	return cfg, release, nil
}

// attach ties the tunnel to the session: closing the session closes the tunnel.
func attach(sess driver.Session, err error, release func() error) (driver.Session, error) {
	if err != nil {
		_ = release()
		return nil, err
	}
	t := &tunneledSession{Session: sess, release: release}
	p, isPager := sess.(driver.Pager)
	c, isCopier := sess.(driver.Copier)
	switch {
	case isPager && isCopier:
		return &tunneledPagerCopierSession{tunneledSession: t, Pager: p, Copier: c}, nil
	case isPager:
		return &tunneledPagerSession{tunneledSession: t, Pager: p}, nil
	case isCopier:
		return &tunneledCopierSession{tunneledSession: t, Copier: c}, nil
	}
	return t, nil
}

type tunneledSession struct {
	driver.Session
	release func() error
	once    sync.Once
	err     error
}

func (t *tunneledSession) Close() error {
	err := t.Session.Close()
	t.once.Do(func() { t.err = t.release() })
	if err != nil {
		return err
	}
	return t.err
}

// tunneledPagerSession keeps the optional Pager capability of the session.
type tunneledPagerSession struct {
	*tunneledSession
	driver.Pager
}

// tunneledCopierSession keeps the optional Copier capability (COPY FROM STDIN) of the session.
type tunneledCopierSession struct {
	*tunneledSession
	driver.Copier
}

// tunneledPagerCopierSession keeps both.
type tunneledPagerCopierSession struct {
	*tunneledSession
	driver.Pager
	driver.Copier
}

func splitLocal(addr string) (string, int, error) {
	h, p, err := net.SplitHostPort(addr)
	if err == nil {
		var n int
		if n, err = strconv.Atoi(p); err == nil {
			return h, n, nil
		}
	}
	return "", 0, errs.Wrap(errs.Internal, "The tunnel returned an address DBView cannot read.", err).WithDetail(addr)
}
