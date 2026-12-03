// Global setup and teardown of the fixdata run (the data, er, compare and dash specs on one adapter): it makes the empty database
// `w4_data` on PostgreSQL, MySQL and MariaDB that data-*.spec.ts reads. The er, compare and dash helpers make and drop their own.
// Always starts from nothing, and drops it at the end.
import { execFileSync } from 'node:child_process'
import { PW } from './data-helpers'

const run = (c: string, args: readonly string[]): void => { try { execFileSync('docker', ['exec', '-i', c, ...args], { stdio: ['ignore', 'ignore', 'ignore'] }) } catch { /* the database may not exist yet */ } }
const pg = (sql: string): void => run('dbview-test-pg', ['psql', '-U', 'postgres', '-X', '-q', '-c', sql])
const my = (c: 'dbview-test-mysql' | 'dbview-test-mariadb', sql: string): void => run(c, [c === 'dbview-test-mysql' ? 'mysql' : 'mariadb', '-uroot', `-p${PW}`, '-e', sql])

export function teardown(): void {
  pg('DROP DATABASE IF EXISTS w4_data WITH (FORCE)')
  my('dbview-test-mysql', 'DROP DATABASE IF EXISTS w4_data')
  my('dbview-test-mariadb', 'DROP DATABASE IF EXISTS w4_data')
}

export default function setup(): void {
  teardown()
  pg('CREATE DATABASE w4_data')
  my('dbview-test-mysql', 'CREATE DATABASE w4_data')
  my('dbview-test-mariadb', 'CREATE DATABASE w4_data')
}
