package transfer

import (
	"unicode/utf8"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/core/guard"
)

// Task kinds registered with the task engine.
const (
	KindExport  = "export"
	KindImport  = "import"
	KindRunFile = "run-file"
)

// ExportOptions control the file an export writes. The zero value is a sensible CSV.
type ExportOptions struct {
	Delimiter string `json:"delimiter,omitempty"` // one character; default "," (CSV) or tab (TSV)
	Quote     string `json:"quote,omitempty"`     // one character; default ", or "none"
	NoHeader  bool   `json:"noHeader,omitempty"`
	// NullText is what NULL looks like. Empty (the default) writes an empty unquoted field and quotes real empty strings, so the
	// two stay different when read back.
	NullText string `json:"nullText,omitempty"`
	// DateFormat is a Go layout (for example 02/01/2006 15:04) applied to date and time values; values that do not parse stay as they are.
	DateFormat string   `json:"dateFormat,omitempty"`
	Encoding   string   `json:"encoding,omitempty"` // utf-8 (default), utf-8-bom, utf-16le, utf-16be, windows-1252, iso-8859-1
	Columns    []string `json:"columns,omitempty"`  // a subset, in this order
	Limit      int64    `json:"limit,omitempty"`    // most rows to write; 0 means all
	Gzip       bool     `json:"gzip,omitempty"`
	CRLF       bool     `json:"crlf,omitempty"`
	QuoteAll   bool     `json:"quoteAll,omitempty"`
	// NoSafePrefix turns off the formula-injection guard: by default CSV, TSV and XLSX text cells that start with = + - @ tab or
	// carriage return get a leading apostrophe so a spreadsheet does not run them.
	NoSafePrefix bool `json:"noSafePrefix,omitempty"`
	// SQL script options.
	BatchSize   int    `json:"batchSize,omitempty"`   // rows per INSERT (default 100)
	IncludeDDL  bool   `json:"includeDdl,omitempty"`  // start the script with CREATE TABLE
	TargetTable string `json:"targetTable,omitempty"` // table name in the INSERTs (default: the source table)
	SQLDialect  string `json:"sqlDialect,omitempty"`  // postgres, mysql, mariadb or sqlite (default: the connection's)
	Sheet       string `json:"sheet,omitempty"`       // XLSX sheet name (default Sheet1)
	Overwrite   bool   `json:"overwrite,omitempty"`   // replace an existing file
	// AllowTruncate lets a cell cut at the 64 KB result limit be written cut (with a warning) instead of failing the export.
	AllowTruncate bool `json:"allowTruncate,omitempty"`
}

// ExportSpec is the stored description of an export task.
type ExportSpec struct {
	Connection domain.ConnectionID `json:"connection"`
	Database   string              `json:"database,omitempty"`
	Schema     string              `json:"schema,omitempty"`
	Table      string              `json:"table,omitempty"` // a table or a view
	SQL        string              `json:"sql,omitempty"`   // or any single SELECT; it is checked by the Guard again when the task runs
	Format     Format              `json:"format"`
	Path       string              `json:"path"`
	Options    ExportOptions       `json:"options"`
	Caller     guard.CallerType    `json:"caller"`
}

// ReadOptions describe how to read a file. The zero value detects what it can.
type ReadOptions struct {
	Delimiter string `json:"delimiter,omitempty"` // default: detected
	Quote     string `json:"quote,omitempty"`     // default ", or "none"
	Header    string `json:"header,omitempty"`    // "auto" (default), "yes" or "no"
	Encoding  string `json:"encoding,omitempty"`  // default: detected
	NullText  string `json:"nullText,omitempty"`  // unquoted text that means NULL (default: empty)
	Sheet     string `json:"sheet,omitempty"`     // XLSX sheet (default: the first)
	// DateFormat is a Go layout the file's dates are written in; DecimalSeparator and ThousandSeparator describe its numbers.
	DateFormat        string `json:"dateFormat,omitempty"`
	DecimalSeparator  string `json:"decimalSeparator,omitempty"`
	ThousandSeparator string `json:"thousandSeparator,omitempty"`
	// StripSafePrefix undoes the export's formula guard: a leading apostrophe before = + - @ is removed.
	StripSafePrefix bool `json:"stripSafePrefix,omitempty"`
}

