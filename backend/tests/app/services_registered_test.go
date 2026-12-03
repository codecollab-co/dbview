package app_test

import (
	"os"
	"reflect"
	"regexp"
	"sort"
	"testing"

	"github.com/codecollab-co/dbview/internal/app/api"
)

// Every service of the UI contract (a field of api.Set) must be registered in the desktop app and in Map, which the
// end-to-end adapter serves. The desktop app once shipped without DriverService because only main.go was forgotten.
// main.go has the desktop build tag, so it is read as text.
func TestEveryServiceIsRegisteredInTheDesktopApp(t *testing.T) {
	var fields, types []string
	st := reflect.TypeOf(api.Set{})
	for i := range st.NumField() {
		fields = append(fields, st.Field(i).Name)
		types = append(types, st.Field(i).Type.Elem().Name())
	}

	src, err := os.ReadFile("../../cmd/dbview-app/main.go")
	if err != nil {
		t.Fatal(err)
	}
	var registered []string
	for _, m := range regexp.MustCompile(`application\.NewService\(svc\.(\w+)\)`).FindAllStringSubmatch(string(src), -1) {
		registered = append(registered, m[1])
	}
	if got, want := sorted(registered), sorted(fields); !reflect.DeepEqual(got, want) {
		t.Errorf("cmd/dbview-app/main.go registers %v, api.Set has %v", got, want)
	}

	mapped := reflect.ValueOf((&api.Set{}).Map()).MapKeys()
	var keys []string
	for _, k := range mapped {
		keys = append(keys, k.String())
	}
	if got, want := sorted(keys), sorted(types); !reflect.DeepEqual(got, want) {
		t.Errorf("api.Set.Map has %v, api.Set has %v", got, want)
	}
}

func sorted(s []string) []string {
	out := append([]string{}, s...)
	sort.Strings(out)
	return out
}
