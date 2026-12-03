package query

import (
	"context"
	"strings"
	"time"
	"unicode"

	"github.com/codecollab-co/dbview/core/conn"
	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
)

// SavedQuery is a named piece of SQL the user keeps. ConnectionID is empty for
// a query that works on any connection.
type SavedQuery struct {
	ID             string              `json:"id"`
	ConnectionID   domain.ConnectionID `json:"connectionId,omitempty"`
	ConnectionName string              `json:"connectionName,omitempty"`
	Folder         string              `json:"folder,omitempty"`
	Name           string              `json:"name"`
	SQL            string              `json:"sql"`
	CreatedAt      time.Time           `json:"createdAt"`
	UpdatedAt      time.Time           `json:"updatedAt"`
}

// SavedFilter selects saved queries. An empty ConnectionID means all.
type SavedFilter struct {
	ConnectionID domain.ConnectionID
}

// SavedRepository stores saved queries.
type SavedRepository interface {
	List(ctx context.Context, f SavedFilter) ([]SavedQuery, error)
	// Get returns NOT_FOUND when the id is unknown.
	Get(ctx context.Context, id string) (SavedQuery, error)
	// Save inserts or updates by id. A repeated name in the same connection and folder is CONFLICT.
	Save(ctx context.Context, q SavedQuery) error
	// Delete returns NOT_FOUND when the id is unknown.
	Delete(ctx context.Context, id string) error
}

// MaxSavedSQL is the longest SQL a saved query may hold.
const MaxSavedSQL = 1 << 20

// Saved manages saved queries.
type Saved struct {
	conns *conn.Service
	repo  SavedRepository
	ids   domain.IDGenerator
	now   func() time.Time
}

// NewSaved returns a Saved service.
func NewSaved(conns *conn.Service, repo SavedRepository, ids domain.IDGenerator, now func() time.Time) *Saved {
	return &Saved{conns: conns, repo: repo, ids: ids, now: now}
}

// SaveInput creates a saved query, or replaces the one with ID set.
type SaveInput struct {
	ID         string
	Connection string // name or id; empty for any connection
	Folder     string
	Name       string
	SQL        string
	// Overwrite makes a new save replace the query that has the same name, folder and
	// connection, instead of failing with CONFLICT.
	Overwrite bool
}

// List returns saved queries, optionally for one connection (name or id).
func (s *Saved) List(ctx context.Context, connection string) ([]SavedQuery, error) {
	var f SavedFilter
	if connection != "" {
		c, err := s.conns.Resolve(ctx, connection)
		if err != nil {
			return nil, err
		}
		f.ConnectionID = c.ID
	}
	return s.repo.List(ctx, f)
}

// Scopes for ListScoped.
const (
	ScopeAll        = "all"        // every saved query (with a connection given: that connection's)
	ScopeConnection = "connection" // only the queries tied to the given connection
	ScopeGlobal     = "global"     // only the queries that work on any connection
	ScopeAvailable  = "available"  // the connection's own queries and the global ones: what a console offers
)

// ListScoped lists saved queries for the connection (name or id) in one of the scopes above.
func (s *Saved) ListScoped(ctx context.Context, connection, scope string) ([]SavedQuery, error) {
	all, err := s.repo.List(ctx, SavedFilter{})
	if err != nil {
		return nil, err
	}
	var id domain.ConnectionID
	if connection != "" {
		c, err := s.conns.Resolve(ctx, connection)
		if err != nil {
			return nil, err
		}
		id = c.ID
	}
	var keep func(q SavedQuery) bool
	switch scope {
	case "", ScopeAll:
		keep = func(q SavedQuery) bool { return id == "" || q.ConnectionID == id }
	case ScopeConnection:
		keep = func(q SavedQuery) bool { return q.ConnectionID != "" && (id == "" || q.ConnectionID == id) }
	case ScopeGlobal:
		keep = func(q SavedQuery) bool { return q.ConnectionID == "" }
	case ScopeAvailable:
		keep = func(q SavedQuery) bool { return q.ConnectionID == "" || q.ConnectionID == id }
	default:
		return nil, errs.New(errs.InvalidArgument, "The scope must be all, connection, global or available.").WithDetail("field: scope")
	}
	out := []SavedQuery{}
	for _, q := range all {
		if keep(q) {
			out = append(out, q)
		}
	}
	return out, nil
}

// Get returns a saved query by id.
func (s *Saved) Get(ctx context.Context, id string) (SavedQuery, error) { return s.repo.Get(ctx, id) }

// Rename changes the name of a saved query. A name already used in the same folder and connection is CONFLICT.
func (s *Saved) Rename(ctx context.Context, id, name string) (SavedQuery, error) {
	q, err := s.repo.Get(ctx, id)
	if err != nil {
		return SavedQuery{}, err
	}
	if q.Name, err = cleanName(name); err != nil {
		return SavedQuery{}, err
	}
	return s.update(ctx, q)
}

