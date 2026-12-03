package tunnel_test

import (
	"strings"
	"testing"
	"time"

	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/tunnel"
)

var db = tunnel.Target{Host: "db.internal", Port: 5432}

func TestAWSSSMOpensForwardsAndClosesTheProcessGroup(t *testing.T) {
	f := newFakes(t)
	var steps []tunnel.Step
	tun, err := tunnel.Open(ctx5(t), tunnel.AWSSSMSpec{Target: db, Instance: "i-0abc", Profile: "dev", Region: "eu-west-1"},
		f.opts(tunnel.WithProgress(func(s tunnel.Step) { steps = append(steps, s) }))...)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(stepNames(steps), ","); got != "resolve CLI,authenticate,open tunnel,reach target" {
		t.Fatalf("steps: %s", got)
	}
	if !strings.HasPrefix(tun.LocalAddr(), "127.0.0.1:") {
		t.Fatalf("must bind 127.0.0.1 only: %s", tun.LocalAddr())
	}
	echo(t, tun.LocalAddr())
	calls := f.calls(t)
	for _, want := range []string{"--target i-0abc", "AWS-StartPortForwardingSessionToRemoteHost", `"host":["db.internal"]`, `"portNumber":["5432"]`, "--profile dev", "--region eu-west-1"} {
		if !strings.Contains(calls, want) {
			t.Errorf("aws call lacks %q:\n%s", want, calls)
		}
	}
	// the helper's output is in the tunnel log with secrets masked
	log := strings.Join(tun.Health().Log, "\n")
	if !strings.Contains(log, "Waiting for connections") || strings.Contains(log, "SECRETVALUE123") || !strings.Contains(log, "[masked]") {
		t.Fatalf("log not masked or incomplete:\n%s", log)
	}
	child := f.childPID(t)
	if !alive(child) {
		t.Fatal("the helper's child should be running")
	}
	must(t, tun.Close())
	must(t, tun.Close()) // idempotent
	eventually(t, "process group to end", 3*time.Second, func() bool { return !alive(child) })
	if tun.Health().State != tunnel.StateClosed {
		t.Fatalf("state %s", tun.Health().State)
	}
}

func TestProvidersOpenForwardAndClose(t *testing.T) {
	cases := []struct {
		name  string
		spec  tunnel.Spec
		calls []string
	}{
		{"azure", tunnel.AzureBastionSpec{Target: db, Bastion: "bast", ResourceGroup: "rg", ResourceID: "/subscriptions/s/vm", Subscription: "sub"},
			[]string{"network bastion tunnel", "--name bast", "--resource-group rg", "--resource-port 5432", "--target-resource-id /subscriptions/s/vm", "--subscription sub"}},
		{"azure by ip", tunnel.AzureBastionSpec{Target: db, Bastion: "bast", ResourceGroup: "rg", IP: "10.0.0.4"},
			[]string{"--target-ip-address 10.0.0.4"}},
		{"gcp iap", tunnel.GCPIAPSpec{Target: tunnel.Target{Host: "vm", Port: 5432}, Instance: "vm-1", Zone: "europe-west1-b", Project: "proj"},
			[]string{"compute start-iap-tunnel vm-1 5432", "--zone=europe-west1-b", "--project=proj", "--local-host-port=127.0.0.1:"}},
		{"gcp cloudsql", tunnel.GCPCloudSQLSpec{InstanceConnectionName: "proj:region:inst", IAMAuth: true, PrivateIP: true},
			[]string{"--address 127.0.0.1", "--auto-iam-authn", "--private-ip", "proj:region:inst"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newFakes(t)
			tun, err := tunnel.Open(ctx5(t), c.spec, f.opts()...)
			if err != nil {
				t.Fatal(err)
			}
			echo(t, tun.LocalAddr())
			for _, want := range c.calls {
				if !strings.Contains(f.calls(t), want) {
					t.Errorf("call lacks %q:\n%s", want, f.calls(t))
				}
			}
			child := f.childPID(t)
			must(t, tun.Close())
			eventually(t, "child to end", 3*time.Second, func() bool { return !alive(child) })
		})
	}
}

