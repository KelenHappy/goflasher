#!/usr/bin/env bash
# Development tasks, run inside the image by dev.sh or dev.ps1. They mirror the
# commands in .github/workflows; outputs go to dist/, which Git ignores.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/../.."

check() {
  local file unformatted=0
  # A Windows checkout may hold CRLF files, which gofmt alone would reject.
  while IFS= read -r -d '' file; do
    [[ -f "$file" ]] || continue
    if [[ -n "$(tr -d '\r' <"$file" | gofmt -l)" ]]; then
      echo "gofmt required for: $file" >&2
      unformatted=1
    fi
  done < <(git ls-files -z --cached --others --exclude-standard '*.go')
  [[ "$unformatted" = 0 ]]
  go vet ./...
  go vet -tags fyne,no_emoji ./cmd/usbwriter
  git ls-files -z --cached --others --exclude-standard '*.sh' | xargs -0 shellcheck
}

unit_tests() { go test ./...; }
race_tests() { go test -race ./...; }
gui_tests() { go test -race -tags "fyne ci" ./cmd/usbwriter; }

build_linux() {
  mkdir -p dist
  go build -trimpath -tags fyne,no_emoji -ldflags "-s -w" -o dist/goflasher ./cmd/usbwriter
  go build -trimpath -ldflags "-s -w" -o dist/goflasher-helper ./cmd/goflasher-helper
}

# build_windows embeds the UAC manifest as the release job does. The result is
# unsigned and omits wimlib, so it cannot build Windows installer media.
build_windows() (
  mkdir -p dist
  syso=cmd/usbwriter/goflasher_windows_amd64.syso
  trap 'rm -f "$syso"' EXIT
  x86_64-w64-mingw32-windres --target=pe-x86-64 -I packaging/windows packaging/windows/goflasher.rc -O coff -o "$syso"
  GOOS=windows GOARCH=amd64 CGO_ENABLED=1 CC=x86_64-w64-mingw32-gcc \
    go build -trimpath -tags fyne,no_emoji -ldflags "-s -w -H=windowsgui" -o dist/GoFlasher.exe ./cmd/usbwriter
)

for task in "${@:-all}"; do
  echo "== $task"
  case "$task" in
    check) check ;;
    test) unit_tests ;;
    race) race_tests ;;
    gui) gui_tests ;;
    build-linux) build_linux ;;
    build-windows) build_windows ;;
    release) packaging/dev/release.sh ;;
    all) check; race_tests; gui_tests; build_linux; build_windows ;;
    *) echo "unknown task: $task (check, test, race, gui, build-linux, build-windows, all, release)" >&2; exit 64 ;;
  esac
done
