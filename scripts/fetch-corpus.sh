#!/usr/bin/env bash
# Downloads the public test corpora into the directory given as the first argument.
# Needs: curl, git, unzip, tar. About 48 GB when complete; finished parts are skipped.
set -uo pipefail

here=$(cd "$(dirname "$0")" && pwd)
root=${1:?usage: fetch-corpus.sh DIR [part...]}
shift
parts=("$@")
if [ ${#parts[@]} -eq 0 ]; then
  parts=(git jbig2 govdocs ccmain archive stress)
fi
mkdir -p "$root" && cd "$root" || exit 1
root=$PWD

s3=https://digitalcorpora.s3.amazonaws.com/corpora/files

fetch() { # url file
  [ -s "$2" ] || { curl -sfL --retry 5 -C - -o "$2.part" "$1" && mv "$2.part" "$2"; }
}

clone() { # url dir [sparse-path]
  [ -d "$2/.git" ] && return
  if [ -n "${3:-}" ]; then
    git clone -q --depth 1 --filter=blob:none --sparse "$1" "$2" && git -C "$2" sparse-checkout set "$3"
  else
    git clone -q --depth 1 "$1" "$2"
  fi
}

part_git() {
  clone https://github.com/mozilla/pdf.js pdfjs test/pdfs
  clone https://github.com/veraPDF/veraPDF-corpus verapdf
  clone https://github.com/qpdf/qpdf qpdf qpdf/qtest
  clone https://github.com/pdf-association/safedocs safedocs
  clone https://github.com/pdf-association/pdf20examples pdf20examples
  clone https://github.com/pdf-association/pdf-differences pdf-differences
  clone https://github.com/uclouvain/openjpeg-data openjpeg-data
  clone https://github.com/openpreserve/format-corpus format-corpus pdfCabinetOfHorrors
  clone https://github.com/pdfcpu/pdfcpu pdfcpu pkg/testdata
  clone https://github.com/apache/pdfbox pdfbox
  clone https://github.com/SerenityOS/serenity serenity Tests/LibGfx/test-inputs/jbig2
  clone https://gitlab.freedesktop.org/poppler/test poppler
}

part_jbig2() {
  mkdir -p jbig2-suite/pdf jbig2-suite/jbig2
  curl -sfL https://nico.github.io/jbig2-bench/ -o jbig2-suite/index.html
  grep -oE 'build/pdfs/[A-Za-z0-9_.-]+\.pdf' jbig2-suite/index.html | sort -u |
    while read -r p; do fetch "https://nico.github.io/jbig2-bench/$p" "jbig2-suite/pdf/${p##*/}"; done
  grep -oE 'build/jbig2/[A-Za-z0-9_.-]+\.jbig2' jbig2-suite/index.html | sort -u |
    while read -r p; do fetch "https://nico.github.io/jbig2-bench/$p" "jbig2-suite/jbig2/${p##*/}"; done
}

unpack_zip() { # url dir
  [ -e "$2/.done" ] && return
  mkdir -p "$2"
  fetch "$1" "$2.zip" && unzip -qoj "$2.zip" '*.pdf' -d "$2" && touch "$2/.done" && rm -f "$2.zip"
}

part_govdocs() {
  mkdir -p govdocs
  for n in 000 111 222 333 444 555 666 777; do
    unpack_zip "$s3/govdocs1/zipfiles/$n.zip" "govdocs/$n"
  done
}

part_ccmain() {
  mkdir -p ccmain
  for n in 0000 1111 2222 3333 4444 5555 6666 7777; do
    dir=$(printf '%d000-%d999' "${n:0:1}" "${n:0:1}")
    unpack_zip "$s3/CC-MAIN-2021-31-PDF-UNTRUNCATED/zipfiles/$dir/$n.zip" "ccmain/$n"
  done
}

part_archive() { # scanned books: JBIG2, JPX, and CCITT at scale
  mkdir -p archive
  while read -r id file; do
    fetch "https://archive.org/download/$id/$file" "archive/$file"
  done < "$here/archive-books.txt"
}

part_stress() { # PDF attachments of public bug trackers; some are malicious, so run readers sandboxed
  mkdir -p stress
  for n in 1 6 3 5 2 4; do
    [ -e "stress/batch$n/.done" ] && continue
    mkdir -p "stress/batch$n"
    fetch "https://labs.pdfa.org/stressful-corpus/pdfs_202011/batch$n.tgz" "stress/batch$n.tgz" &&
      tar xzf "stress/batch$n.tgz" -C "stress/batch$n" && touch "stress/batch$n/.done" && rm -f "stress/batch$n.tgz"
  done
}

for p in "${parts[@]}"; do
  echo "== $p"
  "part_$p"
  echo "== $p done ($(du -sh "$root" | cut -f1))"
done
