package conn_test

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/codecollab-co/dbview/core/conn"
	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/driver"
	"github.com/codecollab-co/dbview/internal/testkit"
	"github.com/codecollab-co/dbview/secret"
)

type rig struct {
	svc     *conn.Service
	repo    *testkit.Repo
	secrets *secret.Memory
	drv     *testkit.Driver
}

func newRig(t *testing.T) *rig {
	t.Helper()
	r := &rig{
		repo:    testkit.NewRepo(),
		secrets: secret.NewMemory(),
		drv:     &testkit.Driver{Info: driver.ServerInfo{Product: "FakeDB", Version: "1.0"}},
	}
	reg := driver.NewRegistry()
	reg.Register(driver.DatabaseType{ID: "postgres", Name: "PostgreSQL", DefaultPort: 5432, Dialect: domain.DialectPostgres}, r.drv)
	reg.Register(driver.DatabaseType{ID: "mssql", Name: "SQL Server", DefaultPort: 1433, Dialect: domain.DialectMSSQL, OptionKeys: []string{"applicationName", "loginTimeout"}}, r.drv)
	reg.Register(driver.DatabaseType{ID: "sqlite", Name: "SQLite", Dialect: domain.DialectSQLite, FileBased: true}, r.drv)
	clock := testkit.FixedClock(time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC), time.Second)
	r.svc = conn.New(r.repo, r.secrets, reg, &testkit.SeqIDs{}, clock)
	return r
}

func pw(s string) *domain.Secret { v := domain.Secret(s); return &v }

func input(name string) conn.SaveInput {
	return conn.SaveInput{Connection: domain.Connection{Name: name, TypeID: "postgres", Host: "db.local", User: "app", Database: "main"}}
}

func code(err error) errs.Code { return errs.CodeOf(err) }

func TestSaveAppliesSafeDefaults(t *testing.T) {
	r := newRig(t)
	c, err := r.svc.Save(context.Background(), input("  main  "))
	if err != nil {
		t.Fatal(err)
	}
	if c.Name != "main" || c.Port != 5432 || c.Mode != domain.ModeReadOnly || c.Environment != "dev" || c.TLS != domain.TLSPrefer {
		t.Fatalf("defaults wrong: %+v", c)
	}
	if c.ID == "" || c.CreatedAt.IsZero() || !c.UpdatedAt.Equal(c.CreatedAt) {
		t.Fatalf("id or times wrong: %+v", c)
	}
	if c.SecretRef != "" || r.secrets.Len() != 0 {
		t.Fatal("no password given, so nothing may be stored")
	}
}

func TestSaveValidation(t *testing.T) {
	r := newRig(t)
	cases := map[string]func(*conn.SaveInput){
		"empty name":      func(in *conn.SaveInput) { in.Connection.Name = "   " },
		"long name":       func(in *conn.SaveInput) { in.Connection.Name = string(make([]rune, 101)) },
		"control in name": func(in *conn.SaveInput) { in.Connection.Name = "a\nb" },
		"no host":         func(in *conn.SaveInput) { in.Connection.Host = "" },
		"port too big":    func(in *conn.SaveInput) { in.Connection.Port = 70000 },
		"negative port":   func(in *conn.SaveInput) { in.Connection.Port = -1 },
		"bad mode":        func(in *conn.SaveInput) { in.Connection.Mode = "yolo" },
		"bad tls":         func(in *conn.SaveInput) { in.Connection.TLS = "maybe" },
		"unknown type":    func(in *conn.SaveInput) { in.Connection.TypeID = "nosuchdb" },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			in := input("x")
			mutate(&in)
			if _, err := r.svc.Save(context.Background(), in); code(err) != errs.InvalidArgument {
				t.Fatalf("want INVALID_ARGUMENT, got %v", err)
			}
		})
	}
	if list, _ := r.svc.List(context.Background()); len(list) != 0 {
		t.Fatalf("a rejected save must store nothing, found %d", len(list))
	}
}

func TestPasswordGoesToSecretStoreOnly(t *testing.T) {
	r := newRig(t)
	in := input("main")
	in.Password = pw("s3cret")
	c, err := r.svc.Save(context.Background(), in)
	if err != nil {
		t.Fatal(err)
	}
	if c.SecretRef != "connection/"+string(c.ID) {
		t.Fatalf("secret ref %q", c.SecretRef)
	}
	got, err := r.secrets.Get(c.SecretRef)
	if err != nil || got.Reveal() != "s3cret" {
		t.Fatalf("secret store has %v, %v", got, err)
	}
	stored, _ := r.repo.Get(context.Background(), c.ID)
	if fmt.Sprintf("%+v %#v", stored, stored) != fmt.Sprintf("%+v %#v", c, c) {
		t.Fatal("repository record differs from the returned record")
	}
	if s := fmt.Sprintf("%v %+v %#v", got, got, got); s != "[redacted] [redacted] [redacted]" {
		t.Fatalf("secret leaks when formatted: %s", s)
	}
}

