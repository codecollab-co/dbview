package jdbc_test

import (
	"context"
	"testing"
	"time"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/core/guard"
	"github.com/codecollab-co/dbview/driver"
	"github.com/codecollab-co/dbview/driver/jdbc"
)

// runAll sends text to the session statement by statement and returns the first error.
func runAll(s driver.Session, stmts ...string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	for _, q := range stmts {
		cur, err := s.Query(ctx, driver.Statement{SQL: q})
		if err != nil {
			return err
		}
		for done := false; !done; {
			if _, done, err = cur.Next(100); err != nil {
				_ = cur.Close()
				return err
			}
		}
		_ = cur.Close()
	}
	return nil
}

func guardBlocks(t *testing.T, d domain.Dialect, sql string) bool {
	t.Helper()
	for _, c := range []guard.Caller{{Type: guard.CallerUI}, {Type: guard.CallerAgent, Policy: guard.PolicyRead}} {
		dec, err := guard.Check(c, domain.ModeReadOnly, d, sql)
		if err != nil || dec.Verdict != guard.Block {
			return false
		}
	}
	return true
}

// F11 (Oracle): the URI types fetch a URL when a method runs. The server tried the call on a read-only session.
func TestOracleNetworkTypesAreStopped(t *testing.T) {
	cfg := serverConfig(t, "DBVIEW_TEST_ORACLE", 1521)
	install(t, jdbc.Oracle)
	cfg.ReadOnly = true
	s, err := bridge.Driver(jdbc.Oracle).Open(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	for _, q := range []string{
		"SELECT HTTPURITYPE('http://127.0.0.1:9/x').getclob() FROM dual",
		"SELECT SYS.HTTPURITYPE('http://127.0.0.1:9/x').getclob() FROM dual",
		`SELECT "SYS"."HTTPURITYPE"('http://127.0.0.1:9/x').getclob() FROM dual`,
		"SELECT DBURITYPE('/PUBLIC/DUAL').getclob() FROM dual",
		"SELECT XDBURITYPE('/public').getclob() FROM dual",
	} {
		if !guardBlocks(t, domain.DialectOracle, q) {
			t.Errorf("the guard lets %q through", q)
		}
		// The driver checks again before it sends (second layer). Reviewed by hand on the server with sqlplus:
		// unguarded, HTTPURITYPE reaches UTL_HTTP and fails only on the network ACL (ORA-24247).
		if err := runAll(s, q); errs.CodeOf(err) != errs.ReadonlyBlocked {
			t.Errorf("the driver sent %q: %v", q, err)
		}
	}
}

// F11 (SQL Server): statements that need no separator after a SELECT and that the scan did not know.
func TestSQLServerStatementsAfterASelectAreStopped(t *testing.T) {
	cfg := serverConfig(t, "DBVIEW_TEST_MSSQL", 1433)
	install(t, jdbc.SQLServer)
	cfg.ReadOnly = true
	s, err := bridge.Driver(jdbc.SQLServer).Open(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	for _, q := range []string{"SELECT 1 CHECKPOINT", "SELECT 1 USE master", "SELECT 1 ENABLE TRIGGER ALL ON DATABASE"} {
		if !guardBlocks(t, domain.DialectMSSQL, q) {
			t.Errorf("the guard lets %q through", q)
		}
		if err := runAll(s, q); errs.CodeOf(err) != errs.ReadonlyBlocked { // SQL Server has no read-only session: the guard is the fence
			t.Errorf("the driver sent %q: %v", q, err)
		}
	}
}

// F10: a connection option must not turn the certificate check off. SQL Server's test container has a self-signed
// certificate, so verify-full must fail; before the fix the option trustServerCertificate=true overrode it and connected.
func TestSQLServerOptionsCannotWeakVerifyFull(t *testing.T) {
	cfg := serverConfig(t, "DBVIEW_TEST_MSSQL", 1433)
	install(t, jdbc.SQLServer)
	d := bridge.Driver(jdbc.SQLServer)
	cfg.TLS = domain.TLSVerifyFull
	for _, opts := range []map[string]string{nil, {"trustServerCertificate": "true"}, {"TrustServerCertificate": "true", "encrypt": "false"}} {
		cfg.Options = opts
		s, err := d.Open(context.Background(), cfg)
		if err == nil {
			_ = s.Close()
			t.Fatalf("verify-full connected to a server with a self-signed certificate (options %v)", opts)
		}
	}
	cfg.Options = map[string]string{"applicationName": "DBView hardening test"} // an allowed option still works
	cfg.TLS = domain.TLSPrefer
	s, err := d.Open(context.Background(), cfg)
	if err != nil {
		t.Fatalf("an allowed option must not break the connection: %v", err)
	}
	_ = s.Close()
}
