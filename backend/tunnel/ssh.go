package tunnel

import (
	"context"
	"crypto/x509"
	"errors"
	"io"
	"net"
	"os"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"

	"github.com/codecollab-co/dbview/core/errs"
)

const (
	sshDialTimeout      = 15 * time.Second
	sshKeepaliveTimeout = 10 * time.Second
)

// sshTunnel forwards a local listener through an SSH connection and keeps that connection alive.
type sshTunnel struct {
	spec SSHSpec
	cfg  *config
	ln   net.Listener
	box  stateBox
	closeOnce

	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup
	mu     sync.RWMutex
	client *ssh.Client // nil while reconnecting
}

func openSSH(ctx context.Context, s SSHSpec, c *config) (Tunnel, error) {
	var client *ssh.Client
	if err := c.stage("authenticate", func() (string, error) {
		var err error
		client, err = dialSSH(ctx, s, c)
		return "signed in to " + s.SSHHost, err
	}); err != nil {
		return nil, err
	}
	t := &sshTunnel{spec: s, cfg: c, client: client}
	t.box.h.State = StateUp
	if err := c.stage("open tunnel", func() (string, error) {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			return "", errs.Wrap(errs.TunnelFailed, "Could not open a local port for the tunnel.", err).
				WithHint("Close programs that use many ports, then try again.")
		}
		t.ln = ln
		return t.LocalAddr(), nil
	}); err != nil {
		_ = client.Close()
		return nil, err
	}
	if err := c.stage("reach target", func() (string, error) {
		conn, err := client.Dial("tcp", net.JoinHostPort(s.Host, itoa(s.Port)))
		if err != nil {
			return "", errs.Wrap(errs.TunnelFailed, "The SSH server could not reach the database host.", err).
				WithDetail(net.JoinHostPort(s.Host, itoa(s.Port))).
				WithHint("Check the database host and port as the SSH server sees them, and that the server allows TCP forwarding.")
		}
		return "", conn.Close()
	}); err != nil {
		_ = t.ln.Close()
		_ = client.Close()
		return nil, err
	}
	t.ctx, t.cancel = context.WithCancel(context.Background())
	t.wg.Add(2)
	go t.accept()
	go t.supervise()
	return t, nil
}

func (t *sshTunnel) LocalAddr() string { return t.ln.Addr().String() }
func (t *sshTunnel) Health() Health    { return t.box.get(nil) }

func (t *sshTunnel) current() *ssh.Client {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.client
}

func (t *sshTunnel) accept() {
	defer t.wg.Done()
	for {
		local, err := t.ln.Accept()
		if err != nil {
			return
		}
		t.wg.Add(1)
		go t.forward(local)
	}
}

func (t *sshTunnel) forward(local net.Conn) {
	defer t.wg.Done()
	defer func() { _ = local.Close() }()
	c := t.current()
	if c == nil {
		return // reconnecting: the driver sees a closed connection and may retry
	}
	remote, err := c.Dial("tcp", net.JoinHostPort(t.spec.Host, itoa(t.spec.Port)))
	if err != nil {
		return
	}
	defer func() { _ = remote.Close() }()
	done := make(chan struct{}, 2)
	go func() { _, _ = io.Copy(remote, local); done <- struct{}{} }()
	go func() { _, _ = io.Copy(local, remote); done <- struct{}{} }()
	select {
	case <-done:
	case <-t.ctx.Done():
	}
}

// supervise sends keepalives and reconnects when the SSH connection drops.
func (t *sshTunnel) supervise() {
	defer t.wg.Done()
	for {
		c := t.current()
		dead := make(chan struct{})
		go func() { _ = c.Wait(); close(dead) }()
		tick := time.NewTicker(t.cfg.timing.Health)
	watch:
		for {
			select {
			case <-t.ctx.Done():
				tick.Stop()
				return
			case <-dead:
				break watch
			case <-tick.C:
				if !keepalive(c) {
					_ = c.Close()
					break watch
				}
			}
		}
		tick.Stop()
		t.box.set(StateDegraded, "The SSH connection was lost; reconnecting.")
		t.mu.Lock()
		t.client = nil
		t.mu.Unlock()
		if !t.reconnect() {
			return
		}
	}
}

