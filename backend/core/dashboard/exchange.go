package dashboard

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strings"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
)

func domainConn(id string) domain.ConnectionID { return domain.ConnectionID(id) }

// ExportFormat and ExportVersion identify an exported dashboard file.
const (
	ExportFormat    = "dbview-dashboard"
	ExportVersion   = 1
	maxImportSize   = 4 << 20
	maxImportCharts = 100
)

// Export is the JSON file of one dashboard with the charts its tiles use. It names connections by name, never by id
// and never with credentials, so a file can be shared; the importer maps each name to a local connection.
type Export struct {
	Format    string          `json:"format"`
	Version   int             `json:"version"`
	Dashboard ExportDashboard `json:"dashboard"`
	Charts    []ExportChart   `json:"charts"`
}

// ExportDashboard is the dashboard part of an Export. Tiles refer to charts by Key.
type ExportDashboard struct {
	Name        string       `json:"name"`
	Description string       `json:"description,omitempty"`
	Refresh     Refresh      `json:"refresh"`
	Tiles       []ExportTile `json:"tiles"`
}

// ExportTile is a Tile with the chart named by its key in the file.
type ExportTile struct {
	Kind     TileKind `json:"kind"`
	ChartKey string   `json:"chart,omitempty"`
	Text     string   `json:"text,omitempty"`
	X        int      `json:"x"`
	Y        int      `json:"y"`
	W        int      `json:"w"`
	H        int      `json:"h"`
}

// ExportChart is a chart in a file.
type ExportChart struct {
	Key        string     `json:"key"`
	Name       string     `json:"name"`
	Connection string     `json:"connection"`
	Database   string     `json:"database,omitempty"`
	Schema     string     `json:"schema,omitempty"`
	SQL        string     `json:"sql"`
	Type       ChartType  `json:"type"`
	Mapping    Mapping    `json:"mapping"`
	Options    Options    `json:"options"`
	Params     []ParamDef `json:"params"`
	RowLimit   int        `json:"rowLimit,omitempty"`
	TimeoutSec int        `json:"timeoutSec,omitempty"`
}

// Export builds the file of a dashboard (id or name).
func (s *Service) Export(ctx context.Context, ref string) (Export, error) {
	d, err := s.FindDashboard(ctx, ref)
	if err != nil {
		return Export{}, err
	}
	names, err := s.connectionNames(ctx)
	if err != nil {
		return Export{}, err
	}
	out := Export{Format: ExportFormat, Version: ExportVersion, Charts: []ExportChart{},
		Dashboard: ExportDashboard{Name: d.Name, Description: d.Description, Refresh: d.Refresh, Tiles: []ExportTile{}}}
	keys := map[string]string{}
	for _, t := range d.Tiles {
		et := ExportTile{Kind: t.Kind, Text: t.Text, X: t.X, Y: t.Y, W: t.W, H: t.H}
		if t.Kind == TileChart {
			key, seen := keys[t.ChartID]
			if !seen {
				c, err := s.repo.GetChart(ctx, t.ChartID)
				if err != nil {
					return Export{}, err
				}
				key = fmt.Sprintf("c%d", len(keys)+1)
				keys[t.ChartID] = key
				out.Charts = append(out.Charts, ExportChart{Key: key, Name: c.Name, Connection: names[c.ConnectionID], Database: c.Database,
					Schema: c.Schema, SQL: c.SQL, Type: c.Type, Mapping: c.Mapping, Options: c.Options, Params: nonNilParams(c.Params),
					RowLimit: c.RowLimit, TimeoutSec: c.TimeoutSec})
			}
			et.ChartKey = key
		}
		out.Dashboard.Tiles = append(out.Dashboard.Tiles, et)
	}
	return out, nil
}

func nonNilParams(p []ParamDef) []ParamDef {
	if p == nil {
		return []ParamDef{}
	}
	return p
}

// ImportOptions steers Import.
type ImportOptions struct {
	// Connections maps a connection name in the file to a local connection (name or id). A name that is not mapped
	// is looked up by itself.
	Connections map[string]string
	// Name replaces the dashboard's name.
	Name string
	// DryRun checks the file and reports what it needs without saving anything.
	DryRun bool
}

// ImportResult says what an import did, or with DryRun what it would do.
type ImportResult struct {
	Dashboard Dashboard `json:"dashboard"` // zero ID on a dry run
	Charts    []Chart   `json:"charts"`
	// NeedsConnections lists the connection names of the file that no local connection answers to.
	NeedsConnections []string `json:"needsConnections"`
	ChartCount       int      `json:"chartCount"`
	TileCount        int      `json:"tileCount"`
	DashboardName    string   `json:"dashboardName"`
}