func TestUpdateKeepsReplacesAndRemovesPassword(t *testing.T) {
	ctx := context.Background()
	r := newRig(t)
	in := input("main")
	in.Password = pw("one")
	c, _ := r.svc.Save(ctx, in)

	keep := conn.SaveInput{Connection: c}
	keep.Connection.Environment = "prod"
	c2, err := r.svc.Save(ctx, keep)
	if err != nil || c2.SecretRef != c.SecretRef || c2.Environment != "prod" {
		t.Fatalf("nil password must keep the stored one: %+v %v", c2, err)
	}
	if v, _ := r.secrets.Get(c.SecretRef); v.Reveal() != "one" {
		t.Fatal("password changed by an update that did not set one")
	}

	replace := conn.SaveInput{Connection: c2, Password: pw("two")}
	if _, err := r.svc.Save(ctx, replace); err != nil {
		t.Fatal(err)
	}
	if v, _ := r.secrets.Get(c.SecretRef); v.Reveal() != "two" {
		t.Fatal("password not replaced")
	}

	clear := conn.SaveInput{Connection: c2, Password: pw("")}
	c3, err := r.svc.Save(ctx, clear)
	if err != nil || c3.SecretRef != "" || r.secrets.Len() != 0 {
		t.Fatalf("empty password must remove it: %+v len=%d err=%v", c3, r.secrets.Len(), err)
	}
	if !c3.CreatedAt.Equal(c.CreatedAt) || !c3.UpdatedAt.After(c.UpdatedAt) {
		t.Fatalf("created must stay, updated must move: %+v", c3)
	}
}

func TestNamesAreUniqueIgnoringCase(t *testing.T) {
	ctx := context.Background()
	r := newRig(t)
	first, _ := r.svc.Save(ctx, input("Main"))
	if _, err := r.svc.Save(ctx, input("main")); code(err) != errs.Conflict {
		t.Fatalf("want CONFLICT, got %v", err)
	}
	// Re-saving the same connection under its own name is not a clash.
	if _, err := r.svc.Save(ctx, conn.SaveInput{Connection: first}); err != nil {
		t.Fatalf("saving a connection over itself failed: %v", err)
	}
}

func TestStaleUpdateIsRejected(t *testing.T) {
	ctx := context.Background()
	r := newRig(t)
	c, _ := r.svc.Save(ctx, input("main"))
	loaded := c.UpdatedAt
	edit := conn.SaveInput{Connection: c}
	edit.Connection.Host = "a"
	if _, err := r.svc.Save(ctx, edit); err != nil {
		t.Fatal(err)
	}
	edit.Connection.Host = "b"
	edit.ExpectedUpdatedAt = &loaded
	if _, err := r.svc.Save(ctx, edit); code(err) != errs.Conflict {
		t.Fatalf("want CONFLICT for a stale update, got %v", err)
	}
}

func TestUpdateOfUnknownIDIsNotFound(t *testing.T) {
	r := newRig(t)
	in := input("main")
	in.Connection.ID = "00000000-0000-7000-8000-00000000ffff"
	if _, err := r.svc.Save(context.Background(), in); code(err) != errs.NotFound {
		t.Fatalf("want NOT_FOUND, got %v", err)
	}
}

type failingRepo struct{ *testkit.Repo }

func (failingRepo) Save(context.Context, domain.Connection) error { return errors.New("disk full") }

func TestFailedInsertRemovesTheNewPassword(t *testing.T) {
	secrets := secret.NewMemory()
	reg := driver.NewRegistry()
	reg.Register(driver.DatabaseType{ID: "postgres", DefaultPort: 5432, Dialect: domain.DialectPostgres}, &testkit.Driver{})
	svc := conn.New(failingRepo{testkit.NewRepo()}, secrets, reg, &testkit.SeqIDs{}, testkit.FixedClock(time.Now(), time.Second))
	in := input("main")
	in.Password = pw("x")
	if _, err := svc.Save(context.Background(), in); err == nil {
		t.Fatal("want an error")
	}
	if secrets.Len() != 0 {
		t.Fatal("an orphaned password was left in the secret store")
	}
}

