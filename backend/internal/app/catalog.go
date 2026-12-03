package app

import (
	"context"

	"github.com/codecollab-co/dbview/core/conn"
	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/driver"
)

// WithMetaIn runs fn on a metadata reader bound to catalog. "" or the session's own catalog uses the session;
// another database of the same server gets a short read-only session of its own, closed when fn returns.
// That is how the explorer looks into every database of a server without moving the session.
func (m *Sessions) WithMetaIn(ctx context.Context, id domain.SessionID, catalog string, fn func(driver.MetadataReader) error) error {
	s, err := m.Get(id)
	if err != nil {
		return err
	}
	info := s.Info()
	if catalog == "" || catalog == info.Catalog {
		return s.WithMeta(fn)
	}
	c, err := m.conns.Get(ctx, info.ConnectionID)
	if err != nil {
		return err
	}
	sess, err := m.conns.Open(withConnection(ctx, c.ID), c, catalog, "", conn.ReadOnly())
	if err != nil {
		return err
	}
	defer func() { _ = sess.Close() }()
	return fn(sess.Meta())
}
