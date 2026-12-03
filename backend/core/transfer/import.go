package transfer

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/codecollab-co/dbview/core/conn"
	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/core/task"
	"github.com/codecollab-co/dbview/driver"
)

// Import limits.
const (
	defaultBatchRows = 1000
	bulkBatchRows    = 10000
	maxBatchRows     = 50000
	maxBatchBytes    = 4 << 20 // a SQL statement stays below the server's packet limit
	maxLoggedBad     = 20
)

// CastReport says how well one file column converted to its table column.
type CastReport struct {
	Column  string `json:"column"`
	Target  string `json:"target"`
	Type    string `json:"type"`
	Nulls   int64  `json:"nulls"`
	Failed  int64  `json:"failed"`
	Example string `json:"example,omitempty"`
}

// ImportResult is the summary stored on a finished import task.
type ImportResult struct {
	Rows        int64        `json:"rows"`    // data rows read
	Written     int64        `json:"written"` // in a dry run: the rows that would be written
	Skipped     int64        `json:"skipped"` // rows the duplicate policy left alone
	Bad         int64        `json:"bad"`     // rows that did not convert or were refused
	DryRun      bool         `json:"dryRun,omitempty"`
	Created     bool         `json:"created,omitempty"`
	CreateSQL   string       `json:"createSql,omitempty"`
	Mode        string       `json:"mode"` // insert or copy
	Casts       []CastReport `json:"casts,omitempty"`
	RejectsPath string       `json:"rejectsPath,omitempty"`
	Warnings    []string     `json:"warnings,omitempty"`
	// FileHash is the SHA-256 of the file that was read; a later import of the same file into a table without a key is refused.
	FileHash string `json:"fileHash,omitempty"`
}

// importCheckpoint is where a resumed import continues. Rows counts the data rows fully handled (written, skipped or rejected).
type importCheckpoint struct {
	Rows     int64  `json:"rows"`
	Written  int64  `json:"written"`
	Skipped  int64  `json:"skipped"`
	Bad      int64  `json:"bad"`
	FileHash string `json:"fileHash"`
	Created  bool   `json:"created,omitempty"`
	// InFlight is the number of rows after Rows whose batch was sent but not confirmed when the process died.
	InFlight int `json:"inFlight,omitempty"`
}

// mapped is one column of the load: file column src goes to table column col.
type mapped struct {
	src    int
	col    domain.ColumnInfo
	cls    class
	header string
}

