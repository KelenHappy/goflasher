#!/usr/bin/env bash
# Runs a task from tasks.sh, or any command, in the reusable Podman image, on
# Linux, macOS, or Git Bash. Without arguments it runs every check and build.
#   packaging/dev/dev.sh [check|test|race|gui|build-linux|build-windows|all|release]
# "release" rehearses the CI and release workflows; run it before pushing.
#   packaging/dev/dev.sh run COMMAND [ARG...]
#   packaging/dev/dev.sh shell
set -euo pipefail
if ! command -v podman >/dev/null; then
  echo "podman is not installed (Fedora: sudo dnf install podman; Debian/Ubuntu: sudo apt install podman)" >&2
  exit 69
fi
here=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
root=$(cd "$here/../.." && pwd)
# Git Bash would otherwise rewrite the container-side /src paths.
if command -v cygpath >/dev/null; then
  export MSYS2_ARG_CONV_EXCL='*' MSYS_NO_PATHCONV=1
  here=$(cygpath -m "$here") root=$(cygpath -m "$root")
fi
go_version=$(sed -n 's/^go \([0-9.]*\).*/\1/p' "$root/go.mod")
image="localhost/goflasher-dev:go$go_version"
# Every layer is cached, so this is a no-op unless the toolchain changed.
podman build --quiet --build-arg "GO_VERSION=$go_version" --tag "$image" --file "$here/Containerfile" "$here" >/dev/null

interactive=()
case "${1:-all}" in
  shell) interactive=(-it); command=(bash) ;;
  run) shift; command=("$@") ;;
  *) command=(bash packaging/dev/tasks.sh "${@:-all}") ;;
esac
# No --privileged and no device passthrough: containers never see USB media.
exec podman run --rm "${interactive[@]}" --security-opt label=disable \
  --volume "$root:/src" \
  --volume goflasher-gomod:/go/pkg/mod \
  --volume goflasher-gocache:/cache/go-build \
  "$image" "${command[@]}"
