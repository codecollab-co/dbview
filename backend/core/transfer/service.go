// Package transfer moves data in and out of databases as tasks: export a table, a view or a query to a file; import
// a file into a table; run a file of SQL statements. Each runs on the task engine (core/task), so it has progress, a
// log, cancel, and resume from a checkpoint after a crash.
//
// Everything that touches a database goes through the Guard and the connection's access mode: exports re-check their
// SELECT and read through a read-only session, imports are writes and need a connection that allows them (and approval
// where the mode asks for it), and run-file checks every statement.
package transfer

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/codecollab-co/dbview/core/conn"
	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/core/guard"
	"github.com/codecollab-co/dbview/core/schema"
	"github.com/codecollab-co/dbview/core/task"
)

// Service starts transfer tasks.
type Service struct {
	conns   *conn.Service
	schema  *schema.Service
	tasks   *task.Engine
	creator TableCreator
	now     func() time.Time
}

// New returns a Service and registers its task kinds with the engine.
func New(conns *conn.Service, sch *schema.Service, tasks *task.Engine, now func() time.Time) *Service {
	s := &Service{conns: conns, schema: sch, tasks: tasks, creator: basicCreator{}, now: now}
	tasks.Register(KindExport, task.RunnerFunc(s.runExport))
	tasks.Register(KindImport, task.RunnerFunc(s.runImport))
	tasks.Register(KindRunFile, task.RunnerFunc(s.runFile))
	return s
}

// WithTableCreator replaces the CREATE TABLE writer (the ddl package supplies one).
func (s *Service) WithTableCreator(c TableCreator) { s.creator = c }

// absPath makes a user path absolute so a task means the same thing wherever it runs.
func absPath(field, p string) (string, error) {
	if strings.TrimSpace(p) == "" {
		return "", errs.New(errs.InvalidArgument, "A file path is required.").WithDetail("field: " + field)
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", errs.Wrap(errs.InvalidArgument, "The path is not valid.", err).WithDetail("field: " + field)
	}
	return abs, nil
}

func (s *Service) connection(ctx context.Context, ref domain.ConnectionID) (domain.Connection, domain.Dialect, error) {
	c, err := s.conns.Resolve(ctx, string(ref))
	if err != nil {
		return domain.Connection{}, "", err
	}
	d, err := s.conns.Dialect(c)
	return c, d, err
}

// StartExport checks an export and queues it. The SQL of a query source passes the Guard here and again when the task runs.
func (s *Service) StartExport(ctx context.Context, spec ExportSpec) (task.Task, error) {
	if err := checkCaller(spec.Caller); err != nil {
		return task.Task{}, err
	}
	c, d, err := s.connection(ctx, spec.Connection)
	if err != nil {
		return task.Task{}, err
	}
	spec.Connection = c.ID
	if (spec.Table == "") == (strings.TrimSpace(spec.SQL) == "") {
		return task.Task{}, errs.New(errs.InvalidArgument, "Give either a table or a SELECT statement to export.").WithDetail("field: table")
	}
	if spec.Format == "" {
		spec.Format = FormatCSV
	}
	switch spec.Format {
	case FormatCSV, FormatTSV, FormatJSON, FormatJSONL, FormatSQL, FormatMarkdown, FormatXLSX:
	default:
		return task.Task{}, errs.Newf(errs.InvalidArgument, "Export cannot write %q files.", spec.Format).WithDetail("field: format").
			WithHint("Formats: csv, tsv, json, jsonl, sql, markdown, xlsx.")
	}
	if spec.Path, err = absPath("path", spec.Path); err != nil {
		return task.Task{}, err
	}
	if err := checkExportOptions(spec, d); err != nil {
		return task.Task{}, err
	}
	if spec.SQL != "" {
		if err := requireReadOnlySelect(c, d, spec.Caller, spec.SQL); err != nil {
			return task.Task{}, err
		}
	}
	if !spec.Options.Overwrite {
		if _, err := os.Lstat(spec.Path); err == nil {
			return task.Task{}, errs.Newf(errs.Conflict, "%s already exists.", spec.Path).WithDetail("field: path").WithHint("Choose another name, or allow overwriting.")
		}
	}
	what := spec.Table
	if what == "" {
		what = "a query"
	}
	return s.tasks.Submit(ctx, task.NewTask{Kind: KindExport, Title: "Export " + what + " to " + filepath.Base(spec.Path), ConnectionID: c.ID, Spec: spec})
}