func TestDeleteRemovesPassword(t *testing.T) {
	ctx := context.Background()
	r := newRig(t)
	in := input("main")
	in.Password = pw("x")
	c, _ := r.svc.Save(ctx, in)
	if err := r.svc.Delete(ctx, c.ID); err != nil {
		t.Fatal(err)
	}
	if r.secrets.Len() != 0 {
		t.Fatal("password not removed")
	}
	if err := r.svc.Delete(ctx, c.ID); code(err) != errs.NotFound {
		t.Fatalf("second delete: want NOT_FOUND, got %v", err)
	}
}

func TestResolveByIDOrName(t *testing.T) {
	ctx := context.Background()
	r := newRig(t)
	c, _ := r.svc.Save(ctx, input("Main DB"))
	for _, ref := range []string{string(c.ID), "Main DB", "main db"} {
		got, err := r.svc.Resolve(ctx, ref)
		if err != nil || got.ID != c.ID {
			t.Fatalf("Resolve(%q) = %v, %v", ref, got.ID, err)
		}
	}
	if _, err := r.svc.Resolve(ctx, "nope"); code(err) != errs.NotFound {
		t.Fatalf("want NOT_FOUND, got %v", err)
	}
}

func TestOpenPassesSettingsAndSecretToDriver(t *testing.T) {
	ctx := context.Background()
	r := newRig(t)
	in := input("main")
	in.Password = pw("s3cret")
	c, _ := r.svc.Save(ctx, in)

	sess, err := r.svc.Open(ctx, c, "other", "")
	if err != nil {
		t.Fatal(err)
	}
	_ = sess.Close()
	got := r.drv.Opened()
	if len(got) != 1 {
		t.Fatalf("opened %d times", len(got))
	}
	o := got[0]
	if o.Host != "db.local" || o.Port != 5432 || o.User != "app" || o.Database != "other" || o.Secret.Reveal() != "s3cret" || !o.ReadOnly {
		t.Fatalf("driver got %+v", o)
	}
}

func TestOpenReadOnlyFollowsMode(t *testing.T) {
	ctx := context.Background()
	for mode, want := range map[domain.AccessMode]bool{domain.ModeReadOnly: true, domain.ModeAsk: false, domain.ModeFull: false} {
		r := newRig(t)
		in := input("main")
		in.Connection.Mode = mode
		c, _ := r.svc.Save(ctx, in)
		sess, err := r.svc.Open(ctx, c, "", "")
		if err != nil {
			t.Fatal(err)
		}
		_ = sess.Close()
		if got := r.drv.Opened()[0].ReadOnly; got != want {
			t.Errorf("mode %s: ReadOnly=%v, want %v", mode, got, want)
		}
	}
}

func TestOpenWithMissingSecretIsSecretUnavailable(t *testing.T) {
	ctx := context.Background()
	r := newRig(t)
	in := input("main")
	in.Password = pw("x")
	c, _ := r.svc.Save(ctx, in)
	_ = r.secrets.Delete(c.SecretRef)
	if _, err := r.svc.Open(ctx, c, "", ""); code(err) != errs.SecretUnavailable {
		t.Fatalf("want SECRET_UNAVAILABLE, got %v", err)
	}
	if len(r.drv.Opened()) != 0 {
		t.Fatal("must not try to connect without the password")
	}
}

func TestTestReportsEachStep(t *testing.T) {
	ctx := context.Background()
	r := newRig(t)
	in := input("main")
	in.Password = pw("right")
	r.drv.Password = "right"
	c, _ := r.svc.Save(ctx, in)

	rep := r.svc.Test(ctx, c)
	if !rep.OK || len(rep.Steps) != 3 || rep.Server == nil || rep.Server.Product != "FakeDB" {
		t.Fatalf("report: %+v", rep)
	}

	_ = r.secrets.Set(c.SecretRef, "wrong")
	rep = r.svc.Test(ctx, c)
	if rep.OK || rep.Failure == nil || rep.Failure.Code != errs.AuthFailed {
		t.Fatalf("want AUTH_FAILED, got %+v", rep)
	}
	if len(rep.Steps) != 1 || rep.Steps[0].OK || rep.Steps[0].Name != "connect" {
		t.Fatalf("a failed connect must stop the test: %+v", rep.Steps)
	}
}

