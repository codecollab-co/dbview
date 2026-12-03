package domain

// Dialect names the SQL dialect of a database type. The Guard needs it because
// comments, string escapes and statement kinds differ between databases, and a
// statement read with the wrong rules can hide a write.
type Dialect string

// The dialects the Guard knows.
const (
	DialectPostgres Dialect = "postgres"
	DialectMySQL    Dialect = "mysql"
	DialectMariaDB  Dialect = "mariadb"
	DialectSQLite   Dialect = "sqlite"
	DialectMSSQL    Dialect = "mssql"
	DialectOracle   Dialect = "oracle"
)

// Valid reports whether d is a known dialect.
func (d Dialect) Valid() bool {
	return d == DialectPostgres || d == DialectMySQL || d == DialectMariaDB || d == DialectSQLite || d == DialectMSSQL || d == DialectOracle
}
