//go:build !race

package sqlite_test

// slowSteps makes a statement that returns one row at once and the second after about a second of work.
const slowSteps = 6_000_000
