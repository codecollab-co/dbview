//go:build !windows

package store_test

import (
	"context"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/codecollab-co/dbview/store"
)

// F13: the app database holds history and connection records, so only its owner may read it (and its -wal and -shm).
func TestDatabaseFilesAreOwnerOnly(t *testing.T) {
	old := syscall.Umask(0o022) // the usual umask would give 0644
	defer syscall.Umask(old)
	path := filepath.Join(t.TempDir(), "data", "app.db")
	db, err := store.Open(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Connections().Save(context.Background(), sample("00000000-0000-7000-8000-000000000001", "one")); err != nil {
		t.Fatal(err)
	}
	check := func(when string) {
		t.Helper()
		for _, suffix := range []string{"", "-wal", "-shm"} {
			info, err := os.Stat(path + suffix)
			if os.IsNotExist(err) && suffix != "" {
				continue
			}
			if err != nil || info.Mode().Perm() != 0o600 {
				t.Errorf("%s: %s%s mode %v (%v), want 0600", when, filepath.Base(path), suffix, info, err)
			}
		}
	}
	check("new database")
	_ = db.Close()
	// #nosec G302 -- the test makes a loose file on purpose, to see it tightened
	if err := os.Chmod(path, 0o644); err != nil { // a database made by an older version
		t.Fatal(err)
	}
	db, err = store.Open(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	check("existing database with a loose mode")
}
