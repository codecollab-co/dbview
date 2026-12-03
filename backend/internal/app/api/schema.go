package api

import (
	"context"
	"strings"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	coreschema "github.com/codecollab-co/dbview/core/schema"
	"github.com/codecollab-co/dbview/driver"
	"github.com/codecollab-co/dbview/internal/app"
)

// SchemaService reads database structure for the explorer.
type SchemaService struct{ a *app.App }

func (s *SchemaService) meta(id domain.SessionID, fn func(driver.MetadataReader) error) error {
	sess, err := s.a.Sessions.Get(id)
	if err != nil {
		return err
	}
	return sess.WithMeta(fn)
}

// ListCatalogs lists the databases on the server.
func (s *SchemaService) ListCatalogs(ctx context.Context, req SessionRequest) (ListCatalogsResponse, error) {
	return do(ctx, s.a, "SchemaService.ListCatalogs", func(ctx context.Context) (ListCatalogsResponse, error) {
		var out []domain.Catalog
		err := s.meta(req.SessionID, func(m driver.MetadataReader) (err error) { out, err = m.Catalogs(ctx); return })
		return ListCatalogsResponse{Items: nonNil(out)}, err
	})
}

// ListCatalogsResponse lists databases.
type ListCatalogsResponse struct {
	Items []domain.Catalog `json:"items"`
}

// ListSchemasRequest lists the schemas of the session's database.
type ListSchemasRequest struct {
	SessionID domain.SessionID `json:"sessionId"`
	Catalog   string           `json:"catalog,omitempty"`
}

// ListSchemasResponse lists schemas.
type ListSchemasResponse struct {
	Items []domain.Schema `json:"items"`
}

// ListSchemas lists schemas in the session's database.
func (s *SchemaService) ListSchemas(ctx context.Context, req ListSchemasRequest) (ListSchemasResponse, error) {
	return do(ctx, s.a, "SchemaService.ListSchemas", func(ctx context.Context) (ListSchemasResponse, error) {
		sess, err := s.a.Sessions.Get(req.SessionID)
		if err != nil {
			return ListSchemasResponse{}, err
		}
		if req.Catalog != "" && req.Catalog != sess.Info().Catalog {
			return ListSchemasResponse{}, errs.New(errs.InvalidArgument, "A session looks into one database only.").
				WithDetail("field: catalog").WithNextAction("open_session").WithHint("Open a session on that database.")
		}
		var out []domain.Schema
		err = sess.WithMeta(func(m driver.MetadataReader) (err error) { out, err = m.Schemas(ctx); return })
		return ListSchemasResponse{Items: nonNil(out)}, err
	})
}

// ListObjectsRequest lists objects of one kind in one schema.
type ListObjectsRequest struct {
	SessionID domain.SessionID `json:"sessionId"`
	// Catalog is another database of the same server; empty means the session's own.
	Catalog string            `json:"catalog,omitempty"`
	Schema  string            `json:"schema,omitempty"`
	Kind    domain.ObjectKind `json:"kind"`
	Search  string            `json:"search,omitempty"`
}

// ListObjectsResponse lists objects.
type ListObjectsResponse struct {
	Items []domain.ObjectRef `json:"items"`
}

// ListObjects lists the objects of one kind (table, view, materialized_view, sequence, function, procedure, trigger,
// index or type). A kind the database does not have is an empty list. With catalog it looks into another database.
func (s *SchemaService) ListObjects(ctx context.Context, req ListObjectsRequest) (ListObjectsResponse, error) {
	return do(ctx, s.a, "SchemaService.ListObjects", func(ctx context.Context) (ListObjectsResponse, error) {
		if !req.Kind.Valid() {
			return ListObjectsResponse{}, errs.New(errs.InvalidArgument, "The kind must be table, view, materialized_view, sequence, function, procedure, trigger, index or type.").WithDetail("field: kind")
		}
		var out []domain.ObjectRef
		err := s.a.Sessions.WithMetaIn(ctx, req.SessionID, req.Catalog, func(m driver.MetadataReader) (err error) { out, err = m.Objects(ctx, req.Schema, req.Kind); return })
		if err != nil {
			return ListObjectsResponse{}, err
		}
		if q := strings.ToLower(req.Search); q != "" {
			kept := out[:0:0]
			for _, o := range out {
				if strings.Contains(strings.ToLower(o.Name), q) {
					kept = append(kept, o)
				}
			}
			out = kept
		}
		return ListObjectsResponse{Items: nonNil(out)}, nil
	})
}

// GetTableRequest names one table or view.
type GetTableRequest struct {
	SessionID domain.SessionID `json:"sessionId"`
	Ref       domain.ObjectRef `json:"ref"`
}