func (s *Service) runImport(ctx context.Context, h *task.Handle) error {
	var spec ImportSpec
	if err := h.Spec(&spec); err != nil {
		return err
	}
	c, err := s.conns.Get(ctx, spec.Connection)
	if err != nil {
		return err
	}
	d, err := s.conns.Dialect(c)
	if err != nil {
		return err
	}
	if err := sqlDialect(d); err != nil {
		return err
	}
	var opts []conn.OpenOption
	if spec.DryRun {
		opts = append(opts, conn.ReadOnly())
	}
	sess, err := s.conns.Open(ctx, c, spec.Database, spec.Schema, opts...)
	if err != nil {
		return err
	}
	defer func() { _ = sess.Close() }()

	var cp importCheckpoint
	resumed, err := h.Checkpoint(&cp)
	if err != nil {
		return err
	}
	hash, err := fileHash(spec.Path)
	if err != nil {
		return err
	}
	if resumed && cp.FileHash != "" && cp.FileHash != hash {
		return errs.New(errs.Conflict, "The file changed since this import started, so it cannot continue from its checkpoint.").
			WithHint("Start a new import.")
	}
	cp.FileHash = hash

	of, err := openFile(spec.Path, spec.Format, spec.Read)
	if err != nil {
		return err
	}
	defer of.close()
	size := of.info.Size
	h.SetTotals(of.info.TotalRows, &size)

	res := ImportResult{DryRun: spec.DryRun, Mode: "insert", FileHash: hash}
	ld, err := s.prepareLoad(ctx, h, sess, d, spec, of, &cp, &res)
	if err != nil {
		return err
	}
	if !spec.DryRun && !spec.AllowDuplicates && !resumed && len(ld.keys) == 0 && (spec.Policy == "" || spec.Policy == PolicyError) {
		if prev := s.earlierImport(ctx, c.ID, spec, hash); prev != "" {
			return errs.Newf(errs.Conflict, "This file was already imported into %s (task %s), and the table has no key to refuse the same rows again.", spec.Table, prev).
				WithDetail("field: allowDuplicates").WithHint("Add the rows again on purpose with --allow-duplicates, or give the table a primary key.")
		}
	}
	if len(ld.cols) == 0 {
		return errs.New(errs.InvalidArgument, "No column of the file matches a column of the table.").WithDetail("field: mapping").
			WithHint("Map columns with --map file_column=table_column. Table columns: " + strings.Join(ld.tableNames, ", "))
	}
	if spec.Bulk && d == domain.DialectPostgres && spec.Policy != "" && spec.Policy != PolicyError {
		res.Warnings = append(res.Warnings, "Bulk mode uses multi-row INSERT for the "+spec.Policy+" policy, because COPY cannot skip or update duplicates.")
	}
	res.Casts = make([]CastReport, len(ld.cols))
	for i, m := range ld.cols {
		res.Casts[i] = CastReport{Column: m.header, Target: m.col.Name, Type: m.cls.String()}
	}

	// Skip what a resumed import already handled.
	for i := int64(0); i < cp.Rows; i++ {
		if _, err := of.rr.next(); err != nil {
			if err == io.EOF {
				break
			}
			return err
		}
	}
	rj := &rejects{path: spec.RejectsPath, append: cp.Bad > 0, created: cp.Bad > 0}
	if rj.path == "" {
		rj.path = spec.Path + ".rejects.csv"
	}
	defer rj.close()

	run := &loader{s: s, h: h, sess: sess, spec: spec, ld: ld, cp: &cp, res: &res, rj: rj, of: of, dialect: d}
	if err := run.run(ctx); err != nil {
		return err
	}
	res.Rows, res.Written, res.Skipped, res.Bad = cp.Rows, cp.Written, cp.Skipped, cp.Bad
	if rj.created {
		res.RejectsPath = rj.path
		h.AddArtifact("rejects", rj.path)
	}
	h.SetResult(res)
	verb := "Wrote"
	if spec.DryRun {
		verb = "Checked (nothing written)"
	}
	h.Logf("info", "%s %d of %d rows: %d skipped by the duplicate policy, %d rejected.", verb, res.Written, res.Rows, res.Skipped, res.Bad)
	return nil
}

// load is the resolved plan of an import: the table, the columns, the SQL pieces.
type load struct {
	table       string // qualified and quoted
	cols        []mapped
	tableNames  []string
	keys        []string
	allCols     []domain.ColumnInfo
	width       int
	opts        convOpts
	noBackslash bool
}

