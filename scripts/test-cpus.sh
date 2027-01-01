#!/usr/bin/env bash
# Runs the tests on emulated processors that lack what newer ones have: AVX-512 (Haswell), any AVX
# (Nehalem), or only AVX-512 but not AES on vectors (max), and on one with the other byte order
# (s390x). Assembly that needs more than it asks for ends there with an illegal instruction.
# Takes some of these names, or none for all. Needs Linux, qemu-user, and a few minutes for each.
set -euo pipefail

cd "$(dirname "$0")/.."
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
[ $# -gt 0 ] || set -- Haswell Nehalem max s390x
failed=0

for processor; do
  case $processor in
    s390x) arch=s390x emulator=(qemu-s390x) ;;
    *) arch=amd64 emulator=(qemu-x86_64 -cpu "$processor") ;;
  esac
  for package in $(go list -f '{{if .TestGoFiles}}{{.Dir}}{{end}}' . ./internal/...); do
    name=$(basename "$package")
    [ -e "$work/$arch-$name" ] || GOARCH=$arch go test -vet=off -tags emulated -c -o "$work/$arch-$name" "$package"
    printf '%-8s %-18s ' "$processor" "$name"
    if (cd "$package" && "${emulator[@]}" "$work/$arch-$name" -test.run Test >"$work/log" 2>&1); then
      echo PASS
    else
      failed=1
      echo FAIL
      cat "$work/log"
    fi
  done
done
exit "$failed"
