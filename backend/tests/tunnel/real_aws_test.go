package tunnel_test

// TestRealAWS runs the AWS tunnel against the user's own account. It is skipped
// unless DBVIEW_REAL_AWS=1 and is never run by the agents or CI; the steps are in
// _plan_docs/12-aws-real-run.md.

import (
	"net"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/driver"
	"github.com/codecollab-co/dbview/driver/pg"
	"github.com/codecollab-co/dbview/tunnel"
)

func TestRealAWS(t *testing.T) {
	if os.Getenv("DBVIEW_REAL_AWS") != "1" {
		t.Skip("DBVIEW_REAL_AWS is not 1")
	}
	env := func(k, def string) string {
		if v := os.Getenv(k); v != "" {
			return v
		}
		if def == "" {
			t.Fatalf("set %s (see _plan_docs/12-aws-real-run.md)", k)
		}
		return def
	}
	port, _ := strconv.Atoi(env("REAL_AWS_DB_PORT", "5432"))
	host, user := env("REAL_AWS_DB_HOST", ""), env("REAL_AWS_DB_USER", "")
	spec := tunnel.AWSSSMSpec{
		Target: tunnel.Target{Host: host, Port: port}, Instance: env("REAL_AWS_INSTANCE", ""),
		Profile: env("REAL_AWS_PROFILE", ""), Region: env("REAL_AWS_REGION", ""),
	}
	progress := tunnel.WithProgress(func(s tunnel.Step) {
		t.Logf("step %-14s ok=%-5v %v %s", s.Name, s.OK, s.Duration.Round(10e6), s.Message)
	})

	var secret domain.Secret
	if os.Getenv("REAL_AWS_IAM") == "1" {
		cred, err := tunnel.ParseCredential(map[string]string{"kind": "aws-rds-iam", "aws.profile": spec.Profile, "aws.region": spec.Region}, host, port, user)
		must(t, err)
		secret, err = tunnel.Token(ctx5(t), cred, progress)
		must(t, err)
	} else {
		secret = domain.Secret(env("REAL_AWS_DB_PASSWORD", ""))
	}

	// the real runner: the machine's PATH and HOME, so the aws CLI finds its own sign-in
	tun, err := tunnel.Open(ctx5(t), spec, progress)
	must(t, err)
	h, p, _ := net.SplitHostPort(tun.LocalAddr())
	n, _ := strconv.Atoi(p)
	sess, err := pg.Driver{}.Open(ctx5(t), driver.OpenConfig{Host: h, Port: n, User: user, Secret: secret, Database: env("REAL_AWS_DB_NAME", "postgres"), TLS: domain.TLSRequire})
	must(t, err)
	info, err := sess.ServerInfo(ctx5(t))
	must(t, err)
	t.Logf("connected through the tunnel: %s %s", info.Product, info.Version)
	must(t, sess.Close())
	t.Logf("tunnel log:\n%s", strings.Join(tun.Health().Log, "\n"))
	must(t, tun.Close())

	if out, _ := exec.Command("pgrep", "-fl", "ssm start-session").Output(); len(out) > 0 { // #nosec G204 -- fixed command
		t.Fatalf("a session-manager process is still running after Close:\n%s", out)
	}
}
