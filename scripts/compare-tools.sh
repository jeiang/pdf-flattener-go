#!/usr/bin/env bash
# Times other PDF software against pdfflatten on the documents of docs/data/tools-*.txt, one
# process for each document, on one core, results in memory. Run it in the shell that
# `nix develop .#verify` opens, on a machine that does nothing else.
#
# Prints class, tool, seconds, seconds in user mode and in the kernel, documents that failed,
# MB written, and the most MB of memory that a process held: the median and the largest. The
# other programs run without network and can write only their results.
set -uo pipefail

usage="usage: compare-tools.sh CORPORA [class...]"
repo=$(cd "$(dirname "$0")/.." && pwd)
corpora=$(realpath "${1:?$usage}")
shift
classes=("$@")
[ ${#classes[@]} -gt 0 ] || classes=(small text photos lzw ccitt jbig2 jpx)
work=$(mktemp -d /dev/shm/tools.XXXX)
trap 'rm -rf "$work"' EXIT
(cd "$repo" && go build -o "$work/pdfflatten" ./cmd/pdfflatten) || exit 1

cat > "$work/loop.sh" << 'EOF'
#!/usr/bin/env bash
# loop.sh TOOL LIST DIR
failed=0
one() {
  case $1 in
    pdfflatten) "$3/pdfflatten" "$2" "$3/out.pdf" ;;
    qpdf) qpdf --warning-exit-0 --flatten-annotations=print --generate-appearances --object-streams=disable --remove-info --remove-metadata "$2" "$3/out.pdf" ;;
    mutool-clean) mutool clean -gggg -z "$2" "$3/out.pdf" ;;
    mutool-convert) mutool convert -F pdf -o "$3/out.pdf" "$2" ;;
    pdftocairo) pdftocairo -pdf "$2" "$3/out.pdf" ;;
    pdfcpu) pdfcpu optimize -c disable "$2" "$3/out.pdf" ;;
    ghostscript) gs -q -dSAFER -dBATCH -dNOPAUSE -dPrinted -sDEVICE=pdfwrite -dCompatibilityLevel=1.7 -dMonoImageFilter=/FlateEncode -dPassThroughJPXImages=false \
      -dDownsampleMonoImages=false -dDownsampleGrayImages=false -dDownsampleColorImages=false -sOutputFile="$3/out.pdf" "$2" ;;
  esac
}
export -f one
export TIMEFORMAT='%R %U %S'
bytes=0
rm -f "$3/peaks"
time while read -r f; do
  rm -f "$3/out.pdf"
  command time -q -a -o "$3/peaks" -f %M timeout 120 bash -c 'one "$@"' _ "$1" "$f" "$3" > /dev/null 2>&1 || failed=$((failed + 1))
  [ -e "$3/out.pdf" ] && bytes=$((bytes + $(stat -c %s "$3/out.pdf")))
done < "$2"
mapfile -t kb < <(sort -n "$3/peaks")
echo "$failed $((bytes / 1000000)) $((kb[${#kb[@]} / 2] / 1024)) $((kb[-1] / 1024))" >&2
EOF

cd "$corpora" || exit 1
for class in "${classes[@]}"; do
  list=$repo/docs/data/tools-$class.txt
  xargs cat < "$list" > /dev/null
  for tool in none pdfflatten "pdfflatten all cores" qpdf mutool-clean mutool-convert pdftocairo pdfcpu ghostscript; do
    cores=1
    [[ $tool == *cores ]] && cores=0-$(($(nproc) - 1))
    line=$(taskset -c "$cores" bwrap --ro-bind / / --dev /dev --proc /proc --tmpfs /tmp --bind "$work" "$work" --setenv HOME /tmp --setenv TMPDIR /tmp --setenv TEMP /tmp \
      --unshare-all --die-with-parent bash "$work/loop.sh" "${tool%% *}" "$list" "$work" 2>&1 | tr '\n' ' ')
    printf '%s\t%s\t%s\n' "$class" "$tool" "$line"
  done
done