// Import reads a file written by Export. Everything is checked as untrusted input (size, format, every chart and
// tile through the same Validate as a saved one) before anything is saved. Imported SQL runs only through Run, so the
// Guard judges it like any other chart.
func (s *Service) Import(ctx context.Context, data []byte, o ImportOptions) (ImportResult, error) {
	if len(data) > maxImportSize {
		return ImportResult{}, invalid("file", "The file is larger than 4 MiB.")
	}
	var f Export
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&f); err != nil {
		return ImportResult{}, errs.Wrap(errs.InvalidArgument, "This is not a DBView dashboard file.", err).WithHint("Export a dashboard from DBView and use that file.")
	}
	if _, err := dec.Token(); err != io.EOF {
		return ImportResult{}, invalid("file", "The file has text after the dashboard.")
	}
	if f.Format != ExportFormat {
		return ImportResult{}, invalid("format", "This is not a DBView dashboard file.")
	}
	if f.Version != ExportVersion {
		return ImportResult{}, errs.Newf(errs.NotSupported, "This file is version %d; this DBView reads version %d.", f.Version, ExportVersion).WithHint("Update DBView.")
	}
	if len(f.Charts) > maxImportCharts {
		return ImportResult{}, invalid("charts", fmt.Sprintf("A file holds at most %d charts.", maxImportCharts))
	}

	// Which local connection answers each name in the file.
	local := map[string]string{}
	var missing []string
	for _, c := range f.Charts {
		if _, done := local[c.Connection]; done {
			continue
		}
		ref := c.Connection
		if m := o.Connections[c.Connection]; m != "" {
			ref = m
		}
		cn, err := s.conns.Resolve(ctx, ref)
		switch {
		case err == nil:
			local[c.Connection] = string(cn.ID)
		case errs.CodeOf(err) == errs.NotFound:
			local[c.Connection] = ""
			missing = append(missing, c.Connection)
		default:
			return ImportResult{}, err
		}
	}
	sort.Strings(missing)
	res := ImportResult{Charts: []Chart{}, NeedsConnections: nonNilStrings(missing), ChartCount: len(f.Charts), TileCount: len(f.Dashboard.Tiles)}

	name := strings.TrimSpace(o.Name)
	if name == "" {
		name = strings.TrimSpace(f.Dashboard.Name)
	}
	existingD, err := s.repo.ListDashboards(ctx)
	if err != nil {
		return res, err
	}
	existingC, err := s.repo.ListCharts(ctx)
	if err != nil {
		return res, err
	}
	taken := func(list []string) map[string]bool {
		m := map[string]bool{}
		for _, n := range list {
			m[strings.ToLower(n)] = true
		}
		return m
	}
	var dn, cnm []string
	for _, d := range existingD {
		dn = append(dn, d.Name)
	}
	for _, c := range existingC {
		cnm = append(cnm, c.Name)
	}
	name = freeName(name, taken(dn))
	res.DashboardName = name

	// Build and validate everything before the first save.
	now := s.now().UTC()
	usedC := taken(cnm)
	chartIDs := map[string]string{}
	charts := make([]Chart, 0, len(f.Charts))
	for i, ec := range f.Charts {
		if ec.Key == "" || chartIDs[ec.Key] != "" {
			return res, invalid(fmt.Sprintf("charts[%d].key", i), "Every chart needs its own key.")
		}
		c := Chart{ID: s.ids.New(), Name: freeName(strings.TrimSpace(ec.Name), usedC), ConnectionID: domainConn(local[ec.Connection]), Database: ec.Database,
			Schema: ec.Schema, SQL: ec.SQL, Type: ec.Type, Mapping: ec.Mapping, Options: ec.Options, Params: nonNilParams(ec.Params),
			RowLimit: ec.RowLimit, TimeoutSec: ec.TimeoutSec, CreatedAt: now, UpdatedAt: now}
		usedC[strings.ToLower(c.Name)] = true
		if err := c.Validate(); err != nil {
			return res, fmt.Errorf("chart %q: %w", ec.Name, err)
		}
		chartIDs[ec.Key] = c.ID
		charts = append(charts, c)
	}
	d := Dashboard{ID: s.ids.New(), Name: name, Description: f.Dashboard.Description, Refresh: f.Dashboard.Refresh, Tiles: []Tile{}, CreatedAt: now, UpdatedAt: now}
	for i, et := range f.Dashboard.Tiles {
		t := Tile{ID: fmt.Sprintf("t%d", i+1), Kind: et.Kind, Text: et.Text, X: et.X, Y: et.Y, W: et.W, H: et.H}
		if et.Kind == TileChart {
			if t.ChartID = chartIDs[et.ChartKey]; t.ChartID == "" {
				return res, invalid(fmt.Sprintf("tiles[%d].chart", i), fmt.Sprintf("The tile uses the chart key %q, which the file does not define.", et.ChartKey))
			}
		}
		d.Tiles = append(d.Tiles, t)
	}
	if err := d.Validate(); err != nil {
		return res, err
	}
	res.Dashboard, res.Charts = d, charts
	if o.DryRun {
		res.Dashboard.ID = ""
		return res, nil
	}
	if len(missing) > 0 {
		return res, errs.Newf(errs.InvalidArgument, "No local connection matches: %s.", strings.Join(missing, ", ")).
			WithDetail("field: connections").WithHint("Map each name to one of your connections, or create a connection with that name.")
	}
	var saved []string
	rollback := func() {
		for _, id := range saved {
			_ = s.repo.DeleteChart(context.WithoutCancel(ctx), id)
		}
	}
	for i := range charts {
		cn, err := s.conns.Get(ctx, charts[i].ConnectionID)
		if err != nil {
			rollback()
			return res, err
		}
		charts[i].ConnectionName = cn.Name
		if err := s.repo.SaveChart(ctx, charts[i]); err != nil {
			rollback()
			return res, err
		}
		saved = append(saved, charts[i].ID)
	}
	if err := s.repo.SaveDashboard(ctx, d); err != nil {
		rollback()
		return res, err
	}
	res.Charts = charts
	return res, nil
}

func nonNilStrings(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// freeName returns name, or name with " (2)", " (3)" and so on, so it does not repeat a taken name (lower case keys).
func freeName(name string, taken map[string]bool) string {
	if !taken[strings.ToLower(name)] {
		return name
	}
	for n := 2; ; n++ {
		if cand := fmt.Sprintf("%s (%d)", name, n); !taken[strings.ToLower(cand)] {
			return cand
		}
	}
}
