package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/core/task"
)

// Tasks is the task repository (core/task.Repo).
type Tasks struct {
	db *sql.DB
}

var _ task.Repo = (*Tasks)(nil)

// Tasks returns the repository backed by this database.
func (d *DB) Tasks() *Tasks { return &Tasks{db: d.sql} }

const taskColumns = `id, kind, title, connection_id, state, spec_json, checkpoint_json, result_json, artifacts_json,
	rows_done, bytes_done, total_rows, total_bytes, error_json, owner, heartbeat_at, cancel_requested, created_at, started_at, finished_at`

// tsOpt is ts, but a zero time is stored as the empty string.
func tsOpt(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return ts(t)
}

func tsp(t *time.Time) string {
	if t == nil {
		return ""
	}
	return ts(*t)
}

func parseOpt(s string) (time.Time, error) {
	if s == "" {
		return time.Time{}, nil
	}
	return parseTS(s)
}

func parseTSP(s string) (*time.Time, error) {
	t, err := parseOpt(s)
	if err != nil || t.IsZero() {
		return nil, err
	}
	return &t, nil
}

func nullInt(p *int64) any {
	if p == nil {
		return nil
	}
	return *p
}

func scanTask(row scanner) (task.Task, error) {
	var (
		t                                     task.Task
		id, conn, state                       string
		spec, cp, result, arts, errJSON       string
		totalRows, totalBytes                 sql.NullInt64
		heartbeat, created, started, finished string
		cancelReq                             int
		err                                   error
	)
	if err = row.Scan(&id, &t.Kind, &t.Title, &conn, &state, &spec, &cp, &result, &arts, &t.Progress.Rows, &t.Progress.Bytes,
		&totalRows, &totalBytes, &errJSON, &t.Owner, &heartbeat, &cancelReq, &created, &started, &finished); err != nil {
		return task.Task{}, err
	}
	t.ID, t.ConnectionID, t.State = domain.TaskID(id), domain.ConnectionID(conn), task.State(state)
	t.Spec = json.RawMessage(spec)
	if cp != "" {
		t.Checkpoint = json.RawMessage(cp)
	}
	if result != "" {
		t.Result = json.RawMessage(result)
	}
	t.CancelRequested = cancelReq != 0
	if totalRows.Valid {
		t.Progress.TotalRows = &totalRows.Int64
	}
	if totalBytes.Valid {
		t.Progress.TotalBytes = &totalBytes.Int64
	}
	t.Artifacts = []task.Artifact{}
	if err = json.Unmarshal([]byte(arts), &t.Artifacts); err != nil {
		return task.Task{}, err
	}
	if errJSON != "" {
		t.Error = &task.ErrorInfo{}
		if err = json.Unmarshal([]byte(errJSON), t.Error); err != nil {
			return task.Task{}, err
		}
	}
	if t.Heartbeat, err = parseOpt(heartbeat); err != nil {
		return task.Task{}, err
	}
	if t.CreatedAt, err = parseOpt(created); err != nil {
		return task.Task{}, err
	}
	if t.StartedAt, err = parseTSP(started); err != nil {
		return task.Task{}, err
	}
	if t.FinishedAt, err = parseTSP(finished); err != nil {
		return task.Task{}, err
	}
	t.Normalize()
	return t, nil
}

func encodeTask(t task.Task) (arts, errJSON string, err error) {
	if t.Artifacts == nil {
		t.Artifacts = []task.Artifact{}
	}
	a, err := json.Marshal(t.Artifacts)
	if err != nil {
		return "", "", err
	}
	if t.Error != nil {
		e, err := json.Marshal(t.Error)
		if err != nil {
			return "", "", err
		}
		errJSON = string(e)
	}
	return string(a), errJSON, nil
}

