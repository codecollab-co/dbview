package ai_test

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/codecollab-co/dbview/ai"
	"github.com/codecollab-co/dbview/core/domain"
)

// The text-to-SQL eval: 30 questions on the sample shop database. A candidate
// passes when it returns the same rows as the reference query, found by running both.

type evalCase struct {
	ID       string `json:"id"`
	Question string `json:"question"`
	SQL      string `json:"sql"`
	Ordered  bool   `json:"ordered"`
}

func loadCases(t *testing.T) []evalCase {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "ai-eval", "cases.json"))
	if err != nil {
		t.Fatal(err)
	}
	var cases []evalCase
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	return cases
}

// readOnlyDB opens the sample database so that nothing a candidate says can change it.
func readOnlyDB(t *testing.T, path string) *sql.DB {
	t.Helper()
	u := url.URL{Scheme: "file", Path: path, RawQuery: "mode=ro"}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func normalize(v any) string {
	switch x := v.(type) {
	case nil:
		return "NULL"
	case []byte:
		return string(x)
	case int64:
		return strconv.FormatInt(x, 10)
	case float64:
		s := strconv.FormatFloat(x, 'f', 4, 64)
		s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
		if s == "" || s == "-" {
			return "0"
		}
		return s
	}
	return fmt.Sprint(v)
}

func resultRows(db *sql.DB, q string) ([]string, error) {
	rows, err := db.Query(q)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	cols, _ := rows.Columns()
	var out []string
	for rows.Next() {
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			return nil, err
		}
		cells := make([]string, len(cols))
		for i, v := range vals {
			cells[i] = normalize(v)
		}
		out = append(out, strings.Join(cells, "\x1f"))
	}
	return out, rows.Err()
}

// scoreCase runs the reference and the candidate and compares their rows.
func scoreCase(db *sql.DB, c evalCase, candidate string) (bool, string) {
	want, err := resultRows(db, c.SQL)
	if err != nil {
		return false, "reference failed: " + err.Error()
	}
	got, err := resultRows(db, candidate)
	if err != nil {
		return false, "candidate failed: " + err.Error()
	}
	if !c.Ordered {
		slices.Sort(want)
		slices.Sort(got)
	}
	if !slices.Equal(want, got) {
		return false, fmt.Sprintf("rows differ: want %d rows %.80q, got %d rows %.80q", len(want), strings.Join(want, "|"), len(got), strings.Join(got, "|"))
	}
	return true, ""
}

func TestEvalSetIsSound(t *testing.T) {
	cases := loadCases(t)
	if len(cases) != 30 {
		t.Fatalf("the eval set has %d cases, want 30", len(cases))
	}
	db := readOnlyDB(t, sampleDB(t))
	seen := map[string]bool{}
	for _, c := range cases {
		if seen[c.ID] || c.Question == "" {
			t.Fatalf("bad case %+v", c)
		}
		seen[c.ID] = true
		rows, err := resultRows(db, c.SQL)
		if err != nil || len(rows) == 0 {
			t.Fatalf("%s: reference must run and return rows (err %v, %d rows)", c.ID, err, len(rows))
		}
		if ok, why := scoreCase(db, c, c.SQL); !ok {
			t.Fatalf("%s: a query must score against itself: %s", c.ID, why)
		}
	}
}

func TestEvalScorerRejectsWrongAnswers(t *testing.T) {
	db := readOnlyDB(t, sampleDB(t))
	byID := map[string]evalCase{}
	for _, c := range loadCases(t) {
		byID[c.ID] = c
	}
	unordered, ordered := byID["q06"], byID["q03"]
	for name, tc := range map[string]struct {
		c    evalCase
		sql  string
		want bool
	}{
		"same rows, other row order (unordered case)": {unordered, "SELECT country, COUNT(*) FROM customers GROUP BY country ORDER BY country DESC", true},
		"integer versus float":                        {byID["q20"], "SELECT 20", true},
		"different rows":                              {unordered, "SELECT country, COUNT(*) FROM customers WHERE id > 3 GROUP BY country", false},
		"extra column":                                {unordered, "SELECT country, COUNT(*), 1 FROM customers GROUP BY country", false},
		"wrong order (ordered case)":                  {ordered, "SELECT name, price FROM products ORDER BY price ASC LIMIT 1", false},
		"syntax error":                                {unordered, "SELEC 1", false},
		"a write is refused by the read-only handle":  {unordered, "DROP TABLE customers", false},
	} {
		if ok, why := scoreCase(db, tc.c, tc.sql); ok != tc.want {
			t.Errorf("%s: got %v (%s)", name, ok, why)
		}
	}
}

