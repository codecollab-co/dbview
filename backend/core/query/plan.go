package query

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
)

// PlanNode is one step of a query plan, the same shape for every database.
type PlanNode struct {
	Name       string            `json:"name"`             // the operation: "Seq Scan", "table", "nested_loop"
	Detail     string            `json:"detail,omitempty"` // what it works on: table, index, condition
	Rows       *float64          `json:"rows,omitempty"`   // rows the server expects
	Cost       *float64          `json:"cost,omitempty"`   // the server's own cost unit
	ActualRows *float64          `json:"actualRows,omitempty"`
	ActualMs   *float64          `json:"actualMs,omitempty"`
	Props      map[string]string `json:"props,omitempty"` // every other plain value the server gave
	Children   []PlanNode        `json:"children"`
}

// PlanResult is a plan as text and, where the server gives JSON, as a tree.
type PlanResult struct {
	Analyze bool      `json:"analyze"`
	Text    string    `json:"text"`
	Tree    *PlanNode `json:"tree,omitempty"` // nil when the server has no JSON plan for this call
	// TreeNote says why Tree is missing.
	TreeNote string `json:"treeNote,omitempty"`
}

// jsonPrefix is the EXPLAIN that returns a JSON plan, or "" when the dialect has none (for this analyze setting).
func jsonPrefix(d domain.Dialect, analyze bool) string {
	switch d {
	case domain.DialectPostgres:
		if analyze {
			return "EXPLAIN (ANALYZE, FORMAT JSON) "
		}
		return "EXPLAIN (FORMAT JSON) "
	case domain.DialectMySQL:
		if !analyze { // MySQL's EXPLAIN ANALYZE has only a text tree
			return "EXPLAIN FORMAT=JSON "
		}
	case domain.DialectMariaDB:
		if analyze {
			return "ANALYZE FORMAT=JSON "
		}
		return "EXPLAIN FORMAT=JSON "
	}
	return ""
}

// ExplainPlan explains one statement as text and as a tree. It never runs the statement twice: with Analyze the
// text is drawn from the tree when the server gives one.
func (s *Service) ExplainPlan(ctx context.Context, req ExplainRequest) (PlanResult, error) {
	st, dialect, err := s.single(ctx, req.Connection, req.Caller, req.SQL, "Explaining")
	if err != nil {
		return PlanResult{}, err
	}
	out := PlanResult{Analyze: req.Analyze}
	run := func(prefix string) (StatementResult, error) {
		res, err := s.Run(ctx, RunRequest{Connection: req.Connection, Database: req.Database, Schema: req.Schema, Caller: req.Caller,
			Approved: req.Approved, SQL: prefix + st.SQL, Timeout: req.Timeout})
		if err != nil {
			return StatementResult{}, err
		}
		return res.Statements[0], nil
	}
	prefix := jsonPrefix(dialect, req.Analyze)
	if prefix != "" {
		stm, err := run(prefix)
		if err != nil {
			return PlanResult{}, err
		}
		if tree, perr := parsePlan(dialect, stm); perr == nil {
			out.Tree, out.Text = tree, renderPlan(*tree)
			return out, nil
		} else {
			out.TreeNote = perr.Error()
		}
	} else {
		out.TreeNote = "This database gives no JSON plan."
		if req.Analyze {
			out.TreeNote = "This database gives no JSON plan with ANALYZE."
		}
	}
	p, err := explainPrefix(dialect, req.Analyze)
	if err != nil {
		return PlanResult{}, err
	}
	stm, err := run(p)
	if err != nil {
		return PlanResult{}, err
	}
	out.Text = planText(stm)
	return out, nil
}

// planText lays a plan result out as text: one line per row when there is one column, else an aligned table.
func planText(st StatementResult) string {
	if len(st.Columns) == 1 {
		lines := make([]string, len(st.Rows))
		for i, r := range st.Rows {
			lines[i] = r[0].String()
		}
		return strings.Join(lines, "\n")
	}
	w := make([]int, len(st.Columns))
	cells := make([][]string, 0, len(st.Rows)+1)
	head := make([]string, len(st.Columns))
	for i, c := range st.Columns {
		head[i], w[i] = c.Name, len(c.Name)
	}
	cells = append(cells, head)
	for _, r := range st.Rows {
		line := make([]string, len(r))
		for i, c := range r {
			line[i] = strings.ReplaceAll(c.String(), "\n", " ")
			w[i] = max(w[i], len([]rune(line[i])))
		}
		cells = append(cells, line)
	}
	var b strings.Builder
	for _, line := range cells {
		for i, v := range line {
			b.WriteString(v + strings.Repeat(" ", w[i]-len([]rune(v))+2))
		}
		b.WriteString("\n")
	}
	return strings.TrimRight(b.String(), " \n")
}

// renderPlan draws a tree as indented text.
func renderPlan(n PlanNode) string {
	var b strings.Builder
	var walk func(n PlanNode, depth int)
	walk = func(n PlanNode, depth int) {
		b.WriteString(strings.Repeat("  ", depth))
		if depth > 0 {
			b.WriteString("-> ")
		}
		b.WriteString(n.Name)
		if n.Detail != "" {
			b.WriteString(" " + n.Detail)
		}
		var facts []string
		if n.Cost != nil {
			facts = append(facts, "cost="+trimFloat(*n.Cost))
		}
		if n.Rows != nil {
			facts = append(facts, "rows="+trimFloat(*n.Rows))
		}
		if n.ActualRows != nil {
			facts = append(facts, "actual rows="+trimFloat(*n.ActualRows))
		}
		if n.ActualMs != nil {
			facts = append(facts, "actual time="+trimFloat(*n.ActualMs)+" ms")
		}
		if len(facts) > 0 {
			b.WriteString("  (" + strings.Join(facts, " ") + ")")
		}
		b.WriteString("\n")
		for _, c := range n.Children {
			walk(c, depth+1)
		}
	}
	walk(n, 0)
	return strings.TrimRight(b.String(), "\n")
}

