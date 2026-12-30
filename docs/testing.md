# Testing

How it was checked that the library is right, what that found, and what is not covered.
Commands named here are in `bench/`, corpora in [research.md](research.md#5-corpora).

## 1. Tests in the repository

`go test ./...` needs nothing but Go. There are tests where a mistake would lose data, open a hole, or break the contract
of the package. Plain wiring has none.

| what | against what |
|---|---|
| DEFLATE decoder and encoders | Go's standard library, with data of all kinds, limits, and streams that break off; code lengths for 20,000 sets of frequencies against the rules of the format |
| CCITT | four files written by libtiff; 3000 random images from an encoder in the test, as they are and damaged; the way that skips pixels, in Go, with AVX2, and with AVX-512, against the one that does not; Group 3 rows with codes and zeros between them in every arrangement, under right and wrong parameters |
| arithmetic decoder | the test sequence of T.88 annex H, and a decoder that follows the flow charts of the standard word by word, stuffed bits included |
| JBIG2 | 116 files of the SerenityOS suite, which must all give the same image; the fast generic decoder, for one image and for 16 in step, against one that goes pixel by pixel, and so the one for refinement; images that end, stop, or fail while others go on |
| JPEG 2000 | 57 files of the conformance suite T.803 if they are there; every kernel in assembly against its version in Go; 16 random code-blocks of all shapes, styles, and lengths in step against one by one; several readers of an image against one |
| JPEG encoder | Go's standard library reads what was written, at most 3 levels off with the finest tables; strips joined in any division give the same bytes; codes written 64 at a time against those written in pairs, with coefficients of every size |
| Brotli | files with every kind of block, and a digest of the built-in dictionary |
| LZW, ASCII85, hexadecimal, run lengths | encoders in the test |
| AES in CBC mode, RC4 | the standard library, for all lengths up to 1500 and 3000 bytes |
| whole documents | what stays and what goes; every conversion; values that are not well-formed; eight page trees and tables that are damaged; one that would unpack to 2^40 pages; a document encrypted in the seven ways that qpdf knows; and that `File` leaves the old file alone if it fails |

Everything with assembly is run at each level that the machine has, and again with `-tags purego`. The Mac used for development has an ARM processor, so
that covers the versions in Go on another architecture, there also with the race detector.

### Other processors

`scripts/test-cpus.sh` runs all tests on processors that QEMU emulates: one with AVX2 but without AVX-512 (Haswell), one without either (Nehalem), one that has AES for vectors but not AVX-512, like
some of Intel's, and one with the other byte order (IBM z). All tests pass there.

Its first run found two mistakes. The code for AVX2 that lists the changes of a fax image had one instruction of AVX-512, so that every such image crashed the program on older processors. And DEFLATE was decoded
wrongly with the other byte order. Neither can show on a machine that has everything, also not with AVX-512 switched off by a variable, as was done before.

### Memory

`internal/guard` places data so that it ends right before a page that cannot be accessed, and what begins behind another one. A read or write
outside of a buffer then crashes the test. All kernels in assembly are tested that way.

### Pointers and data races

All tests also pass with Go's race detector, on both architectures. So did 460 real documents, with one, two, and eight goroutines for each: 169 with JBIG2, 97 with JPEG 2000, 45 with CCITT, 31 with LZW, 83 encrypted, and 100 with annotations.

The detector switches on Go's check of pointer arithmetic, too, and that found one more mistake, late. When nothing was left to look up, the match search of the DEFLATE encoder formed a pointer to the byte behind its input. It
never read there, so no inaccessible page could show it. But a program built with `-race` ended at that point, and that is how others would have met it: in their own tests. Without the check it did no harm in
27 million calls under constant garbage collection.

The 460 documents had not shown it, because data from documents lies in larger buffers. So there was another run with the check on, for which every buffer, and the input of every decoder and encoder, ends where its memory ends. The old code
fails there within the first directory. Now all 47,525 documents pass and give the same bytes as ever.

### A file with a password

`testdata/encrypted` was made with qpdf 12.4.3 (`--static-id`), with the passwords `schlüssel` for the user and `owner` for
the owner.

## 2. Fuzzing

Go's own fuzzer, with real files of every kind to start from. For whole documents a run fails if there is a caught panic, if the result
is not a sound document (each entry of the table and each length has to be right to the byte), if three goroutines give something else than one, or if flattening the result again does not
keep all pages and end in a fixed form. The decoders are compared with a second implementation where there is one: with Go's
library for DEFLATE, with a decoder that follows the standard step by step for arithmetic code, with the way that makes pixels for fax images.

Million runs with the code as it is now. None failed:

| | with assembly, on the machine of the benchmarks | in Go, on an Apple M3 |
|---|---|---|
| whole documents | 9.3 | 95.2 |
| DEFLATE decoder | 78.9 | 55.4 |
| DEFLATE encoders | 33.7 | 17.0 |
| CCITT | 44.4 | 92.5 |
| arithmetic decoder | 76.2 | 61.8 |
| JBIG2 | 8.7 | 29.7 |
| JPEG 2000 | 14.3 | 117.6 |
| Brotli, which is only in Go | 63.6 | 41.1 |

Versions before that had about 200 million more. Four files for JPEG 2000 that made them fail or run for minutes are part of `go test` now.

What no other test had found:

* **Endless progressions in JPEG 2000.** If the headers of packets are elsewhere in the file, empty packets cost nothing. A file of
  200 bytes could keep the decoder busy for hours. Now there is a budget for going over packets.
* **Resolution levels without columns.** The vector code took the address of the first sample of an empty row. That mistake was made twice, in
  two kernels, and the second one came after the fuzzing of the first. So: fuzz after the last change.
* **A segment of arithmetic code that starts with 0xFF 0x80.** That leads to a state which the flow charts of the standard do not expect. Go and
  assembly went on differently.
* **JBIG2 regions of enormous height without data.** Work that uses up no input is limited now.
* **A minute for 371 bytes.** A JPEG 2000 image with 65,535 tiles of one pixel, 32 components, and 32 levels passed the limit, which counted samples. But setting up a resolution of a tile takes as long as
  256 samples. Now that counts, and so do the rows of each tile ([experiments.md](experiments.md#77-work-that-the-limit-did-not-count)).
* **A last tile-part of 12 bytes** whose header ends with what reads like the end of the image. The document failed with a caught panic. 58 million runs had not found it, and then four minutes did.

The fuzzer seemed to hang at times: by default it spends a minute on making each interesting input smaller. `-fuzzminimizetime 1x` avoids that. With `1s` its
processes are stopped and started again all the time, and half as many new inputs are found.

## 3. Conformance and other decoders

* **JPEG 2000**: of the files of T.803, 45 decode to the same samples as the reference images, 11 differ by at most 1, and one is not supported because
  it has 257 components. Of the 34,680 different streams in the corpora all but four are the same as from OpenJPEG 2.5.4 or differ by 1. The
  four have 16 bits and the 9-7 transform. They differ by up to 3, because OpenJPEG's constant for 2/K is not exact. 5 streams are decoded
  only here, and about 636 by neither.
* **JBIG2**: all files of the suite, the way they are and embedded in PDF, compared with MuPDF and jbig2dec where those support them.
* **CCITT**: 474 documents with 9542 pages look the same in MuPDF as before the decoder was rewritten to skip pixels, and 2243 pages in Poppler.
* **Brotli**: 31,500 streams made with ten settings of the reference encoder.
* **Same results everywhere**: the 34,680 JPEG 2000 streams, in two output formats, were decoded by one reader, by 8 readers in slabs of 8 rows in random
  order, by 3 readers in slabs of 32 rows, and by the pure Go version with 4 readers. The digests are the same.

## 4. Whole documents

`bench/corpus` flattens files, has qpdf check the result, and compares pages with other renderers. Those programs read
files from unknown sources, so they run in bubblewrap without network, home directory, or a place to write.

### Every document of the corpora

All 47,524 PDF files of the corpora, 38.9 GB, with the code as it is now:

| | documents |
|---|---|
| flattened | 47,108 |
| refused: no pages | 168 |
| refused: password needed | 158 |
| refused: not a PDF | 78 |
| refused: encrypted for certificates or in an unknown way | 12 |

* Each was flattened by one, by two, and by five goroutines, with the same bytes each time. No input file was changed, and there was no caught panic.
* 1087 were so damaged that a new table of their objects had to be made by scanning them. 1307 were decrypted.
* qpdf finds no fault with any result whose input it accepts. It complains about 636 results and about the inputs of the same 636: damaged Flate and JPEG data, mistakes in the content of pages, and dictionaries with the same key twice, all of which are passed on as they are.
* @@REFUSED@@

### Pages before and after

Each page is drawn from the input and from the result, by the same program at 40 dpi, and the two are compared. A pixel differs if one of its colors is off by more than 8 of 255. A page with more than 0.2% of such
pixels is looked at.

@@RENDERRUN@@

Every group of differences was looked at, with the original and the result side by side in all three programs. What is left has one of these reasons:

* **Screen and paper.** `pdftoppm` draws what the screen shows, and the result is what prints. Of the 137 documents of the small corpora that differ much in Poppler alone, only 52 still do with
  `Options.Screen`.
* **Things that a program adds by itself.** MuPDF draws a "SIGN" mark into signature fields without an appearance. Fields and shapes without an appearance look a bit different in each program, and the result has the look that this library
  gives them.
* **Scaling.** At 40 dpi images are made much smaller, and MuPDF does that differently for JPEG 2000 and JBIG2 than for Flate and JPEG.
* **Images that a program cannot decode** but this library can: extended templates of JBIG2 in Poppler, damaged or oddly separated fax rows in all three.
* **Damaged files** in which the programs find other pages or objects than this library, and other ones than each other. In 118 documents of the large corpora a program has another number of pages or another size for the input than for the
  result. In none of them does the result have fewer pages than qpdf lists, apart from one document that is there twice, with 515 of 516: the last page stands inside the data of a stream.
* **Documents made by fuzzers**, with numbers beyond 2^32 and fonts of random bytes.

### What looking at pages found

Flattened files had passed qpdf and all tests by then. The comparison had run before, too, but on a sample of the large corpora, and not every page that it flagged had been looked at. Looking at all of them brought these mistakes, all fixed:

| what was wrong | documents that changed |
|---|---|
| after a clip by the even-odd rule, MuPDF dropped the next annotation; each form is followed by an empty clip now | 3028, of which four look different |
| page trees with nodes that are named twice, tables that miss pages, trees overwritten by a page | 52: 13 have more pages, 6 had failed with "no pages", and 2 turned out to be encrypted |
| check boxes and buttons with an empty appearance or one without a bounding box, in documents that want new ones | 33 |
| streams without an end, which hid the objects behind them | 31, of which 7 had failed with "no pages" |
| strings in hexadecimal with other characters in between, which readers understand in different ways | 11 |
| leftovers of a longer file behind a shorter one | 5 |
| a resource dictionary that is at the same time a node of the page tree or a content stream: fonts and images were gone | 4 (617 others lost entries that mean nothing in such a dictionary) |
| fax rows that are separated in another way than the parameters say | 3 |
| content that shows only while a layer is off, on scans with a second version of the text | 3 |
| `Decode` for a JPEG 2000 image with a palette inside | 2 |
| gray JPEG 2000 images with an unnamed second component, which is opacity | 2 |
| AES keys of 256 bits in name only | 1 |

The numbers come from flattening all 47525 documents once with each version. The two corrections of limits and of tile-parts in JPEG 2000, which fuzzing had asked for, changed none.

Three things that this taught: a sample does not find what is in 3 of 47,524 documents. A difference is only explained once the two pictures have been seen. And a program that agrees with the result proves nothing if
it shares the mistake, so the original was always looked at in all three.

### One file that covers all fax parameters

GHOSTSCRIPT-702896-2.pdf of the stress corpus has the same page 24 times, with its Group 3 rows separated in six ways and four combinations of the parameters `EndOfLine` and `EncodedByteAlign`. Pages that look right:

| Poppler | MuPDF | Ghostscript | this library before | now |
|---|---|---|---|---|
| 12 | 14 | 12 | 12 | 24 |

### Files beyond 4 GiB

A document of 5.45 GB, 13 images of 400 MB with object offsets beyond 2^32, comes out with all data and offsets right, through `File` and through standard input and output.

### Every buffer beside forbidden memory

For one run, every buffer from the library's pools, every row of JPEG 2000 coefficients, and every JBIG2 bitmap was replaced by memory of its own that is full of 0xA5 and ends right before a page that cannot be accessed. All 47,525
documents came out the same to the byte, and nothing crashed. So no code reads or writes behind these buffers, and none uses memory that it has not written. (138 documents had to run in a
process of their own, because the kernel allows no more than 1,048,576 mappings.)

### Flattening twice

A result that is flattened again must stay the same, because nothing is left to change. That holds for 46,907 of 47,102 documents, compared object by object. In 194 of the others something is
missing in the input. It is written as `null`, and the second pass drops the entry. The last one has a space more in an array.

### Comparison across versions

After each change, results were compared with those of the version before, by their bytes where the change should have none, otherwise object by object with all streams
decoded: 6630 documents. That found, for example, a wrong last bit in some JPEG files, which no viewer
shows and no test had covered. For the corrections in the table above, the results of all 47,524 documents were compared, so that each only changed what it was meant to.

## 5. What is not covered

* **AES-GCM** (ISO/TS 32003) follows the text of the specification. No file from another program was found to test with.
* **Windows** compiles and is checked by `go vet`, but nothing was run there. 32-bit platforms do not compile.
* **Intel processors** were not at hand. What the code does there was checked with emulated ones, how fast it is was not measured.
* **Microsoft Print to PDF** was not run for comparison.
* **What Acrobat shows** is known only from the standard and from files that Acrobat made.