func checkExportOptions(spec ExportSpec, d domain.Dialect) error {
	o := spec.Options
	if err := checkEncoding(o.Encoding); err != nil {
		return err
	}
	if o.Limit < 0 || o.BatchSize < 0 || o.BatchSize > 10000 {
		return errs.New(errs.InvalidArgument, "The limit cannot be negative, and the batch size is 1 to 10000.").WithDetail("field: options")
	}
	if spec.Format == FormatCSV || spec.Format == FormatTSV {
		if _, err := newCSVRows(nopWriter{}, spec.Format, o); err != nil {
			return err
		}
	}
	if spec.Format == FormatSQL {
		target := d
		if o.SQLDialect != "" {
			target = domain.Dialect(o.SQLDialect)
		}
		return sqlDialect(target)
	}
	return nil
}

type nopWriter struct{}

func (nopWriter) Write(p []byte) (int, error) { return len(p), nil }

// writeCheck is the Guard's verdict on what an import will run: INSERT statements, and CREATE TABLE when the table is made.
func writeCheck(c domain.Connection, d domain.Dialect, caller guard.CallerType, approved, create bool) error {
	stmts := "INSERT INTO t (a) VALUES (1)"
	if create {
		stmts = "CREATE TABLE t (a int); " + stmts
	}
	dec, err := guard.Check(guard.Caller{Type: caller}, c.Mode, d, stmts)
	if err != nil {
		return err
	}
	switch {
	case dec.Verdict == guard.Block:
		return errs.New(dec.BlockCode, dec.Reason).WithRisk("write").WithNextAction("change_mode").
			WithHint("Importing writes to the database. Use a connection in a mode that allows writes.")
	case dec.Verdict == guard.NeedsApproval && !approved:
		return errs.New(errs.NeedsApproval, dec.Reason).WithRisk("write").WithNextAction("confirm").
			WithHint("Run it again with explicit approval (--allow-write --yes).")
	}
	return nil
}

