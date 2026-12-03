package dashboard

import (
	"context"
	"fmt"
	"strings"

	"github.com/codecollab-co/dbview/core/errs"
)

// SuggestRequest asks the AI for a chart for a result. The columns (names and kinds) always go with the request; the
// sample rows go only where the connection's AI policy allows result samples (the ai package decides).
type SuggestRequest struct {
	ProviderID string
	Model      string
	Connection string // name or id
	SQL        string // the query that produced the result; may be empty
	Columns    []Column
	Rows       [][]any
	Hint       string // what the user wants to see, in words; may be empty
}

// RawSuggestion is what the model answered, before anything is checked.
type RawSuggestion struct {
	Title string
	Type  string
	X     string
	Y     []string
	SQL   string
}

// Asker is the AI behind Suggest. The app wires it to the ai package's make_chart intent; core does not import ai.
type Asker interface {
	AskChart(ctx context.Context, req SuggestRequest) (RawSuggestion, error)
}

// Suggestion is a checked chart proposal. Nothing in it has been run. The UI shows it, the user accepts it, and it
// then runs through Preview or Run like any chart, so the Guard judges its SQL at that moment.
type Suggestion struct {
	Name    string    `json:"name"`
	Type    ChartType `json:"type"`
	Mapping Mapping   `json:"mapping"`
	Options Options   `json:"options"`
	// SQL is a replacement query the model proposed. It is empty when the model kept the request's query, or when its
	// proposal was not a single read statement (see Notes).
	SQL   string   `json:"sql,omitempty"`
	Notes []string `json:"notes"`
}

// Suggest asks the AI for a chart and checks the answer against the chart schema: a known type, a mapping that fits
// the type, columns that exist (for the query the user already has), and any proposed SQL that is one read statement.
func (s *Service) Suggest(ctx context.Context, req SuggestRequest) (Suggestion, error) {
	if s.ask == nil {
		return Suggestion{}, errs.New(errs.NotSupported, "AI is not available in this build.")
	}
	if len(req.Columns) == 0 {
		return Suggestion{}, invalid("columns", "Run the query first: the AI needs the result's columns.")
	}
	cn, err := s.conns.Resolve(ctx, req.Connection)
	if err != nil {
		return Suggestion{}, err
	}
	dialect, err := s.conns.Dialect(cn)
	if err != nil {
		return Suggestion{}, err
	}
	raw, err := s.ask.AskChart(ctx, req)
	if err != nil {
		return Suggestion{}, err
	}

	out := Suggestion{Name: strings.TrimSpace(raw.Title), Type: ChartType(strings.ToLower(raw.Type)), Notes: []string{}}
	if out.Name == "" {
		out.Name = "Suggested chart"
	}
	if len([]rune(out.Name)) > maxNameRunes {
		out.Name = string([]rune(out.Name)[:maxNameRunes])
	}
	if !out.Type.Valid() {
		return Suggestion{}, errs.Newf(errs.AIProviderError, "The model suggested an unknown chart type %q.", raw.Type)
	}

	// The model's SQL is only a proposal: it must be exactly one read statement, and it is never run here.
	sameSQL := strings.Join(strings.Fields(raw.SQL), " ") == strings.Join(strings.Fields(req.SQL), " ")
	proposed := !sameSQL && strings.TrimSpace(raw.SQL) != ""
	if proposed {
		if err := ReadOnlyCheck(dialect, raw.SQL); err != nil {
			out.Notes = append(out.Notes, "The model proposed a different query that is not a single read-only SELECT. It was dropped; your query is kept.")
			proposed = false
		} else {
			out.SQL = strings.TrimSpace(raw.SQL)
			out.Notes = append(out.Notes, "The model proposed a different query. Read it before you use it.")
		}
	}

	// Without a proposed query the columns must be the ones the user's result has. With one, the names are checked
	// when the chart runs (CheckColumns warns).
	match := func(name string) (string, bool) {
		for _, c := range req.Columns {
			if strings.EqualFold(c.Name, name) {
				return c.Name, true
			}
		}
		return name, proposed && name != ""
	}
	var m Mapping
	var bad []string
	if raw.X != "" {
		var ok bool
		if m.X, ok = match(raw.X); !ok {
			bad = append(bad, raw.X)
		}
	}
	for _, y := range raw.Y {
		name, ok := match(y)
		if !ok {
			bad = append(bad, y)
		}
		m.Y = append(m.Y, name)
	}
	if len(bad) > 0 {
		return Suggestion{}, errs.Newf(errs.AIProviderError, "The model used columns the result does not have: %s.", strings.Join(bad, ", ")).WithHint("Ask again, or build the chart by hand.")
	}
	m = fitMapping(out.Type, m, req.Columns)
	probe := Chart{Name: out.Name, SQL: "select 1", Type: out.Type, Mapping: m, Options: out.Options, Params: []ParamDef{}}
	if err := probe.Validate(); err != nil {
		return Suggestion{}, errs.Wrap(errs.AIProviderError, fmt.Sprintf("The model's chart does not fit the %s type.", out.Type), err).WithHint("Ask again, or build the chart by hand.")
	}
	out.Mapping = m
	return out, nil
}

// fitMapping trims a mapping to what the type uses, so a pie keeps one value column and a table keeps none.
func fitMapping(t ChartType, m Mapping, cols []Column) Mapping {
	switch t {
	case Pie, Donut, Scatter, Heatmap:
		if len(m.Y) > 1 {
			m.Y = m.Y[:1]
		}
	case Number:
		m.X = ""
		if len(m.Y) > 1 {
			m.Y = m.Y[:1]
		}
	case Table:
		return Mapping{}
	}
	if t == Number && len(m.Y) == 0 && len(cols) > 0 {
		m.Y = []string{cols[len(cols)-1].Name}
	}
	return m
}