func trimFloat(f float64) string { return strconv.FormatFloat(f, 'f', -1, 64) }

// parsePlan reads the JSON plan a server returned in the first cell of the first row.
func parsePlan(d domain.Dialect, st StatementResult) (*PlanNode, error) {
	if len(st.Rows) == 0 || len(st.Rows[0]) == 0 {
		return nil, errs.New(errs.Internal, "The server returned no JSON plan.")
	}
	raw := st.Rows[0][0].Text
	if d == domain.DialectPostgres {
		var top []struct {
			Plan map[string]any `json:"Plan"`
		}
		if err := json.Unmarshal([]byte(raw), &top); err != nil || len(top) == 0 || top[0].Plan == nil {
			return nil, errs.New(errs.Internal, "The JSON plan could not be read.")
		}
		n := pgNode(top[0].Plan)
		return &n, nil
	}
	var top map[string]any
	if err := json.Unmarshal([]byte(raw), &top); err != nil || len(top) == 0 {
		return nil, errs.New(errs.Internal, "The JSON plan could not be read.")
	}
	n := mysqlNode("plan", top)
	return &n, nil
}

func num(m map[string]any, keys ...string) *float64 {
	for _, k := range keys {
		switch v := m[k].(type) {
		case float64:
			return &v
		case string:
			if f, err := strconv.ParseFloat(v, 64); err == nil {
				return &f
			}
		}
	}
	return nil
}

func scalarText(v any) (string, bool) {
	switch x := v.(type) {
	case string:
		return x, true
	case float64:
		return trimFloat(x), true
	case bool:
		return strconv.FormatBool(x), true
	case []any:
		parts := make([]string, 0, len(x))
		for _, e := range x {
			s, ok := e.(string)
			if !ok {
				return "", false
			}
			parts = append(parts, s)
		}
		return strings.Join(parts, ", "), len(parts) > 0
	}
	return "", false
}

// pgNode converts one PostgreSQL plan node ("Node Type", "Plans", ...).
func pgNode(m map[string]any) PlanNode {
	n := PlanNode{Children: []PlanNode{}, Props: map[string]string{}}
	n.Name, _ = m["Node Type"].(string)
	n.Rows, n.Cost = num(m, "Plan Rows"), num(m, "Total Cost")
	n.ActualRows, n.ActualMs = num(m, "Actual Rows"), num(m, "Actual Total Time")
	var detail []string
	if s, ok := m["Index Name"].(string); ok {
		detail = append(detail, "using "+s)
	}
	if s, ok := m["Relation Name"].(string); ok {
		if sch, ok := m["Schema"].(string); ok {
			s = sch + "." + s
		}
		detail = append(detail, "on "+s)
	}
	n.Detail = strings.Join(detail, " ")
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		switch k {
		case "Node Type", "Plans", "Plan Rows", "Total Cost", "Actual Rows", "Actual Total Time", "Relation Name", "Schema", "Index Name":
		default:
			if s, ok := scalarText(m[k]); ok {
				n.Props[k] = s
			}
		}
	}
	if plans, ok := m["Plans"].([]any); ok {
		for _, p := range plans {
			if pm, ok := p.(map[string]any); ok {
				n.Children = append(n.Children, pgNode(pm))
			}
		}
	}
	if len(n.Props) == 0 {
		n.Props = nil
	}
	return n
}

// mysqlNode converts a MySQL or MariaDB JSON plan generically: an object is a node named by its key, an array of
// objects is a list of children, and plain values become properties.
func mysqlNode(name string, m map[string]any) PlanNode {
	n := PlanNode{Name: name, Children: []PlanNode{}, Props: map[string]string{}}
	n.Rows = num(m, "rows_produced_per_join", "rows_examined_per_scan", "rows")
	if ci, ok := m["cost_info"].(map[string]any); ok {
		n.Cost = num(ci, "query_cost", "prefix_cost", "read_cost")
	}
	if t, ok := m["table_name"].(string); ok {
		n.Detail = t
		if k, ok := m["key"].(string); ok {
			n.Detail += " using " + k
		}
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		switch v := m[k].(type) {
		case map[string]any:
			if k != "cost_info" {
				n.Children = append(n.Children, mysqlNode(k, v))
			}
		case []any:
			if s, ok := scalarText(v); ok {
				n.Props[k] = s
				continue
			}
			for _, e := range v {
				if em, ok := e.(map[string]any); ok {
					// {"table": {...}} inside a list is the table node itself
					if len(em) == 1 {
						for ek, ev := range em {
							if evm, ok := ev.(map[string]any); ok {
								n.Children = append(n.Children, mysqlNode(ek, evm))
								continue
							}
							n.Props[ek] = fmt.Sprint(ev)
						}
						continue
					}
					n.Children = append(n.Children, mysqlNode(k, em))
				}
			}
		default:
			if s, ok := scalarText(v); ok && k != "table_name" {
				n.Props[k] = s
			}
		}
	}
	if len(n.Props) == 0 {
		n.Props = nil
	}
	return n
}