func keepalive(c *ssh.Client) bool {
	ok := make(chan bool, 1)
	go func() { _, _, err := c.SendRequest("keepalive@openssh.com", true, nil); ok <- err == nil }()
	select {
	case v := <-ok:
		return v
	case <-time.After(sshKeepaliveTimeout):
		return false
	}
}

func (t *sshTunnel) reconnect() bool {
	var last error
	for i := 0; i < t.cfg.timing.Restarts; i++ {
		select {
		case <-t.ctx.Done():
			return false
		case <-time.After(t.cfg.timing.Backoff << i):
		}
		ctx, cancel := context.WithTimeout(t.ctx, sshDialTimeout)
		c, err := dialSSH(ctx, t.spec, t.cfg)
		cancel()
		if err == nil {
			t.mu.Lock()
			t.client = c
			t.mu.Unlock()
			t.box.restarted()
			t.box.set(StateUp, "")
			return true
		}
		last = err
		if e, ok := errs.As(err); !ok || !e.Retryable {
			break // a changed key or a refused login will not fix itself
		}
	}
	msg := "The SSH connection could not be restored."
	if e, ok := errs.As(last); ok {
		msg = e.Message
	}
	t.box.set(StateFailed, msg)
	return false
}

// Close stops listening and drops the SSH connection.
func (t *sshTunnel) Close() error {
	return t.do(func() error {
		t.cancel()
		_ = t.ln.Close()
		if c := t.current(); c != nil {
			_ = c.Close()
		}
		t.wg.Wait()
		t.box.closed()
		return nil
	})
}

// dialSSH connects, checks the host key and signs in.
func dialSSH(ctx context.Context, s SSHSpec, c *config) (*ssh.Client, error) {
	auth, closeAuth, err := authMethods(s)
	if err != nil {
		return nil, err
	}
	defer closeAuth()
	hc := &hostChecker{ctx: ctx, path: s.KnownHosts, trust: c.trust}
	if hc.path == "" {
		return nil, errs.New(errs.InvalidArgument, "No known hosts file was given for the SSH tunnel.").WithDetail("field: tunnel.ssh.knownHosts")
	}
	conf := &ssh.ClientConfig{User: s.User, Auth: auth, HostKeyCallback: hc.callback, Timeout: sshDialTimeout}
	addr := net.JoinHostPort(s.SSHHost, itoa(s.SSHPort))
	client, err := handshake(ctx, addr, conf)
	if err != nil && hc.wantAlgs != nil && hc.err == nil {
		conf.HostKeyAlgorithms, hc.wantAlgs = hc.wantAlgs, nil // the server prefers a key type we have no record of
		client, err = handshake(ctx, addr, conf)
	}
	if err != nil {
		return nil, mapSSHError(err, hc, s, addr)
	}
	return client, nil
}

func handshake(ctx context.Context, addr string, conf *ssh.ClientConfig) (*ssh.Client, error) {
	conn, err := (&net.Dialer{Timeout: conf.Timeout}).DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, err
	}
	_ = conn.SetDeadline(time.Now().Add(sshDialTimeout))
	cc, chans, reqs, err := ssh.NewClientConn(conn, addr, conf)
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	_ = conn.SetDeadline(time.Time{})
	return ssh.NewClient(cc, chans, reqs), nil
}

