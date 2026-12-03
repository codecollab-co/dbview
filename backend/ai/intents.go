package ai

import (
	"bytes"
	"embed"
	"encoding/json"
	"regexp"
	"strings"
	"text/template"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
)

//go:embed prompts/*.tmpl
var promptFS embed.FS

// Intent is what the user wants from one message.
type Intent string

// The intents. Each has its task text below; the shared rules are in prompts/system.tmpl.
const (
	IntentTextToSQL Intent = "text_to_sql"
	IntentExplain   Intent = "explain_sql"
	IntentOptimize  Intent = "optimize_sql"
	IntentFixError  Intent = "fix_error"
	IntentRewrite   Intent = "rewrite_sql"
	IntentChat      Intent = "free_chat"
	IntentChart     Intent = "make_chart"
)

// Intents lists every intent in a stable order.
var Intents = []Intent{IntentTextToSQL, IntentExplain, IntentOptimize, IntentFixError, IntentRewrite, IntentChat, IntentChart}

// Valid reports whether i is a known intent.
func (i Intent) Valid() bool {
	for _, k := range Intents {
		if i == k {
			return true
		}
	}
	return false
}

// tasks is the intent-specific part of the system prompt.
var tasks = map[Intent]string{
	IntentTextToSQL: "Write one SQL query that answers the request. After the code block add at most three short notes about assumptions you made.",
	IntentExplain:   "Explain what the SQL in editor_sql does, step by step, in plain language: tables, joins, filters, grouping, ordering. Point out anything surprising (implicit casts, NULL handling, rows that can duplicate). Do not rewrite it unless asked.",
	IntentOptimize:  "Review the SQL in editor_sql for speed on this database. Give the improved SQL in a fenced block and list each change with the reason it helps. The result must stay the same. Suggest indexes as text only. If it is already fine, say so.",
	IntentFixError:  "The database returned the error in the error data for the SQL in editor_sql. Say what caused it in one or two sentences, then give the corrected SQL in a fenced block.",
	IntentRewrite:   "Rewrite the SQL in editor_sql as requested (format it, convert it to this dialect, or simplify it). The meaning must stay identical. Return the result in a fenced block and list anything that cannot be converted exactly.",
	IntentChat:      "Answer the question about the database or about SQL. Keep it short. Give SQL only when it helps.",
	IntentChart:     `Suggest one chart for the request. Reply with one fenced json block holding exactly {"title": string, "type": "bar"|"line"|"pie"|"scatter"|"table", "x": a column name, "y": [column names], "sql": string}. The SQL must be one read-only query that returns those columns. Add at most one sentence outside the block.`,
}

var systemTmpl = template.Must(template.ParseFS(promptFS, "prompts/system.tmpl"))

// SystemData feeds the system template.
type SystemData struct {
	Dialect string
	Task    string
	Preset  string
	Agent   bool
}

// RenderSystem builds the system prompt for an intent. The text is a pure
// function of its inputs, so golden tests can pin it.
func RenderSystem(intent Intent, dialect domain.Dialect, preset string, agent bool) (string, error) {
	task, ok := tasks[intent]
	if !ok {
		return "", errs.Newf(errs.InvalidArgument, "Unknown intent %q.", intent).WithDetail("field: intent")
	}
	label := string(dialect)
	if label == "" {
		label = "SQL"
	}
	var buf bytes.Buffer
	if err := systemTmpl.Execute(&buf, SystemData{Dialect: label, Task: task, Preset: strings.TrimSpace(preset), Agent: agent}); err != nil {
		return "", errs.Wrap(errs.Internal, "Could not render the prompt.", err)
	}
	return buf.String(), nil
}

var fenceRe = regexp.MustCompile("(?s)```([a-zA-Z]*)[ \t]*\n(.*?)```")

// ExtractSQL returns the SQL code blocks of an answer, in order. The UI shows
// them as proposals; nothing here runs them.
func ExtractSQL(answer string) []string {
	var out []string
	for _, m := range fenceRe.FindAllStringSubmatch(answer, -1) {
		if lang := strings.ToLower(m[1]); lang == "sql" || lang == "" {
			if s := strings.TrimSpace(m[2]); s != "" {
				out = append(out, s)
			}
		}
	}
	return out
}

// ChartSuggestion is the validated answer of the make_chart intent.
type ChartSuggestion struct {
	Title string   `json:"title"`
	Type  string   `json:"type"`
	X     string   `json:"x"`
	Y     []string `json:"y"`
	SQL   string   `json:"sql"`
}

// ParseChart reads and validates the JSON block of a make_chart answer.
func ParseChart(answer string) (ChartSuggestion, error) {
	var raw string
	for _, m := range fenceRe.FindAllStringSubmatch(answer, -1) {
		if strings.EqualFold(m[1], "json") {
			raw = m[2]
			break
		}
	}
	if raw == "" {
		raw = strings.TrimSpace(answer) // some models skip the fence
	}
	var c ChartSuggestion
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&c); err != nil {
		return c, errs.Wrap(errs.AIProviderError, "The model's chart suggestion is not valid JSON.", err)
	}
	switch c.Type {
	case "bar", "line", "pie", "scatter", "table":
	default:
		return c, errs.Newf(errs.AIProviderError, "The model suggested an unknown chart type %q.", c.Type)
	}
	if strings.TrimSpace(c.SQL) == "" || (c.Type != "table" && (c.X == "" || len(c.Y) == 0)) {
		return c, errs.New(errs.AIProviderError, "The model's chart suggestion is missing the SQL or the columns.")
	}
	return c, nil
}
