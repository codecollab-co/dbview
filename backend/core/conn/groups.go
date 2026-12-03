package conn

import (
	"context"
	"regexp"
	"strings"
	"unicode"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
)

// GroupRepository stores connection groups and the order of the tree. The store implements it; Service works
// without one (then every group call is NOT_SUPPORTED), so older repositories keep working.
type GroupRepository interface {
	List(ctx context.Context) ([]domain.Group, error)
	// Save inserts or updates by id; the position of an existing group stays.
	Save(ctx context.Context, g domain.Group) error
	// Delete returns NOT_FOUND for an unknown id; the group's connections become ungrouped.
	Delete(ctx context.Context, id domain.GroupID) error
	// MoveConnections puts connections into a group (empty: ungrouped) before one of its connections (empty: at the end).
	MoveConnections(ctx context.Context, ids []domain.ConnectionID, group domain.GroupID, before domain.ConnectionID) error
	// MoveGroups reorders groups; before empty means at the end.
	MoveGroups(ctx context.Context, ids []domain.GroupID, before domain.GroupID) error
}

// WithGroups enables groups and ordering. It returns s for chaining.
func (s *Service) WithGroups(r GroupRepository) *Service {
	s.groups = r
	return s
}

func (s *Service) groupRepo() (GroupRepository, error) {
	if s.groups == nil {
		return nil, errs.New(errs.NotSupported, "This build has no connection groups.")
	}
	return s.groups, nil
}

// colorRe accepts a swatch name ("blue") or a hex colour ("#3366cc").
var colorRe = regexp.MustCompile(`^(#[0-9a-fA-F]{6}|[a-z][a-z0-9-]{0,19})$`)

// ValidColor reports whether c is empty, a swatch name or a #rrggbb colour.
func ValidColor(c string) bool { return c == "" || colorRe.MatchString(c) }

// ListGroups returns the groups in tree order.
func (s *Service) ListGroups(ctx context.Context) ([]domain.Group, error) {
	r, err := s.groupRepo()
	if err != nil {
		return nil, err
	}
	return r.List(ctx)
}

// GroupInput creates a group (empty ID) or replaces the name, colour and collapsed state of one.
type GroupInput struct {
	ID        domain.GroupID
	Name      string
	Color     string
	Collapsed bool
}

// SaveGroup creates or updates a group. Names are unique ignoring case.
func (s *Service) SaveGroup(ctx context.Context, in GroupInput) (domain.Group, error) {
	r, err := s.groupRepo()
	if err != nil {
		return domain.Group{}, err
	}
	bad := func(field, msg string) error {
		return errs.New(errs.InvalidArgument, msg).WithDetail("field: " + field)
	}
	name := strings.TrimSpace(in.Name)
	switch {
	case name == "":
		return domain.Group{}, bad("name", "The group needs a name.")
	case len([]rune(name)) > domain.MaxNameLength || strings.IndexFunc(name, unicode.IsControl) >= 0:
		return domain.Group{}, bad("name", "The group name is too long or has control characters.")
	case !ValidColor(in.Color):
		return domain.Group{}, bad("color", "The colour must be a swatch name or #rrggbb.")
	}
	all, err := r.List(ctx)
	if err != nil {
		return domain.Group{}, err
	}
	g := domain.Group{ID: in.ID, Name: name, Color: in.Color, Collapsed: in.Collapsed, Position: len(all)}
	if g.ID == "" {
		g.ID = domain.GroupID(s.ids.New())
	}
	known := false
	for _, o := range all {
		if o.ID == g.ID {
			known, g.Position = true, o.Position
		} else if strings.EqualFold(o.Name, name) {
			return domain.Group{}, errs.Newf(errs.Conflict, "A group called %q already exists.", name)
		}
	}
	if in.ID != "" && !known {
		return domain.Group{}, errs.New(errs.NotFound, "No group has that id.")
	}
	return g, r.Save(ctx, g)
}

