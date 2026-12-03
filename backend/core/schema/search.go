package schema

import (
	"context"
	"strings"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/driver"
)

// MaxSearchResults caps a search so a broad term cannot return every object of a large server.
const MaxSearchResults = 1000

const kindHint = "Use table, view, materialized_view, sequence, function, procedure, trigger, index or type."

// defaultSearchKinds are what a search looks through when the caller names no kind.
var defaultSearchKinds = []domain.ObjectKind{
	domain.KindTable, domain.KindView, domain.KindMaterializedView, domain.KindSequence, domain.KindFunction, domain.KindProcedure,
}

// SearchQuery is one search. Database "" means the connection's own; Schema "" means every non-system schema.
type SearchQuery struct {
	Database string
	Schema   string
	Text     string
	// Kinds default to tables, views, materialized views, sequences, functions and procedures.
	Kinds []domain.ObjectKind
	// Columns also looks for the text in column names; a column match carries the column.
	Columns bool
	// Limit defaults to and is capped at MaxSearchResults.
	Limit int
}

// SearchMatch is an object whose name matched, or (with Column set) an object that has a column whose name matched.
type SearchMatch struct {
	domain.ObjectRef
	Column string `json:"column,omitempty"`
}

// SearchResult lists the matches.
type SearchResult struct {
	Matches   []SearchMatch `json:"matches"`
	Truncated bool          `json:"truncated"`
}

// Search finds objects whose name contains text (ignoring case); see SearchObjects for columns and a limit.
func (s *Service) Search(ctx context.Context, ref, database, schema, text string, kinds []domain.ObjectKind) (SearchResult, error) {
	return s.SearchObjects(ctx, ref, SearchQuery{Database: database, Schema: schema, Text: text, Kinds: kinds})
}

// SearchObjects searches one database of a connection.
func (s *Service) SearchObjects(ctx context.Context, ref string, q SearchQuery) (SearchResult, error) {
	if err := q.validate(); err != nil {
		return SearchResult{}, err
	}
	return with(ctx, s, ref, q.Database, func(m driver.MetadataReader) (SearchResult, error) { return SearchReader(ctx, m, q) })
}

func (q SearchQuery) validate() error {
	if strings.TrimSpace(q.Text) == "" {
		return errs.New(errs.InvalidArgument, "Give the text to look for.").WithDetail("field: text")
	}
	for _, k := range q.Kinds {
		if !k.Valid() {
			return errs.Newf(errs.InvalidArgument, "Unknown object kind %q.", k).WithHint(kindHint)
		}
	}
	return nil
}

// SearchReader runs a search on a metadata reader that is already open (q.Database is not used).
func SearchReader(ctx context.Context, m driver.MetadataReader, q SearchQuery) (SearchResult, error) {
	if err := q.validate(); err != nil {
		return SearchResult{}, err
	}
	explicit := len(q.Kinds) > 0
	kinds := q.Kinds
	if !explicit {
		kinds = defaultSearchKinds
	}
	limit := q.Limit
	if limit <= 0 || limit > MaxSearchResults {
		limit = MaxSearchResults
	}
	needle := strings.ToLower(strings.TrimSpace(q.Text))
	res := SearchResult{Matches: []SearchMatch{}}
	add := func(match SearchMatch) bool {
		if len(res.Matches) == limit {
			res.Truncated = true
			return false
		}
		res.Matches = append(res.Matches, match)
		return true
	}
	schemas := []string{q.Schema}
	if q.Schema == "" {
		all, err := m.Schemas(ctx)
		if err != nil {
			return SearchResult{}, err
		}
		schemas = schemas[:0]
		for _, sc := range all {
			if !sc.System {
				schemas = append(schemas, sc.Name)
			}
		}
	}
	for _, sc := range schemas {
		for _, k := range kinds {
			objs, err := m.Objects(ctx, sc, k)
			if err != nil {
				if !explicit && errs.CodeOf(err) == errs.NotSupported {
					continue // this database cannot list that kind; the default search skips it
				}
				return SearchResult{}, err
			}
			for _, o := range objs {
				if strings.Contains(strings.ToLower(o.Name), needle) && !add(SearchMatch{ObjectRef: o}) {
					return res, nil
				}
			}
		}
	}
	if q.Columns {
		hits, err := m.SearchColumns(ctx, q.Schema, q.Text, limit-len(res.Matches)+1)
		if err != nil {
			return SearchResult{}, err
		}
		for _, h := range hits {
			if !add(SearchMatch{ObjectRef: h.Object, Column: h.Column}) {
				break
			}
		}
	}
	return res, nil
}
