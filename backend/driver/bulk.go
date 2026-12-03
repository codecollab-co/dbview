package driver

import (
	"context"
	"io"
)

// Copier is an optional capability of a Session: it runs a PostgreSQL `COPY ... FROM STDIN` statement
// with the data read from data, in COPY's text format (tab separated, \N for NULL, backslash escapes).
// It returns the number of rows copied. The statement is atomic: a bad row fails the whole COPY.
// Import's bulk mode and Run SQL file's COPY blocks use it; the caller has already passed the statement to the Guard.
type Copier interface {
	CopyFromStdin(ctx context.Context, sql string, data io.Reader) (int64, error)
}
