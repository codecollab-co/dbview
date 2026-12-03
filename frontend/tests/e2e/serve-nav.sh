#!/bin/sh
# The nav suite's own server (fix-nav): its own build output and adapter binary, port 55461. Run by playwright.nav.config.ts.
cd "$(dirname "$0")/../.."
HOME_DIR="${DBV_NAV_HOME:-${TMPDIR:-/tmp}/dbview-fixnav-home}"
mkdir -p "$HOME_DIR"
pnpm exec vite build --bypass-lock --mode e2e --outDir dist-e2e-fixnav --logLevel error || exit 1
(cd ../backend && go build -tags e2e -o bin/dbview-e2e-fixnav ./cmd/dbview-e2e) || exit 1
exec ../backend/bin/dbview-e2e-fixnav -addr 127.0.0.1:55461 -home "$HOME_DIR" -web dist-e2e-fixnav
