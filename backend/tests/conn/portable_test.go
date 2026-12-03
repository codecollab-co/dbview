package conn_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/codecollab-co/dbview/core/conn"
	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
)

func TestExportHasNoSecretsOrIds(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	in := input("prod")
	in.Password = pw("hunter2-secret")
	in.Connection.Mode = domain.ModeAsk
	saved, err := r.svc.Save(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.svc.Save(ctx, input("other")); err != nil {
		t.Fatal(err)
	}
	f, err := r.svc.Export(ctx, nil)
	if err != nil || len(f.Connections) != 2 || f.Format != conn.ExportFormat {
		t.Fatalf("%+v %v", f, err)
	}
	raw, _ := json.Marshal(f)
	for _, banned := range []string{"hunter2", string(saved.ID), "secretRef", "connection/"} {
		if strings.Contains(string(raw), banned) {
			t.Fatalf("export contains %q: %s", banned, raw)
		}
	}
	one, err := r.svc.Export(ctx, []string{"PROD"})
	if err != nil || len(one.Connections) != 1 || one.Connections[0].Mode != domain.ModeAsk {
		t.Fatalf("%+v %v", one, err)
	}
	if _, err := r.svc.Export(ctx, []string{"ghost"}); code(err) != errs.NotFound {
		t.Fatalf("unknown name: %v", err)
	}
}

func TestImportRoundTripAndConflicts(t *testing.T) {
	ctx := context.Background()
	src := newRig(t)
	for _, n := range []string{"a", "b"} {
		in := input(n)
		in.Connection.Mode = domain.ModeFull
		if _, err := src.svc.Save(ctx, in); err != nil {
			t.Fatal(err)
		}
	}
	f, _ := src.svc.Export(ctx, nil)
	raw, _ := json.Marshal(f)
	parsed, err := conn.ParseExport(raw)
	if err != nil {
		t.Fatal(err)
	}

	dst := newRig(t)
	rep, err := dst.svc.Import(ctx, parsed, conn.ImportOptions{DryRun: true})
	if err != nil || len(rep.Items) != 2 || rep.Items[0].Action != "created" || !rep.Items[0].Writes {
		t.Fatalf("%+v %v", rep, err)
	}
	if list, _ := dst.svc.List(ctx); len(list) != 0 {
		t.Fatalf("a dry run must save nothing, got %d", len(list))
	}
	if _, err = dst.svc.Import(ctx, parsed, conn.ImportOptions{}); err != nil {
		t.Fatal(err)
	}
	list, _ := dst.svc.List(ctx)
	if len(list) != 2 || list[0].HasPassword() || list[0].Mode != domain.ModeFull {
		t.Fatalf("%+v", list)
	}
	oldID := list[0].ID

	rep, _ = dst.svc.Import(ctx, parsed, conn.ImportOptions{OnConflict: conn.ConflictSkip})
	if rep.Items[0].Action != "skipped" || rep.Items[1].Action != "skipped" {
		t.Fatalf("skip: %+v", rep)
	}
	rep, _ = dst.svc.Import(ctx, parsed, conn.ImportOptions{OnConflict: conn.ConflictRename})
	if rep.Items[0].As != "a (2)" || rep.Items[1].As != "b (2)" {
		t.Fatalf("rename: %+v", rep)
	}
	rep, _ = dst.svc.Import(ctx, parsed, conn.ImportOptions{OnConflict: conn.ConflictRename})
	if rep.Items[0].As != "a (3)" {
		t.Fatalf("rename again: %+v", rep)
	}
	rep, _ = dst.svc.Import(ctx, parsed, conn.ImportOptions{OnConflict: conn.ConflictReplace})
	if rep.Items[0].Action != "replaced" {
		t.Fatalf("replace: %+v", rep)
	}
	if again, _ := dst.svc.Get(ctx, oldID); again.Name != "a" {
		t.Fatalf("replace keeps the id: %+v", again)
	}
	if _, err := dst.svc.Import(ctx, parsed, conn.ImportOptions{OnConflict: "merge"}); code(err) != errs.InvalidArgument {
		t.Fatalf("unknown choice: %v", err)
	}
}

func TestImportReportsInvalidEntriesAndKeepsGoing(t *testing.T) {
	r := newRig(t)
	f := conn.ExportFile{Format: conn.ExportFormat, Version: conn.ExportVersion, Connections: []conn.ExportedConnection{
		{Name: "bad", TypeID: "postgres", Environment: "dev", Mode: domain.ModeReadOnly, TLS: domain.TLSPrefer}, // no host
		{Name: "unknown", TypeID: "oracle", Host: "h", Environment: "dev", Mode: domain.ModeReadOnly, TLS: domain.TLSPrefer},
		{Name: "good", TypeID: "postgres", Host: "h", Environment: "dev", Mode: domain.ModeReadOnly, TLS: domain.TLSPrefer},
	}}
	for _, dry := range []bool{true, false} {
		rep, err := r.svc.Import(context.Background(), f, conn.ImportOptions{DryRun: dry})
		if err != nil || rep.Items[0].Action != "invalid" || rep.Items[1].Action != "invalid" || rep.Items[2].Action != "created" {
			t.Fatalf("dry=%v %+v %v", dry, rep, err)
		}
	}
}

func TestParseExportIsStrict(t *testing.T) {
	for name, text := range map[string]string{
		"not json":      "hello",
		"wrong format":  `{"format":"other","version":1,"connections":[]}`,
		"unknown field": `{"format":"dbview-connections","version":1,"connections":[],"extra":1}`,
		"unknown entry": `{"format":"dbview-connections","version":1,"connections":[{"name":"a","password":"x"}]}`,
		"trailing text": `{"format":"dbview-connections","version":1,"connections":[]} x`,
	} {
		if _, err := conn.ParseExport([]byte(text)); code(err) != errs.InvalidArgument {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := conn.ParseExport([]byte(`{"format":"dbview-connections","version":2,"connections":[]}`)); code(err) != errs.NotSupported {
		t.Errorf("newer version: %v", err)
	}
	if _, err := conn.ParseExport([]byte(`{"format":"dbview-connections","version":1,"connections":[]}`)); err != nil {
		t.Errorf("empty file: %v", err)
	}
}

func TestTestDraftUsesThePasswordOnceAndStoresNothing(t *testing.T) {
	r := newRig(t)
	r.drv.Password = "right"
	ctx := context.Background()
	c := domain.Connection{Name: "draft", TypeID: "postgres", Host: "h", User: "u"}
	rep, err := r.svc.TestDraft(ctx, c, "right")
	if err != nil || !rep.OK {
		t.Fatalf("%+v %v", rep, err)
	}
	rep, err = r.svc.TestDraft(ctx, c, "wrong")
	if err != nil || rep.OK || code(rep.Failure) != errs.AuthFailed {
		t.Fatalf("%+v %v", rep, err)
	}
	if _, err = r.svc.TestDraft(ctx, domain.Connection{Name: "x", TypeID: "postgres"}, ""); code(err) != errs.InvalidArgument {
		t.Fatalf("missing host: %v", err)
	}
	if _, err = r.svc.TestDraft(ctx, domain.Connection{Name: "x", TypeID: "nope", Host: "h"}, ""); code(err) != errs.InvalidArgument {
		t.Fatalf("unknown type: %v", err)
	}
	if list, _ := r.svc.List(ctx); len(list) != 0 || r.secrets.Len() != 0 {
		t.Fatalf("nothing may be stored: %d connections, %d secrets", len(list), r.secrets.Len())
	}
}