// The whole path (context builder, prompt, provider call, answer extraction) with a model that
// answers every question correctly. It proves the plumbing and the scorer, not a real model.
func TestEvalThroughTheServiceWithAnOracleModel(t *testing.T) {
	cases := loadCases(t)
	byQuestion := map[string]string{}
	for _, c := range cases {
		byQuestion[c.Question] = c.SQL
	}
	oracle := func(req ai.ChatRequest) []ai.Event {
		text := req.Messages[len(req.Messages)-1].Text()
		if !strings.Contains(text, "order_items(") || !strings.Contains(text, `dialect="sqlite"`) {
			return []ai.Event{ai.ErrorEvent{Err: fmt.Errorf("the prompt has no schema: %.200s", text)}}
		}
		q := text[strings.LastIndex(text, "Request: ")+len("Request: "):]
		return say("```sql\n" + byQuestion[q] + "\n```")(req)
	}
	w := newWorld(t, worldOpts{fake: &fakeProvider{steps: []func(ai.ChatRequest) []ai.Event{oracle}}})
	db := readOnlyDB(t, w.dbPath)
	pass := 0
	for _, c := range cases {
		res, _ := w.ask(ai.SendRequest{Connection: "shop", Intent: ai.IntentTextToSQL, Text: c.Question})
		if len(res.SQL) == 0 {
			t.Fatalf("%s: no SQL in the answer: %q", c.ID, res.Text)
		}
		if ok, why := scoreCase(db, c, res.SQL[0]); ok {
			pass++
		} else {
			t.Errorf("%s: %s", c.ID, why)
		}
	}
	if pass != 30 {
		t.Fatalf("%d of 30", pass)
	}
}

// TestEvalAgainstClaude spends real tokens, so it runs only when ANTHROPIC_API_KEY is already in the
// environment. It reads the key from there and nowhere else. Set DBVIEW_AI_EVAL_MODEL to try another model.
func TestEvalAgainstClaude(t *testing.T) {
	key := os.Getenv("ANTHROPIC_API_KEY")
	if key == "" {
		t.Skip("ANTHROPIC_API_KEY is not set: the real-model eval was not run")
	}
	cases := loadCases(t)
	w := newWorld(t, worldOpts{})
	cfg := ai.ProviderConfig{Name: "claude-eval", Kind: ai.KindAnthropic, DefaultModel: os.Getenv("DBVIEW_AI_EVAL_MODEL")}
	p, err := w.svc.SaveProvider(w.ctx, ai.SaveProviderInput{Config: cfg, APIKey: domain.Secret(key)})
	if err != nil {
		t.Fatal(err)
	}
	db := readOnlyDB(t, w.dbPath)
	var (
		mu      sync.Mutex
		pass    int
		failure []string
		wg      sync.WaitGroup
		sem     = make(chan struct{}, 4)
	)
	for _, c := range cases {
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			res, err := w.svc.Ask(w.ctx, ai.SendRequest{ProviderID: p.ID, Connection: "shop", Intent: ai.IntentTextToSQL, Text: c.Question, Effort: ai.EffortMedium}, nil)
			ok, why := false, ""
			switch {
			case err != nil:
				why = err.Error()
			case len(res.SQL) == 0:
				why = "no SQL in the answer"
			default:
				ok, why = scoreCase(db, c, res.SQL[len(res.SQL)-1])
			}
			mu.Lock()
			defer mu.Unlock()
			if ok {
				pass++
			} else {
				failure = append(failure, c.ID+": "+why)
			}
		}()
	}
	wg.Wait()
	slices.Sort(failure)
	t.Logf("text-to-SQL eval: %d of %d correct", pass, len(cases))
	for _, f := range failure {
		t.Log("  " + f)
	}
	if pass < 24 {
		t.Fatalf("only %d of %d correct (the bar is 24)", pass, len(cases))
	}
}