// GetTable describes a table or view: columns, primary key, indexes, foreign keys, unique and check constraints,
// comments, owner, engine and size estimates. A field the database does not have is absent. ref.Catalog names another
// database of the same server.
func (s *SchemaService) GetTable(ctx context.Context, req GetTableRequest) (domain.TableDetail, error) {
	return do(ctx, s.a, "SchemaService.GetTable", func(ctx context.Context) (domain.TableDetail, error) {
		var out domain.TableDetail
		err := s.a.Sessions.WithMetaIn(ctx, req.SessionID, req.Ref.Catalog, func(m driver.MetadataReader) (err error) { out, err = m.Table(ctx, req.Ref); return })
		out.Normalize()
		return out, err
	})
}

// ListCatalogSchemasRequest names a database of the server.
type ListCatalogSchemasRequest struct {
	SessionID domain.SessionID `json:"sessionId"`
	Catalog   string           `json:"catalog"`
}

// ListCatalogSchemas lists the schemas of any database of the server, not only the session's own, so the explorer can
// show every database with its schemas.
func (s *SchemaService) ListCatalogSchemas(ctx context.Context, req ListCatalogSchemasRequest) (ListSchemasResponse, error) {
	return do(ctx, s.a, "SchemaService.ListCatalogSchemas", func(ctx context.Context) (ListSchemasResponse, error) {
		if req.Catalog == "" {
			return ListSchemasResponse{}, errs.New(errs.InvalidArgument, "A database name is required.").WithDetail("field: catalog")
		}
		var out []domain.Schema
		err := s.a.Sessions.WithMetaIn(ctx, req.SessionID, req.Catalog, func(m driver.MetadataReader) (err error) { out, err = m.Schemas(ctx); return })
		return ListSchemasResponse{Items: nonNil(out)}, err
	})
}

// GetDDLRequest names the object. ref.Table names the table of a trigger or index and ref.Args picks a function overload.
type GetDDLRequest struct {
	SessionID domain.SessionID `json:"sessionId"`
	Ref       domain.ObjectRef `json:"ref"`
}

// GetDDL returns the CREATE statements of any object kind. source is "server" when the database wrote the text and
// "catalog" when DBView assembled it from the system catalogs (PostgreSQL). NOT_SUPPORTED, with a hint, where the
// database cannot produce it.
func (s *SchemaService) GetDDL(ctx context.Context, req GetDDLRequest) (coreschema.DDL, error) {
	return do(ctx, s.a, "SchemaService.GetDDL", func(ctx context.Context) (coreschema.DDL, error) {
		if req.Ref.Name == "" || !req.Ref.Kind.Valid() {
			return coreschema.DDL{}, errs.New(errs.InvalidArgument, "Give the name and a valid kind of the object.").WithDetail("field: ref")
		}
		sess, err := s.a.Sessions.Get(req.SessionID)
		if err != nil {
			return coreschema.DDL{}, err
		}
		c, err := s.a.Connections.Get(ctx, sess.Info().ConnectionID)
		if err != nil {
			return coreschema.DDL{}, err
		}
		dialect, err := s.a.Connections.Dialect(c)
		if err != nil {
			return coreschema.DDL{}, err
		}
		var text string
		err = s.a.Sessions.WithMetaIn(ctx, req.SessionID, req.Ref.Catalog, func(m driver.MetadataReader) (err error) { text, err = m.DDL(ctx, req.Ref); return })
		if err != nil {
			return coreschema.DDL{}, err
		}
		return coreschema.DDL{Ref: req.Ref, SQL: text, Source: coreschema.SourceOf(dialect, req.Ref.Kind)}, nil
	})
}

// SearchObjectsRequest is one search of a database. Schema empty means every non-system schema; Kinds empty means tables,
// views, materialized views, sequences, functions and procedures; Limit defaults to and is capped at 1000.
type SearchObjectsRequest struct {
	SessionID domain.SessionID    `json:"sessionId"`
	Catalog   string              `json:"catalog,omitempty"`
	Schema    string              `json:"schema,omitempty"`
	Text      string              `json:"text"`
	Kinds     []domain.ObjectKind `json:"kinds,omitempty"`
	Columns   bool                `json:"columns,omitempty"`
	Limit     int                 `json:"limit,omitempty"`
}

// SearchObjects finds objects by part of their name (and, with columns, tables that have a column of that name).
func (s *SchemaService) SearchObjects(ctx context.Context, req SearchObjectsRequest) (coreschema.SearchResult, error) {
	return do(ctx, s.a, "SchemaService.SearchObjects", func(ctx context.Context) (coreschema.SearchResult, error) {
		var out coreschema.SearchResult
		err := s.a.Sessions.WithMetaIn(ctx, req.SessionID, req.Catalog, func(m driver.MetadataReader) (err error) {
			out, err = coreschema.SearchReader(ctx, m, coreschema.SearchQuery{Schema: req.Schema, Text: req.Text, Kinds: req.Kinds, Columns: req.Columns, Limit: req.Limit})
			return
		})
		return out, err
	})
}
