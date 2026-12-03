package ai

import (
	"context"
	"fmt"
	"path"
	"regexp"
	"sort"
	"strings"
	"unicode"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
)

// MaxSelectedTables is how many tables a user may pin to a question.
const MaxSelectedTables = 8

// ContextPolicy is the per-connection limit on what may be sent to a model.
// The defaults send names and types only: no comments, no row values.
type ContextPolicy struct {
	// SchemaTokenBudget caps the schema text (about four characters per token).
	SchemaTokenBudget int `json:"schemaTokenBudget"`
	// IncludeComments sends column comments. Off by default.
	IncludeComments bool `json:"includeComments"`
	// AllowSampleRows lets the builder read and send example rows. Off by default.
	AllowSampleRows bool `json:"allowSampleRows"`
	// SampleRows is how many rows per table (default 3, at most 20).
	SampleRows int `json:"sampleRows"`
	// AllowResultSample lets the rows of the user's last result go along. Off by default.
	AllowResultSample bool `json:"allowResultSample"`
	// MaxCellChars cuts every sent value (default 200).
	MaxCellChars int `json:"maxCellChars"`
	// MaxHistoryMessages is how many earlier messages of the chat are sent (default 12).
	MaxHistoryMessages int `json:"maxHistoryMessages"`
	// DenyColumns hides the values of columns, as "table.column" or "*.column"
	// (glob patterns allowed). Names and types are still sent.
	DenyColumns []string `json:"denyColumns,omitempty"`
}

// Normalize fills defaults and clamps limits.
func (p ContextPolicy) Normalize() ContextPolicy {
	def := func(v *int, d, lo, hi int) {
		if *v <= 0 {
			*v = d
		}
		*v = min(max(*v, lo), hi)
	}
	def(&p.SchemaTokenBudget, 6000, 500, 100_000)
	def(&p.SampleRows, 3, 1, 20)
	def(&p.MaxCellChars, 200, 20, 2000)
	def(&p.MaxHistoryMessages, 12, 0+1, 100)
	return p
}

// sensitiveColumn matches column names whose values are never sent, whatever the policy says.
var sensitiveColumn = regexp.MustCompile(`(?i)pass(word|wd|phrase)|secret|token|api_?key|private_?key|credential|card_?(no|num)|(^|_)(ssn|cvv|iban|pwd|salt|hash)($|_)`)

// masked reports whether the values of table.column must not leave the machine.
func (p ContextPolicy) masked(table, column string) bool {
	if sensitiveColumn.MatchString(column) {
		return true
	}
	full := strings.ToLower(table + "." + column)
	for _, pat := range p.DenyColumns {
		if ok, _ := path.Match(strings.ToLower(pat), full); ok {
			return true
		}
	}
	return false
}

// SchemaSource is what the builder reads about the connection.
type SchemaSource interface {
	Tables(ctx context.Context) ([]domain.ObjectRef, error)
	Table(ctx context.Context, name string) (domain.TableDetail, error)
	// Sample returns up to n rows of a table as display text.
	Sample(ctx context.Context, table string, n int) (cols []string, rows [][]string, err error)
}

// ResultSample is rows from the user's own last result.
type ResultSample struct {
	Columns []string
	Rows    [][]string
}

// ContextInput is everything one request may draw on.
type ContextInput struct {
	Intent         Intent
	Question       string
	Dialect        domain.Dialect
	Database       string // name only, shown to the model; never host or user
	SelectedTables []string
	EditorSQL      string
	LastError      string
	Result         *ResultSample
	Preset         string
	Agent          bool
}

// SentItem is one line of the "what was sent" summary.
type SentItem struct {
	Kind   string `json:"kind"`
	Label  string `json:"label,omitempty"`
	Tokens int    `json:"tokens"`
}

// Built is a prompt ready to send, with the record of what it contains.
type Built struct {
	System string
	// User is the text of the user message (context blocks, then the request).
	User string
	// Items summarises the context for the panel; Text() shows the exact prompt.
	Items      []SentItem
	Tables     []string
	Omitted    []string // tables left out by the token budget
	Redactions int
}

// Builder turns a question and a connection into a prompt.
type Builder struct {
	Source SchemaSource
	Policy ContextPolicy
}

func approxTokens(s string) int { return (len(s) + 3) / 4 }

// dataBlock wraps untrusted text so the model can tell it from instructions.
// A closing tag inside the text cannot end the block early.
var dataEscaper = strings.NewReplacer("</data", `<\/data`, "<data", `<\data`)

func dataBlock(kind, attrs, body string) string {
	if attrs != "" {
		attrs = " " + attrs
	}
	return fmt.Sprintf("<data kind=%q%s>\n%s\n</data>\n", kind, attrs, dataEscaper.Replace(body))
}

