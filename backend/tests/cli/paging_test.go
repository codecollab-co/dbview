package cli_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/codecollab-co/dbview/core/domain"
)

// pagedTables gives the fake database five tables so a listing can be cut into pages.
func pagedTables(w *fakeWorld) {
	var list []domain.ObjectRef
	for _, n := range []string{"a", "b", "c", "d", "e"} {
		list = append(list, domain.ObjectRef{Schema: "public", Name: n, Kind: domain.KindTable})
	}
	w.drv.Objects["main/public/table"] = list
}

func TestListingsPageThroughMetaPage(t *testing.T) {
	w := newFakeWorld(t)
	pagedTables(w)
	golden(t, "meta_tables_page2_json", w.step(t, 0, "", "meta", "tables", "main", "--schema", "public", "--page-no", "2", "--page-size", "2", "--json"))
	golden(t, "meta_tables_page3_human", w.step(t, 0, "", "meta", "tables", "main", "--schema", "public", "--page-no", "3", "--page-size", "2"))
	golden(t, "meta_tables_beyond_json", w.step(t, 0, "", "meta", "tables", "main", "--schema", "public", "--page-no", "9", "--page-size", "2", "--json"))
	golden(t, "conn_list_page_json", w.step(t, 0, "", "connections", "list", "--page-size", "1", "--json"))

	// Without --page-size the listing is complete and carries no page.
	var env struct {
		Data []domain.ObjectRef
		Meta struct{ Page *struct{} }
	}
	if err := json.Unmarshal([]byte(w.step(t, 0, "", "meta", "tables", "main", "--schema", "public", "--json")), &env); err != nil || len(env.Data) != 5 || env.Meta.Page != nil {
		t.Fatalf("whole list: %d rows, page %v, %v", len(env.Data), env.Meta.Page, err)
	}
	for _, bad := range [][]string{{"--page-no", "2"}, {"--page-size", "-1"}, {"--page-size", "10001"}, {"--page-size", "2", "--page-no", "0"}} {
		w.step(t, 2, "", append([]string{"meta", "tables", "main", "--schema", "public", "--json"}, bad...)...)
	}
}

func TestCompletionsTakeTheShellFromTheEnvironment(t *testing.T) {
	t.Setenv("SHELL", "/bin/zsh")
	stdout, _, code := run(t, "completions")
	if code != 0 || !strings.HasPrefix(stdout, "#compdef dbview") {
		t.Fatalf("zsh from $SHELL: code %d, %.30s", code, stdout)
	}
	t.Setenv("SHELL", "")
	if _, stderr, code := run(t, "completions"); code != 2 || !strings.Contains(stderr, "unknown shell") {
		t.Fatalf("no shell: code %d, %s", code, stderr)
	}
}

func TestMissingArgumentErrorShowsTheUsage(t *testing.T) {
	_, stderr, code := run(t, "sql", "query")
	if code != 2 || !strings.Contains(stderr, "usage: dbview sql query <connection>") {
		t.Fatalf("code %d, stderr %q", code, stderr)
	}
}

func TestKeyCommandsShowExamplesInHelp(t *testing.T) {
	for _, cmd := range [][]string{
		{"sql", "query"}, {"meta", "tables"}, {"meta", "table"}, {"meta", "databases"}, {"meta", "schemas"}, {"meta", "ddl"},
		{"connections", "create"}, {"connections", "test"}, {"connections", "delete"}, {"connections", "list"}, {"completions"},
	} {
		_, stderr, code := run(t, append(cmd, "--help")...)
		if code != 0 || !strings.Contains(stderr, "Examples:") {
			t.Errorf("%v --help: code %d, no Examples section", cmd, code)
		}
	}
}
