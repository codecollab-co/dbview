// Package mariadb is the MariaDB driver. MariaDB speaks the MySQL protocol, so
// the session, cancel (KILL QUERY), read-only mode and error mapping are the MySQL
// driver's; this package registers the type with MariaDB's own Guard dialect and
// turns on the MariaDB differences in driver/mysql.
package mariadb

import (
	"context"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/driver"
	"github.com/codecollab-co/dbview/driver/mysql"
)

// Type describes MariaDB in the registry.
var Type = driver.DatabaseType{ID: "mariadb", Name: "MariaDB", DefaultPort: 3306, Dialect: domain.DialectMariaDB}

// Driver opens MariaDB sessions.
type Driver struct{}

// Open connects and prepares the session like the MySQL driver does.
func (Driver) Open(ctx context.Context, cfg driver.OpenConfig) (driver.Session, error) {
	return mysql.Driver{MariaDB: true}.Open(ctx, cfg)
}
