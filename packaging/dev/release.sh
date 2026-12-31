#!/usr/bin/env bash
# Rehearses the CI and release workflows before a push. Run it through
# "dev.sh release"; it needs the dev image. It works on a copy of the source,
# so it leaves dist/ and the working tree alone.
#
# What Podman on Linux cannot cover: the real Git Bash, signtool/mt, the
# approved WinLibs libwim.a, running Windows tests, and the macOS DMG.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/../.."

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
version=v0.0.0-betav0
mkdir -p "$work/src" "$work/bin"

untracked=$(git ls-files --others --exclude-standard)
if [[ -n "$untracked" ]]; then
  printf 'note: checked here, but missing on GitHub until added to Git:\n%s\n' "$untracked"
fi
git ls-files -z --cached --others --exclude-standard |
  while IFS= read -r -d '' file; do
    if [[ -e "$file" ]]; then printf '%s\0' "$file"; fi
  done | tar --null -T - -cf - | tar -xf - -C "$work/src"
cd "$work/src"
# The quality job compares generated files with the Git index.
git init --quiet
git add --all

# The image already holds the packages the workflows install, so sudo only
# checks that. A failure here means the Containerfile needs the package too.
cat >"$work/bin/sudo" <<'SHIM'
#!/usr/bin/env bash
set -euo pipefail
[[ "$1" = apt-get ]] || exec "$@"
[[ "$2" = install ]] || exit 0
for package in "${@:3}"; do
  [[ "$package" = -* ]] || dpkg -s "$package" >/dev/null
done
SHIM
# cygpath exists only in Git Bash; container paths need no conversion.
cat >"$work/bin/cygpath" <<'SHIM'
#!/usr/bin/env bash
printf '%s\n' "${!#}"
SHIM
chmod +x "$work/bin/sudo" "$work/bin/cygpath"
export PATH="$work/bin:$PATH"

# The result only proves that the Windows build compiles and links; its hash is
# not an approved one, so it must never be released.
build_windows_wimlib() {
  # shellcheck disable=SC1091
  source packaging/wimlib/lock.sh
  load_wimlib_lock packaging/wimlib/BUILD.lock
  packaging/wimlib/fetch.sh "$RUNNER_TEMP"
  tar --no-same-owner -xf "$RUNNER_TEMP/$WIMLIB_SOURCE" -C "$RUNNER_TEMP"
  (
    cd "$RUNNER_TEMP/wimlib-$WIMLIB_VERSION"
    ./configure --quiet --host=x86_64-w64-mingw32 "${WIMLIB_CONFIGURE_FLAGS[@]}"
    make --silent -j"$(nproc)" libwim.la
    install -D -m644 .libs/libwim.a "$RUNNER_TEMP/wimlib-windows/lib/libwim.a"
    install -D -m644 include/wimlib.h "$RUNNER_TEMP/wimlib-windows/include/wimlib.h"
  )
}

# go test -exec true compiles and links the tests without running them.
windows_go() {
  GOOS=windows GOARCH=amd64 CGO_ENABLED=1 CC=x86_64-w64-mingw32-gcc \
    CGO_CFLAGS="-I$RUNNER_TEMP/wimlib-windows/include" \
    CGO_LDFLAGS="-L$RUNNER_TEMP/wimlib-windows/lib" go "$@"
}

run_workflow="$work/bin/runworkflow"
go build -o "$run_workflow" ./packaging/dev/runworkflow

echo "== workflow syntax"
SHELLCHECK_OPTS=--severity=warning actionlint
ci_checks() {
  echo "== CI quality job"
  "$run_workflow" .github/workflows/ci.yml quality "$version"
  echo "== GUI tests"
  go test -race -tags "fyne ci" ./cmd/usbwriter
}

linux_release() {
  echo "== release: Linux job"
  "$run_workflow" .github/workflows/release.yml linux "$version"
}

windows_and_macos() {
  echo "== release: Windows cross-build"
  mkdir dist
  build_windows_wimlib
  windows_go test -exec true ./...
  windows_go test -exec true -tags "fyne ci" ./cmd/usbwriter
  windows_go test -exec true -tags wimlib ./internal/wim/...
  syso=cmd/usbwriter/goflasher_windows_amd64.syso
  x86_64-w64-mingw32-windres --target=pe-x86-64 -I packaging/windows packaging/windows/goflasher.rc -O coff -o "$syso"
  windows_go build -trimpath -tags fyne,no_emoji,wimlib -ldflags "-s -w -H=windowsgui" -o dist/GoFlasher.exe ./cmd/usbwriter
  rm "$syso"
  packaging/legal/links-wimlib.sh dist/GoFlasher.exe
  grep -qaF requireAdministrator dist/GoFlasher.exe
  echo "== release: Windows packaging"
  WIMLIB_COMPLIANCE_RECORD="$PWD/docs/legal/wimlib-1.14.5" \
    "$run_workflow" .github/workflows/release.yml windows "$version" \
    "Build portable ZIP and checksum" "Verify portable contents and secret exclusion"

  echo "== macOS source set (compile only)"
  CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go test -exec true ./...
  CGO_ENABLED=0 GOOS=darwin GOARCH=amd64 go test -exec true ./...
}

# The parts are independent, so they run at the same time, each in its own copy
# because the quality job regenerates files and both releases write dist/.
# Each log is printed whole once its part ends.
parts=(ci_checks linux_release windows_and_macos)
pids=()
for part in "${parts[@]}"; do
  mkdir -p "$work/$part/tmp"
  cp -a "$work/src" "$work/$part/src"
  (
    set -e
    cd "$work/$part/src"
    export RUNNER_TEMP="$work/$part/tmp"
    "$part"
  ) >"$work/$part.log" 2>&1 &
  pids+=("$!")
done
failed=()
for i in "${!parts[@]}"; do
  if ! wait "${pids[$i]}"; then failed+=("${parts[$i]}"); fi
  cat "$work/${parts[$i]}.log"
done
if [[ "${#failed[@]}" -ne 0 ]]; then
  echo "Release rehearsal FAILED: ${failed[*]}" >&2
  exit 1
fi
echo "Release rehearsal passed."
