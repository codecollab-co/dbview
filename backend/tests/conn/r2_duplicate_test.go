package conn_test

import (
	"context"
	"testing"

	"github.com/codecollab-co/dbview/core/conn"
	"github.com/codecollab-co/dbview/core/errs"
)

func TestDuplicateCopiesBothSecretsAndNumbersTheName(t *testing.T) {
	ctx := context.Background()
	r := newRig(t)
	in := input("main")
	in.Password = pw("db-secret")
	in.Connection.Options = map[string]string{"tunnel.kind": "ssh", "tunnel.ssh.host": "bastion"}
	src, err := r.svc.Save(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.svc.SetTunnelSecret(ctx, src.ID, "ssh-secret"); err != nil {
		t.Fatal(err)
	}
	cp, err := r.svc.Duplicate(ctx, src.ID, "")
	if err != nil || cp.Name != "Copy of main" || cp.ID == src.ID || cp.SecretRef == src.SecretRef {
		t.Fatalf("copy: %+v %v", cp, err)
	}
	if got, _ := r.secrets.Get(cp.SecretRef); got != "db-secret" {
		t.Fatalf("password not copied: %q", got)
	}
	if got, _ := r.secrets.Get("connection/" + string(cp.ID) + "/tunnel"); got != "ssh-secret" {
		t.Fatalf("tunnel secret not copied: %q", got)
	}
	again, err := r.svc.Duplicate(ctx, src.ID, "")
	if err != nil || again.Name != "Copy of main (2)" {
		t.Fatalf("numbering: %+v %v", again, err)
	}
	if _, err := r.svc.Duplicate(ctx, src.ID, "main"); code(err) != errs.Conflict {
		t.Fatalf("a taken name: %v", err)
	}
	if _, err := r.svc.Duplicate(ctx, "missing", ""); code(err) != errs.NotFound {
		t.Fatalf("unknown: %v", err)
	}
	// Deleting the copy leaves the original's secrets alone.
	if err := r.svc.Delete(ctx, cp.ID); err != nil {
		t.Fatal(err)
	}
	if got, _ := r.secrets.Get(src.SecretRef); got != "db-secret" {
		t.Fatalf("original lost its password: %q", got)
	}
}

func TestTunnelTargetChangeNeedsTheTunnelSecretAgain(t *testing.T) {
	ctx := context.Background()
	r := newRig(t)
	in := input("main")
	in.Connection.Options = map[string]string{"tunnel.kind": "ssh", "tunnel.ssh.host": "bastion"}
	src, _ := r.svc.Save(ctx, in)
	moved := src
	moved.Options = map[string]string{"tunnel.kind": "ssh", "tunnel.ssh.host": "evil"}
	if err := r.svc.CheckTunnelTarget(src, moved); err != nil {
		t.Fatalf("nothing saved, nothing to leak: %v", err)
	}
	if err := r.svc.SetTunnelSecret(ctx, src.ID, "ssh-secret"); err != nil {
		t.Fatal(err)
	}
	if err := r.svc.CheckTunnelTarget(src, src); err != nil {
		t.Fatalf("unchanged: %v", err)
	}
	if err := r.svc.CheckTunnelTarget(src, moved); code(err) != errs.InvalidArgument {
		t.Fatalf("changed target with a saved secret: %v", err)
	}
	// Saving the change drops the saved tunnel secret instead of sending it to the new host.
	if _, err := r.svc.Save(ctx, conn.SaveInput{Connection: moved}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.secrets.Get("connection/" + string(src.ID) + "/tunnel"); code(err) != errs.NotFound {
		t.Fatalf("the saved tunnel secret survived the move: %v", err)
	}
}
