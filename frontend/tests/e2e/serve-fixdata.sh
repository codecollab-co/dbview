#!/bin/sh
# The fix-data run's own server: own bundle (dist-e2e-fixdata) and adapter binary (backend/bin/dbview-e2e-fixdata), port 55463,
# a fresh data folder per run. Run by playwright.fixdata.config.ts. Headless: nothing opens a window.
cd "$(dirname "$0")/../.."
HOME_DIR="${DBV_DATA_HOME:-${TMPDIR:-/tmp}/dbview-fixdata-home}"
rm -rf "$HOME_DIR"
mkdir -p "$HOME_DIR"
[ -f dist-e2e-fixdata/index.html ] && [ -z "$DBV_REBUILD" ] || pnpm exec vite build --mode e2e --outDir dist-e2e-fixdata --bypass-lock --logLevel error || exit 1
(cd ../backend && go build -tags e2e -o bin/dbview-e2e-fixdata ./cmd/dbview-e2e) || exit 1
exec ../backend/bin/dbview-e2e-fixdata -addr 127.0.0.1:55463 -home "$HOME_DIR" -web dist-e2e-fixdata
