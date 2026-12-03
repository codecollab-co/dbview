#!/bin/sh
# The er-compare suites' own server: own build output and adapter binary, a fixed data folder, port 55464 (ER, default).
# The compare suite sets DBV_ER_PORT, DBV_ER_NAME so it can run next to the ER suite without sharing files.
# Run by playwright.er.config.ts and playwright.compare.config.ts.
cd "$(dirname "$0")/../.."
NAME="${DBV_ER_NAME:-er}"
PORT="${DBV_ER_PORT:-55464}"
HOME_DIR="${TMPDIR:-/tmp}/dbview-ui-$NAME-home"
mkdir -p "$HOME_DIR"
pnpm exec vite build --mode e2e --outDir "dist-e2e-$NAME" --logLevel error || exit 1
(cd ../backend && go build -tags e2e -o "bin/dbview-e2e-$NAME" ./cmd/dbview-e2e) || exit 1
exec "../backend/bin/dbview-e2e-$NAME" -addr "127.0.0.1:$PORT" -home "$HOME_DIR" -web "dist-e2e-$NAME"