// SetGroupCollapsed remembers whether the tree shows the group folded.
func (s *Service) SetGroupCollapsed(ctx context.Context, id domain.GroupID, collapsed bool) (domain.Group, error) {
	g, err := s.group(ctx, string(id))
	if err != nil {
		return domain.Group{}, err
	}
	g.Collapsed = collapsed
	return g, s.groups.Save(ctx, g)
}

// DeleteGroup removes a group. Its connections stay and become ungrouped.
func (s *Service) DeleteGroup(ctx context.Context, id domain.GroupID) error {
	r, err := s.groupRepo()
	if err != nil {
		return err
	}
	return r.Delete(ctx, id)
}

// ResolveGroup finds a group by id or by name (ignoring case).
func (s *Service) ResolveGroup(ctx context.Context, ref string) (domain.Group, error) {
	return s.group(ctx, ref)
}

func (s *Service) group(ctx context.Context, ref string) (domain.Group, error) {
	r, err := s.groupRepo()
	if err != nil {
		return domain.Group{}, err
	}
	all, err := r.List(ctx)
	if err != nil {
		return domain.Group{}, err
	}
	for _, g := range all {
		if string(g.ID) == ref || strings.EqualFold(g.Name, ref) {
			return g, nil
		}
	}
	return domain.Group{}, errs.Newf(errs.NotFound, "No group is called %q.", ref).WithHint("Run `dbview connections groups list` to see the groups, or `dbview connections groups create <name>`.")
}

// MoveRequest is MoveItems: put the items in a place of the tree. IDs are all connections or all groups.
// Connections go into GroupID (empty: ungrouped); groups only reorder, so GroupID must be empty for them.
type MoveRequest struct {
	IDs      []string
	GroupID  domain.GroupID
	BeforeID string
}

// MoveItems regroups and reorders connections, or reorders groups. The result is stored, so the order survives a restart.
func (s *Service) MoveItems(ctx context.Context, req MoveRequest) error {
	r, err := s.groupRepo()
	if err != nil {
		return err
	}
	if len(req.IDs) == 0 {
		return errs.New(errs.InvalidArgument, "Give at least one id to move.").WithDetail("field: ids")
	}
	groups, err := r.List(ctx)
	if err != nil {
		return err
	}
	isGroup := func(id string) bool {
		for _, g := range groups {
			if string(g.ID) == id {
				return true
			}
		}
		return false
	}
	first := isGroup(req.IDs[0])
	for _, id := range req.IDs {
		if isGroup(id) != first {
			return errs.New(errs.InvalidArgument, "Move connections or groups, not both in one call.").WithDetail("field: ids")
		}
	}
	if first {
		if req.GroupID != "" {
			return errs.New(errs.InvalidArgument, "Groups cannot be put inside a group.").WithDetail("field: groupId")
		}
		ids := make([]domain.GroupID, len(req.IDs))
		for i, id := range req.IDs {
			ids[i] = domain.GroupID(id)
		}
		return r.MoveGroups(ctx, ids, domain.GroupID(req.BeforeID))
	}
	ids := make([]domain.ConnectionID, len(req.IDs))
	for i, id := range req.IDs {
		if _, err := domain.ParseID("connection", id); err != nil {
			return err
		}
		ids[i] = domain.ConnectionID(id)
	}
	return r.MoveConnections(ctx, ids, req.GroupID, domain.ConnectionID(req.BeforeID))
}

// SetColor changes only the colour of a connection.
func (s *Service) SetColor(ctx context.Context, id domain.ConnectionID, color string) (domain.Connection, error) {
	if !ValidColor(color) {
		return domain.Connection{}, errs.New(errs.InvalidArgument, "The colour must be a swatch name or #rrggbb.").WithDetail("field: color")
	}
	c, err := s.repo.Get(ctx, id)
	if err != nil {
		return domain.Connection{}, err
	}
	c.Color, c.UpdatedAt = color, s.now().UTC()
	return c, s.repo.Save(ctx, c)
}
