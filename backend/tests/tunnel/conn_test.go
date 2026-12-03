package tunnel_test

import (
	"context"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/codecollab-co/dbview/core/conn"
	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/driver"
	"github.com/codecollab-co/dbview/internal/testkit"
	"github.com/codecollab-co/dbview/secret"
	"github.com/codecollab-co/dbview/tunnel"
)

type connRig struct {
	f       *fakes
	svc     *conn.Service
	drv     *testkit.Driver
	secrets *secret.Memory
}

func newConnRig(t *testing.T, cloud conn.CloudAccess) *connRig {
	t.Helper()
	r := &connRig{f: newFakes(t), drv: &testkit.Driver{Info: driver.ServerInfo{Product: "FakeDB", Version: "1"}}, secrets: secret.NewMemory()}
	reg := driver.NewRegistry()
	reg.Register(driver.DatabaseType{ID: "postgres", Name: "PostgreSQL", DefaultPort: 5432, Dialect: domain.DialectPostgres}, r.drv)
	clock := testkit.FixedClock(time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC), time.Millisecond)
	r.svc = conn.New(testkit.NewRepo(), r.secrets, reg, &testkit.SeqIDs{}, clock)
	if cloud == nil {
		cloud = tunnel.Access{KnownHosts: t.TempDir() + "/known_hosts", Options: r.f.opts()}
	}
	r.svc.WithCloudAccess(cloud)
	return r
}

func (r *connRig) save(t *testing.T, opts map[string]string) domain.Connection {
	t.Helper()
	c, err := r.svc.Save(context.Background(), conn.SaveInput{Connection: domain.Connection{
		Name: "prod", TypeID: "postgres", Host: "mydb.abc.us-west-2.rds.amazonaws.com", User: "app", Database: "main", Options: opts,
	}})
	must(t, err)
	return c
}

// #nosec G101 -- option keys, not credentials
var awsOpts = map[string]string{
	"tunnel.kind": "aws-ssm", "tunnel.aws.instance": "i-0abc", "tunnel.aws.profile": "dev",
	"credential.kind": "aws-rds-iam", "credential.aws.profile": "dev", "keep.me": "yes",
}

func TestOpenConnectsThroughTheTunnelAndClosesItWithTheSession(t *testing.T) {
	r := newConnRig(t, nil)
	c := r.save(t, awsOpts)
	sess, err := r.svc.Open(ctx5(t), c, "", "")
	must(t, err)
	cfg := r.drv.Opened()[0]
	if cfg.Host != "127.0.0.1" || cfg.Port == 5432 || cfg.Port == 0 {
		t.Fatalf("driver must get the local address, got %s:%d", cfg.Host, cfg.Port)
	}
	if !strings.Contains(cfg.Secret.Reveal(), "X-Amz-Signature") {
		t.Fatal("the IAM token must replace the password")
	}
	if cfg.Options["tls.serverName"] != c.Host || cfg.Options["keep.me"] != "yes" || len(cfg.Options) != 2 {
		t.Fatalf("driver options: %v", cfg.Options)
	}
	echo(t, "127.0.0.1:"+itoa(cfg.Port))
	child := r.f.childPID(t)
	must(t, sess.Close())
	eventually(t, "tunnel to close with the session", 3*time.Second, func() bool { return !alive(child) })
	must(t, sess.Close()) // closing twice is fine
}

func TestOpenWithoutTunnelOptionsIsUnchanged(t *testing.T) {
	r := newConnRig(t, nil)
	c := r.save(t, map[string]string{"application_name": "dbview"})
	sess, err := r.svc.Open(ctx5(t), c, "", "")
	must(t, err)
	defer func() { _ = sess.Close() }()
	cfg := r.drv.Opened()[0]
	if cfg.Host != c.Host || cfg.Port != 5432 || cfg.Options["application_name"] != "dbview" {
		t.Fatalf("%+v", cfg)
	}
}

func TestTunnelOptionsWithoutCloudAccessAreRefused(t *testing.T) {
	r := newConnRig(t, nil)
	r.svc.WithCloudAccess(nil)
	_, err := r.svc.Open(ctx5(t), r.save(t, awsOpts), "", "")
	if errs.CodeOf(err) != errs.NotSupported {
		t.Fatalf("got %v", err)
	}
}

func TestFailedOpenLeavesNoTunnelBehind(t *testing.T) {
	r := newConnRig(t, nil)
	r.drv.OpenErr = errs.New(errs.ConnFailed, "no")
	c := r.save(t, map[string]string{"tunnel.kind": "azure-bastion", "tunnel.azure.bastion": "b", "tunnel.azure.resourceGroup": "rg", "tunnel.azure.targetIp": "10.0.0.4"})
	if _, err := r.svc.Open(ctx5(t), c, "", ""); errs.CodeOf(err) != errs.ConnFailed {
		t.Fatalf("got %v", err)
	}
	child := r.f.childPID(t)
	eventually(t, "tunnel to close", 3*time.Second, func() bool { return !alive(child) })
}