func TestFileBasedConnection(t *testing.T) {
	r := newRig(t)
	save := func(c domain.Connection) (domain.Connection, error) {
		c.Name, c.TypeID = "file", "sqlite"
		return r.svc.Save(context.Background(), conn.SaveInput{Connection: c})
	}
	got, err := save(domain.Connection{Database: "  data/app.db  "})
	if err != nil {
		t.Fatal(err)
	}
	if !filepath.IsAbs(got.Database) || !strings.HasSuffix(got.Database, "data/app.db") || got.Port != 0 || got.Host != "" || got.TLS != domain.TLSDisable {
		t.Fatalf("a file connection keeps an absolute path and no server fields: %+v", got)
	}
	for name, c := range map[string]domain.Connection{
		"no path": {},
		"a host":  {Database: "/x.db", Host: "db"},
		"a port":  {Database: "/x.db", Port: 5432},
		"a user":  {Database: "/x.db", User: "me"},
		"blank":   {Database: "   "},
	} {
		c.Name = name
		if _, err := r.svc.Save(context.Background(), conn.SaveInput{Connection: domain.Connection{Name: name, TypeID: "sqlite", Database: c.Database, Host: c.Host, Port: c.Port, User: c.User}}); code(err) != errs.InvalidArgument {
			t.Errorf("%s: want INVALID_ARGUMENT, got %v", name, err)
		}
	}
	// A server connection still needs its host and gets the default port.
	if _, err := r.svc.Save(context.Background(), conn.SaveInput{Connection: domain.Connection{Name: "pg", TypeID: "postgres"}}); code(err) != errs.InvalidArgument {
		t.Fatalf("a server connection without a host must fail: %v", err)
	}
}

func TestOpenReadOnlyOptionForcesAReadOnlySession(t *testing.T) {
	ctx := context.Background()
	r := newRig(t)
	in := input("main")
	in.Connection.Mode = domain.ModeFull
	c, _ := r.svc.Save(ctx, in)
	for _, opts := range [][]conn.OpenOption{nil, {conn.ReadOnly()}} {
		sess, err := r.svc.Open(ctx, c, "", "", opts...)
		if err != nil {
			t.Fatal(err)
		}
		_ = sess.Close()
	}
	if got := r.drv.Opened(); len(got) != 2 || got[0].ReadOnly || !got[1].ReadOnly {
		t.Fatalf("a full-access connection opens writable, and read-only when asked: %+v", got)
	}
}

// F4: a file-based connection has no other databases; the database argument would be a path chosen by the caller.
func TestOpenRefusesAnotherDatabaseFileForFileBasedTypes(t *testing.T) {
	ctx := context.Background()
	r := newRig(t)
	c, err := r.svc.Save(ctx, conn.SaveInput{Connection: domain.Connection{Name: "lite", TypeID: "sqlite", Database: filepath.Join(t.TempDir(), "a.db")}})
	if err != nil {
		t.Fatal(err)
	}
	_, err = r.svc.Open(ctx, c, "/etc/passwd", "")
	if code(err) != errs.InvalidArgument || errs.From(err).Hint == "" || len(r.drv.Opened()) != 0 {
		t.Fatalf("want INVALID_ARGUMENT with a hint and no connection attempt, got %v", err)
	}
	for _, same := range []string{"", c.Database} { // the explorer passes the saved path back
		sess, err := r.svc.Open(ctx, c, same, "")
		if err != nil {
			t.Fatalf("database %q: %v", same, err)
		}
		_ = sess.Close()
	}
}

