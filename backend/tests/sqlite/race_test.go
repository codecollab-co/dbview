//go:build race

package sqlite_test

// The race detector slows the transpiled SQLite about ten times.
const slowSteps = 600_000