// prepareLoad resolves (and, with Create, builds) the target table and the column mapping.
func (s *Service) prepareLoad(ctx context.Context, h *task.Handle, sess driver.Session, d domain.Dialect, spec ImportSpec, of *openedFile, cp *importCheckpoint, res *ImportResult) (*load, error) {
	ld := &load{table: qualify(d, spec.Schema, spec.Table), width: len(of.columns), opts: convOptsOf(spec.Read)}
	ld.opts.dialect = d
	if isMySQLFamily(d) {
		mode, err := scalar(ctx, sess, "SELECT @@sql_mode")
		if err != nil {
			return nil, err
		}
		ld.noBackslash = strings.Contains(strings.ToUpper(mode), "NO_BACKSLASH_ESCAPES")
	}

	var detail domain.TableDetail
	switch {
	case spec.Create && !cp.Created:
		if _, err := tableDetail(ctx, sess, spec.Schema, spec.Table); err == nil {
			return nil, errs.Newf(errs.Conflict, "The table %s already exists.", spec.Table).WithDetail("field: table").
				WithHint("Import into it without --create, or choose another name.")
		}
		stmt, nt, err := s.planCreate(ctx, h, d, spec, of, res)
		if err != nil {
			return nil, err
		}
		res.CreateSQL, res.Created = stmt, true
		if spec.DryRun { // nothing exists to read back: describe the table that would be made
			detail.Ref = domain.ObjectRef{Schema: spec.Schema, Name: spec.Table, Kind: domain.KindTable}
			for i, c := range nt.Columns {
				detail.Columns = append(detail.Columns, domain.ColumnInfo{Position: i + 1, Name: c.Name, TypeName: c.Type, Nullable: c.Nullable})
			}
			break
		}
		if _, _, err := execCount(ctx, sess, stmt); err != nil {
			return nil, err
		}
		cp.Created = true
		if err := h.SaveCheckpoint(cp); err != nil {
			return nil, err
		}
		h.Logf("info", "Created table %s.", spec.Table)
		if detail, err = tableDetail(ctx, sess, spec.Schema, spec.Table); err != nil {
			return nil, err
		}
	default:
		var err error
		if detail, err = tableDetail(ctx, sess, spec.Schema, spec.Table); err != nil {
			return nil, err
		}
		res.Created = spec.Create && cp.Created
	}
	ld.allCols = detail.Columns
	for _, c := range detail.Columns {
		ld.tableNames = append(ld.tableNames, c.Name)
	}
	ld.keys = spec.Keys
	if len(ld.keys) == 0 {
		ld.keys = detail.PrimaryKey
	}
	cols, warns, err := buildMapping(of.columns, of.info.HasHeader, spec.Mapping, detail.Columns, d)
	if spec.Create && len(spec.Mapping) == 0 && len(detail.Columns) == len(of.columns) {
		// The table was made from the file, one column per file column in order; names may have been cleaned, so go by position.
		cols, warns, err = nil, nil, nil
		for i, c := range detail.Columns {
			cols = append(cols, mapped{src: i, col: c, cls: classOf(d, c.TypeName), header: of.columns[i]})
		}
	}
	if err != nil {
		return nil, err
	}
	ld.cols = cols
	res.Warnings = append(res.Warnings, warns...)
	for _, w := range warns {
		h.Logf("warn", "%s", w)
	}
	if spec.Policy != "" && spec.Policy != PolicyError {
		if err := checkKeys(d, spec.Policy, ld); err != nil {
			return nil, err
		}
	}
	return ld, nil
}

func checkKeys(d domain.Dialect, policy string, ld *load) error {
	if len(ld.keys) == 0 && !isMySQLFamily(d) {
		return errs.Newf(errs.InvalidArgument, "The %s policy needs a key, and the table has no primary key.", policy).WithDetail("field: keys").
			WithHint("Name the key columns with --key.")
	}
	have := map[string]bool{}
	for _, m := range ld.cols {
		have[m.col.Name] = true
	}
	for _, k := range ld.keys {
		found := false
		for _, c := range ld.allCols {
			found = found || c.Name == k
		}
		if !found {
			return errs.Newf(errs.InvalidArgument, "The table has no column %q to use as a key.", k).WithDetail("field: keys")
		}
		if (policy == PolicyUpdate || policy == PolicyReplace) && !have[k] && !isMySQLFamily(d) {
			return errs.Newf(errs.InvalidArgument, "The key column %q is not among the imported columns.", k).WithDetail("field: keys").
				WithHint("Map a file column to it, or choose other key columns.")
		}
	}
	return nil
}