// Create inserts a new task.
func (r *Tasks) Create(ctx context.Context, t task.Task) error {
	arts, errJSON, err := encodeTask(t)
	if err != nil {
		return internal("Could not save the task.", err)
	}
	_, err = r.db.ExecContext(ctx, `INSERT INTO task (id, kind, title, connection_id, state, spec_json, checkpoint_json, result_json,
		artifacts_json, rows_done, bytes_done, total_rows, total_bytes, error_json, owner, heartbeat_at, cancel_requested, created_at,
		started_at, finished_at) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,0,?,?,?)`,
		string(t.ID), t.Kind, t.Title, string(t.ConnectionID), string(t.State), string(t.Spec), string(t.Checkpoint), string(t.Result), arts,
		t.Progress.Rows, t.Progress.Bytes, nullInt(t.Progress.TotalRows), nullInt(t.Progress.TotalBytes), errJSON, t.Owner, tsOpt(t.Heartbeat),
		ts(t.CreatedAt), tsp(t.StartedAt), tsp(t.FinishedAt))
	if err != nil {
		return internal("Could not save the task.", err)
	}
	return nil
}

// Save writes the fields that change after creation. A cancel request is cleared when the task is not live.
func (r *Tasks) Save(ctx context.Context, t task.Task) error {
	arts, errJSON, err := encodeTask(t)
	if err != nil {
		return internal("Could not save the task.", err)
	}
	// cancel_requested is never written here: only RequestCancel sets it, and a new run (Queued) clears it.
	res, err := r.db.ExecContext(ctx, `UPDATE task SET state=?, checkpoint_json=?, result_json=?, artifacts_json=?, rows_done=?, bytes_done=?,
		total_rows=?, total_bytes=?, error_json=?, owner=?, heartbeat_at=?, started_at=?, finished_at=?,
		cancel_requested = CASE WHEN ? = 'queued' THEN 0 ELSE cancel_requested END WHERE id=?`,
		string(t.State), string(t.Checkpoint), string(t.Result), arts, t.Progress.Rows, t.Progress.Bytes,
		nullInt(t.Progress.TotalRows), nullInt(t.Progress.TotalBytes), errJSON, t.Owner, tsOpt(t.Heartbeat), tsp(t.StartedAt), tsp(t.FinishedAt),
		string(t.State), string(t.ID))
	if err != nil {
		return internal("Could not save the task.", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return errs.New(errs.NotFound, "That task does not exist.")
	}
	return nil
}

// Get returns one task.
func (r *Tasks) Get(ctx context.Context, id domain.TaskID) (task.Task, error) {
	t, err := scanTask(r.db.QueryRowContext(ctx, `SELECT `+taskColumns+` FROM task WHERE id = ?`, string(id)))
	if errors.Is(err, sql.ErrNoRows) {
		return task.Task{}, errs.New(errs.NotFound, "That task does not exist.")
	}
	if err != nil {
		return task.Task{}, internal("Could not read the task.", err)
	}
	return t, nil
}

// List returns tasks newest first.
func (r *Tasks) List(ctx context.Context, f task.Filter) ([]task.Task, error) {
	q := `SELECT ` + taskColumns + ` FROM task`
	var where []string
	var args []any
	if len(f.States) > 0 {
		marks := strings.TrimSuffix(strings.Repeat("?,", len(f.States)), ",")
		where = append(where, "state IN ("+marks+")")
		for _, s := range f.States {
			args = append(args, string(s))
		}
	}
	if f.Kind != "" {
		where, args = append(where, "kind = ?"), append(args, f.Kind)
	}
	if f.ConnectionID != "" {
		where, args = append(where, "connection_id = ?"), append(args, string(f.ConnectionID))
	}
	if len(where) > 0 {
		q += ` WHERE ` + strings.Join(where, " AND ") //nolint:gosec // the fragments are fixed text above; values go in args
	}
	limit := f.Limit
	if limit <= 0 {
		limit = 100
	}
	q += ` ORDER BY created_at DESC, id DESC LIMIT ?`
	args = append(args, limit)
	rows, err := r.db.QueryContext(ctx, q, args...) //nolint:gosec // only fixed fragments and placeholders are joined
	if err != nil {
		return nil, internal("Could not read the tasks.", err)
	}
	defer func() { _ = rows.Close() }()
	out := []task.Task{}
	for rows.Next() {
		t, err := scanTask(rows)
		if err != nil {
			return nil, internal("A task record is damaged.", err)
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// Delete removes a task and its log.
func (r *Tasks) Delete(ctx context.Context, id domain.TaskID) error {
	if _, err := r.db.ExecContext(ctx, `DELETE FROM task WHERE id = ?`, string(id)); err != nil {
		return internal("Could not delete the task.", err)
	}
	return nil
}

// AppendLog adds lines in one transaction and trims the log to task.MaxLogLines.
func (r *Tasks) AppendLog(ctx context.Context, id domain.TaskID, lines []task.LogLine) error {
	if len(lines) == 0 {
		return nil
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return internal("Could not write the task log.", err)
	}
	defer func() { _ = tx.Rollback() }()
	var last int64
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(seq), 0) FROM task_log WHERE task_id = ?`, string(id)).Scan(&last); err != nil {
		return internal("Could not write the task log.", err)
	}
	for _, l := range lines {
		last++
		if _, err := tx.ExecContext(ctx, `INSERT INTO task_log (task_id, seq, at, level, line) VALUES (?,?,?,?,?)`,
			string(id), last, ts(l.At), l.Level, l.Line); err != nil {
			return internal("Could not write the task log.", err)
		}
	}
	if last > task.MaxLogLines {
		if _, err := tx.ExecContext(ctx, `DELETE FROM task_log WHERE task_id = ? AND seq <= ?`, string(id), last-task.MaxLogLines); err != nil {
			return internal("Could not write the task log.", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return internal("Could not write the task log.", err)
	}
	return nil
}

// Log returns lines with Seq greater than after.
func (r *Tasks) Log(ctx context.Context, id domain.TaskID, after int64, limit int) ([]task.LogLine, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT seq, at, level, line FROM task_log WHERE task_id = ? AND seq > ? ORDER BY seq LIMIT ?`,
		string(id), after, limit)
	if err != nil {
		return nil, internal("Could not read the task log.", err)
	}
	defer func() { _ = rows.Close() }()
	out := []task.LogLine{}
	for rows.Next() {
		var (
			l  task.LogLine
			at string
		)
		if err := rows.Scan(&l.Seq, &at, &l.Level, &l.Line); err != nil {
			return nil, internal("A task log line is damaged.", err)
		}
		if l.At, err = parseOpt(at); err != nil {
			return nil, internal("A task log line has a bad time.", err)
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

// Touch records a heartbeat for the given tasks of owner.
func (r *Tasks) Touch(ctx context.Context, owner string, ids []domain.TaskID, at time.Time) error {
	for _, id := range ids {
		if _, err := r.db.ExecContext(ctx, `UPDATE task SET heartbeat_at = ? WHERE id = ? AND owner = ? AND state IN ('queued','running')`,
			ts(at), string(id), owner); err != nil {
			return internal("Could not record the task heartbeat.", err)
		}
	}
	return nil
}

// Stale returns live tasks of other owners whose heartbeat is older than before.
func (r *Tasks) Stale(ctx context.Context, before time.Time, except string) ([]task.Task, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT `+taskColumns+` FROM task WHERE state IN ('queued','running') AND owner <> ? AND heartbeat_at < ?`,
		except, ts(before))
	if err != nil {
		return nil, internal("Could not read the tasks.", err)
	}
	defer func() { _ = rows.Close() }()
	var out []task.Task
	for rows.Next() {
		t, err := scanTask(rows)
		if err != nil {
			return nil, internal("A task record is damaged.", err)
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// RequestCancel flags a live task so the engine that runs it stops it.
func (r *Tasks) RequestCancel(ctx context.Context, id domain.TaskID) error {
	if _, err := r.db.ExecContext(ctx, `UPDATE task SET cancel_requested = 1 WHERE id = ? AND state IN ('queued','running')`, string(id)); err != nil {
		return internal("Could not cancel the task.", err)
	}
	return nil
}
