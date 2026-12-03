package dashboard

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/codecollab-co/dbview/core/conn"
	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
)

// Repo stores charts, dashboards and cached results. Names are unique ignoring case (a duplicate is CONFLICT).
// Get, Delete and a Save of an unknown id return NOT_FOUND.
type Repo interface {
	ListCharts(ctx context.Context) ([]Chart, error)
	GetChart(ctx context.Context, id string) (Chart, error)
	SaveChart(ctx context.Context, c Chart) error
	DeleteChart(ctx context.Context, id string) error
	ListDashboards(ctx context.Context) ([]Dashboard, error)
	GetDashboard(ctx context.Context, id string) (Dashboard, error)
	SaveDashboard(ctx context.Context, d Dashboard) error
	DeleteDashboard(ctx context.Context, id string) error
	// GetCache returns the cached result of a chart for a key, or ok false.
	GetCache(ctx context.Context, chartID, key string) (r Result, ok bool, err error)
	// PutCache keeps the newest result per (chart, key) and the newest few keys per chart.
	PutCache(ctx context.Context, chartID, key string, r Result) error
	DropCache(ctx context.Context, chartID string) error
	// Reset removes every chart and dashboard.
	Reset(ctx context.Context) error
}

// Service manages charts and dashboards and runs charts.
type Service struct {
	conns *conn.Service
	repo  Repo
	ids   domain.IDGenerator
	now   func() time.Time
	ask   Asker

	mu      sync.Mutex
	running map[string]context.CancelFunc // by run id, so a run can be cancelled from another call
}

// New returns a Service.
func New(conns *conn.Service, repo Repo, ids domain.IDGenerator, now func() time.Time) *Service {
	return &Service{conns: conns, repo: repo, ids: ids, now: now, running: map[string]context.CancelFunc{}}
}

// WithAsker sets the AI helper used by Suggest.
func (s *Service) WithAsker(a Asker) *Service { s.ask = a; return s }

// connectionNames maps connection ids to names, for display.
func (s *Service) connectionNames(ctx context.Context) (map[domain.ConnectionID]string, error) {
	list, err := s.conns.List(ctx)
	if err != nil {
		return nil, err
	}
	m := make(map[domain.ConnectionID]string, len(list))
	for _, c := range list {
		m[c.ID] = c.Name
	}
	return m, nil
}

// ListCharts returns every chart ordered by name.
func (s *Service) ListCharts(ctx context.Context) ([]Chart, error) {
	list, err := s.repo.ListCharts(ctx)
	if err != nil {
		return nil, err
	}
	names, err := s.connectionNames(ctx)
	if err != nil {
		return nil, err
	}
	for i := range list {
		list[i].ConnectionName = names[list[i].ConnectionID]
	}
	return list, nil
}

// FindChart returns a chart by id or by name (ignoring case).
func (s *Service) FindChart(ctx context.Context, ref string) (Chart, error) {
	if _, err := domain.ParseID("chart", ref); err == nil {
		c, err := s.repo.GetChart(ctx, ref)
		if err == nil {
			names, nerr := s.connectionNames(ctx)
			if nerr != nil {
				return Chart{}, nerr
			}
			c.ConnectionName = names[c.ConnectionID]
		}
		return c, err
	}
	list, err := s.ListCharts(ctx)
	if err != nil {
		return Chart{}, err
	}
	for _, c := range list {
		if strings.EqualFold(c.Name, ref) {
			return c, nil
		}
	}
	return Chart{}, errs.Newf(errs.NotFound, "No chart is called %q.", ref).WithHint("Run `dbview charts list` to see the saved charts.")
}