// buildMapping pairs file columns with table columns.
func buildMapping(fileCols []string, hasHeader bool, m []ColumnMap, table []domain.ColumnInfo, d domain.Dialect) ([]mapped, []string, error) {
	byName := map[string]domain.ColumnInfo{}
	for _, c := range table {
		byName[strings.ToLower(c.Name)] = c
	}
	srcIndex := func(ref string) (int, bool) {
		for i, n := range fileCols {
			if strings.EqualFold(n, ref) {
				return i, true
			}
		}
		if n, err := strconv.Atoi(ref); err == nil && n >= 1 && n <= len(fileCols) {
			return n - 1, true
		}
		return 0, false
	}
	var out []mapped
	var warns []string
	used := map[string]bool{}
	add := func(src int, col domain.ColumnInfo) error {
		if used[col.Name] {
			return errs.Newf(errs.InvalidArgument, "The table column %q is mapped twice.", col.Name).WithDetail("field: mapping")
		}
		used[col.Name] = true
		out = append(out, mapped{src: src, col: col, cls: classOf(d, col.TypeName), header: fileCols[src]})
		return nil
	}
	explicit := map[int]bool{} // file columns the caller placed (or skipped); the rest are matched by name
	if len(m) > 0 {
		for _, cm := range m {
			i, ok := srcIndex(cm.Source)
			if !ok {
				return nil, nil, errs.Newf(errs.InvalidArgument, "The file has no column %q.", cm.Source).WithDetail("field: mapping").
					WithHint("File columns: " + strings.Join(fileCols, ", "))
			}
			explicit[i] = true
			if cm.Skip {
				continue
			}
			col, ok := byName[strings.ToLower(cm.Target)]
			if !ok {
				return nil, nil, errs.Newf(errs.InvalidArgument, "The table has no column %q.", cm.Target).WithDetail("field: mapping")
			}
			if err := add(i, col); err != nil {
				return nil, nil, err
			}
		}
	}
	for i, n := range fileCols {
		if explicit[i] {
			continue
		}
		if col, ok := byName[strings.ToLower(n)]; ok && !used[col.Name] {
			if err := add(i, col); err != nil {
				return nil, nil, err
			}
		} else {
			warns = append(warns, fmt.Sprintf("File column %q has no column of that name in the table and is left out.", n))
		}
	}
	if len(out) == 0 && len(m) == 0 && !hasHeader && len(fileCols) <= len(table) { // no names to go by: take the table's order
		out, warns = nil, nil
		for i := range fileCols {
			if err := add(i, table[i]); err != nil {
				return nil, nil, err
			}
		}
		warns = append(warns, "The file has no header, so its columns were matched to the table's columns by position.")
	}
	return out, warns, nil
}

