package jdbc

import (
	"context"
	"strings"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/driver"
)

// DDL asks the server for the text of the object where the server has a way to give it: Oracle through
// DBMS_METADATA, and SQL Server for the objects that have a stored definition (views, functions,
// procedures, triggers). JDBC itself has no such call, so every other database says NOT_SUPPORTED.
func (m meta) DDL(ctx context.Context, ref domain.ObjectRef) (string, error) {
	schema := ref.Schema
	if schema == "" {
		schema = m.s.schema
	}
	var query string
	switch m.s.spec.Type.Dialect {
	case domain.DialectOracle:
		typ := map[domain.ObjectKind]string{
			domain.KindTable: "TABLE", domain.KindView: "VIEW", domain.KindMaterializedView: "MATERIALIZED_VIEW", domain.KindSequence: "SEQUENCE",
			domain.KindFunction: "FUNCTION", domain.KindProcedure: "PROCEDURE", domain.KindTrigger: "TRIGGER", domain.KindIndex: "INDEX", domain.KindType: "TYPE",
		}[ref.Kind]
		if typ == "" {
			return "", errs.Newf(errs.NotSupported, "Oracle has no DDL for kind %q.", ref.Kind)
		}
		query = "SELECT DBMS_METADATA.GET_DDL('" + typ + "', '" + quote(ref.Name) + "'" + oracleOwner(schema) + ") FROM DUAL"
	case domain.DialectMSSQL:
		switch ref.Kind {
		case domain.KindView, domain.KindFunction, domain.KindProcedure, domain.KindTrigger:
			query = "SELECT OBJECT_DEFINITION(OBJECT_ID(N'" + quote(bracket(schema)+"."+bracket(ref.Name)) + "'))"
		default:
			return "", errs.Newf(errs.NotSupported, "SQL Server does not give the DDL of a %s.", strings.ReplaceAll(string(ref.Kind), "_", " ")).
				WithHint("Only views, functions, procedures and triggers have a stored definition; script a table with SQL Server Management Studio.")
		}
	default:
		return "", errs.Newf(errs.NotSupported, "%s has no DDL call.", m.s.spec.Type.Name).
			WithHint("JDBC metadata does not carry DDL; run SCRIPT or SHOW CREATE in the console if the database has it.")
	}
	cur, err := m.s.Query(ctx, driver.Statement{SQL: query})
	if err != nil {
		return "", err
	}
	defer func() { _ = cur.Close() }()
	rows, _, err := cur.Next(1)
	if err != nil {
		return "", err
	}
	if len(rows) == 0 || len(rows[0]) == 0 || rows[0][0].Kind == domain.CellNull || strings.TrimSpace(rows[0][0].String()) == "" {
		return "", errs.Newf(errs.NotFound, "The %s %q does not exist.", ref.Kind, ref.Name)
	}
	if rows[0][0].Truncated {
		return "", errs.New(errs.NotSupported, "The definition is too large to read in one piece.")
	}
	return strings.TrimSpace(rows[0][0].String()), nil
}

func quote(s string) string { return strings.ReplaceAll(s, "'", "''") }

func bracket(s string) string { return "[" + strings.ReplaceAll(s, "]", "]]") + "]" }

func oracleOwner(schema string) string {
	if schema == "" {
		return ""
	}
	return ", '" + quote(schema) + "'"
}
