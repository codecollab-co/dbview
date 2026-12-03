#!/bin/sh
# Measures connect time, first-row latency, 1M-row throughput and heap, and writes
# a markdown table the README can include. PostgreSQL is measured when DBVIEW_TEST_PG
# is set (make pg-up); SQLite always. Usage: scripts/bench/run.sh [output.md]
set -eu
root="$(cd "$(dirname "$0")/../.." && pwd)"
out="${1:-$root/_plan_docs/benchmarks/$(date +%Y-%m-%d).md}"
mkdir -p "$(dirname "$out")"
: "${DBVIEW_TEST_PG:=postgres://postgres:p%40ss%20w%2Frd%3A1@127.0.0.1:55433/appdb}"
export DBVIEW_TEST_PG
cd "$root/backend"
DBVIEW_BENCH_OUT="$out" go test -count=1 -run '^TestBench$' -timeout 10m ./tests/stress
echo "wrote $out"
