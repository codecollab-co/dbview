package sqlite

import "testing"

func TestFileURI(t *testing.T) {
	for _, c := range []struct{ path, want string }{
		{`/tmp/a b/t.db`, `file:///tmp/a%20b/t.db?mode=rw`},
		{`C:\Users\x y\t.db`, `file:///C:/Users/x%20y/t.db?mode=rw`},
		{`d:/data/t.db`, `file:///d:/data/t.db?mode=rw`},
		{`\\srv\share\t.db`, `file:////srv/share/t.db?mode=rw`},
	} {
		if got := fileURI(c.path, "rw"); got != c.want {
			t.Errorf("fileURI(%q) = %q, want %q", c.path, got, c.want)
		}
	}
}