func mapSSHError(err error, hc *hostChecker, s SSHSpec, addr string) error {
	if hc.err != nil {
		return hc.err
	}
	if ctxErr := context.Cause(hc.ctx); ctxErr != nil {
		return errs.From(ctxErr)
	}
	// "message type 51" is x/crypto's wording when a server refuses the keyboard-interactive fallback.
	if strings.Contains(err.Error(), "unable to authenticate") || strings.Contains(err.Error(), "unexpected message type 51") {
		hint := "Check the user name and password."
		switch s.Auth {
		case SSHKey:
			hint = "Check that the server has the public key of " + s.KeyFile + " for user " + s.User + "."
		case SSHAgent:
			hint = "Check that your agent holds a key the server accepts (ssh-add -l)."
		}
		return errs.Wrap(errs.AuthFailed, "The SSH server rejected the login.", err).WithHint(hint)
	}
	return errs.Wrap(errs.TunnelFailed, "Could not connect to the SSH server.", err).WithDetail(addr).
		WithHint("Check the host and port, and that the server is reachable from this computer.").AsRetryable()
}

// authMethods builds the login for s. The returned func releases the agent connection.
func authMethods(s SSHSpec) ([]ssh.AuthMethod, func(), error) {
	noop := func() {}
	switch s.Auth {
	case SSHPassword:
		pw := s.Secret.Reveal()
		return []ssh.AuthMethod{
			ssh.Password(pw),
			ssh.KeyboardInteractive(func(_, _ string, qs []string, _ []bool) ([]string, error) {
				a := make([]string, len(qs))
				for i := range a {
					a[i] = pw
				}
				return a, nil
			}),
		}, noop, nil
	case SSHKey:
		signer, err := loadKey(s)
		if err != nil {
			return nil, noop, err
		}
		return []ssh.AuthMethod{ssh.PublicKeys(signer)}, noop, nil
	case SSHAgent:
		sock := os.Getenv("SSH_AUTH_SOCK")
		if sock == "" {
			return nil, noop, errs.New(errs.TunnelFailed, "No SSH agent is running.").
				WithHint("Start your SSH agent and add a key with ssh-add, or choose another login method.")
		}
		conn, err := net.Dial("unix", sock) // #nosec G704 -- SSH_AUTH_SOCK is the user's own agent socket
		if err != nil {
			return nil, noop, errs.Wrap(errs.TunnelFailed, "Could not talk to the SSH agent.", err).WithHint("Check SSH_AUTH_SOCK.")
		}
		return []ssh.AuthMethod{ssh.PublicKeysCallback(agent.NewClient(conn).Signers)}, func() { _ = conn.Close() }, nil
	}
	return nil, noop, errs.New(errs.InvalidArgument, "The SSH login must be password, key or agent.").WithDetail("field: tunnel.ssh.auth")
}

func loadKey(s SSHSpec) (ssh.Signer, error) {
	home, _ := os.UserHomeDir()
	path := expandHome(s.KeyFile, home)
	pem, err := os.ReadFile(path) // #nosec G304 -- the user chose this key file
	if err != nil {
		return nil, errs.Wrap(errs.TunnelFailed, "Could not read the SSH key file.", err).WithDetail(path).
			WithHint("Check the path and that DBView may read the file.")
	}
	signer, err := ssh.ParsePrivateKey(pem)
	var missing *ssh.PassphraseMissingError
	if errors.As(err, &missing) {
		if s.Secret.Empty() {
			return nil, errs.New(errs.AuthFailed, "The SSH key needs its passphrase.").WithHint("Enter the key's passphrase in the connection settings.")
		}
		signer, err = ssh.ParsePrivateKeyWithPassphrase(pem, []byte(s.Secret.Reveal()))
		if errors.Is(err, x509.IncorrectPasswordError) {
			return nil, errs.New(errs.AuthFailed, "The passphrase of the SSH key is wrong.").WithHint("Enter the key's passphrase again.")
		}
	}
	if err != nil {
		return nil, errs.Wrap(errs.TunnelFailed, "The SSH key file could not be read as a private key.", err).WithDetail(path).
			WithHint("Use an OpenSSH or PEM private key, not the .pub file.")
	}
	return signer, nil
}
