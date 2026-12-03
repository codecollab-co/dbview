#!/usr/bin/env bash
# Builds the macOS app bundle bin/DBView.app for this Mac (and with `dmg` a disk image).
#   scripts/package.sh [app|dmg]
# Needs: Go, Node + pnpm (frontend), a JDK 17+ (the bridge jar; JAVA_HOME, default /opt/homebrew/opt/openjdk@25), Xcode command line tools.
# Signing: ad-hoc by default (opens on this Mac). SIGN_IDENTITY="Developer ID Application: ..." signs for distribution
# with the hardened runtime; notarising is a separate step (README, "Distribute").
# The frontend dist and the bindings are built from what is in the tree; this script never runs `make bindings`.
set -euo pipefail
cd "$(dirname "$0")/.."
ROOT=$PWD
MODE=${1:-app}
APP_NAME=DBView
BIN_DIR=${BIN_DIR:-bin}
STAGE=$ROOT/$BIN_DIR/stage
APP=$ROOT/$BIN_DIR/$APP_NAME.app
ARCH=${ARCH:-$(go env GOARCH)}

[ "$(uname -s)" = Darwin ] || { echo "package.sh builds the macOS app and must run on a Mac" >&2; exit 1; }
# VERSION in the environment (the release workflow passes the tag without its v) wins over buildinfo.go.
VERSION=${VERSION:-$(sed -n 's/^[[:space:]]*Version = "\(.*\)".*/\1/p' backend/internal/buildinfo/buildinfo.go | head -1)}
[ -n "$VERSION" ] || { echo "could not read Version from backend/internal/buildinfo/buildinfo.go" >&2; exit 1; }
COMMIT=$(git rev-parse --short=12 HEAD 2>/dev/null || true)
DATE=$(date -u +%Y-%m-%dT%H:%M:%SZ)
LDFLAGS="-s -w -X github.com/codecollab-co/dbview/internal/buildinfo.Version=$VERSION -X github.com/codecollab-co/dbview/internal/buildinfo.Commit=$COMMIT -X github.com/codecollab-co/dbview/internal/buildinfo.Date=$DATE"
echo "==> DBView $VERSION ($COMMIT) for darwin/$ARCH"

echo "==> frontend"
# PACKAGE_SKIP_TYPECHECK=1 runs vite build without tsc -b; PACKAGE_SKIP_FRONTEND=1 reuses backend/cmd/dbview-app/web as it is
# (both for a tree where another change is half done; never for a release).
if [ -z "${PACKAGE_SKIP_FRONTEND:-}" ]; then
  (cd frontend && pnpm install --frozen-lockfile && if [ -n "${PACKAGE_SKIP_TYPECHECK:-}" ]; then pnpm exec vite build; else pnpm build; fi)
  find backend/cmd/dbview-app/web -mindepth 1 ! -name .keep -delete
  cp -R frontend/dist/. backend/cmd/dbview-app/web/
fi

echo "==> bridge jar"
JAVA_HOME=${JAVA_HOME:-/opt/homebrew/opt/openjdk@25} make bridge

echo "==> binaries"
rm -rf "$STAGE"; mkdir -p "$STAGE"
export GOOS=darwin GOARCH=$ARCH CGO_ENABLED=1 MACOSX_DEPLOYMENT_TARGET=13.0 CGO_CFLAGS=-mmacosx-version-min=13.0 CGO_LDFLAGS=-mmacosx-version-min=13.0
(cd backend && go build -tags desktop,production -trimpath -ldflags "$LDFLAGS" -o "$STAGE/dbview-app" ./cmd/dbview-app \
  && go build -trimpath -ldflags "$LDFLAGS" -o "$STAGE/dbview" ./cmd/dbview)
cp backend/bin/dbview-bridge.jar "$STAGE/"

echo "==> bundle"
rm -rf "$APP"
mkdir -p "$APP/Contents/MacOS" "$APP/Contents/Resources"
cp "$STAGE/dbview-app" "$STAGE/dbview" "$APP/Contents/MacOS/"
# The programs look for the jar next to themselves. codesign treats a plain file in MacOS/ as unsigned code, so the jar
# is a sealed resource and MacOS/ holds a symlink to it (os.Stat follows it; package-check.sh proves the app does).
cp "$STAGE/dbview-bridge.jar" "$APP/Contents/Resources/"
ln -s ../Resources/dbview-bridge.jar "$APP/Contents/MacOS/dbview-bridge.jar"
cp build/darwin/icons.icns "$APP/Contents/Resources/icons.icns"
cp build/darwin/Info.plist "$APP/Contents/Info.plist"
plutil -replace CFBundleShortVersionString -string "$VERSION" "$APP/Contents/Info.plist"
plutil -replace CFBundleVersion -string "${VERSION%%-*}" "$APP/Contents/Info.plist"
plutil -lint "$APP/Contents/Info.plist" >/dev/null

echo "==> sign (${SIGN_IDENTITY:-ad-hoc})"
xattr -cr "$APP"
if [ -n "${SIGN_IDENTITY:-}" ]; then
  FLAGS=(--force --options runtime --timestamp --entitlements build/darwin/entitlements.plist --sign "$SIGN_IDENTITY")
else
  FLAGS=(--force --sign -)
fi
# Inside out: the nested programs first, then the bundle.
codesign "${FLAGS[@]}" "$APP/Contents/MacOS/dbview"
codesign "${FLAGS[@]}" "$APP/Contents/MacOS/dbview-app"
codesign "${FLAGS[@]}" "$APP"
codesign --verify --deep --strict "$APP"

if [ "$MODE" = dmg ]; then
  echo "==> disk image"
  DMG=$ROOT/$BIN_DIR/$APP_NAME-$VERSION-$ARCH.dmg
  DIR=$(mktemp -d)
  trap 'rm -rf "$DIR"' EXIT
  cp -R "$APP" "$DIR/"
  ln -s /Applications "$DIR/Applications"
  rm -f "$DMG"
  hdiutil create -quiet -volname "$APP_NAME" -srcfolder "$DIR" -format UDZO -ov "$DMG"
  [ -z "${SIGN_IDENTITY:-}" ] || codesign --force --timestamp --sign "$SIGN_IDENTITY" "$DMG"
  echo "$DMG"
fi
echo "$APP"