// Build assembles the prompt. Every piece of free text and every value goes
// through Redact; masked columns never leave as values.
func (b *Builder) Build(ctx context.Context, in ContextInput) (Built, error) {
	if !in.Intent.Valid() {
		return Built{}, errs.Newf(errs.InvalidArgument, "Unknown intent %q.", in.Intent).WithDetail("field: intent")
	}
	if len(in.SelectedTables) > MaxSelectedTables {
		return Built{}, errs.Newf(errs.InvalidArgument, "Pick at most %d tables.", MaxSelectedTables).WithDetail("field: tables")
	}
	pol := b.Policy.Normalize()
	var out Built
	red := func(s string) string {
		r, n := Redact(s)
		out.Redactions += n
		return r
	}
	var sb strings.Builder
	add := func(kind, label, body string, attrs string) {
		blk := dataBlock(kind, attrs, body)
		sb.WriteString(blk)
		out.Items = append(out.Items, SentItem{Kind: kind, Label: label, Tokens: approxTokens(blk)})
	}

	if b.Source != nil {
		tables, omitted, err := b.pickTables(ctx, pol, in)
		if err != nil {
			return Built{}, err
		}
		out.Omitted = omitted
		if len(tables) > 0 {
			var schema strings.Builder
			if in.Database != "" {
				fmt.Fprintf(&schema, "database: %s\n", in.Database)
			}
			for _, t := range tables {
				schema.WriteString(renderTable(t, pol))
				schema.WriteByte('\n')
				out.Tables = append(out.Tables, t.Ref.Name)
			}
			add("schema", fmt.Sprintf("%d tables", len(tables)), red(strings.TrimSpace(schema.String())), fmt.Sprintf("dialect=%q", in.Dialect))
		}
		if pol.AllowSampleRows {
			for _, t := range tables {
				if !containsFold(in.SelectedTables, t.Ref.Name) {
					continue // samples only for tables the user chose
				}
				cols, rows, err := b.Source.Sample(ctx, t.Ref.Name, pol.SampleRows)
				if err != nil {
					continue // a failed sample is not a failed question
				}
				add("sample_rows", t.Ref.Name, red(strings.TrimSpace(renderRows(t.Ref.Name, cols, rows, pol))), fmt.Sprintf("table=%q", t.Ref.Name))
			}
		}
	}
	if strings.TrimSpace(in.EditorSQL) != "" {
		add("editor_sql", "", red(in.EditorSQL), "")
	}
	if strings.TrimSpace(in.LastError) != "" {
		add("error", "", red(in.LastError), "")
	}
	if in.Result != nil && pol.AllowResultSample {
		add("result_sample", fmt.Sprintf("%d rows", len(in.Result.Rows)), red(strings.TrimSpace(renderRows("", in.Result.Columns, in.Result.Rows, pol))), "")
	}
	question := red(strings.TrimSpace(in.Question))
	sb.WriteString("Request: " + question)
	out.Items = append(out.Items, SentItem{Kind: "question", Tokens: approxTokens(question)})
	out.User = sb.String()

	system, err := RenderSystem(in.Intent, in.Dialect, in.Preset, in.Agent)
	if err != nil {
		return Built{}, err
	}
	out.System = system
	return out, nil
}

func containsFold(list []string, s string) bool {
	for _, v := range list {
		if strings.EqualFold(v, s) {
			return true
		}
	}
	return false
}

// words splits a name or sentence into lowercase words of 3+ letters, with a
// crude plural strip, so "orders" matches "order_items".
func words(s string) []string {
	var out []string
	var cur []rune
	flush := func() {
		if len(cur) >= 3 {
			w := strings.ToLower(string(cur))
			if strings.HasSuffix(w, "ies") && len(w) > 4 {
				w = w[:len(w)-3] + "y"
			} else if strings.HasSuffix(w, "s") && !strings.HasSuffix(w, "ss") {
				w = w[:len(w)-1]
			}
			out = append(out, w)
		}
		cur = cur[:0]
	}
	var prev rune
	for _, r := range s {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			if unicode.IsUpper(r) && unicode.IsLower(prev) { // camelCase boundary
				flush()
			}
			cur = append(cur, r)
		default:
			flush()
		}
		prev = r
	}
	flush()
	return out
}