func TestHelpfulErrors(t *testing.T) {
	aws := tunnel.AWSSSMSpec{Target: db, Instance: "i-0abc", Profile: "dev", Region: "eu-west-1"}
	cases := []struct {
		name       string
		spec       tunnel.Spec
		tool, mode string
		runner     func(*fakes) tunnel.Runner // nil: the fakes
		msg, hint  string
		code       errs.Code
	}{
		{"aws cli missing", aws, "", "", func(f *fakes) tunnel.Runner { return f.without(t, "aws") }, "AWS CLI was not found", "Install the AWS CLI", errs.TunnelFailed},
		{"plugin missing (binary)", aws, "", "", func(f *fakes) tunnel.Runner { return f.without(t, "session-manager-plugin") }, "Session Manager plugin is missing", "Install the Session Manager plugin", errs.TunnelFailed},
		{"plugin missing (aws says so)", aws, "aws", "noplugin", nil, "Session Manager plugin is missing", "Install the Session Manager plugin", errs.TunnelFailed},
		{"sso expired", aws, "aws", "expired", nil, "sign-in has expired", "aws sso login --profile dev", errs.TunnelFailed},
		{"no credentials", aws, "aws", "nocreds", nil, "Not signed in to AWS", "aws configure", errs.TunnelFailed},
		{"wrong region", aws, "aws", "badregion", nil, "could not be reached in that region", "eu-west-1", errs.TunnelFailed},
		{"port in use", aws, "aws", "exit-early", nil, "local port", "free port", errs.TunnelFailed},
		{"azure not signed in", tunnel.AzureBastionSpec{Target: db, Bastion: "b", ResourceGroup: "rg", IP: "10.0.0.4"}, "az", "notsignedin", nil, "Not signed in to Azure", "az login", errs.TunnelFailed},
		{"gcloud not signed in", tunnel.GCPIAPSpec{Target: db, Instance: "vm", Zone: "z"}, "gcloud", "notsignedin", nil, "Not signed in to Google Cloud", "gcloud auth login", errs.TunnelFailed},
		{"cloud sql no credentials", tunnel.GCPCloudSQLSpec{InstanceConnectionName: "p:r:i"}, "cloud-sql-proxy", "nocreds", nil, "application default credentials", "application-default login", errs.TunnelFailed},
		{"proxy missing", tunnel.GCPCloudSQLSpec{InstanceConnectionName: "p:r:i"}, "", "", func(f *fakes) tunnel.Runner { return f.without(t, "cloud-sql-proxy") }, "Cloud SQL Auth Proxy was not found", "Install", errs.TunnelFailed},
		{"never ready", aws, "aws", "never-ready", nil, "", "", errs.Timeout},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newFakes(t)
			if c.tool != "" {
				f.mode(t, c.tool, c.mode)
			}
			opts := f.opts(tunnel.WithTiming(tunnel.Timing{Ready: 400 * time.Millisecond, Health: 100 * time.Millisecond, Backoff: 20 * time.Millisecond, KillWait: 200 * time.Millisecond, Restarts: 1}))
			if c.runner != nil {
				opts = append(opts, tunnel.WithRunner(c.runner(f)))
			}
			_, err := tunnel.Open(ctx5(t), c.spec, opts...)
			if err == nil {
				t.Fatal("want an error")
			}
			e := asErr(t, err)
			if e.Code != c.code {
				t.Fatalf("code %s, error %v", e.Code, e)
			}
			if !strings.Contains(e.Message, c.msg) || !strings.Contains(e.Hint, c.hint) {
				t.Fatalf("message %q hint %q; want %q / %q", e.Message, e.Hint, c.msg, c.hint)
			}
		})
	}
}

func TestFailedStepIsReported(t *testing.T) {
	f := newFakes(t)
	f.mode(t, "aws", "expired")
	var steps []tunnel.Step
	_, err := tunnel.Open(ctx5(t), tunnel.AWSSSMSpec{Target: db, Instance: "i-1"}, f.opts(tunnel.WithProgress(func(s tunnel.Step) { steps = append(steps, s) }))...)
	if err == nil || len(steps) != 2 || !steps[0].OK || steps[1].OK || steps[1].Name != "authenticate" {
		t.Fatalf("steps %+v err %v", steps, err)
	}
}

func TestHelperIsRestartedWhenItDies(t *testing.T) {
	f := newFakes(t)
	f.mode(t, "aws", "die-once") // the first helper listens for 0.4 s, then exits
	tun, err := tunnel.Open(ctx5(t), tunnel.AWSSSMSpec{Target: db, Instance: "i-1"}, f.opts()...)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tun.Close() }()
	addr := tun.LocalAddr()
	eventually(t, "restart", 5*time.Second, func() bool { h := tun.Health(); return h.Restarts == 1 && h.State == tunnel.StateUp })
	if tun.LocalAddr() != addr {
		t.Fatal("the local address must survive a restart")
	}
	echo(t, addr)
}

func TestTunnelFailsAfterTooManyRestarts(t *testing.T) {
	f := newFakes(t)
	f.mode(t, "aws", "fail-restarts")
	tun, err := tunnel.Open(ctx5(t), tunnel.AWSSSMSpec{Target: db, Instance: "i-1"}, f.opts(tunnel.WithTiming(tunnel.Timing{Ready: 2 * time.Second, Health: 50 * time.Millisecond, Backoff: 20 * time.Millisecond, KillWait: 200 * time.Millisecond, Restarts: 2}))...)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tun.Close() }()
	eventually(t, "failed state", 10*time.Second, func() bool { return tun.Health().State == tunnel.StateFailed })
}

