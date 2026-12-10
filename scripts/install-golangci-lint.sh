#!/usr/bin/env bash
set -u
cd "$(dirname "$0")/.." || exit 1
version=$(tr -d '[:space:]' < scripts/golangci-lint.version)
bin_dir="${XDG_CACHE_HOME:-$HOME/.cache}/roadmap-quest/bin"
target="$bin_dir/golangci-lint-$version"

if [ -x "$target" ]; then
  echo "golangci-lint $version already installed"
  exit 0
fi

case "${RQ_UNAME_S:-$(uname -s)}" in
  Darwin) os=darwin ;;
  Linux) os=linux ;;
  *) echo "install-golangci-lint: unsupported system ${RQ_UNAME_S:-$(uname -s)}"; exit 1 ;;
esac
case "${RQ_UNAME_M:-$(uname -m)}" in
  arm64|aarch64) arch=arm64 ;;
  x86_64|amd64) arch=amd64 ;;
  *) echo "install-golangci-lint: unsupported chip ${RQ_UNAME_M:-$(uname -m)}"; exit 1 ;;
esac

dir="golangci-lint-$version-$os-$arch"
archive="$dir.tar.gz"
want=$(awk -v f="$archive" '$2 == f {print $1}' scripts/golangci-lint.sums)
if [ -z "$want" ]; then
  echo "install-golangci-lint: no checksum for $archive in scripts/golangci-lint.sums"
  exit 1
fi

base="${RQ_LINT_BASE_URL:-https://github.com/golangci/golangci-lint/releases/download/v$version}"
mkdir -p "$bin_dir" || exit 1
work=$(mktemp -d "$bin_dir/.install.XXXXXX") || exit 1
trap 'rm -rf "$work"' EXIT

curl -fsSL -o "$work/$archive" "$base/$archive" || { echo "install-golangci-lint: download failed: $base/$archive"; exit 1; }

if command -v sha256sum >/dev/null; then
  got=$(sha256sum "$work/$archive" | awk '{print $1}')
else
  got=$(shasum -a 256 "$work/$archive" | awk '{print $1}')
fi
if [ "$got" != "$want" ]; then
  echo "install-golangci-lint: checksum mismatch for $archive"
  echo "  want $want"
  echo "  got  $got"
  exit 1
fi

tar -xzf "$work/$archive" -C "$work" "$dir/golangci-lint" || { echo "install-golangci-lint: bad archive"; exit 1; }
mv "$work/$dir/golangci-lint" "$target.tmp" && mv "$target.tmp" "$target" || exit 1
echo "golangci-lint $version installed"