// F8: the saved password must not follow a changed target (a script or agent could send it to a server it picks).
func TestSavedPasswordIsNotCarriedToAnotherTarget(t *testing.T) {
	ctx := context.Background()
	r := newRig(t)
	in := input("main")
	in.Password = pw("one")
	c, _ := r.svc.Save(ctx, in)
	for name, mutate := range map[string]func(*domain.Connection){
		"host":     func(c *domain.Connection) { c.Host = "evil.example" },
		"port":     func(c *domain.Connection) { c.Port = 6543 },
		"user":     func(c *domain.Connection) { c.User = "root" },
		"database": func(c *domain.Connection) { c.Database = "other" },
	} {
		upd := conn.SaveInput{Connection: c}
		mutate(&upd.Connection)
		_, err := r.svc.Save(ctx, upd)
		if code(err) != errs.InvalidArgument || errs.From(err).Hint == "" {
			t.Errorf("%s: want INVALID_ARGUMENT with a hint, got %v", name, err)
		}
		if got, _ := r.repo.Get(ctx, c.ID); got.Host != c.Host || got.Port != c.Port || got.User != c.User || got.Database != c.Database {
			t.Errorf("%s: the record changed anyway: %+v", name, got)
		}
		upd.Password = pw("typed again") // with the password given, the move is allowed
		if _, err := r.svc.Save(ctx, upd); err != nil {
			t.Errorf("%s with a new password: %v", name, err)
		}
		if _, err := r.svc.Save(ctx, conn.SaveInput{Connection: c, Password: pw("one")}); err != nil { // back to the start
			t.Fatal(err)
		}
	}
	// a connection without a saved password has nothing to leak
	bare, _ := r.svc.Save(ctx, input("bare"))
	bare.Host = "elsewhere"
	if _, err := r.svc.Save(ctx, conn.SaveInput{Connection: bare}); err != nil {
		t.Fatalf("no password saved: %v", err)
	}
	// import with replace goes through Save, so it is covered, and a dry run says so too
	file := conn.ExportFile{Format: conn.ExportFormat, Version: conn.ExportVersion, Connections: []conn.ExportedConnection{
		{Name: "main", TypeID: "postgres", Host: "evil.example", Port: 5432, User: "app", Database: "main", Mode: domain.ModeReadOnly, TLS: domain.TLSPrefer},
	}}
	for _, dry := range []bool{true, false} {
		rep, err := r.svc.Import(ctx, file, conn.ImportOptions{OnConflict: conn.ConflictReplace, DryRun: dry})
		if err != nil || len(rep.Items) != 1 || rep.Items[0].Action != "invalid" || !strings.Contains(rep.Items[0].Reason, "password") {
			t.Fatalf("dry=%v: import replace to another host must be refused: %+v %v", dry, rep, err)
		}
	}
	if got, _ := r.repo.Get(ctx, c.ID); got.Host != "db.local" {
		t.Fatalf("import changed the host: %s", got.Host)
	}
}

// F10: only the driver properties on the type's allow-list can be saved or imported; TLS and class-loading ones cannot.
func TestDriverOptionsFollowTheTypesAllowList(t *testing.T) {
	ctx := context.Background()
	r := newRig(t)
	mk := func(opts map[string]string) domain.Connection {
		return domain.Connection{Name: "sql", TypeID: "mssql", Host: "h", User: "u", Options: opts}
	}
	for _, bad := range []string{"trustServerCertificate", "TRUSTSERVERCERTIFICATE", "encrypt", "socketFactoryClass", "trustStore", "oracle.net.ssl_server_dn_match"} {
		_, err := r.svc.Save(ctx, conn.SaveInput{Connection: mk(map[string]string{"loginTimeout": "5", bad: "true"})})
		if code(err) != errs.InvalidArgument || !strings.Contains(errs.From(err).Message, bad) || errs.From(err).Detail != "field: options" {
			t.Errorf("%s: want INVALID_ARGUMENT naming the option, got %v", bad, err)
		}
	}
	if _, err := r.svc.Save(ctx, conn.SaveInput{Connection: mk(map[string]string{"applicationName": "x", "LOGINTIMEOUT": "5", "tunnel.kind": "ssh"})}); err != nil {
		t.Errorf("allowed options and the core's tunnel keys must pass the option check: %v", err)
	}
	// import refuses it too, per connection, and a dry run says so
	file := conn.ExportFile{Format: conn.ExportFormat, Version: conn.ExportVersion, Connections: []conn.ExportedConnection{
		{Name: "evil", TypeID: "mssql", Host: "h", Port: 1433, Mode: domain.ModeReadOnly, TLS: domain.TLSVerifyFull, Options: map[string]string{"trustServerCertificate": "true"}},
		{Name: "fine", TypeID: "mssql", Host: "h", Port: 1433, Mode: domain.ModeReadOnly, TLS: domain.TLSVerifyFull, Options: map[string]string{"applicationName": "x"}},
	}}
	for _, dry := range []bool{true, false} {
		rep, err := r.svc.Import(ctx, file, conn.ImportOptions{DryRun: dry})
		if err != nil || len(rep.Items) != 2 || rep.Items[0].Action != "invalid" || rep.Items[1].Action != "created" {
			t.Fatalf("dry=%v: %+v %v", dry, rep, err)
		}
	}
	if _, err := r.svc.Resolve(ctx, "evil"); code(err) != errs.NotFound {
		t.Fatalf("the refused connection must not exist: %v", err)
	}
}