// SaveChart creates a chart (empty ID) or replaces one. ConnectionID may hold a connection id or name. A change
// drops the cached results of the chart.
func (s *Service) SaveChart(ctx context.Context, c Chart) (Chart, error) {
	c.Name = strings.TrimSpace(c.Name)
	if err := c.Validate(); err != nil {
		return Chart{}, err
	}
	cn, err := s.conns.Resolve(ctx, string(c.ConnectionID))
	if err != nil {
		return Chart{}, err
	}
	c.ConnectionID, c.ConnectionName = cn.ID, cn.Name
	if c.Params == nil {
		c.Params = []ParamDef{}
	}
	now := s.now().UTC()
	c.UpdatedAt = now
	if c.ID == "" {
		c.ID, c.CreatedAt = s.ids.New(), now
	} else {
		old, err := s.repo.GetChart(ctx, c.ID)
		if err != nil {
			return Chart{}, err
		}
		c.CreatedAt = old.CreatedAt
	}
	if err := s.repo.SaveChart(ctx, c); err != nil {
		return Chart{}, err
	}
	if err := s.repo.DropCache(ctx, c.ID); err != nil {
		return Chart{}, err
	}
	return c, nil
}

// DeleteChart removes a chart, its cached results and its tiles on every dashboard.
func (s *Service) DeleteChart(ctx context.Context, id string) error {
	if err := s.repo.DeleteChart(ctx, id); err != nil {
		return err
	}
	ds, err := s.repo.ListDashboards(ctx)
	if err != nil {
		return err
	}
	for _, d := range ds {
		kept := d.Tiles[:0:0]
		for _, t := range d.Tiles {
			if t.ChartID != id {
				kept = append(kept, t)
			}
		}
		if len(kept) != len(d.Tiles) {
			d.Tiles, d.UpdatedAt = kept, s.now().UTC()
			if err := s.repo.SaveDashboard(ctx, d); err != nil {
				return err
			}
		}
	}
	return nil
}

// ListDashboards returns every dashboard ordered by name.
func (s *Service) ListDashboards(ctx context.Context) ([]Dashboard, error) {
	return s.repo.ListDashboards(ctx)
}

// FindDashboard returns a dashboard by id or by name (ignoring case).
func (s *Service) FindDashboard(ctx context.Context, ref string) (Dashboard, error) {
	if _, err := domain.ParseID("dashboard", ref); err == nil {
		return s.repo.GetDashboard(ctx, ref)
	}
	list, err := s.repo.ListDashboards(ctx)
	if err != nil {
		return Dashboard{}, err
	}
	for _, d := range list {
		if strings.EqualFold(d.Name, ref) {
			return d, nil
		}
	}
	return Dashboard{}, errs.Newf(errs.NotFound, "No dashboard is called %q.", ref)
}

// SaveDashboard creates a dashboard (empty ID) or replaces one. Every chart tile must name an existing chart.
func (s *Service) SaveDashboard(ctx context.Context, d Dashboard) (Dashboard, error) {
	d.Name = strings.TrimSpace(d.Name)
	if d.Refresh.Rule == "" {
		d.Refresh.Rule = RefreshManual
	}
	if d.Tiles == nil {
		d.Tiles = []Tile{}
	}
	if err := d.Validate(); err != nil {
		return Dashboard{}, err
	}
	charts, err := s.repo.ListCharts(ctx)
	if err != nil {
		return Dashboard{}, err
	}
	known := make(map[string]bool, len(charts))
	for _, c := range charts {
		known[c.ID] = true
	}
	for i, t := range d.Tiles {
		if t.Kind == TileChart && !known[t.ChartID] {
			return Dashboard{}, errs.Newf(errs.NotFound, "Tile %d uses a chart that does not exist.", i+1).WithDetail("field: tiles")
		}
	}
	now := s.now().UTC()
	d.UpdatedAt = now
	if d.ID == "" {
		d.ID, d.CreatedAt = s.ids.New(), now
	} else {
		old, err := s.repo.GetDashboard(ctx, d.ID)
		if err != nil {
			return Dashboard{}, err
		}
		d.CreatedAt = old.CreatedAt
	}
	return d, s.repo.SaveDashboard(ctx, d)
}

// DeleteDashboard removes a dashboard. Its charts stay.
func (s *Service) DeleteDashboard(ctx context.Context, id string) error {
	return s.repo.DeleteDashboard(ctx, id)
}

// Reset removes every chart and dashboard (the end-to-end adapter only).
func (s *Service) Reset(ctx context.Context) error { return s.repo.Reset(ctx) }