// pickTables chooses the tables to describe: the user's selection first, then
// tables whose names match the question, then their foreign-key neighbours,
// until the token budget is reached. A small schema is sent whole.
func (b *Builder) pickTables(ctx context.Context, pol ContextPolicy, in ContextInput) ([]domain.TableDetail, []string, error) {
	refs, err := b.Source.Tables(ctx)
	if err != nil {
		return nil, nil, err
	}
	byLower := map[string]string{}
	for _, r := range refs {
		byLower[strings.ToLower(r.Name)] = r.Name
	}
	var order []string
	seen := map[string]bool{}
	push := func(name string) {
		if canon, ok := byLower[strings.ToLower(name)]; ok && !seen[canon] {
			seen[canon] = true
			order = append(order, canon)
		}
	}
	selected := map[string]bool{}
	for _, s := range in.SelectedTables {
		if _, ok := byLower[strings.ToLower(s)]; !ok {
			return nil, nil, errs.Newf(errs.InvalidArgument, "The table %q does not exist on this connection.", s).WithDetail("field: tables")
		}
		push(s)
		selected[byLower[strings.ToLower(s)]] = true
	}

	// Rank the rest by how many question words appear in the table name.
	qWords := map[string]bool{}
	for _, w := range words(in.Question + " " + in.EditorSQL) {
		qWords[w] = true
	}
	type scored struct {
		name  string
		score int
	}
	var ranked []scored
	for _, r := range refs {
		s := 0
		for _, w := range words(r.Name) {
			if qWords[w] {
				s += 3
			}
		}
		if s > 0 {
			ranked = append(ranked, scored{r.Name, s})
		}
	}
	sort.SliceStable(ranked, func(i, j int) bool { return ranked[i].score > ranked[j].score })
	small := len(refs) <= 30
	if small {
		for _, r := range ranked {
			push(r.name)
		}
		for _, r := range refs {
			push(r.Name)
		}
	} else {
		for i, r := range ranked {
			if i >= 12 {
				break
			}
			push(r.name)
		}
	}

	var out []domain.TableDetail
	var omitted []string
	used := 0
	described := map[string]domain.TableDetail{}
	describe := func(name string) (domain.TableDetail, error) {
		if t, ok := described[name]; ok {
			return t, nil
		}
		t, err := b.Source.Table(ctx, name)
		if err == nil {
			described[name] = t
		}
		return t, err
	}
	for i := 0; i < len(order); i++ { // order grows while neighbours are appended
		name := order[i]
		t, err := describe(name)
		if err != nil {
			return nil, nil, err
		}
		cost := approxTokens(renderTable(t, pol))
		if used+cost > pol.SchemaTokenBudget && !selected[name] {
			omitted = append(omitted, name)
			continue
		}
		used += cost
		out = append(out, t)
		if !small && len(order) < 40 {
			for _, n := range referencedTables(t) {
				push(n)
			}
		}
	}
	return out, omitted, nil
}

// referencedTables lists the tables t has a foreign key to, from the real foreign keys of the table.
func referencedTables(t domain.TableDetail) []string {
	out := make([]string, 0, len(t.ForeignKeys))
	for _, fk := range t.ForeignKeys {
		out = append(out, fk.RefTable)
	}
	return out
}

// renderTable writes one table as "name(col type [pk|fk->t.col|null], ...)". An fk marker is a real foreign key
// of the table; a composite key marks each of its columns.
func renderTable(t domain.TableDetail, pol ContextPolicy) string {
	pk := map[string]bool{}
	for _, c := range t.PrimaryKey {
		pk[strings.ToLower(c)] = true
	}
	fkOf := map[string]string{} // column -> "table.column"
	for _, fk := range t.ForeignKeys {
		ref := fk.RefTable
		if fk.RefSchema != "" && fk.RefSchema != t.Ref.Schema {
			ref = fk.RefSchema + "." + ref
		}
		for i, c := range fk.Columns {
			if i < len(fk.RefColumns) {
				fkOf[strings.ToLower(c)] = ref + "." + fk.RefColumns[i]
			}
		}
	}
	parts := make([]string, 0, len(t.Columns))
	for _, c := range t.Columns {
		p := c.Name + " " + c.TypeName
		if pk[strings.ToLower(c.Name)] {
			p += " pk"
		}
		if ref, ok := fkOf[strings.ToLower(c.Name)]; ok {
			p += " fk->" + ref
		}
		if c.Nullable {
			p += " null"
		}
		if pol.IncludeComments && c.Comment != "" {
			p += fmt.Sprintf(" %q", truncate(c.Comment, 120))
		}
		parts = append(parts, p)
	}
	name := t.Ref.Name
	if t.Ref.Schema != "" {
		name = t.Ref.Schema + "." + name
	}
	if t.Ref.Kind == domain.KindView {
		name += " [view]"
	}
	return name + "(" + strings.Join(parts, ", ") + ")"
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "..."
}

// renderRows writes rows as tab-separated text, cutting cells and masking
// columns the policy hides.
func renderRows(table string, cols []string, rows [][]string, pol ContextPolicy) string {
	var sb strings.Builder
	sb.WriteString(strings.Join(cols, "\t") + "\n")
	for _, row := range rows {
		cells := make([]string, len(row))
		for i, v := range row {
			switch {
			case i < len(cols) && pol.masked(table, cols[i]):
				cells[i] = redactedMark
			default:
				cells[i] = strings.NewReplacer("\t", " ", "\n", " ", "\r", " ").Replace(truncate(v, pol.MaxCellChars))
			}
		}
		sb.WriteString(strings.Join(cells, "\t") + "\n")
	}
	return sb.String()
}