// planCreate scans the whole file for types and builds the CREATE TABLE statement.
func (s *Service) planCreate(ctx context.Context, h *task.Handle, d domain.Dialect, spec ImportSpec, of *openedFile, res *ImportResult) (stmt string, nt NewTable, err error) {
	if err := sqlDialect(d); err != nil {
		return "", NewTable{}, err
	}
	scan, err := openFile(spec.Path, spec.Format, spec.Read)
	if err != nil {
		return "", NewTable{}, err
	}
	defer scan.close()
	stats := make([]colStats, len(scan.columns))
	co := convOptsOf(spec.Read)
	probes := idProbes(scan.columns, spec)
	for n := int64(0); ; n++ {
		rec, err := scan.rr.next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", NewTable{}, err
		}
		for i := range stats {
			if i < len(rec) {
				stats[i].add(rec[i], co)
				if p := probes[i]; p != nil {
					p.add(rec[i])
				}
			}
		}
		if n%50000 == 0 {
			if err := ctx.Err(); err != nil {
				return "", NewTable{}, errs.From(err)
			}
		}
	}
	if len(spec.NewColumns) > 0 && len(spec.NewColumns) != len(stats) {
		return "", NewTable{}, errs.Newf(errs.InvalidArgument, "The file has %d columns but %d column definitions were given.", len(stats), len(spec.NewColumns)).WithDetail("field: newColumns")
	}
	nt = NewTable{Schema: spec.Schema, Name: spec.Table}
	seen := map[string]bool{}
	for i, st := range stats {
		name := columnName(scan.columns[i], i+1)
		typ := sqlType(d, st.inferred)
		nullable := true
		if len(spec.NewColumns) > 0 {
			nc := spec.NewColumns[i]
			if nc.Name != "" {
				name = nc.Name
			}
			if nc.Type != "" {
				typ = nc.Type
			}
			nullable = nc.Nullable
		}
		for base, n := name, 2; seen[strings.ToLower(name)]; n++ {
			name = base + "_" + strconv.Itoa(n)
		}
		seen[strings.ToLower(name)] = true
		nt.Columns = append(nt.Columns, TableColumn{Name: name, Type: typ, Nullable: nullable})
	}
	if err := choosePrimaryKey(&nt, scan.columns, stats, probes, spec); err != nil {
		return "", NewTable{}, err
	}
	switch {
	case len(nt.PrimaryKey) > 0 && len(spec.Keys) == 0:
		res.Warnings = append(res.Warnings, "The new table has the primary key "+strings.Join(nt.PrimaryKey, ", ")+": the file has an integer id column with unique values.")
	case len(nt.PrimaryKey) == 0:
		res.Warnings = append(res.Warnings, "The new table has no primary key (the file has no unique integer id column), so loading the same file again adds every row again. "+
			"Name a key with --key <column>, or accept duplicates with --allow-duplicates.")
	}
	for _, w := range res.Warnings {
		h.Logf("warn", "%s", w)
	}
	stmt, err = s.creator.CreateTable(d, nt)
	if err != nil {
		return "", NewTable{}, err
	}
	h.Logf("info", "Inferred %d column types from the whole file.", len(stats))
	return stmt, nt, nil
}

// earlierImport returns the id of a finished import of the same file into the same table, or "".
func (s *Service) earlierImport(ctx context.Context, connection domain.ConnectionID, spec ImportSpec, hash string) string {
	list, err := s.tasks.List(ctx, task.Filter{Kind: KindImport, ConnectionID: connection, States: []task.State{task.Succeeded}, Limit: 200})
	if err != nil {
		return "" // the check is a safety net: a store problem must not stop an import
	}
	for _, t := range list {
		var old ImportSpec
		res, ok := decodeTaskResult(t)
		if ok && res.FileHash == hash && !res.DryRun && res.Written > 0 && json.Unmarshal(t.Spec, &old) == nil &&
			old.Table == spec.Table && old.Schema == spec.Schema && old.Database == spec.Database {
			return string(t.ID)
		}
	}
	return ""
}

func decodeTaskResult(t task.Task) (ImportResult, bool) {
	var r ImportResult
	return r, len(t.Result) > 0 && json.Unmarshal(t.Result, &r) == nil
}

// maxKeyProbe is how many distinct values of an id-like column are remembered to prove it unique; a larger file gets no automatic key.
const maxKeyProbe = 2_000_000

// idProbe watches one column that could be a key (named id or <table>_id) for a repeated or missing value.
type idProbe struct {
	seen    map[string]struct{}
	invalid bool
}

func (p *idProbe) add(f Field) {
	if p.invalid {
		return
	}
	if f.Null || strings.TrimSpace(f.Text) == "" || len(p.seen) >= maxKeyProbe {
		p.invalid = true
		p.seen = nil
		return
	}
	if _, dup := p.seen[f.Text]; dup {
		p.invalid = true
		p.seen = nil
		return
	}
	p.seen[f.Text] = struct{}{}
}

// idProbes returns a probe per column that looks like an id, by index. Nothing is probed when the caller named the key.
func idProbes(cols []string, spec ImportSpec) map[int]*idProbe {
	out := map[int]*idProbe{}
	if len(spec.Keys) > 0 {
		return out
	}
	for i, c := range cols {
		if n := strings.ToLower(columnName(c, i+1)); n == "id" || n == strings.ToLower(spec.Table)+"_id" {
			out[i] = &idProbe{seen: map[string]struct{}{}}
		}
	}
	return out
}

