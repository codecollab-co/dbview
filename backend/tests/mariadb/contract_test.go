package mariadb_test

import (
	"context"
	"testing"

	"github.com/codecollab-co/dbview/driver"
	"github.com/codecollab-co/dbview/driver/contract"
	"github.com/codecollab-co/dbview/driver/mariadb"
)

func TestContract(t *testing.T) {
	cfg := cfgFromEnv(t)
	db := admin(t, cfg)
	_, err := db.Exec(`DROP TABLE IF EXISTS ` + contract.Table + `, contract_big, contract_nums;
		CREATE TABLE ` + contract.Table + ` (a int NOT NULL, b varchar(20) NOT NULL, PRIMARY KEY (b, a));
		INSERT INTO ` + contract.Table + ` VALUES (1, 'one'), (2, 'two');
		CREATE TABLE contract_nums (n int NOT NULL PRIMARY KEY);
		INSERT INTO contract_nums SELECT seq FROM seq_1_to_1000;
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
			_, err := mariadb.Driver{}.Open(context.Background(), c)
			return err
		},
		Stream100k: "SELECT n, MD5(n) FROM contract_big LIMIT 100000",
		Huge:       "SELECT n, pad FROM contract_big",
		Slow:       "SELECT SLEEP(30)",
		Product:    "MariaDB",
		Unsupported: map[contract.Feature]string{
			contract.JSON: "MariaDB's JSON type is an alias of LONGTEXT; the protocol reports text, so the cell is text",
		},
	})
}
