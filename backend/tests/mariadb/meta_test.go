package mariadb_test

import (
	"context"
	"testing"

	"github.com/codecollab-co/dbview/driver"
	"github.com/codecollab-co/dbview/driver/contract"
)

// TestRichMetadata reads indexes, foreign keys, constraints, generated columns, comments, stats and DDL from a database
// built with every kind of object, then recreates the objects from the DDL in a second database and compares.
func TestRichMetadata(t *testing.T) {
	cfg := cfgFromEnv(t)
	adm := admin(t, cfg)
	contract.RunMySQLFamilyMeta(t, contract.MySQLFamilyEnv{
		MariaDB: true,
		Open: func(t *testing.T, db string) driver.Session {
			c := cfg
			c.Database = db
			return open(t, c)
		},
		Exec: func(t *testing.T, db, sql string) {
			t.Helper()
			conn, err := adm.Conn(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = conn.Close() }()
			if db != "" {
				if _, err := conn.ExecContext(context.Background(), "USE "+db); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := conn.ExecContext(context.Background(), sql); err != nil {
				t.Fatalf("%v\n%s", err, sql)
			}
		},
	})
}