// choosePrimaryKey gives a table made from a file a primary key: the columns named with --key, else the first id-like
// column whose values are all present, unique and integers. The key columns become NOT NULL.
func choosePrimaryKey(nt *NewTable, fileCols []string, stats []colStats, probes map[int]*idProbe, spec ImportSpec) error {
	var pick []int
	if len(spec.Keys) > 0 {
		for _, k := range spec.Keys {
			at := -1
			for i, c := range nt.Columns {
				if strings.EqualFold(c.Name, k) || (i < len(fileCols) && strings.EqualFold(fileCols[i], k)) {
					at = i
					break
				}
			}
			if at < 0 {
				return errs.Newf(errs.InvalidArgument, "The file has no column %q to use as the key of the new table.", k).WithDetail("field: keys")
			}
			pick = append(pick, at)
		}
	} else {
		for i := 0; i < len(stats); i++ {
			if p := probes[i]; p != nil && !p.invalid && stats[i].Nulls == 0 && (stats[i].Kind == kInt || stats[i].Kind == kBigint) {
				pick = []int{i}
				break
			}
		}
	}
	for _, i := range pick {
		nt.Columns[i].Nullable = false
		nt.PrimaryKey = append(nt.PrimaryKey, nt.Columns[i].Name)
	}
	return nil
}

// scalar runs a statement that returns one value and returns its text.
func scalar(ctx context.Context, sess driver.Session, sqlText string) (string, error) {
	cur, err := sess.Query(ctx, driver.Statement{SQL: sqlText})
	if err != nil {
		return "", err
	}
	defer func() { _ = cur.Close() }()
	rows, _, err := cur.Next(1)
	if err != nil || len(rows) == 0 || len(rows[0]) == 0 {
		return "", err
	}
	return rows[0][0].String(), nil
}

// execCount runs one statement without a result set and returns the rows it changed.
func execCount(ctx context.Context, sess driver.Session, sqlText string) (n int64, ok bool, err error) {
	cur, err := sess.Query(ctx, driver.Statement{SQL: sqlText})
	if err != nil {
		return 0, false, err
	}
	defer func() { _ = cur.Close() }()
	for {
		_, done, err := cur.Next(100)
		if err != nil {
			return 0, false, err
		}
		if done {
			break
		}
	}
	n, ok = cur.RowsAffected()
	return n, ok, nil
}

// ---- rejects file

// rejects writes the rows an import refused, with the reason, as CSV.
type rejects struct {
	path    string
	append  bool
	created bool
	f       *os.File
	w       *csvWriter
	bw      *bufio.Writer
}

func (r *rejects) add(row int64, reason string, rec []Field) error {
	if r.f == nil {
		flags := os.O_CREATE | os.O_WRONLY | os.O_TRUNC
		if r.append {
			flags = os.O_CREATE | os.O_WRONLY | os.O_APPEND
		}
		if err := os.MkdirAll(filepath.Dir(r.path), 0o700); err != nil {
			return fileErr("write", r.path, err)
		}
		f, err := os.OpenFile(r.path, flags, 0o600) // #nosec G304 -- the path is the user's choice
		if err != nil {
			return fileErr("write", r.path, err)
		}
		r.f, r.created = f, true
		r.bw = bufio.NewWriter(f)
		r.w = &csvWriter{w: r.bw, delim: ',', quote: '"', eol: "\n", safePrefix: true}
		if !r.append {
			_ = r.w.writeRecord([]outField{{text: "row"}, {text: "error"}, {text: "values..."}})
		}
	}
	out := []outField{{text: strconv.FormatInt(row, 10)}, {text: reason, isText: true}}
	for _, f := range rec {
		out = append(out, outField{text: f.Text, null: f.Null, isText: true})
	}
	return r.w.writeRecord(out)
}

func (r *rejects) close() {
	if r.f != nil {
		_ = r.bw.Flush()
		_ = r.f.Close()
	}
}
