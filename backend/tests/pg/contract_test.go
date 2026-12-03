package pg_test

import (
	"context"
	"testing"

	"github.com/codecollab-co/dbview/driver"
	"github.com/codecollab-co/dbview/driver/contract"
	"github.com/codecollab-co/dbview/driver/pg"
)

func TestContract(t *testing.T) {
	cfg := cfgFromEnv(t)
	adm := adminConn(t, cfg)
	ctx := context.Background()
	if _, err := adm.Exec(ctx, `DROP TABLE IF EXISTS `+contract.Table+`;
		CREATE TABLE `+contract.Table+` (a int NOT NULL, b text NOT NULL, PRIMARY KEY (b, a));
		INSERT INTO `+contract.Table+` VALUES (1, 'one'), (2, 'two')`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = adm.Exec(ctx, `DROP TABLE IF EXISTS `+contract.Table) })
	contract.Run(t, contract.Harness{
		Open: func(t *testing.T, readOnly bool) driver.Session {
			c := cfg
			c.ReadOnly = readOnly
			return open(t, c)
		},
		WrongPassword: func(t *testing.T) error {
			c := cfg
			c.Secret = "wrong"
			_, err := pg.Driver{}.Open(ctx, c)
			return err
		},
		Stream100k: "SELECT g, md5(g::text) FROM generate_series(1, 100000) g",
		Huge:       "SELECT generate_series(1, 200000000) AS g",
		Slow:       "SELECT pg_sleep(30)",
		Product:    "PostgreSQL",
		Unsupported: map[contract.Feature]string{
			contract.NUL: "text cannot hold a NUL character (SQLSTATE 54000)",
		},
		OpenMissing: func(t *testing.T) error {
			c := cfg
			c.Database, c.ReadOnly = "dbview_no_such_db", true
			_, err := pg.Driver{}.Open(ctx, c)
			return err
		},
	})
}
