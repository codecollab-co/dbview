package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"modernc.org/sqlite"

	"github.com/codecollab-co/dbview/core/dashboard"
	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
)

// Dashboards is the chart and dashboard repository (core/dashboard.Repo).
type Dashboards struct {
	db *sql.DB
}

var _ dashboard.Repo = (*Dashboards)(nil)

// Dashboards returns the repository backed by this database.
func (d *DB) Dashboards() *Dashboards { return &Dashboards{db: d.sql} }

// cacheKeepPerChart is how many cached results (different variable values) a chart keeps.
const cacheKeepPerChart = 20

const chartColumns = `id, name, connection_id, catalog, schema_name, sql, type, mapping_json, options_json, params_json, row_limit, timeout_sec, created_at, updated_at`

func scanChart(row scanner) (dashboard.Chart, error) {
	var (
		c                        dashboard.Chart
		conn, typ                string
		mapping, options, params string
		created, updated         string
	)
	if err := row.Scan(&c.ID, &c.Name, &conn, &c.Database, &c.Schema, &c.SQL, &typ, &mapping, &options, &params, &c.RowLimit, &c.TimeoutSec, &created, &updated); err != nil {
		return dashboard.Chart{}, err
	}
	c.ConnectionID, c.Type = domain.ConnectionID(conn), dashboard.ChartType(typ)
	for _, p := range []struct {
		text string
		to   any
	}{{mapping, &c.Mapping}, {options, &c.Options}, {params, &c.Params}} {
		if err := json.Unmarshal([]byte(p.text), p.to); err != nil {
			return dashboard.Chart{}, fmt.Errorf("chart %s: %w", c.ID, err)
		}
	}
	if c.Params == nil {
		c.Params = []dashboard.ParamDef{}
	}
	var err error
	if c.CreatedAt, err = parseTS(created); err != nil {
		return dashboard.Chart{}, err
	}
	c.UpdatedAt, err = parseTS(updated)
	return c, err
}

// ListCharts returns every chart ordered by name.
func (r *Dashboards) ListCharts(ctx context.Context) ([]dashboard.Chart, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT `+chartColumns+` FROM chart ORDER BY name COLLATE NOCASE`)
	if err != nil {
		return nil, internal("Could not read the charts.", err)
	}
	defer func() { _ = rows.Close() }()
	out := []dashboard.Chart{}
	for rows.Next() {
		c, err := scanChart(rows)
		if err != nil {
			return nil, internal("A chart is damaged.", err)
		}
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, internal("Could not read the charts.", err)
	}
	return out, nil
}

// GetChart returns one chart or NOT_FOUND.
func (r *Dashboards) GetChart(ctx context.Context, id string) (dashboard.Chart, error) {
	c, err := scanChart(r.db.QueryRowContext(ctx, `SELECT `+chartColumns+` FROM chart WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return dashboard.Chart{}, errs.New(errs.NotFound, "No chart has that id.")
	}
	if err != nil {
		return dashboard.Chart{}, internal("Could not read the chart.", err)
	}
	return c, nil
}

func marshal(v any) string {
	b, err := json.Marshal(v)
	if err != nil { // the values are plain structs; this cannot happen
		panic("store: " + err.Error())
	}
	return string(b)
}

// SaveChart inserts or updates by id.
func (r *Dashboards) SaveChart(ctx context.Context, c dashboard.Chart) error {
	_, err := r.db.ExecContext(ctx, `
		INSERT INTO chart (`+chartColumns+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET name = excluded.name, connection_id = excluded.connection_id, catalog = excluded.catalog,
			schema_name = excluded.schema_name, sql = excluded.sql, type = excluded.type, mapping_json = excluded.mapping_json,
			options_json = excluded.options_json, params_json = excluded.params_json, row_limit = excluded.row_limit,
			timeout_sec = excluded.timeout_sec, updated_at = excluded.updated_at`,
		c.ID, c.Name, string(c.ConnectionID), c.Database, c.Schema, c.SQL, string(c.Type), marshal(c.Mapping), marshal(c.Options),
		marshal(c.Params), c.RowLimit, c.TimeoutSec, ts(c.CreatedAt), ts(c.UpdatedAt))
	var se *sqlite.Error
	if errors.As(err, &se) && se.Code() == sqliteConstraintUnique {
		return errs.Newf(errs.Conflict, "A chart called %q already exists.", c.Name)
	}
	if err != nil {
		return internal("Could not save the chart.", err)
	}
	return nil
}

// DeleteChart removes a chart and its cached results.
func (r *Dashboards) DeleteChart(ctx context.Context, id string) error {
	res, err := r.db.ExecContext(ctx, `DELETE FROM chart WHERE id = ?`, id)
	if err != nil {
		return internal("Could not delete the chart.", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return errs.New(errs.NotFound, "No chart has that id.")
	}
	return nil
}

const dashboardColumns = `id, name, description, tiles_json, refresh_json, created_at, updated_at`

func scanDashboard(row scanner) (dashboard.Dashboard, error) {
	var (
		d                dashboard.Dashboard
		tiles, refresh   string
		created, updated string
	)
	if err := row.Scan(&d.ID, &d.Name, &d.Description, &tiles, &refresh, &created, &updated); err != nil {
		return dashboard.Dashboard{}, err
	}
	if err := json.Unmarshal([]byte(tiles), &d.Tiles); err != nil {
		return dashboard.Dashboard{}, fmt.Errorf("dashboard %s: %w", d.ID, err)
	}
	if err := json.Unmarshal([]byte(refresh), &d.Refresh); err != nil {
		return dashboard.Dashboard{}, fmt.Errorf("dashboard %s: %w", d.ID, err)
	}
	if d.Tiles == nil {
		d.Tiles = []dashboard.Tile{}
	}
	var err error
	if d.CreatedAt, err = parseTS(created); err != nil {
		return dashboard.Dashboard{}, err
	}
	d.UpdatedAt, err = parseTS(updated)
	return d, err
}

// ListDashboards returns every dashboard ordered by name.
func (r *Dashboards) ListDashboards(ctx context.Context) ([]dashboard.Dashboard, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT `+dashboardColumns+` FROM dashboard ORDER BY name COLLATE NOCASE`)
	if err != nil {
		return nil, internal("Could not read the dashboards.", err)
	}
	defer func() { _ = rows.Close() }()
	out := []dashboard.Dashboard{}
	for rows.Next() {
		d, err := scanDashboard(rows)
		if err != nil {
			return nil, internal("A dashboard is damaged.", err)
		}
		out = append(out, d)
	}
	if err := rows.Err(); err != nil {
		return nil, internal("Could not read the dashboards.", err)
	}
	return out, nil
}

