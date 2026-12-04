#!/usr/bin/env bash

set -euo pipefail

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$root"

ci=false
if (($#)); then
  if [[ "$1" != "--ci" || $# -ne 1 ]]; then
    echo "usage: $0 [--ci]" >&2
    exit 2
  fi
  ci=true
fi

# Tests that resolve workstation paths must never inherit the operator's real
# configuration roots. Preserve only Go's caches across the sandbox.
go_cache="${GOCACHE:-$(go env GOCACHE)}"
go_mod_cache="${GOMODCACHE:-$(go env GOMODCACHE)}"
go_path="${GOPATH:-$(go env GOPATH)}"
validation_home="${PACKY_VALIDATION_HOME:-}"
validation_config_home="${PACKY_VALIDATION_CONFIG_HOME:-}"
sandbox=""
if [[ -n "$validation_home" || -n "$validation_config_home" ]]; then
  if [[ -z "$validation_home" || -z "$validation_config_home" || "$validation_home" != /* || "$validation_config_home" != /* ]]; then
    echo "PACKY_VALIDATION_HOME and PACKY_VALIDATION_CONFIG_HOME must both be absolute when supplied" >&2
    exit 1
  fi
  export HOME="$validation_home"
  export XDG_CONFIG_HOME="$validation_config_home"
else
  sandbox="$(mktemp -d "${TMPDIR:-/tmp}/packy-validation.XXXXXX")"
  export HOME="$sandbox/home"
  export XDG_CONFIG_HOME="$sandbox/xdg"
fi
cleanup() { [[ -z "$sandbox" ]] || rm -rf "$sandbox"; }
trap cleanup EXIT
export GOCACHE="$go_cache"
export GOMODCACHE="$go_mod_cache"
export GOPATH="$go_path"
mkdir -p "$HOME" "$XDG_CONFIG_HOME"

go_files=()
while IFS= read -r file; do
  [[ -f "$file" && ! -L "$file" ]] && go_files+=("$file")
done < <(git ls-files --cached --others --exclude-standard -- '*.go')

echo "==> formatting"
unformatted="$(gofmt -l "${go_files[@]}")"
if [[ -n "$unformatted" ]]; then
  echo "These Go files are not gofmt-clean:" >&2
  echo "$unformatted" >&2
  exit 1
fi

echo "==> vet"
TIMEFORMAT="==> vet elapsed %3R s"
time go vet ./...

echo "==> static analysis"
TIMEFORMAT="==> static analysis elapsed %3R s"
time ./scripts/validate-static-analysis.sh

echo "==> tests"
test_packages=()
while IFS= read -r package; do
  if [[ "$ci" == true ]]; then
    case "$package" in
      github.com/yersonargotev/packy/internal/lifecycle | github.com/yersonargotev/packy/internal/pack | github.com/yersonargotev/packy/internal/readiness | github.com/yersonargotev/packy/internal/receipt) continue ;;
    esac
  fi
  if [[ "$ci" == false ]]; then
    case "$package" in
      github.com/yersonargotev/packy/internal/cli) continue ;;
    esac
  fi
  test_packages+=("$package")
done < <(go list ./...)

if [[ "$ci" == true ]]; then
  TIMEFORMAT="==> tests elapsed %3R s"
  time go test "${test_packages[@]}" &
  tests_pid=$!
  echo "==> race"
  TIMEFORMAT="==> race elapsed %3R s"
  time go test -race ./internal/lifecycle ./internal/pack ./internal/readiness ./internal/receipt &
  race_pid=$!
  tests_status=0
  race_status=0
  wait "$tests_pid" || tests_status=$?
  wait "$race_pid" || race_status=$?
  ((tests_status == 0 && race_status == 0))
else
  TIMEFORMAT="==> tests elapsed %3R s"
  time go test "${test_packages[@]}"
fi
