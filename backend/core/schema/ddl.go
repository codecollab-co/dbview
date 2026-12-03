package schema

import (
	"context"

	"github.com/codecollab-co/dbview/core/conn"
	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
)

// DDL is the statement text that creates an object.
type DDL struct {
	Ref domain.ObjectRef `json:"ref"`
	SQL string           `json:"sql"`
	// Source is "server" when the database wrote the text, and "catalog" when DBView assembled it from the
	// system catalogs (PostgreSQL, and indexes in MySQL), which gives the same statements but not the server's own spelling.
	Source string `json:"source"`
}

// DDL returns the CREATE statements of one object by name. kind is any object kind.
func (s *Service) DDL(ctx context.Context, ref, database, schema, name string, kind domain.ObjectKind) (DDL, error) {
	return s.DDLOf(ctx, ref, database, domain.ObjectRef{Schema: schema, Name: name, Kind: kind})
}

// DDLOf is DDL for an object reference; use obj.Args to pick one overload of a function and obj.Table to
// name the table of a trigger or an index.
func (s *Service) DDLOf(ctx context.Context, ref, database string, obj domain.ObjectRef) (DDL, error) {
	if obj.Name == "" {
		return DDL{}, errs.New(errs.InvalidArgument, "An object name is required.").WithDetail("field: name")
	}
	if !obj.Kind.Valid() {
		return DDL{}, errs.Newf(errs.InvalidArgument, "Unknown object kind %q.", obj.Kind).WithDetail("field: kind").WithHint(kindHint)
	}
	c, err := s.conns.Resolve(ctx, ref)
	if err != nil {
		return DDL{}, err
	}
	dialect, err := s.conns.Dialect(c)
	if err != nil {
		return DDL{}, err
	}
	sess, err := s.conns.Open(ctx, c, database, "", conn.ReadOnly())
	if err != nil {
		return DDL{}, err
	}
	defer func() { _ = sess.Close() }()
	text, err := sess.Meta().DDL(ctx, obj)
	if err != nil {
		return DDL{}, err
	}
	obj.Catalog = database
	return DDL{Ref: obj, SQL: text, Source: SourceOf(dialect, obj.Kind)}, nil
}

// SourceOf says who writes the DDL of a kind of object on a dialect: "server" or "catalog" (see DDL.Source).
func SourceOf(d domain.Dialect, kind domain.ObjectKind) string {
	if d == domain.DialectPostgres || (kind == domain.KindIndex && (d == domain.DialectMySQL || d == domain.DialectMariaDB)) {
		return "catalog"
	}
	return "server"
}