// GetDashboard returns one dashboard or NOT_FOUND.
func (r *Dashboards) GetDashboard(ctx context.Context, id string) (dashboard.Dashboard, error) {
	d, err := scanDashboard(r.db.QueryRowContext(ctx, `SELECT `+dashboardColumns+` FROM dashboard WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return dashboard.Dashboard{}, errs.New(errs.NotFound, "No dashboard has that id.")
	}
	if err != nil {
		return dashboard.Dashboard{}, internal("Could not read the dashboard.", err)
	}
	return d, nil
}

// SaveDashboard inserts or updates by id.
func (r *Dashboards) SaveDashboard(ctx context.Context, d dashboard.Dashboard) error {
	_, err := r.db.ExecContext(ctx, `
		INSERT INTO dashboard (`+dashboardColumns+`) VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET name = excluded.name, description = excluded.description, tiles_json = excluded.tiles_json,
			refresh_json = excluded.refresh_json, updated_at = excluded.updated_at`,
		d.ID, d.Name, d.Description, marshal(d.Tiles), marshal(d.Refresh), ts(d.CreatedAt), ts(d.UpdatedAt))
	var se *sqlite.Error
	if errors.As(err, &se) && se.Code() == sqliteConstraintUnique {
		return errs.Newf(errs.Conflict, "A dashboard called %q already exists.", d.Name)
	}
	if err != nil {
		return internal("Could not save the dashboard.", err)
	}
	return nil
}

// DeleteDashboard removes a dashboard.
func (r *Dashboards) DeleteDashboard(ctx context.Context, id string) error {
	res, err := r.db.ExecContext(ctx, `DELETE FROM dashboard WHERE id = ?`, id)
	if err != nil {
		return internal("Could not delete the dashboard.", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return errs.New(errs.NotFound, "No dashboard has that id.")
	}
	return nil
}

// GetCache returns the kept result of a chart for a key.
func (r *Dashboards) GetCache(ctx context.Context, chartID, key string) (dashboard.Result, bool, error) {
	var text string
	err := r.db.QueryRowContext(ctx, `SELECT result_json FROM chart_cache WHERE chart_id = ? AND cache_key = ?`, chartID, key).Scan(&text)
	if errors.Is(err, sql.ErrNoRows) {
		return dashboard.Result{}, false, nil
	}
	if err != nil {
		return dashboard.Result{}, false, internal("Could not read the kept result.", err)
	}
	var res dashboard.Result
	if err := json.Unmarshal([]byte(text), &res); err != nil {
		return dashboard.Result{}, false, nil // a damaged cache entry is a miss; the next run replaces it
	}
	return res, true, nil
}

// PutCache keeps a result and prunes the chart's older ones.
func (r *Dashboards) PutCache(ctx context.Context, chartID, key string, res dashboard.Result) error {
	_, err := r.db.ExecContext(ctx, `
		INSERT INTO chart_cache (chart_id, cache_key, ran_at, result_json) VALUES (?, ?, ?, ?)
		ON CONFLICT(chart_id, cache_key) DO UPDATE SET ran_at = excluded.ran_at, result_json = excluded.result_json`,
		chartID, key, ts(res.AsOf), marshal(res))
	if err != nil {
		return internal("Could not keep the result.", err)
	}
	_, err = r.db.ExecContext(ctx, `
		DELETE FROM chart_cache WHERE chart_id = ? AND cache_key NOT IN
		  (SELECT cache_key FROM chart_cache WHERE chart_id = ? ORDER BY ran_at DESC LIMIT ?)`, chartID, chartID, cacheKeepPerChart)
	if err != nil {
		return internal("Could not prune the kept results.", err)
	}
	return nil
}

// DropCache forgets every kept result of a chart.
func (r *Dashboards) DropCache(ctx context.Context, chartID string) error {
	if _, err := r.db.ExecContext(ctx, `DELETE FROM chart_cache WHERE chart_id = ?`, chartID); err != nil {
		return internal("Could not forget the kept results.", err)
	}
	return nil
}

// Reset removes every chart, dashboard and kept result.
func (r *Dashboards) Reset(ctx context.Context) error {
	for _, table := range []string{"dashboard", "chart"} { // chart_cache goes with its chart
		if _, err := r.db.ExecContext(ctx, `DELETE FROM `+table); err != nil { //nolint:gosec // fixed list
			return internal("Could not reset "+table+".", err)
		}
	}
	return nil
}
