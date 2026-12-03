package mysql_test

import (
	"context"
	"testing"

	"github.com/codecollab-co/dbview/driver"
	"github.com/codecollab-co/dbview/driver/contract"
	"github.com/codecollab-co/dbview/driver/mysql"
)

func TestContract(t *testing.T) {
	cfg := cfgFromEnv(t)
	db := admin(t, cfg)
	_, err := db.Exec(`DROP TABLE IF EXISTS ` + contract.Table + `, contract_big, contract_nums;
		CREATE TABLE ` + contract.Table + ` (a int NOT NULL, b varchar(20) NOT NULL, PRIMARY KEY (b, a));
		INSERT INTO ` + contract.Table + ` VALUES (1, 'one'), (2, 'two');
		CREATE TABLE contract_nums (n int NOT NULL PRIMARY KEY);
		SET SESSION cte_max_recursion_depth = 5000;
		INSERT INTO contract_nums WITH RECURSIVE s(n) AS (SELECT 1 UNION ALL SELECT n + 1 FROM s WHERE n < 1000) SELECT n FROM s;
		CREATE TABLE contract_big (n int NOT NULL, pad varchar(250) NOT NULL);
		INSERT INTO contract_big SELECT a.n * 1000 + b.n, REPEAT('x', 200) FROM contract_nums a, contract_nums b`)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = admin(t, cfg).Exec(`DROP TABLE IF EXISTS ` + contract.Table + `, contract_big, contract_nums`)
	})
	contract.Run(t, contract.Harness{
		Open: func(t *testing.T, readOnly bool) driver.Session {
			c := cfg
			c.ReadOnly = readOnly
			return open(t, c)
		},
		WrongPassword: func(t *testing.T) error {
			c := cfg
			c.Secret = "wrong"
			_, err := mysql.Driver{}.Open(context.Background(), c)
			return err
		},
		Stream100k: "SELECT n, MD5(n) FROM contract_big LIMIT 100000",
		Huge:       "SELECT n, pad FROM contract_big",
		Slow:       "SELECT SLEEP(30)",
		Product:    "MySQL",
		OpenMissing: func(t *testing.T) error {
			c := cfg
			c.Database, c.ReadOnly = "dbview_no_such_db", true
			_, err := mysql.Driver{}.Open(context.Background(), c)
			return err
		},
	})
}
