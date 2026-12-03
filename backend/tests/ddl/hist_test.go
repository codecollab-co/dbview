package ddl_test

import (
	"context"

	"github.com/codecollab-co/dbview/core/query"
)

type memHistory struct{ entries []query.HistoryEntry }

func (m *memHistory) Add(_ context.Context, e query.HistoryEntry) error {
	m.entries = append(m.entries, e)
	return nil
}

func (m *memHistory) List(context.Context, query.HistoryFilter) ([]query.HistoryEntry, error) {
	return m.entries, nil
}
