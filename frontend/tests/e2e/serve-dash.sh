#!/bin/sh
# The dashboards suite's own server: own build output (dist-e2e-dash), own adapter binary (backend/bin/dbview-e2e-dash),
# port 55465, a fresh data folder per run. Run by playwright.dash.config.ts. Headless: no browser is opened here.
cd "$(dirname "$0")/../.."
HOME_DIR="${TMPDIR:-/tmp}/dbview-ui-dash-home"
rm -rf "$HOME_DIR"
mkdir -p "$HOME_DIR"
pnpm exec vite build --mode e2e --outDir dist-e2e-dash --logLevel error || exit 1
(cd ../backend && go build -tags e2e -o bin/dbview-e2e-dash ./cmd/dbview-e2e) || exit 1
exec ../backend/bin/dbview-e2e-dash -addr 127.0.0.1:55465 -home "$HOME_DIR" -web dist-e2e-dash
