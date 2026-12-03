package jdbc_test

import (
	"context"
	"strings"
	"testing"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/driver"
	"github.com/codecollab-co/dbview/driver/jdbc"
)

// ddlOf opens a session on a server and returns DDL for one object.
func ddlOf(t *testing.T, spec jdbc.Spec, cfg driver.OpenConfig, ref domain.ObjectRef) (string, error) {
	t.Helper()
	s, err := bridge.Driver(spec).Open(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	return s.Meta().DDL(context.Background(), ref)
}

func TestSQLServerDDLOfStoredObjects(t *testing.T) {
	cfg := serverConfig(t, "DBVIEW_TEST_MSSQL", 1433)
	install(t, jdbc.SQLServer)
	cfg.Database = "dbview_contract"
	d := bridge.Driver(jdbc.SQLServer)
	execAll(t, d, cfg, "IF OBJECT_ID('r2_meta_v') IS NOT NULL DROP VIEW r2_meta_v", "IF OBJECT_ID('r2_meta_f') IS NOT NULL DROP FUNCTION r2_meta_f")
	execAll(t, d, cfg, "CREATE VIEW r2_meta_v AS SELECT a, b FROM contract_items")
	execAll(t, d, cfg, "CREATE FUNCTION r2_meta_f(@x INT) RETURNS INT AS BEGIN RETURN @x * 2 END")
	t.Cleanup(func() { execAll(t, d, cfg, "DROP VIEW r2_meta_v", "DROP FUNCTION r2_meta_f") })
	for _, o := range []domain.ObjectRef{{Name: "r2_meta_v", Kind: domain.KindView}, {Name: "r2_meta_f", Kind: domain.KindFunction}} {
		o.Schema = "dbo"
		text, err := ddlOf(t, jdbc.SQLServer, cfg, o)
		if err != nil || !strings.Contains(strings.ToUpper(text), "CREATE") || !strings.Contains(text, o.Name) {
			t.Errorf("%s: %q %v", o.Name, text, err)
		}
	}
	if _, err := ddlOf(t, jdbc.SQLServer, cfg, domain.ObjectRef{Schema: "dbo", Name: "ghost", Kind: domain.KindView}); errs.CodeOf(err) != errs.NotFound {
		t.Errorf("a missing view must be NOT_FOUND: %v", err)
	}
	if _, err := ddlOf(t, jdbc.SQLServer, cfg, domain.ObjectRef{Schema: "dbo", Name: "contract_items", Kind: domain.KindTable}); errs.CodeOf(err) != errs.NotSupported {
		t.Errorf("a table must be NOT_SUPPORTED with a hint: %v", err)
	}
}

func TestOracleDDLThroughDBMSMetadata(t *testing.T) {
	cfg := serverConfig(t, "DBVIEW_TEST_ORACLE", 1521)
	install(t, jdbc.Oracle)
	d := bridge.Driver(jdbc.Oracle)
	execAll(t, d, cfg,
		"BEGIN EXECUTE IMMEDIATE 'DROP VIEW r2_meta_v'; EXCEPTION WHEN OTHERS THEN NULL; END;",
		"BEGIN EXECUTE IMMEDIATE 'DROP SEQUENCE r2_meta_s'; EXCEPTION WHEN OTHERS THEN NULL; END;",
		"CREATE VIEW r2_meta_v AS SELECT 1 AS one FROM dual",
		"CREATE SEQUENCE r2_meta_s START WITH 7")
	t.Cleanup(func() { execAll(t, d, cfg, "DROP VIEW r2_meta_v", "DROP SEQUENCE r2_meta_s") })
	for _, o := range []domain.ObjectRef{{Name: "R2_META_V", Kind: domain.KindView}, {Name: "R2_META_S", Kind: domain.KindSequence}} {
		text, err := ddlOf(t, jdbc.Oracle, cfg, o)
		if err != nil || !strings.Contains(text, o.Name) {
			t.Errorf("%s: %q %v", o.Name, text, err)
		}
	}
}
