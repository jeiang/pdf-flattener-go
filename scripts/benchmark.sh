#!/usr/bin/env bash
# Measures what docs/benchmarks.md says about this library alone. Needs Linux, systemd, Go, perf, GNU
# time, the corpora of fetch-corpus.sh, 15 GB in /dev/shm, and a machine that does nothing else.
set -euo pipefail

usage="usage: benchmark.sh CORPORA OUT [part...]"
repo=$(cd "$(dirname "$0")/.." && pwd)
corpora=$(realpath "${1:?$usage}")
mkdir -p "${2:?$usage}"
out=$(realpath "$2")
shift 2
parts=("$@")
if [ ${#parts[@]} -eq 0 ]; then
  parts=(corpora cores alone lists files counters memory profile peaks limits)
fi
lists=$repo/docs/data
speed=$out/speed
n=$(nproc)
(cd "$repo" && go build -o "$speed" ./bench/speed && go build -tags purego -o "$speed-go" ./bench/speed)
cd "$corpora"

title() { printf '\n## %s\n' "$*"; }

run() {
  title "${@##*/}"
  "$@"
}

part_corpora() {
  run "$speed" -n 8 -j "$n" -workers "$n" govdocs
  run "$speed" -n 3 -j "$n" -workers "$n" ccmain
  run "$speed-go" -n 3 -j "$n" -workers "$n" govdocs
  run "$speed-go" -n 1 -j "$n" -workers "$n" ccmain
}

part_cores() {
  for k in 1 2 4 6 8; do
    run taskset -c 0-$((k - 1)) "$speed" -n 3 -j $k -workers $k govdocs
    run taskset -c 0-$((k - 1)) "$speed" -n 1 -j $k -workers $k ccmain
  done
}

part_alone() { # one document at a time
  for w in 1 "$n"; do
    run "$speed" -n 3 -j 1 -workers "$w" govdocs
    run "$speed" -n 3 -j 1 -workers "$w" ccmain/0000
  done
}

part_lists() { # documents that need no conversion, and small ones
  for list in unconverted small; do
    run taskset -c 1 "$speed" -n 100 -j 1 -workers 1 -list "$lists/govdocs-$list.txt"
    run "$speed" -n 100 -j "$n" -workers 1 -list "$lists/govdocs-$list.txt"
  done
}

part_files() { # from file to file, and what remains of that if the results are ready
  for dir in /dev/shm/flattened "$out/flattened"; do
    mkdir -p "$dir"
    for floor in "" -floor; do
      run taskset -c 1 "$speed" $floor -n 20 -j 1 -workers 1 -out "$dir" -list "$lists/govdocs-small.txt"
      run "$speed" $floor -n 5 -j "$n" -workers "$n" -out "$dir" govdocs
    done
    rm -r "$dir"
  done
}

part_counters() { # AMD Zen 4
  for corpus in govdocs ccmain; do
    run perf stat -e cycles:u,instructions:u,ex_ret_ops:u,de_src_op_disp.all:u \
      "$speed" -n 3 -j "$n" -workers "$n" $corpus 2>&1
    run perf stat -e cycles:u,de_no_dispatch_per_slot.no_ops_from_frontend:u,de_no_dispatch_per_slot.backend_stalls:u,ex_no_retire.load_not_complete:u,ex_no_retire.not_complete:u \
      "$speed" -n 3 -j "$n" -workers "$n" $corpus 2>&1
    run perf stat -e cycles:u,ex_ret_brn:u,ex_ret_brn_misp:u,ls_any_fills_from_sys.dram_io_all:u,ls_any_fills_from_sys.local_ccx:u,ls_any_fills_from_sys.local_l2:u \
      "$speed" -n 3 -j "$n" -workers "$n" $corpus 2>&1
    run perf stat -e cycles:u,ls_l1_d_tlb_miss.all:u,ls_l1_d_tlb_miss.all_l2_miss:u \
      "$speed" -n 3 -j "$n" -workers "$n" $corpus 2>&1
  done
}

part_memory() { # what the fills from memory in part_counters compare to
  (cd "$repo" && run go run ./bench/memory)
}

part_profile() {
  for corpus in govdocs ccmain; do
    run "$speed" -n 3 -j "$n" -workers "$n" -cpuprofile "$out/$corpus.prof" $corpus
    go tool pprof -top -nodecount 60 "$speed" "$out/$corpus.prof"
  done
}

part_peaks() { # the most memory that the command holds for each document
  local w f
  (cd "$repo" && go build -o "$out/pdfflatten" ./cmd/pdfflatten)
  for w in 1 2 "$n"; do
    rm -f "$out/peaks-$w.tsv"
    for f in ccmain/*/*.pdf govdocs/*/*.pdf; do
      command time -q -a -o "$out/peaks-$w.tsv" -f "%M	%x	$(stat -c %s "$f")	$f" \
        "$out/pdfflatten" -workers "$w" "$f" /dev/shm/peaks.pdf >/dev/null 2>&1 || true
    done
    rm /dev/shm/peaks.pdf
    # The pages of a mapped input count, but the system can take them back.
    awk -F'\t' -v OFS='\t' '$2 == 0 { print $1 - ($3 < 2 ^ 20 ? 0 : $3 / 1024), $1, $4 }' "$out/peaks-$w.tsv" |
      sort -rn >"$out/own-$w.tsv"
    title "$w goroutines: place, KB without the input, KB with it, document: the first 20 and every hundredth"
    awk -v OFS='\t' 'NR <= 20 || NR % 100 == 0 { print NR, $0 } END { print NR " documents" }' "$out/own-$w.tsv"
  done
}

part_limits() { # after peaks: how many of the 200 that hold most fail with so little in a control group
  local w mb f failed
  for w in 1 2 "$n"; do
    for mb in 64 96 128 192 256; do
      failed=0
      while read -r f; do
        systemd-run --user --scope -q -p "MemoryMax=${mb}M" -p MemorySwapMax=0 \
          "$out/pdfflatten" -workers "$w" "$f" "$out/limited.pdf" </dev/null >/dev/null 2>&1 || failed=$((failed + 1))
      done < <(head -200 "$out/own-$n.tsv" | cut -f3)
      echo "$w goroutines, $mb MB: $failed of 200 fail"
    done
  done
  rm -f "$out/limited.pdf" "$out"/.flatten-* # those who were killed leave the latter
}

for part in "${parts[@]}"; do
  "part_$part" | tee "$out/$part.txt"
done
