//go:build race

package stress_test

// The race detector slows the transpiled SQLite about ten times, so the SQLite
// workloads shrink (the PostgreSQL ones keep their size).
const sqliteScale = 10
