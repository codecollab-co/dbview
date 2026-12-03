package pg

import (
	"context"
	"io"

	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/driver"
)

var _ driver.Copier = (*session)(nil)

// CopyFromStdin implements driver.Copier with the protocol's COPY IN, so the data streams through and no row is held in memory.
func (s *session) CopyFromStdin(ctx context.Context, sql string, data io.Reader) (int64, error) {
	if !s.mu.TryLock() {
		return 0, errs.New(errs.SessionBusy, "The session is still running another statement.").WithHint("Wait for it to finish or cancel it.")
	}
	defer s.mu.Unlock()
	tag, err := s.conn.PgConn().CopyFrom(ctx, data, sql)
	if err != nil {
		return 0, mapErr(err, false)
	}
	return tag.RowsAffected(), nil
}
