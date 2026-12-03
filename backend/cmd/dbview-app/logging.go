//go:build desktop

package main

import (
	"io"
	"log/slog"
	"os"
	"path/filepath"
)

const maxLogBytes = 5 << 20

// openLog writes to <home>/logs/dbview.log and to stderr. The file is rotated once at start
// (dbview.log becomes dbview.log.1) when it passed 5 MiB, so it cannot grow without bound.
func openLog(home string) (*slog.Logger, func(), error) {
	dir := filepath.Join(home, "logs")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, nil, err
	}
	path := filepath.Join(dir, "dbview.log")
	if st, err := os.Stat(path); err == nil && st.Size() > maxLogBytes {
		_ = os.Rename(path, path+".1")
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600) //nolint:gosec // path is inside the app data folder
	if err != nil {
		return nil, nil, err
	}
	level := slog.LevelInfo
	if os.Getenv("DBVIEW_DEBUG") != "" {
		level = slog.LevelDebug
	}
	h := slog.NewTextHandler(io.MultiWriter(f, os.Stderr), &slog.HandlerOptions{Level: level})
	return slog.New(h), func() { _ = f.Close() }, nil
}
