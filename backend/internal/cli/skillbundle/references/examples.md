# Worked examples

Each example uses read-only commands unless it says otherwise. Replace the names with the user's connections.

## What differs between two databases

```bash
dbview diff compare dev prod --json          # items[].status: added (only in dev), removed (only in prod), changed
dbview diff compare pg pg --source-schema staging --target-schema public --json    # two schemas of one connection
dbview diff plan dev prod --item table:orders --json    # the statements, risks and fingerprint for one table
dbview diff plan dev prod --sql > migrate.sql           # only the script; nothing ran
```

Report the counts and the risky steps to the user. Running `migrate.sql` is theirs to decide
(`dbview transfer run-file prod migrate.sql --allow-write --yes`).

## Run a saved chart

```bash
dbview charts list --json                               # find the name or id
dbview charts run "Revenue by month" --json             # columns and rows, read-only
dbview charts run revenue --param range=2026-01-01..2026-03-31 --json
dbview charts run revenue --cached --json               # the kept result, no database call
```

## Export a table, then check it

```bash
dbview transfer export pg --table orders --format csv --out /tmp/orders.csv
dbview transfer preview /tmp/orders.csv --connection pg --table orders     # delimiter, encoding, column types
```

## Look at a change before it happens

```bash
dbview ddl plan pg --action drop-table --name old_orders --json     # statements, risks, fingerprint; changes nothing
dbview data apply pg --file changes.json --dry-run --json           # SQL and matched rows; changes nothing
dbview data generate pg --table orders --rows 1000 --seed 7 --dry-run   # plan and first 20 rows; changes nothing
```