func TestTokens(t *testing.T) {
	f := newFakes(t)
	spec, err := tunnel.ParseCredential(map[string]string{"kind": "aws-rds-iam", "aws.profile": "dev"}, "mydb.abc.us-west-2.rds.amazonaws.com", 5432, "app")
	must(t, err)
	tok, err := tunnel.Token(ctx5(t), spec, f.opts()...)
	if err != nil || !strings.Contains(tok.Reveal(), "X-Amz-Signature") || tok.String() != "[redacted]" {
		t.Fatalf("token %v err %v", tok, err)
	}
	if want := "rds generate-db-auth-token --hostname mydb.abc.us-west-2.rds.amazonaws.com --port 5432 --username app --region us-west-2 --profile dev"; !strings.Contains(f.calls(t), want) {
		t.Fatalf("aws call wrong:\n%s", f.calls(t))
	}

	az, _ := tunnel.ParseCredential(map[string]string{"kind": "azure-entra"}, "x.postgres.database.azure.com", 5432, "me@example.test")
	tok, err = tunnel.Token(ctx5(t), az, f.opts()...)
	if err != nil || tok.Reveal() != "eyJfake.entra.token" || !strings.Contains(f.calls(t), "--resource-type oss-rdbms") {
		t.Fatalf("azure token %v err %v\n%s", tok, err, f.calls(t))
	}

	f.mode(t, "aws", "expired")
	_, err = tunnel.Token(ctx5(t), spec, f.opts()...)
	if e := asErr(t, err); e.Code != errs.AuthFailed || !strings.Contains(e.Hint, "aws sso login --profile dev") {
		t.Fatalf("expired: %v", e)
	}
	_, err = tunnel.Token(ctx5(t), spec, tunnel.WithRunner(f.without(t, "aws")))
	if e := asErr(t, err); !strings.Contains(e.Message, "AWS CLI was not found") {
		t.Fatalf("missing: %v", e)
	}
}

func TestParseSettings(t *testing.T) {
	ok, err := tunnel.ParseSettings(map[string]string{"kind": "ssh", "ssh.host": "bastion", "ssh.user": "me", "ssh.auth": "key", "ssh.keyFile": "/k"}, "pw", "db", 5432, "/kh")
	if err != nil {
		t.Fatal(err)
	}
	if s := ok.(tunnel.SSHSpec); s.SSHPort != 22 || s.KnownHosts != "/kh" || s.Host != "db" || s.Secret.Reveal() != "pw" {
		t.Fatalf("%+v", s)
	}
	bad := map[string]map[string]string{
		"unknown kind":     {"kind": "carrier-pigeon"},
		"ssh no host":      {"kind": "ssh", "ssh.user": "u", "ssh.auth": "agent"},
		"ssh bad auth":     {"kind": "ssh", "ssh.host": "h", "ssh.user": "u", "ssh.auth": "magic"},
		"ssh key no file":  {"kind": "ssh", "ssh.host": "h", "ssh.user": "u", "ssh.auth": "key"},
		"ssh bad port":     {"kind": "ssh", "ssh.host": "h", "ssh.user": "u", "ssh.auth": "agent", "ssh.port": "99999"},
		"aws no instance":  {"kind": "aws-ssm"},
		"azure both ids":   {"kind": "azure-bastion", "azure.bastion": "b", "azure.resourceGroup": "g", "azure.targetResourceId": "r", "azure.targetIp": "1.2.3.4"},
		"azure neither id": {"kind": "azure-bastion", "azure.bastion": "b", "azure.resourceGroup": "g"},
	}
	for name, s := range bad {
		if _, err := tunnel.ParseSettings(s, "", "db", 5432, "/kh"); errs.CodeOf(err) != errs.InvalidArgument {
			t.Errorf("%s: want INVALID_ARGUMENT, got %v", name, err)
		}
	}
}

func TestOCIDeletesSessionWhenTheBastionCannotBeReached(t *testing.T) {
	f := newFakes(t)
	key := writeKey(t, "")
	var steps []tunnel.Step
	_, err := tunnel.Open(ctx5(t), tunnel.OCIBastionSpec{
		Target: tunnel.Target{Host: "10.0.0.5", Port: 5432}, BastionID: "ocid1.bastion.oc1..x", Profile: "P", Region: "eu-frankfurt-1",
		PublicKeyFile: key + ".pub", PrivateKeyFile: key, TTLSeconds: 600, BastionAddr: "127.0.0.1:1", KnownHosts: t.TempDir() + "/kh",
	}, f.opts(tunnel.WithProgress(func(s tunnel.Step) { steps = append(steps, s) }))...)
	if e := asErr(t, err); e.Code != errs.TunnelFailed || !strings.Contains(e.Message, "SSH server") {
		t.Fatalf("got %v", e)
	}
	if got := strings.Join(stepNames(steps), ","); !strings.HasPrefix(got, "resolve CLI,authenticate,create session,wait for session,connect to bastion") {
		t.Fatalf("steps: %s", got)
	}
	calls := f.calls(t)
	for _, want := range []string{"--target-private-ip 10.0.0.5", "--target-port 5432", "--session-ttl 600", "--profile P --region eu-frankfurt-1", "session delete --session-id ocid1.bastionsession.oc1..fake --force"} {
		if !strings.Contains(calls, want) {
			t.Errorf("oci calls lack %q:\n%s", want, calls)
		}
	}
}
