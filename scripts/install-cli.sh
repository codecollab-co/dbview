#!/bin/sh
# Install the dbview CLI on macOS or Linux.
#
#   install-cli.sh --base-url https://releases.example/dbview [--version 1.2.3] [--dir ~/.local/bin] [--skill]
#   install-cli.sh --from ./dbview_1.2.3_linux_amd64.tar.gz --checksums ./checksums.txt [--dir ...]
#
# Release layout (what this script expects, one folder per version):
#   <base-url>/<version>/dbview_<version>_<os>_<arch>.tar.gz   (contains the file "dbview")
#   <base-url>/<version>/checksums.txt                         (sha256, "<hash>  <file name>" lines)
# <os> is darwin or linux; <arch> is amd64 or arm64. There is no built-in download address:
# pass --base-url or set DBVIEW_RELEASE_URL. The archive is never installed without a matching checksum.
set -eu

base_url=${DBVIEW_RELEASE_URL:-}
version=${DBVIEW_VERSION:-}
dir=${DBVIEW_INSTALL_DIR:-"$HOME/.local/bin"}
from=
checksums=
want_skill=no

usage() { sed -n '2,13p' "$0" | sed 's/^# \{0,1\}//'; }
die() { printf 'install-cli: %s\n' "$*" >&2; exit 1; }

while [ $# -gt 0 ]; do
  case $1 in
    --base-url) [ $# -ge 2 ] || die "--base-url needs a value"; base_url=$2; shift 2 ;;
    --version) [ $# -ge 2 ] || die "--version needs a value"; version=$2; shift 2 ;;
    --dir) [ $# -ge 2 ] || die "--dir needs a value"; dir=$2; shift 2 ;;
    --from) [ $# -ge 2 ] || die "--from needs a value"; from=$2; shift 2 ;;
    --checksums) [ $# -ge 2 ] || die "--checksums needs a value"; checksums=$2; shift 2 ;;
    --skill) want_skill=yes; shift ;;
    -h|--help) usage; exit 0 ;;
    *) die "unknown option: $1 (try --help)" ;;
  esac
done

case $(uname -s) in
  Darwin) os=darwin ;;
  Linux) os=linux ;;
  *) die "unsupported system $(uname -s); on Windows use install-cli.ps1" ;;
esac
case $(uname -m) in
  x86_64|amd64) arch=amd64 ;;
  arm64|aarch64) arch=arm64 ;;
  *) die "unsupported CPU $(uname -m)" ;;
esac

sha256_of() {
  if command -v sha256sum >/dev/null 2>&1; then sha256sum "$1" | cut -d ' ' -f 1
  elif command -v shasum >/dev/null 2>&1; then shasum -a 256 "$1" | cut -d ' ' -f 1
  else die "need sha256sum or shasum to verify the download"; fi
}

tmp=$(mktemp -d) || die "cannot create a temporary folder"
trap 'rm -rf "$tmp"' EXIT INT TERM

if [ -n "$from" ]; then
  [ -f "$from" ] || die "no such file: $from"
  [ -n "$checksums" ] || die "--from needs --checksums <file> so the archive can be verified"
  [ -f "$checksums" ] || die "no such file: $checksums"
  archive=$from
  name=$(basename "$from")
else
  [ -n "$base_url" ] || die "no download address: pass --base-url or set DBVIEW_RELEASE_URL (or use --from with a local archive)"
  [ -n "$version" ] || die "no version: pass --version (for example 1.2.3)"
  case $base_url in https://*) ;; *) die "the download address must start with https://" ;; esac
  command -v curl >/dev/null 2>&1 || die "curl is required to download"
  name="dbview_${version}_${os}_${arch}.tar.gz"
  archive=$tmp/$name
  checksums=$tmp/checksums.txt
  curl -fsSL --proto '=https' --tlsv1.2 -o "$archive" "$base_url/$version/$name" || die "download failed: $base_url/$version/$name"
  curl -fsSL --proto '=https' --tlsv1.2 -o "$checksums" "$base_url/$version/checksums.txt" || die "download failed: $base_url/$version/checksums.txt"
fi

expected=$(awk -v n="$name" '$2 == n || $2 == "*" n { print $1; exit }' "$checksums")
[ -n "$expected" ] || die "checksums file has no entry for $name"
actual=$(sha256_of "$archive")
[ "$expected" = "$actual" ] || die "checksum mismatch for $name (expected $expected, got $actual); nothing was installed"

tar -xzf "$archive" -C "$tmp" dbview || die "the archive does not contain a file named dbview"
mkdir -p "$dir" || die "cannot create $dir"
# Install through a temporary name in the same folder, then rename, so a running dbview is replaced whole.
install -m 0755 "$tmp/dbview" "$dir/.dbview.new" || die "cannot write to $dir"
mv -f "$dir/.dbview.new" "$dir/dbview"
printf 'Installed dbview to %s/dbview\n' "$dir"

case ":$PATH:" in
  *":$dir:"*) ;;
  *) printf 'Note: %s is not on your PATH. Add it to your shell profile to run `dbview` from anywhere.\n' "$dir" ;;
esac

if [ "$want_skill" = yes ]; then
  "$dir/dbview" skill install --client claude-code
  "$dir/dbview" skill install --client codex
fi
