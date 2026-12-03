// Every database a person may want to add, in categories. DBView opens the ones the core lists (`ListDatabaseTypes`);
// the SQL ones it does not list need a JDBC driver, the document and key-value stores are not supported at all.
import type { DatabaseType } from '../../api/types'

export type TypeCategory = 'Relational' | 'Analytics and warehouses' | 'Embedded' | 'Documents, keys and search'
export const CATEGORIES: readonly TypeCategory[] = ['Relational', 'Analytics and warehouses', 'Embedded', 'Documents, keys and search']

export type CatalogEntry = { readonly id: string; readonly name: string; readonly category: TypeCategory; readonly sql: boolean }
const e = (id: string, name: string, category: TypeCategory, sql = true): CatalogEntry => ({ id, name, category, sql })

export const CATALOG: readonly CatalogEntry[] = [
  e('mysql', 'MySQL', 'Relational'), e('postgres', 'PostgreSQL', 'Relational'), e('mariadb', 'MariaDB', 'Relational'), e('mssql', 'SQL Server', 'Relational'), e('oracle', 'Oracle', 'Relational'),
  e('db2', 'IBM Db2', 'Relational'), e('sybase', 'Sybase', 'Relational'), e('informix', 'Informix', 'Relational'), e('firebird', 'Firebird', 'Relational'),
  e('cockroachdb', 'CockroachDB', 'Relational'), e('yugabytedb', 'YugabyteDB', 'Relational'), e('tidb', 'TiDB', 'Relational'), e('oceanbase', 'OceanBase', 'Relational'), e('oceanbase-oracle', 'OceanBase (Oracle mode)', 'Relational'),
  e('greenplum', 'Greenplum', 'Relational'), e('gaussdb', 'GaussDB', 'Relational'), e('kingbase', 'KingbaseES', 'Relational'), e('dm', 'DM (Dameng)', 'Relational'), e('oscar', 'Oscar', 'Relational'), e('vertica', 'Vertica', 'Relational'),
  e('clickhouse', 'ClickHouse', 'Analytics and warehouses'), e('presto', 'Presto', 'Analytics and warehouses'), e('trino', 'Trino', 'Analytics and warehouses'), e('hive', 'Apache Hive', 'Analytics and warehouses'),
  e('spark', 'Spark SQL', 'Analytics and warehouses'), e('snowflake', 'Snowflake', 'Analytics and warehouses'), e('redshift', 'Amazon Redshift', 'Analytics and warehouses'), e('bigquery', 'Google BigQuery', 'Analytics and warehouses'),
  e('doris', 'Apache Doris', 'Analytics and warehouses'), e('starrocks', 'StarRocks', 'Analytics and warehouses'), e('databricks', 'Databricks SQL', 'Analytics and warehouses'),
  e('sqlite', 'SQLite', 'Embedded'), e('h2', 'H2', 'Embedded'), e('hsqldb', 'HSQLDB', 'Embedded'), e('derby', 'Apache Derby', 'Embedded'), e('duckdb', 'DuckDB', 'Embedded'),
  e('mongodb', 'MongoDB', 'Documents, keys and search', false), e('redis', 'Redis', 'Documents, keys and search', false), e('cassandra', 'Cassandra', 'Documents, keys and search', false), e('elasticsearch', 'Elasticsearch', 'Documents, keys and search', false),
]

/** What a row of the type list does. `driver` types are listed so the person can see them and learn how to add the driver. */
export type TypeStatus = { readonly kind: 'ready'; readonly type: DatabaseType } | { readonly kind: 'driver' } | { readonly kind: 'unsupported' }

export const statusOf = (entry: CatalogEntry, types: readonly DatabaseType[]): TypeStatus => {
  const t = types.find((x) => x.id === entry.id)
  return t ? { kind: 'ready', type: t } : entry.sql ? { kind: 'driver' } : { kind: 'unsupported' }
}

/** The catalog filtered by a search text and grouped by category; a type the core lists that the catalog lacks is added to Relational. */
export function grouped(types: readonly DatabaseType[], query: string): readonly { readonly category: TypeCategory; readonly entries: readonly CatalogEntry[] }[] {
  const known = new Set(CATALOG.map((c) => c.id))
  const all = [...CATALOG, ...types.filter((t) => !known.has(t.id)).map((t) => e(t.id, t.name, 'Relational'))]
  const q = query.trim().toLowerCase()
  const shown = q ? all.filter((c) => c.name.toLowerCase().includes(q) || c.id.includes(q)) : all
  return CATEGORIES.map((category) => ({ category, entries: shown.filter((c) => c.category === category) })).filter((g) => g.entries.length > 0)
}

export const DRIVER_COMMAND = 'dbview drivers download'

/** Types DBView reaches through a JDBC driver jar (the others have their own Go driver). */
export const JDBC_IDS: readonly string[] = ['mssql', 'oracle', 'h2', 'hsqldb']
