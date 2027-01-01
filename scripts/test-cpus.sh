#!/usr/bin/env bash
# Runs the tests on emulated processors that lack what newer ones have: AVX-512, any AVX, or
# only AVX-512 but not AES on vectors, and on one with the other byte order. Assembly that
# needs more than it asks for ends there with an illegal instruction.
# Needs Linux and qemu-user, and takes a few minutes.
set -euo pipefail

cd "$(dirname "$0")/.."
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
failed=0

emulate() { # GOARCH emulator [option...]
  local arch=$1 package name
  shift
  for package in $(go list -f '{{if .TestGoFiles}}{{.Dir}}{{end}}' . ./internal/...); do
    name=$(basename "$package")
    [ -e "$work/$arch-$name" ] || GOARCH=$arch go test -vet=off -c -o "$work/$arch-$name" "$package"
    printf '%-24s %-12s ' "$*" "$name"
    if (cd "$package" && "$@" "$work/$arch-$name" -test.run Test >"$work/log" 2>&1); then
      echo PASS
    else
      failed=1
      echo FAIL
      cat "$work/log"
    fi
  done
}

emulate amd64 qemu-x86_64 -cpu Haswell
emulate amd64 qemu-x86_64 -cpu Nehalem
emulate amd64 qemu-x86_64 -cpu max
emulate s390x qemu-s390x
exit "$failed"
