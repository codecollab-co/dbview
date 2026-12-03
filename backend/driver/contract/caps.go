package contract

// Feature names something a database type may not support. A harness lists
// each unsupported feature with the reason in Harness.Unsupported; the tests
// that need it skip and print that reason, so the skip list is visible in
// `go test -v` and the test plan can quote it.
type Feature string

// The features the suite knows. A new type of database starts with an empty
// Unsupported map and adds an entry only with a reason.
const (
	NaN       Feature = "nan"            // float and decimal NaN
	Inf       Feature = "infinity"       // float Infinity and -Infinity
	NUL       Feature = "nul-in-text"    // a NUL character inside text
	Arrays    Feature = "arrays"         // array values
	Enums     Feature = "enums"          // enum columns
	UUID      Feature = "uuid"           // a native uuid type
	Bool      Feature = "bool"           // a boolean type reported as a bool
	TimeZones Feature = "time-zones"     // timestamps with a zone
	Intervals Feature = "intervals"      // interval values
	JSON      Feature = "json"           // a native json type
	Isolation Feature = "isolation"      // another session cannot see uncommitted rows
	Bytes     Feature = "bytes"          // binary values
	Unsigned  Feature = "unsigned-64bit" // integers above the signed 64-bit range
	// EmptyString: '' is stored as '' and not as NULL (Oracle stores NULL).
	EmptyString Feature = "empty-string"
	// Paging: the session offers driver.Pager (SQL Server has no LIMIT/OFFSET wrapper of the same shape).
	Paging Feature = "paging"
)

// The metadata features.
const (
	// Comments: COMMENT ON (or the database's own way) works for tables and columns.
	Comments Feature = "comments"
	// DDL: the database gives the DDL of a table.
	DDL Feature = "ddl"
	// DDLRerun: running that DDL gives back a table with the same metadata (Oracle's text leaves out comments and names constraints again).
	DDLRerun Feature = "ddl-rerun"
	// KeyIndex: the primary key is listed among the indexes (SQLite keeps no index for a rowid alias).
	KeyIndex Feature = "key-index"
)