// Move puts a saved query in another folder (empty means the top level).
func (s *Saved) Move(ctx context.Context, id, folder string) (SavedQuery, error) {
	q, err := s.repo.Get(ctx, id)
	if err != nil {
		return SavedQuery{}, err
	}
	if q.Folder, err = cleanFolder(folder); err != nil {
		return SavedQuery{}, err
	}
	return s.update(ctx, q)
}

func (s *Saved) update(ctx context.Context, q SavedQuery) (SavedQuery, error) {
	q.UpdatedAt = s.now().UTC()
	return q, s.repo.Save(ctx, q)
}

func cleanName(name string) (string, error) {
	name = strings.TrimSpace(name)
	switch {
	case name == "":
		return "", errs.New(errs.InvalidArgument, "The saved query needs a name.").WithDetail("field: name")
	case len([]rune(name)) > domain.MaxNameLength || strings.IndexFunc(name, unicode.IsControl) >= 0:
		return "", errs.New(errs.InvalidArgument, "The name is too long or has control characters.").WithDetail("field: name")
	}
	return name, nil
}

func cleanFolder(folder string) (string, error) {
	folder = strings.Trim(strings.TrimSpace(folder), "/")
	if len([]rune(folder)) > 2*domain.MaxNameLength || strings.IndexFunc(folder, unicode.IsControl) >= 0 {
		return "", errs.New(errs.InvalidArgument, "The folder is too long or has control characters.").WithDetail("field: folder")
	}
	return folder, nil
}

// Resolve finds a saved query by id or by name. A name used in several places is CONFLICT.
func (s *Saved) Resolve(ctx context.Context, ref string) (SavedQuery, error) {
	if _, err := domain.ParseID("saved query", ref); err == nil {
		return s.repo.Get(ctx, ref)
	}
	all, err := s.repo.List(ctx, SavedFilter{})
	if err != nil {
		return SavedQuery{}, err
	}
	var hits []SavedQuery
	for _, q := range all {
		if strings.EqualFold(q.Name, ref) {
			hits = append(hits, q)
		}
	}
	switch len(hits) {
	case 0:
		return SavedQuery{}, errs.Newf(errs.NotFound, "No saved query is called %q.", ref).
			WithHint("Run `dbview queries list` to see the saved queries.")
	case 1:
		return hits[0], nil
	}
	return SavedQuery{}, errs.Newf(errs.Conflict, "%d saved queries are called %q.", len(hits), ref).
		WithHint("Use the id from `dbview queries list`.")
}

// Save validates and stores a saved query and returns the stored record.
func (s *Saved) Save(ctx context.Context, in SaveInput) (SavedQuery, error) {
	bad := func(field, msg string) error {
		return errs.New(errs.InvalidArgument, msg).WithDetail("field: " + field)
	}
	name, err := cleanName(in.Name)
	if err != nil {
		return SavedQuery{}, err
	}
	folder, err := cleanFolder(in.Folder)
	if err != nil {
		return SavedQuery{}, err
	}
	switch {
	case strings.TrimSpace(in.SQL) == "":
		return SavedQuery{}, bad("sql", "The saved query has no SQL.")
	case len(in.SQL) > MaxSavedSQL:
		return SavedQuery{}, bad("sql", "The SQL is too large to save.")
	}
	q := SavedQuery{ID: in.ID, Folder: folder, Name: name, SQL: in.SQL}
	if in.Connection != "" {
		c, err := s.conns.Resolve(ctx, in.Connection)
		if err != nil {
			return SavedQuery{}, err
		}
		q.ConnectionID, q.ConnectionName = c.ID, c.Name
	}
	if q.ID == "" && in.Overwrite {
		existing, err := s.repo.List(ctx, SavedFilter{ConnectionID: q.ConnectionID})
		if err != nil {
			return SavedQuery{}, err
		}
		for _, e := range existing {
			if e.ConnectionID == q.ConnectionID && e.Folder == q.Folder && strings.EqualFold(e.Name, q.Name) {
				q.ID = e.ID
				break
			}
		}
	}
	now := s.now().UTC()
	if q.ID == "" {
		q.ID, q.CreatedAt = s.ids.New(), now
	} else {
		old, err := s.repo.Get(ctx, q.ID)
		if err != nil {
			return SavedQuery{}, err
		}
		q.CreatedAt = old.CreatedAt
	}
	q.UpdatedAt = now
	if err := s.repo.Save(ctx, q); err != nil {
		return SavedQuery{}, err
	}
	return q, nil
}

// Delete removes a saved query.
func (s *Saved) Delete(ctx context.Context, id string) error { return s.repo.Delete(ctx, id) }
