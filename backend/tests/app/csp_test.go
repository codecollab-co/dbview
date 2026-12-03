package app_test

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/codecollab-co/dbview/internal/app"
)

// F13: the policy the desktop asset handler sends as a header is the one the production page carries as a <meta> tag.
func TestContentSecurityPolicyMatchesTheFrontendBuild(t *testing.T) {
	src, err := os.ReadFile(filepath.Join("..", "..", "..", "frontend", "vite.config.ts"))
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`export const CSP = "([^"]+)"`).FindSubmatch(src)
	if m == nil {
		t.Fatal("vite.config.ts has no `export const CSP`")
	}
	if string(m[1]) != app.ContentSecurityPolicy {
		t.Fatalf("the header and the meta tag differ:\n header: %s\n meta:   %s", app.ContentSecurityPolicy, m[1])
	}
	for _, bad := range []string{"unsafe-eval", "*", "http:", "https:"} {
		if strings.Contains(app.ContentSecurityPolicy, bad) {
			t.Errorf("the policy must not contain %q", bad)
		}
	}
	for _, need := range []string{"default-src 'self'", "script-src 'self'", "object-src 'none'", "connect-src 'self'"} {
		if !strings.Contains(app.ContentSecurityPolicy, need) {
			t.Errorf("the policy misses %q", need)
		}
	}
}