// ColumnMap maps one file column to one table column. Source is a header name or a 1-based position ("3").
type ColumnMap struct {
	Source string `json:"source"`
	Target string `json:"target"`
	Skip   bool   `json:"skip,omitempty"` // leave this file column out
}

// NewColumn is a column of a table to create. Type is a type name of the dialect; empty means the inferred one.
type NewColumn struct {
	Name     string `json:"name"`
	Type     string `json:"type,omitempty"`
	Nullable bool   `json:"nullable"`
}

// Duplicate policies and error policies.
const (
	PolicyError   = "error"   // a duplicate key is an error (default)
	PolicySkip    = "skip"    // keep the existing row
	PolicyUpdate  = "update"  // update the mapped columns of the existing row
	PolicyReplace = "replace" // replace the whole row (unmapped columns go back to their defaults)

	OnErrorStop = "stop" // the first bad row fails the import (default)
	OnErrorSkip = "skip" // bad rows go to the rejects file and the import goes on
)

// ImportSpec is the stored description of an import task.
type ImportSpec struct {
	Connection  domain.ConnectionID `json:"connection"`
	Database    string              `json:"database,omitempty"`
	Schema      string              `json:"schema,omitempty"`
	Table       string              `json:"table"`
	Create      bool                `json:"create,omitempty"` // create the table from the file (it must not exist)
	NewColumns  []NewColumn         `json:"newColumns,omitempty"`
	Path        string              `json:"path"`
	Format      Format              `json:"format"`
	Read        ReadOptions         `json:"read"`
	Mapping     []ColumnMap         `json:"mapping,omitempty"` // empty: by header name, else by position
	Policy      string              `json:"policy,omitempty"`
	Keys        []string            `json:"keys,omitempty"` // conflict columns for update, replace and skip (default: the primary key)
	OnError     string              `json:"onError,omitempty"`
	Bulk        bool                `json:"bulk,omitempty"` // PostgreSQL COPY; larger batches elsewhere
	BatchSize   int                 `json:"batchSize,omitempty"`
	DryRun      bool                `json:"dryRun,omitempty"` // read and convert everything, write nothing
	RejectsPath string              `json:"rejectsPath,omitempty"`
	// AllowDuplicates lets a file that was already imported into a table without a key be added again.
	AllowDuplicates bool             `json:"allowDuplicates,omitempty"`
	Approved        bool             `json:"approved,omitempty"`
	Caller          guard.CallerType `json:"caller"`
}

// RunFileSpec is the stored description of a run-file task.
type RunFileSpec struct {
	Connection  domain.ConnectionID `json:"connection"`
	Database    string              `json:"database,omitempty"`
	Schema      string              `json:"schema,omitempty"`
	Path        string              `json:"path"`
	OnError     string              `json:"onError,omitempty"` // stop (default) or continue
	Transaction bool                `json:"transaction,omitempty"`
	Approved    bool                `json:"approved,omitempty"`
	Caller      guard.CallerType    `json:"caller"`
}

// single reads a one-character option; empty gives def, and "none" (quote only) gives 0.
func single(name, v string, def rune, allowNone bool) (rune, error) {
	switch {
	case v == "":
		return def, nil
	case allowNone && v == "none":
		return 0, nil
	case v == `\t` || v == "tab":
		return '\t', nil
	case utf8.RuneCountInString(v) == 1:
		r, _ := utf8.DecodeRuneInString(v)
		if r == utf8.RuneError || r == '\n' || r == '\r' {
			break
		}
		return r, nil
	}
	return 0, errs.Newf(errs.InvalidArgument, "The %s must be one character.", name).WithDetail("field: " + name)
}

func checkCaller(c guard.CallerType) error {
	switch c {
	case guard.CallerUI, guard.CallerCLI, guard.CallerTask:
		return nil
	}
	return errs.New(errs.PermissionDenied, "Transfers are not available to agents.").
		WithHint("Import, export and run-file are started by a person, from the app or the command line.")
}