// StartImport checks an import and queues it. A .sql file is run as a script (see StartRunFile).
func (s *Service) StartImport(ctx context.Context, spec ImportSpec) (task.Task, error) {
	if err := checkCaller(spec.Caller); err != nil {
		return task.Task{}, err
	}
	c, d, err := s.connection(ctx, spec.Connection)
	if err != nil {
		return task.Task{}, err
	}
	spec.Connection = c.ID
	if spec.Path, err = absPath("path", spec.Path); err != nil {
		return task.Task{}, err
	}
	if spec.Format == "" {
		f, ok := formatFromPath(spec.Path)
		if !ok {
			return task.Task{}, errs.New(errs.InvalidArgument, "Cannot tell the file format from its name.").WithDetail("field: format").
				WithHint("Pass the format: csv, tsv, json, jsonl, xlsx or sql.")
		}
		spec.Format = f
	}
	st, err := os.Stat(spec.Path)
	if err != nil {
		return task.Task{}, fileErr("open", spec.Path, err)
	}
	if st.IsDir() {
		return task.Task{}, errs.Newf(errs.InvalidArgument, "%s is a folder, not a file.", spec.Path).WithDetail("field: path")
	}
	if spec.Format == FormatSQL {
		if spec.Table != "" || spec.Create || len(spec.Mapping) > 0 {
			return task.Task{}, errs.New(errs.InvalidArgument, "A SQL script is run as it is: it has no table or column mapping.").WithHint("Remove the table options, or use run-file.")
		}
		return s.StartRunFile(ctx, RunFileSpec{Connection: c.ID, Database: spec.Database, Schema: spec.Schema, Path: spec.Path, OnError: "stop", Approved: spec.Approved, Caller: spec.Caller})
	}
	if err := sqlDialect(d); err != nil {
		return task.Task{}, err
	}
	if strings.TrimSpace(spec.Table) == "" {
		return task.Task{}, errs.New(errs.InvalidArgument, "A target table is required.").WithDetail("field: table")
	}
	switch spec.Policy {
	case "", PolicyError, PolicySkip, PolicyUpdate, PolicyReplace:
	default:
		return task.Task{}, errs.Newf(errs.InvalidArgument, "The duplicate policy %q is not known.", spec.Policy).WithDetail("field: policy").WithHint("Use error, skip, update or replace.")
	}
	switch spec.OnError {
	case "", OnErrorStop, OnErrorSkip:
	default:
		return task.Task{}, errs.Newf(errs.InvalidArgument, "The error policy %q is not known.", spec.OnError).WithDetail("field: onError").WithHint("Use stop or skip.")
	}
	if spec.BatchSize < 0 || spec.BatchSize > maxBatchRows {
		return task.Task{}, errs.Newf(errs.InvalidArgument, "The batch size is 1 to %d.", maxBatchRows).WithDetail("field: batchSize")
	}
	if err := checkEncoding(spec.Read.Encoding); err != nil {
		return task.Task{}, err
	}
	if spec.RejectsPath != "" {
		if spec.RejectsPath, err = absPath("rejectsPath", spec.RejectsPath); err != nil {
			return task.Task{}, err
		}
	}
	if !spec.DryRun { // a dry run reads and converts only
		if err := writeCheck(c, d, spec.Caller, spec.Approved, spec.Create); err != nil {
			return task.Task{}, err
		}
	}
	return s.tasks.Submit(ctx, task.NewTask{Kind: KindImport, Title: "Import " + filepath.Base(spec.Path) + " into " + spec.Table, ConnectionID: c.ID, Spec: spec, TotalBytes: &[]int64{st.Size()}[0]})
}

// StartRunFile queues a file of SQL statements. Every statement is checked by the Guard when it is reached.
func (s *Service) StartRunFile(ctx context.Context, spec RunFileSpec) (task.Task, error) {
	if err := checkCaller(spec.Caller); err != nil {
		return task.Task{}, err
	}
	c, d, err := s.connection(ctx, spec.Connection)
	if err != nil {
		return task.Task{}, err
	}
	spec.Connection = c.ID
	if err := sqlDialect(d); err != nil {
		return task.Task{}, err
	}
	if spec.Path, err = absPath("path", spec.Path); err != nil {
		return task.Task{}, err
	}
	st, err := os.Stat(spec.Path)
	if err != nil {
		return task.Task{}, fileErr("open", spec.Path, err)
	}
	if st.IsDir() {
		return task.Task{}, errs.Newf(errs.InvalidArgument, "%s is a folder, not a file.", spec.Path).WithDetail("field: path")
	}
	switch spec.OnError {
	case "":
		spec.OnError = OnErrorStop
	case OnErrorStop, "continue":
	default:
		return task.Task{}, errs.Newf(errs.InvalidArgument, "The error policy %q is not known.", spec.OnError).WithDetail("field: onError").WithHint("Use stop or continue.")
	}
	if spec.Transaction && spec.OnError != OnErrorStop {
		return task.Task{}, errs.New(errs.InvalidArgument, "A single transaction needs stop-on-error.").WithDetail("field: transaction")
	}
	return s.tasks.Submit(ctx, task.NewTask{Kind: KindRunFile, Title: "Run " + filepath.Base(spec.Path), ConnectionID: c.ID, Spec: spec, TotalBytes: &[]int64{st.Size()}[0]})
}
