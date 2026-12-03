package er

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
)

// MaxStateBytes is the largest diagram document the store accepts.
const MaxStateBytes = 2 << 20

// Repo is where saved diagrams live.
type Repo interface {
	// List returns the diagrams, newest change first; a connection id limits the list to that connection.
	List(ctx context.Context, connection domain.ConnectionID) ([]Diagram, error)
	Get(ctx context.Context, id string) (Diagram, error)
	// Save inserts or updates by id. A name that is already used by another diagram of the connection is CONFLICT.
	Save(ctx context.Context, d Diagram) error
	Delete(ctx context.Context, id string) error
}

func (s *Service) need() (Repo, error) {
	if s.repo == nil {
		return nil, errs.New(errs.NotSupported, "Saved diagrams are not available in this build.")
	}
	return s.repo, nil
}

// List returns the saved diagrams of a connection ("" for all).
func (s *Service) List(ctx context.Context, connection domain.ConnectionID) ([]Diagram, error) {
	r, err := s.need()
	if err != nil {
		return nil, err
	}
	out, err := r.List(ctx, connection)
	if out == nil {
		out = []Diagram{}
	}
	return out, err
}

// Get returns one saved diagram.
func (s *Service) Get(ctx context.Context, id string) (Diagram, error) {
	r, err := s.need()
	if err != nil {
		return Diagram{}, err
	}
	return r.Get(ctx, id)
}

// Save stores a diagram: a new one when ID is empty, otherwise a replacement. When expected is set and is not the
// stored UpdatedAt, nothing is written and the answer is CONFLICT (another window saved first).
func (s *Service) Save(ctx context.Context, d Diagram, expected *time.Time) (Diagram, error) {
	r, err := s.need()
	if err != nil {
		return Diagram{}, err
	}
	d.Name = strings.TrimSpace(d.Name)
	if d.Name == "" {
		return Diagram{}, errs.New(errs.InvalidArgument, "A diagram needs a name.").WithDetail("field: name")
	}
	if len(d.Name) > 200 {
		return Diagram{}, errs.New(errs.InvalidArgument, "The diagram name is longer than 200 characters.").WithDetail("field: name")
	}
	var probe map[string]json.RawMessage
	if len(d.State) > MaxStateBytes || json.Unmarshal(d.State, &probe) != nil {
		return Diagram{}, errs.New(errs.InvalidArgument, "The diagram state must be a JSON object of at most 2 MB.").WithDetail("field: state")
	}
	c, err := s.conns.Resolve(ctx, string(d.ConnectionID))
	if err != nil {
		return Diagram{}, err
	}
	d.ConnectionID = c.ID
	now := s.now().UTC()
	if d.ID == "" {
		d.ID, d.CreatedAt = s.ids.New(), now
	} else {
		old, err := r.Get(ctx, d.ID)
		if err != nil {
			return Diagram{}, err
		}
		if expected != nil && !old.UpdatedAt.Equal(*expected) {
			return Diagram{}, errs.New(errs.Conflict, "The diagram was saved somewhere else since you opened it.").WithHint("Open it again, or save it under another name.")
		}
		d.CreatedAt = old.CreatedAt
	}
	d.UpdatedAt = now
	if err := r.Save(ctx, d); err != nil {
		return Diagram{}, err
	}
	return d, nil
}

// Delete removes a saved diagram.
func (s *Service) Delete(ctx context.Context, id string) error {
	r, err := s.need()
	if err != nil {
		return err
	}
	return r.Delete(ctx, id)
}