func TestTestReportsTheTunnelSteps(t *testing.T) {
	r := newConnRig(t, nil)
	rep := r.svc.Test(ctx5(t), r.save(t, awsOpts))
	var names []string
	for _, s := range rep.Steps {
		names = append(names, s.Name)
		if !s.OK {
			t.Fatalf("step %s failed: %s", s.Name, s.Message)
		}
	}
	want := "get database token,resolve CLI,authenticate,open tunnel,reach target,connect,ping,server version"
	if !rep.OK || strings.Join(names, ",") != want {
		t.Fatalf("ok=%v steps %v", rep.OK, names)
	}
}

func TestTestShowsWhichTunnelStepFailed(t *testing.T) {
	r := newConnRig(t, nil)
	r.f.mode(t, "aws", "expired")
	rep := r.svc.Test(ctx5(t), r.save(t, map[string]string{"tunnel.kind": "aws-ssm", "tunnel.aws.instance": "i-0abc", "tunnel.aws.profile": "dev"}))
	if rep.OK || rep.Failure == nil || !strings.Contains(rep.Failure.Hint, "aws sso login --profile dev") {
		t.Fatalf("%+v", rep)
	}
	last := rep.Steps[len(rep.Steps)-2]
	if last.Name != "authenticate" || last.OK {
		t.Fatalf("steps %+v", rep.Steps)
	}
}

type recordingAccess struct{ got conn.TunnelRequest }

func (a *recordingAccess) OpenTunnel(_ context.Context, req conn.TunnelRequest, _ func(conn.TestStep)) (conn.Tunnel, error) {
	a.got = req
	return nil, errs.New(errs.TunnelFailed, "stop here")
}
func (a *recordingAccess) Token(context.Context, conn.TokenRequest, func(conn.TestStep)) (domain.Secret, error) {
	return "", nil
}

func TestTunnelSecretIsStoredSeparatelyAndRemovedOnDelete(t *testing.T) {
	rec := &recordingAccess{}
	r := newConnRig(t, rec)
	c := r.save(t, map[string]string{"tunnel.kind": "ssh", "tunnel.ssh.host": "bastion", "tunnel.ssh.user": "me", "tunnel.ssh.auth": "password"})
	must(t, r.svc.SetTunnelSecret(ctx5(t), c.ID, "ssh-pw"))
	if c.SecretRef != "" || r.secrets.Len() != 1 {
		t.Fatal("the tunnel secret must not touch the database password slot")
	}
	_, _ = r.svc.Open(ctx5(t), c, "", "")
	if rec.got.Secret.Reveal() != "ssh-pw" || rec.got.Settings["ssh.host"] != "bastion" || rec.got.Host != c.Host || rec.got.Port != 5432 {
		t.Fatalf("request %+v", rec.got)
	}
	must(t, r.svc.Delete(ctx5(t), c.ID))
	if r.secrets.Len() != 0 {
		t.Fatal("deleting the connection must remove the tunnel secret")
	}
}

type pagerDriver struct{ testkit.Driver }

type pagerSession struct{ driver.Session }

func (pagerSession) WrapPage(sql string, _, _ int) string { return sql }

func (d *pagerDriver) Open(ctx context.Context, cfg driver.OpenConfig) (driver.Session, error) {
	s, err := d.Driver.Open(ctx, cfg)
	return pagerSession{s}, err
}

func TestSessionKeepsThePagerCapability(t *testing.T) {
	f := newFakes(t)
	drv := &pagerDriver{}
	reg := driver.NewRegistry()
	reg.Register(driver.DatabaseType{ID: "postgres", DefaultPort: 5432, Dialect: domain.DialectPostgres}, drv)
	svc := conn.New(testkit.NewRepo(), secret.NewMemory(), reg, &testkit.SeqIDs{}, testkit.FixedClock(time.Now(), time.Millisecond)).
		WithCloudAccess(tunnel.Access{Options: f.opts()})
	c, err := svc.Save(ctx5(t), conn.SaveInput{Connection: domain.Connection{Name: "p", TypeID: "postgres", Host: "db", User: "u", Options: map[string]string{
		"tunnel.kind": "gcp-cloudsql", "tunnel.gcp.instanceConnectionName": "p:r:i"}}})
	must(t, err)
	sess, err := svc.Open(ctx5(t), c, "", "")
	must(t, err)
	defer func() { _ = sess.Close() }()
	if _, ok := sess.(driver.Pager); !ok {
		t.Fatal("the wrapped session lost driver.Pager")
	}
}

func itoa(n int) string { return strconv.Itoa(n) }
