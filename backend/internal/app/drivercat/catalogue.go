package drivercat

// kind says how DBView reaches a database.
type kind string

const (
	// Native is a driver built into DBView; no jar.
	Native kind = "native"
	// Compatible is a database that speaks the wire protocol of a native type. DBView connects with that type and has not been
	// tested against the product itself.
	Compatible kind = "compatible"
	// JDBC is a database reached through a JDBC jar. Only the types DBView registers (see jdbc.Specs) can be used; the rest is listed
	// with their driver's coordinates and marked not supported.
	JDBC kind = "jdbc"
)

// item is one row of the catalogue. Maven is "group:artifact:version" and its version was checked to exist on Maven Central.
type item struct {
	id, name, category string
	port               int
	url                string
	kind               kind
	typeID             string // Native, Compatible: the connection type to use
	maven              string
	license            string
}

const (
	relational = "Relational"
	analytics  = "Analytics and cloud"
	embedded   = "Embedded and file"
	bigdata    = "Big data and SQL engines"
	national   = "Regional vendors"
)

const (
	apache = "Apache-2.0"
	vendor = "Proprietary: accept the vendor's licence before use"
	check  = "Check the vendor's licence before use"
)

// catalogue is every database DBView lists. The first six are the ones it can open.
var catalogue = []item{
	{id: "postgres", name: "PostgreSQL", category: relational, port: 5432, url: "postgres://{host}:{port}/{database}", kind: Native, typeID: "postgres", license: "Built in; no jar"},
	{id: "mysql", name: "MySQL", category: relational, port: 3306, url: "mysql://{host}:{port}/{database}", kind: Native, typeID: "mysql", license: "Built in; no jar"},
	{id: "mariadb", name: "MariaDB", category: relational, port: 3306, url: "mariadb://{host}:{port}/{database}", kind: Native, typeID: "mariadb", license: "Built in; no jar"},
	{id: "sqlite", name: "SQLite", category: embedded, url: "{database}", kind: Native, typeID: "sqlite", license: "Built in; no jar"},
	{id: "mssql", name: "SQL Server", category: relational, port: 1433, url: "jdbc:sqlserver://{host}:{port}", kind: JDBC, license: "MIT"},
	{id: "oracle", name: "Oracle", category: relational, port: 1521, url: "jdbc:oracle:thin:@//{host}:{port}/{database}", kind: JDBC, license: "Oracle Free Use Terms and Conditions"},

	{id: "cockroachdb", name: "CockroachDB", category: relational, port: 26257, url: "postgres://{host}:{port}/{database}", kind: Compatible, typeID: "postgres", license: "Built in; no jar"},
	{id: "yugabytedb", name: "YugabyteDB (YSQL)", category: relational, port: 5433, url: "postgres://{host}:{port}/{database}", kind: Compatible, typeID: "postgres", license: "Built in; no jar"},
	{id: "timescaledb", name: "TimescaleDB", category: analytics, port: 5432, url: "postgres://{host}:{port}/{database}", kind: Compatible, typeID: "postgres", license: "Built in; no jar"},
	{id: "greenplum", name: "Greenplum", category: analytics, port: 5432, url: "postgres://{host}:{port}/{database}", kind: Compatible, typeID: "postgres", license: "Built in; no jar"},
	{id: "tidb", name: "TiDB", category: relational, port: 4000, url: "mysql://{host}:{port}/{database}", kind: Compatible, typeID: "mysql", license: "Built in; no jar"},
	{id: "percona", name: "Percona Server for MySQL", category: relational, port: 3306, url: "mysql://{host}:{port}/{database}", kind: Compatible, typeID: "mysql", license: "Built in; no jar"},
	{id: "singlestore", name: "SingleStore", category: analytics, port: 3306, url: "mysql://{host}:{port}/{database}", kind: Compatible, typeID: "mysql", license: "Built in; no jar"},

	{id: "db2", name: "IBM Db2", category: relational, port: 50000, url: "jdbc:db2://{host}:{port}/{database}", kind: JDBC, maven: "com.ibm.db2:jcc:12.1.0.0", license: vendor},
	{id: "informix", name: "IBM Informix", category: relational, port: 9088, url: "jdbc:informix-sqli://{host}:{port}/{database}", kind: JDBC, maven: "com.ibm.informix:jdbc:15.0.1.4", license: vendor},
	{id: "firebird", name: "Firebird", category: relational, port: 3050, url: "jdbc:firebirdsql://{host}:{port}/{database}", kind: JDBC, maven: "org.firebirdsql.jdbc:jaybird:6.0.7", license: "LGPL-2.1"},
	{id: "sap-hana", name: "SAP HANA", category: relational, port: 30015, url: "jdbc:sap://{host}:{port}/?databaseName={database}", kind: JDBC, maven: "com.sap.cloud.db.jdbc:ngdbc:2.30.12", license: vendor},
	{id: "teradata", name: "Teradata", category: analytics, port: 1025, url: "jdbc:teradata://{host}/DATABASE={database},DBS_PORT={port}", kind: JDBC, maven: "com.teradata.jdbc:terajdbc:20.00.00.63", license: vendor},
	{id: "vertica", name: "Vertica", category: analytics, port: 5433, url: "jdbc:vertica://{host}:{port}/{database}", kind: JDBC, maven: "com.vertica.jdbc:vertica-jdbc:25.3.0-0", license: check},
	{id: "exasol", name: "Exasol", category: analytics, port: 8563, url: "jdbc:exa:{host}:{port}", kind: JDBC, maven: "com.exasol:exasol-jdbc:26.2.11", license: check},
	{id: "redshift", name: "Amazon Redshift", category: analytics, port: 5439, url: "jdbc:redshift://{host}:{port}/{database}", kind: JDBC, maven: "com.amazon.redshift:redshift-jdbc42:2.3.0", license: apache},
	{id: "snowflake", name: "Snowflake", category: analytics, port: 443, url: "jdbc:snowflake://{host}/?db={database}", kind: JDBC, maven: "net.snowflake:snowflake-jdbc:4.4.1", license: apache},
	{id: "clickhouse", name: "ClickHouse", category: analytics, port: 8123, url: "jdbc:clickhouse://{host}:{port}/{database}", kind: JDBC, maven: "com.clickhouse:clickhouse-jdbc:0.11.3", license: apache},
	{id: "cratedb", name: "CrateDB", category: analytics, port: 5432, url: "jdbc:crate://{host}:{port}/", kind: JDBC, maven: "io.crate:crate-jdbc:2.7.0", license: apache},

	{id: "trino", name: "Trino", category: bigdata, port: 8080, url: "jdbc:trino://{host}:{port}/{database}", kind: JDBC, maven: "io.trino:trino-jdbc:484", license: apache},
	{id: "presto", name: "Presto", category: bigdata, port: 8080, url: "jdbc:presto://{host}:{port}/{database}", kind: JDBC, maven: "com.facebook.presto:presto-jdbc:0.300", license: apache},
	{id: "hive", name: "Apache Hive", category: bigdata, port: 10000, url: "jdbc:hive2://{host}:{port}/{database}", kind: JDBC, maven: "org.apache.hive:hive-jdbc:4.2.1", license: apache},
	{id: "drill", name: "Apache Drill", category: bigdata, port: 31010, url: "jdbc:drill:drillbit={host}:{port}", kind: JDBC, maven: "org.apache.drill.exec:drill-jdbc:1.22.0", license: apache},
	{id: "phoenix", name: "Apache Phoenix", category: bigdata, port: 2181, url: "jdbc:phoenix:{host}:{port}", kind: JDBC, maven: "org.apache.phoenix:phoenix-client-hbase-2.5:5.1.3", license: apache},
	{id: "kylin", name: "Apache Kylin", category: bigdata, port: 7070, url: "jdbc:kylin://{host}:{port}/{database}", kind: JDBC, maven: "org.apache.kylin:kylin-jdbc:5.0.5", license: apache},
	{id: "ignite", name: "Apache Ignite", category: bigdata, port: 10800, url: "jdbc:ignite:thin://{host}:{port}", kind: JDBC, maven: "org.apache.ignite:ignite-core:2.17.0", license: apache},

	{id: "h2", name: "H2", category: embedded, port: 9092, url: "jdbc:h2:tcp://{host}:{port}/{database}", kind: JDBC, maven: "com.h2database:h2:2.5.252", license: "MPL-2.0 or EPL-1.0"},
	{id: "hsqldb", name: "HSQLDB", category: embedded, port: 9001, url: "jdbc:hsqldb:hsql://{host}:{port}/{database}", kind: JDBC, maven: "org.hsqldb:hsqldb:2.7.4", license: "BSD-style"},
	{id: "derby", name: "Apache Derby", category: embedded, port: 1527, url: "jdbc:derby://{host}:{port}/{database}", kind: JDBC, maven: "org.apache.derby:derbyclient:10.17.1.0", license: apache},
	{id: "duckdb", name: "DuckDB", category: embedded, url: "jdbc:duckdb:{database}", kind: JDBC, maven: "org.duckdb:duckdb_jdbc:2.0.1.0", license: "MIT"},

	{id: "dameng", name: "DM (Dameng)", category: national, port: 5236, url: "jdbc:dm://{host}:{port}", kind: JDBC, maven: "com.dameng:DmJdbcDriver18:8.1.3.140", license: check},
	{id: "kingbase", name: "KingbaseES", category: national, port: 54321, url: "jdbc:kingbase8://{host}:{port}/{database}", kind: JDBC, maven: "cn.com.kingbase:kingbase8:9.0.1.jre7", license: check},
	{id: "oceanbase", name: "OceanBase", category: national, port: 2881, url: "jdbc:oceanbase://{host}:{port}/{database}", kind: JDBC, maven: "com.oceanbase:oceanbase-client:2.4.19", license: check},
	{id: "opengauss", name: "openGauss", category: national, port: 5432, url: "jdbc:opengauss://{host}:{port}/{database}", kind: JDBC, maven: "org.opengauss:opengauss-jdbc:7.0.0-og", license: check},
}
