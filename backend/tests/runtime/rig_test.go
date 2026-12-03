// Package runtime_test tests the control socket: its auth and file checks, and
// that attached mode (through the socket) gives the same answers as headless
// mode (the services in this process).
package runtime_test

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/codecollab-co/dbview/core/conn"
	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/internal/app"
	"github.com/codecollab-co/dbview/runtime"
	"github.com/codecollab-co/dbview/secret"
)

type rig struct {
	home   string
	app    *app.App
	tokens *secret.Memory
	local  runtime.Local
	conn   domain.Connection
}

// shortDir makes a folder with a short path: socket paths are limited to about 100 characters.
func shortDir(t *testing.T) string {
	t.Helper()
	d, err := os.MkdirTemp("", "dbv")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(d) })
	return d
}

func newRig(t *testing.T) *rig {
	t.Helper()
	ctx := context.Background()
	home := shortDir(t)
	tokens := secret.NewMemory()
	a, err := app.OpenWith(ctx, app.Options{Home: home, Secrets: tokens})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = a.Close() })

	dbPath := filepath.Join(home, "sample.db")
	seed(t, dbPath)
	c, err := a.Connections.Save(ctx, conn.SaveInput{Connection: domain.Connection{Name: "sample", TypeID: "sqlite", Database: dbPath, Mode: domain.ModeReadOnly}})
	if err != nil {
		t.Fatal(err)
	}
	return &rig{home: home, app: a, tokens: tokens, conn: c, local: runtime.Local{Conns: a.Connections, Meta: a.Schema, Queries: a.Query}}
}

func seed(t *testing.T, path string) {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	for _, q := range []string{
		`CREATE TABLE items (id INTEGER PRIMARY KEY, name TEXT NOT NULL, price REAL, note TEXT)`,
		`INSERT INTO items VALUES (1, 'apple', 1.5, 'fresh'), (2, 'pear', NULL, NULL), (3, 'line' || char(10) || 'break', 9007199254740993, 'x')`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
}

func (r *rig) socket() string { return runtime.SocketPath(r.home) }

func (r *rig) dialOptions() runtime.DialOptions {
	return runtime.DialOptions{Socket: r.socket(), Tokens: r.tokens}
}

// start runs a server in the background and returns a client for it. The server stops with the test.
func (r *rig) start(t *testing.T, idle time.Duration) (*runtime.Client, chan error) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	srv := runtime.NewServer(runtime.Options{Socket: r.socket(), Core: r.local, Tokens: r.tokens, Version: "test", IdleTimeout: idle})
	done := make(chan error, 1)
	go func() { done <- srv.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("the server stopped with %v", err)
		}
	})

	deadline := time.Now().Add(5 * time.Second)
	for {
		c, err := runtime.Dial(ctx, r.dialOptions())
		if err == nil {
			t.Cleanup(c.Close)
			return c, done
		}
		if time.Now().After(deadline) {
			t.Fatalf("the server did not come up: %v", err)
		}
		time.Sleep(20 * time.Millisecond)
	}
}
