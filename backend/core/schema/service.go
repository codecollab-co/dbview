// Package schema reads database structure (databases, schemas, tables, columns)
// through a saved connection.
package schema

import (
	"context"

	"github.com/codecollab-co/dbview/core/conn"
	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/driver"
)

// Service reads metadata. Each call opens a session and closes it; the
// background runtime will later keep sessions open.
type Service struct {
	conns *conn.Service
}

// New returns a Service.
func New(conns *conn.Service) *Service { return &Service{conns: conns} }

// Databases lists the databases on the server behind a connection.
func (s *Service) Databases(ctx context.Context, ref string) ([]domain.Catalog, error) {
	return with(ctx, s, ref, "", func(m driver.MetadataReader) ([]domain.Catalog, error) { return m.Catalogs(ctx) })
}

// Schemas lists the schemas of a database ("" means the connection's own database).
func (s *Service) Schemas(ctx context.Context, ref, database string) ([]domain.Schema, error) {
	return with(ctx, s, ref, database, func(m driver.MetadataReader) ([]domain.Schema, error) { return m.Schemas(ctx) })
}

// Objects lists objects of one kind in a schema ("" means the default schema). A kind the database does not have is an empty list.
func (s *Service) Objects(ctx context.Context, ref, database, schema string, kind domain.ObjectKind) ([]domain.ObjectRef, error) {
	if !kind.Valid() {
		return nil, errs.Newf(errs.InvalidArgument, "Unknown object kind %q.", kind).WithHint(kindHint)
	}
	return with(ctx, s, ref, database, func(m driver.MetadataReader) ([]domain.ObjectRef, error) { return m.Objects(ctx, schema, kind) })
}

// Table describes a table or view: columns, keys, indexes, constraints, comments and stats.
func (s *Service) Table(ctx context.Context, ref, database, schema, name string) (domain.TableDetail, error) {
	if name == "" {
		return domain.TableDetail{}, errs.New(errs.InvalidArgument, "A table name is required.").WithDetail("field: name")
	}
	return with(ctx, s, ref, database, func(m driver.MetadataReader) (domain.TableDetail, error) {
		return m.Table(ctx, domain.ObjectRef{Catalog: database, Schema: schema, Name: name, Kind: domain.KindTable})
	})
}

// with resolves the connection, opens a session, runs fn and always closes the session.
func with[T any](ctx context.Context, s *Service, ref, database string, fn func(driver.MetadataReader) (T, error)) (T, error) {
	var zero T
	c, err := s.conns.Resolve(ctx, ref)
	if err != nil {
		return zero, err
	}
	sess, err := s.conns.Open(ctx, c, database, "", conn.ReadOnly())
	if err != nil {
		return zero, err
	}
	defer func() { _ = sess.Close() }()
	return fn(sess.Meta())
}
