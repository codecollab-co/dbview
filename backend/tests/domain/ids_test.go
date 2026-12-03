package domain_test

import (
	"sort"
	"strings"
	"testing"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
)

func TestUUIDv7IsValidUniqueAndSortable(t *testing.T) {
	var gen domain.UUIDv7
	const n = 1000
	ids := make([]string, n)
	seen := make(map[string]struct{}, n)
	for i := range ids {
		ids[i] = gen.New()
		if _, dup := seen[ids[i]]; dup {
			t.Fatalf("duplicate id %s", ids[i])
		}
		seen[ids[i]] = struct{}{}
		if _, err := domain.ParseID("connection", ids[i]); err != nil {
			t.Fatalf("generated id fails ParseID: %v", err)
		}
	}
	// Ids made later in one process must not sort before earlier ones.
	if !sort.StringsAreSorted(ids) {
		t.Fatal("ids generated in sequence are not in sorted order")
	}
}

func TestParseID(t *testing.T) {
	var gen domain.UUIDv7
	good := gen.New()

	cases := []struct {
		name string
		in   string
		ok   bool
	}{
		{"valid v7", good, true},
		{"empty", "", false},
		{"not a uuid", "not-an-id", false},
		{"uuid v4", "3f2b8c1e-5d4a-4b6f-9a7e-0c1d2e3f4a5b", false},
		{"upper case", strings.ToUpper(good), false},
		{"urn form", "urn:uuid:" + good, false},
		{"braces", "{" + good + "}", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := domain.ParseID("connection", tc.in)
			if tc.ok {
				if err != nil || got != tc.in {
					t.Fatalf("got (%q, %v)", got, err)
				}
				return
			}
			if errs.CodeOf(err) != errs.InvalidArgument {
				t.Fatalf("want INVALID_ARGUMENT, got %v", err)
			}
		})
	}
}
