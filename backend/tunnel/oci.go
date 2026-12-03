package tunnel

import (
	"context"
	"encoding/json"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/codecollab-co/dbview/core/errs"
)

// Flags checked against Oracle docs (oci bastion session create-port-forwarding, connecting to
// port forwarding sessions) on 2026-12-02. The session is created with the oci CLI; the forward
// itself is an in-process SSH tunnel to the bastion, so no ssh binary is needed.

func (s OCIBastionSpec) global() []string {
	var g []string
	if s.Profile != "" {
		g = append(g, "--profile", s.Profile)
	}
	if s.Region != "" {
		g = append(g, "--region", s.Region)
	}
	return g
}

func (s OCIBastionSpec) provider() cliProvider {
	return cliProvider{
		label: "Oracle Cloud", binaries: []string{"oci"}, hints: hintCtx{profile: s.Profile, region: s.Region},
		auth: &Cmd{Name: "oci", Args: append([]string{"iam", "region", "list", "--output", "json"}, s.global()...)},
	}
}

type ociSession struct {
	Data struct {
		ID    string `json:"id"`
		State string `json:"lifecycle-state"`
	} `json:"data"`
}

func (s OCIBastionSpec) run(ctx context.Context, c *config, args ...string) (ociSession, error) {
	var out ociSession
	res, err := c.runner.Run(ctx, Cmd{Name: "oci", Args: append(args, s.global()...)})
	if err != nil {
		return out, errs.Wrap(errs.TunnelFailed, "The OCI CLI could not run.", err)
	}
	if res.ExitCode != 0 {
		return out, explain(errs.TunnelFailed, "Oracle Cloud", res.Stderr+"\n"+res.Stdout, s.provider().hints)
	}
	if err := json.Unmarshal([]byte(res.Stdout), &out); err != nil || out.Data.ID == "" {
		return out, errs.New(errs.TunnelFailed, "The OCI CLI answered with something DBView cannot read.").
			WithHint("Update the OCI CLI, or run the command in a terminal to see what it prints.")
	}
	return out, nil
}

type ociTunnel struct {
	Tunnel
	closeOnce
	forget func()
}

func (t *ociTunnel) Close() error {
	return t.do(func() error {
		err := t.Tunnel.Close()
		t.forget()
		return err
	})
}

func openOCI(ctx context.Context, s OCIBastionSpec, c *config) (Tunnel, error) {
	if err := checkCLI(ctx, c, s.provider()); err != nil {
		return nil, err
	}
	var id string
	if err := c.stage("create session", func() (string, error) {
		sess, err := s.run(ctx, c, "bastion", "session", "create-port-forwarding", "--bastion-id", s.BastionID,
			"--ssh-public-key-file", s.PublicKeyFile, "--target-private-ip", s.Host,
			"--target-port", itoa(s.Port), "--session-ttl", itoa(s.TTLSeconds))
		id = sess.Data.ID
		return "", err
	}); err != nil {
		return nil, err
	}
	forget := func() {
		// Best effort: the session ends by itself when its time to live runs out.
		dctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		_, _ = c.runner.Run(dctx, Cmd{Name: "oci", Args: append([]string{"bastion", "session", "delete", "--session-id", id, "--force"}, s.global()...)})
	}
	if err := c.stage("wait for session", func() (string, error) { return "", s.waitActive(ctx, c, id) }); err != nil {
		forget()
		return nil, err
	}
	inner := *c
	inner.progress = func(st Step) {
		if st.Name == "authenticate" {
			st.Name = "connect to bastion"
		}
		c.progress(st)
	}
	host, port := "host.bastion."+s.Region+".oci.oraclecloud.com", 22
	if s.BastionAddr != "" {
		h, p, err := net.SplitHostPort(s.BastionAddr)
		n, _ := strconv.Atoi(p)
		if err != nil || n == 0 {
			forget()
			return nil, errs.New(errs.InvalidArgument, "The bastion address must be host:port.").WithDetail("field: tunnel.oci.bastionAddr")
		}
		host, port = h, n
	}
	t, err := openSSH(ctx, SSHSpec{
		Target: s.Target, SSHHost: host, SSHPort: port, User: id,
		Auth: SSHKey, KeyFile: s.PrivateKeyFile, Secret: s.Secret, KnownHosts: s.KnownHosts,
	}, &inner)
	if err != nil {
		forget()
		return nil, err
	}
	return &ociTunnel{Tunnel: t, forget: forget}, nil
}

// waitActive polls until the session can take connections.
func (s OCIBastionSpec) waitActive(ctx context.Context, c *config, id string) error {
	deadline := time.Now().Add(4 * c.timing.Ready)
	for {
		sess, err := s.run(ctx, c, "bastion", "session", "get", "--session-id", id)
		if err != nil {
			return err
		}
		switch strings.ToUpper(sess.Data.State) {
		case "ACTIVE":
			return nil
		case "FAILED", "DELETED", "DELETING":
			return errs.Newf(errs.TunnelFailed, "The bastion session ended in state %s.", sess.Data.State).
				WithHint("Check the bastion's allowed CIDR, the target IP and port, and your policies.")
		}
		if time.Now().After(deadline) {
			return errs.New(errs.Timeout, "The bastion session did not become active in time.").AsRetryable()
		}
		select {
		case <-ctx.Done():
			return errs.From(ctx.Err())
		case <-time.After(c.timing.Backoff):
		}
	}
}
