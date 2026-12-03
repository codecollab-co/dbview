package app_test

import (
	"flag"
	"os"
	"reflect"
	"sort"
	"testing"

	"github.com/codecollab-co/dbview/internal/app/api"
)

// Every method of every service must be called by some test above (they run first, by file name).
func TestZZEveryMethodIsCalled(t *testing.T) {
	if f := flag.Lookup("test.run"); f != nil && f.Value.String() != "" {
		t.Skip("a -run filter is set; the coverage check needs the whole package")
	}
	if testing.Short() {
		t.Skip("-short")
	}
	// The connection and schema methods are called only by the PostgreSQL tests, which skip without a server.
	if os.Getenv("DBVIEW_TEST_PG") == "" {
		t.Skip("DBVIEW_TEST_PG is not set, so the PostgreSQL tests did not run (see `make test-pg`)")
	}
	var missing []string
	for name, svc := range api.New(nil).Map() {
		v := reflect.ValueOf(svc)
		for i := range v.NumMethod() {
			m := name + "." + v.Type().Method(i).Name
			calledMu.Lock()
			ok := called[m]
			calledMu.Unlock()
			if !ok {
				missing = append(missing, m)
			}
		}
	}
	sort.Strings(missing)
	if len(missing) > 0 {
		t.Errorf("methods no test calls: %v", missing)
	}
}
