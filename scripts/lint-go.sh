#!/usr/bin/env bash
dir=$(cd "${1:-.}" && pwd) || exit 1
cd "$(dirname "$0")/.." || exit 1
root=$(pwd)
version=$(tr -d '[:space:]' < scripts/golangci-lint.version)
bin="${XDG_CACHE_HOME:-$HOME/.cache}/roadmap-quest/bin/golangci-lint-$version"
if [ ! -x "$bin" ]; then
  echo "lint: run make install-golangci-lint"
  exit 1
fi
(cd "$dir" && "$bin" run --config "$root/.golangci.yml") || exit $?
echo "lint: ok"
