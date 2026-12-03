#!/bin/sh
# Builds the e2e bundle and serves it from the e2e adapter (real core). Falls back to a static
# server (fake core only) when the adapter cannot be built; real-core specs then skip themselves.
cd "$(dirname "$0")/../.."
pnpm exec vite build --mode e2e --outDir dist-e2e --logLevel error || exit 1
BIN=../backend/bin/dbview-e2e
# Always rebuild (Go caches): a stale binary would miss new services. Keep an older binary if the build fails.
(cd ../backend && go build -tags e2e -o bin/dbview-e2e ./cmd/dbview-e2e) 2>/dev/null
if [ -x "$BIN" ]; then exec "$BIN" -addr 127.0.0.1:55447 -web dist-e2e; fi
exec pnpm exec vite preview --mode e2e --outDir dist-e2e --host 127.0.0.1 --port 55447 --strictPort
