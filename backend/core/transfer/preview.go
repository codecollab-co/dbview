package transfer

import (
	"context"
	"io"

	"github.com/codecollab-co/dbview/core/conn"
	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
)

// PreviewRequest asks what an import file looks like, and optionally how it would map onto a table.
type PreviewRequest struct {
	Path   string      `json:"path"`
	Format Format      `json:"format,omitempty"`
	Read   ReadOptions `json:"read"`
	Rows   int         `json:"rows,omitempty"` // sample rows to return (default 20, most 200)
	// With a connection and a table the preview also proposes the column mapping and checks the sample against the table's types.
	Connection string      `json:"connection,omitempty"`
	Database   string      `json:"database,omitempty"`
	Schema     string      `json:"schema,omitempty"`
	Table      string      `json:"table,omitempty"`
	Mapping    []ColumnMap `json:"mapping,omitempty"`
}

// PreviewColumn is one column of the file: its name, the type its first rows suggest, and a few values.
type PreviewColumn struct {
	Index    int      `json:"index"`
	Name     string   `json:"name"`
	Type     string   `json:"type"`    // bool, int, bigint, decimal, float, date, timestamp, json, text
	SQLType  string   `json:"sqlType"` // the column type a new table would get, for the connection's dialect (empty without a connection)
	Nulls    int      `json:"nulls"`
	MaxChars int      `json:"maxChars"`
	Samples  []string `json:"samples"`
}

// PreviewTarget is how the file meets an existing table.
type PreviewTarget struct {
	Exists     bool                `json:"exists"`
	Columns    []domain.ColumnInfo `json:"columns,omitempty"`
	PrimaryKey []string            `json:"primaryKey,omitempty"`
	Mapping    []PreviewMap        `json:"mapping,omitempty"`
	Unmapped   []string            `json:"unmappedFileColumns,omitempty"`
	Warnings   []string            `json:"warnings,omitempty"`
}

// PreviewMap is one proposed pairing, with how many of the sampled values would not convert.
type PreviewMap struct {
	Source     string `json:"source"`
	Target     string `json:"target"`
	TargetType string `json:"targetType"`
	Failed     int    `json:"failed"` // sampled values that do not convert to the target type
	Example    string `json:"example,omitempty"`
}

// Preview describes an import file.
type Preview struct {
	File    fileInfo        `json:"file"`
	Columns []PreviewColumn `json:"columns"`
	Rows    [][]*string     `json:"rows"`    // the first rows; null means NULL
	Sampled int             `json:"sampled"` // rows the types were guessed from
	Target  *PreviewTarget  `json:"target,omitempty"`
}

// sampleRows is how many rows the type guess reads.
const sampleRows = 1000

// PreviewImport looks at the start of a file. It writes nothing.
func (s *Service) PreviewImport(ctx context.Context, req PreviewRequest) (Preview, error) {
	path, err := absPath("path", req.Path)
	if err != nil {
		return Preview{}, err
	}
	format := req.Format
	if format == "" {
		f, ok := formatFromPath(path)
		if !ok {
			return Preview{}, errs.New(errs.InvalidArgument, "Cannot tell the file format from its name.").WithDetail("field: format")
		}
		format = f
	}
	if format == FormatSQL {
		return Preview{}, errs.New(errs.InvalidArgument, "A SQL script has no columns to preview.").WithHint("Run it with run-file.")
	}
	want := req.Rows
	switch {
	case want <= 0:
		want = 20
	case want > 200:
		want = 200
	}
	of, err := openFile(path, format, req.Read)
	if err != nil {
		return Preview{}, err
	}
	defer of.close()

	co := convOptsOf(req.Read)
	stats := make([]colStats, len(of.columns))
	out := Preview{File: of.info, Rows: [][]*string{}}
	var sample [][]Field
	for out.Sampled < sampleRows {
		rec, err := of.rr.next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return Preview{}, err
		}
		out.Sampled++
		for i := range stats {
			if i < len(rec) {
				stats[i].add(rec[i], co)
			}
		}
		if len(sample) < want {
			sample = append(sample, rec)
		}
	}
	for _, rec := range sample {
		row := make([]*string, len(of.columns))
		for i := range row {
			if i < len(rec) && !rec[i].Null {
				t := rec[i].Text
				row[i] = &t
			}
		}
		out.Rows = append(out.Rows, row)
	}

	var d domain.Dialect
	var c domain.Connection
	if req.Connection != "" {
		if c, d, err = s.connection(ctx, domain.ConnectionID(req.Connection)); err != nil {
			return Preview{}, err
		}
	}
	for i, st := range stats {
		pc := PreviewColumn{Index: i + 1, Name: of.columns[i], Type: st.Kind.String(), Nulls: st.Nulls, MaxChars: st.MaxLen, Samples: st.Samples}
		if pc.Samples == nil {
			pc.Samples = []string{}
		}
		if d != "" && sqlDialect(d) == nil {
			pc.SQLType = sqlType(d, st.inferred)
		}
		out.Columns = append(out.Columns, pc)
	}
	if req.Table != "" && req.Connection != "" {
		if out.Target, err = s.previewTarget(ctx, c, d, req, of, sample); err != nil {
			return Preview{}, err
		}
	}
	return out, nil
}

func (s *Service) previewTarget(ctx context.Context, c domain.Connection, d domain.Dialect, req PreviewRequest, of *openedFile, sample [][]Field) (*PreviewTarget, error) {
	if err := sqlDialect(d); err != nil {
		return nil, err
	}
	sess, err := s.conns.Open(ctx, c, req.Database, req.Schema, conn.ReadOnly())
	if err != nil {
		return nil, err
	}
	defer func() { _ = sess.Close() }()
	detail, err := tableDetail(ctx, sess, req.Schema, req.Table)
	if errs.CodeOf(err) == errs.NotFound {
		return &PreviewTarget{Exists: false}, nil
	}
	if err != nil {
		return nil, err
	}
	t := &PreviewTarget{Exists: true, Columns: detail.Columns, PrimaryKey: detail.PrimaryKey}
	cols, warns, err := buildMapping(of.columns, of.info.HasHeader, req.Mapping, detail.Columns, d)
	if err != nil {
		return nil, err
	}
	t.Warnings = warns
	used := map[int]bool{}
	co := convOptsOf(req.Read)
	for _, m := range cols {
		used[m.src] = true
		pm := PreviewMap{Source: m.header, Target: m.col.Name, TargetType: m.col.TypeName}
		for _, rec := range sample {
			if m.src >= len(rec) {
				continue
			}
			if _, err := convert(rec[m.src], m.cls, co); err != nil {
				pm.Failed++
				if pm.Example == "" {
					pm.Example = rec[m.src].Text
				}
			}
		}
		t.Mapping = append(t.Mapping, pm)
	}
	for i, n := range of.columns {
		if !used[i] {
			t.Unmapped = append(t.Unmapped, n)
		}
	}
	return t, nil
}
