-- Seed for the UI end-to-end tests (test database on port 55446, never a real one).
drop table if exists big_table, orders, users cascade;
create table users (id serial primary key, email text not null, name text, bio text);
insert into users (email, name, bio) select 'user' || g || '@example.test', 'User ' || g, case when g = 3 then repeat('long bio ', 60) end from generate_series(1, 50) g;
create table orders (id serial primary key, customer text, total numeric(10,2), status text, created_at timestamptz default now());
insert into orders (customer, total, status, created_at)
  select 'customer ' || (g % 50), (g * 37 % 900) + 10, (array['new','paid','shipped'])[1 + g % 3], now() - (g || ' minutes')::interval from generate_series(1, 1200) g;
create view order_totals as select customer, sum(total) as total from orders group by customer;
create table big_table as select g::bigint as id, 'item-' || g as name, (g::bigint * 7919 % 100000) / 100.0 as value, now() - (g || ' seconds')::interval as created, case when g % 5 = 0 then null else 'note ' || g end as note from generate_series(1, 1000000) g;
alter table big_table add primary key (id);
analyze;
