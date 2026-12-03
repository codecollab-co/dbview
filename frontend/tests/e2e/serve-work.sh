#!/bin/sh
# The work suite's own server: its own build output and adapter binary, port 55462. Run by playwright.work.config.ts.
cd "$(dirname "$0")/../.."
HOME_DIR="${DBV_WORK_HOME:-${TMPDIR:-/tmp}/dbview-fixwork-home}"
mkdir -p "$HOME_DIR"
pnpm exec vite build --mode e2e --outDir dist-e2e-fixwork --logLevel error || exit 1
(cd ../backend && go build -tags e2e -o bin/dbview-e2e-fixwork ./cmd/dbview-e2e) || exit 1
exec ../backend/bin/dbview-e2e-fixwork -addr 127.0.0.1:55462 -home "$HOME_DIR" -web dist-e2e-fixwork
