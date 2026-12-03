// Global setup and teardown of the nav suite: it builds every database it reads and drops them afterwards, so a run needs
// no leftovers. PostgreSQL `w4_nav` (container dbview-ui-pg, 55446), MySQL and MariaDB `w4_nav_a` and `w4_nav_b`.
// Always starts from nothing (drop, then create): a half-finished earlier run cannot leak into this one.
import { execFileSync } from 'node:child_process'
import { PW } from './nav-helpers'

const PG = 'dbview-ui-pg'
const MY = ['dbview-test-mysql', 'dbview-test-mariadb'] as const

const pg = (db: string, sql: string): void => { execFileSync('docker', ['exec', '-i', PG, 'psql', '-U', 'postgres', '-d', db, '-X', '-q', '-v', 'ON_ERROR_STOP=1', '-c', sql], { stdio: ['ignore', 'ignore', 'inherit'] }) }
const my = (c: (typeof MY)[number], sql: string): void => { execFileSync('docker', ['exec', '-i', c, c === 'dbview-test-mysql' ? 'mysql' : 'mariadb', '-uroot', `-p${PW}`, '-e', sql], { stdio: ['ignore', 'ignore', 'ignore'] }) }

const SHOP = `
create schema audit; create schema bulk; create schema shop;
create table shop.customers (id serial primary key, email text not null unique, name text);
comment on column shop.customers.email is 'Login address';
insert into shop.customers (email, name) select 'user' || i || '@example.test', 'User ' || i from generate_series(1, 250) i;
create table shop.orders (id bigserial primary key, customer_id int not null references shop.customers (id) on delete cascade,
  total numeric(12,2) not null, note text, placed_at timestamptz default now(), constraint orders_total_check check (total >= 0));
comment on column shop.orders.total is 'Order total with tax';
insert into shop.orders (customer_id, total) select i + 1, i * 1.5 from generate_series(1, 200) i;
create index orders_customer_idx on shop.orders (customer_id, placed_at desc);
create index orders_note_idx on shop.orders (lower(note)) where note is not null;
create view shop.big_orders as select id, customer_id, total from shop.orders where total > 100;
create materialized view shop.order_totals as select count(*) as n, sum(total) as sum_total from shop.orders;
create function shop.add_tax(x numeric) returns numeric language sql as $$ select x * 1.2 $$;
create procedure shop.noop() language plpgsql as $$ begin null; end $$;
create function audit.log_order() returns trigger language plpgsql as $$ begin return new; end $$;
create trigger orders_audit after insert on shop.orders for each row execute function audit.log_order();
create sequence shop.invoice_seq;
create type shop.order_status as enum ('open', 'paid', 'void');`

// 10 500 empty tables in batches of 500 (one transaction per batch keeps the lock table small); zero-padded names sort the same in every order.
const BULK = `do $$ begin for i in 1..10500 loop execute format('create table bulk.t%s (id int)', lpad(i::text, 5, '0')); if i % 500 = 0 then commit; end if; end loop; end $$`

export default function setup(): void {
  teardown()
  execFileSync('docker', ['exec', '-i', PG, 'psql', '-U', 'postgres', '-X', '-q', '-c', 'create database w4_nav'], { stdio: ['ignore', 'ignore', 'inherit'] })
  pg('w4_nav', SHOP)
  pg('w4_nav', BULK)
  for (const c of MY) {
    my(c, 'create database w4_nav_a; create database w4_nav_b')
    my(c, 'create table w4_nav_a.owners (id int primary key, name varchar(40)); create table w4_nav_a.pets (id int primary key, owner_id int, name varchar(40), foreign key (owner_id) references w4_nav_a.owners (id)); create view w4_nav_a.pet_names as select name from w4_nav_a.pets')
    my(c, 'create table w4_nav_b.toys (id int primary key, name varchar(40)); create function w4_nav_b.one() returns int deterministic return 1; create procedure w4_nav_b.say() select 1')
  }
}

export function teardown(): void {
  execFileSync('docker', ['exec', '-i', PG, 'psql', '-U', 'postgres', '-X', '-q', '-c', 'drop database if exists w4_nav with (force)'], { stdio: ['ignore', 'ignore', 'inherit'] })
  for (const c of MY) my(c, 'drop database if exists w4_nav_a; drop database if exists w4_nav_b')
}
