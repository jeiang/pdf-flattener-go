# Testing

How it was checked that the library is right, what that found, and what is not covered. Commands
named here are in `bench/`, corpora in [research.md](research.md#5-corpora).

The runs of section 4 took hours and were made with `8c9d616`, the version whose speed is in
[benchmarks.md](benchmarks.md). What came after it changes the results of 33 of all 47,525
documents: 31 are the subject of [section 5](#5-what-a-review-found), and in two a number has its
17th digit right now. Tests, race detector, fuzzing, and the searches of
[section 6](#6-documents-made-to-do-harm) were repeated with `84848db`, the last commit that changes
code.

## 1. Tests in the repository

`go test ./...` needs nothing but Go. There are tests where a mistake would lose data, open a hole,
or break the contract of the package. Plain wiring has none.

| what                                   | against what                                                                                                                                                                                                                                                                                                                                                                                          |
| -------------------------------------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| DEFLATE decoder and encoders           | Go's standard library, with data of all kinds, limits, and streams that break off; code lengths for 20,000 sets of frequencies against the rules of the format                                                                                                                                                                                                                                        |
| CCITT                                  | four files written by libtiff; 3000 random images from an encoder in the test, as they are and damaged; the way that skips pixels, in Go, with AVX2, and with AVX-512, against the one that does not; Group 3 rows with codes and zeros between them in every arrangement, under right and wrong parameters                                                                                           |
| arithmetic decoder                     | the test sequence of T.88 annex H, and a decoder that follows the flow charts of the standard word by word, stuffed bits included                                                                                                                                                                                                                                                                     |
| JBIG2                                  | 116 files of the SerenityOS suite, which must all give the same image; the fast generic decoder, for one image and for 16 in step, against one that goes pixel by pixel, and so the one for refinement; images that end, stop, or fail while others go on; several goroutines at once                                                                                                                 |
| JPEG 2000                              | 20 files of the conformance suite T.803; every kernel in assembly against its version in Go; 16 random code-blocks of all shapes, styles, and lengths in step against one by one; several readers of an image against one                                                                                                                                                                             |
| JPEG encoder                           | Go's standard library reads what was written, at most 3 levels off with the finest tables; strips joined in any division give the same bytes; codes written 64 at a time against those written in pairs, with coefficients of every size                                                                                                                                                              |
| Brotli                                 | files with every kind of block, and a digest of the built-in dictionary                                                                                                                                                                                                                                                                                                                               |
| LZW, ASCII85, hexadecimal, run lengths | encoders in the test                                                                                                                                                                                                                                                                                                                                                                                  |
| AES in CBC mode, RC4                   | the standard library, for all lengths up to 1500 and 3000 bytes                                                                                                                                                                                                                                                                                                                                       |
| whole documents                        | what stays and what goes; every conversion; values that are not well-formed; eight page trees and tables that are damaged; one that would unpack to 2^40 pages; a document encrypted in the seven ways that qpdf knows; that `File` leaves the old file alone if it fails; 19 small documents that each ask for too much in another way; and one in which each reference leads to each object in turn |

Everything with assembly is run at each level that the machine has, and again with `-tags purego`.
The Mac used for development has an ARM processor, so that covers the versions in Go on another
architecture, there also with the race detector.

Would a test notice if a limit were gone? 19 places count what a document asks for
([section 6](#6-documents-made-to-do-harm)). Each was removed in turn, and 17 times a test failed.
The first try had been sobering: 3 of 17. The two that no test notices are the second of two counts
for object streams, and the one for what JPEG 2000 images become, which would take images too large
for a test that always runs.

`TestVariants` runs only when it is given a directory of documents. It is the program for the
searches of section 6:

```sh
go test -run TestVariants -v -timeout 0 . -variants corpus -kind loops -each 40 -artifacts -outputdir found
```

### Other processors

`scripts/test-cpus.sh` runs all tests on processors that QEMU emulates: one with AVX2 but without
AVX-512 (Haswell), one without either (Nehalem), one that has AES for vectors but not AVX-512, like
some of Intel's, and one with the other byte order (IBM z). All tests pass there.

Its first run found two mistakes. The code for AVX2 that lists the changes of a fax image had one
instruction of AVX-512, so that every such image crashed the program on older processors. And
DEFLATE was decoded wrongly with the other byte order. Neither can show on a machine that has
everything, also not with AVX-512 switched off by a variable, as was done before.

### Memory

`internal/guard` places data so that it ends right before a page that cannot be accessed, and what
begins behind another one. A read or write outside of a buffer then crashes the test. All kernels in
assembly are tested that way.

### Pointers and data races

All tests also pass with Go's race detector, on both architectures. So did 460 real documents, with
one, two, and eight goroutines for each: 169 with JBIG2, 97 with JPEG 2000, 45 with CCITT, 31 with
LZW, 83 encrypted, and 100 with annotations.

That was not enough. A later run took all 44,816 files up to 3 MB, with a build that gives several
goroutines even to files of 2 KB, which otherwise get one. It found that the decoder for 16 JBIG2
images went back to its pool before its last cleanup. Another goroutine that took it in that moment
lost its images, and its document failed. Without the detector, 9 of 210 million calls crashed that
way with 32 goroutines, and none of 1,750 million since. The last version has passed six such runs,
with 2, 4, 8, and 16 goroutines, for paper and for the screen, with a low limit, and with files up
to 100 MB. All of them give the same bytes as one goroutine.

The detector switches on Go's check of pointer arithmetic, too, and that found one more mistake.
When nothing was left to look up, the match search of the DEFLATE encoder formed a pointer to the
byte behind its input. It never read there, so no inaccessible page could show it. But a program
built with `-race` ended at that point, and that is how others would have met it: in their own
tests. Without the check it did no harm in 27 million calls under constant garbage collection.

The 460 documents had not shown it, because data from documents lies in larger buffers. So there was
another run with the check on, for which every buffer, and the input of every decoder and encoder,
ends where its memory ends. The old code fails there within the first directory. Now all 47,525
documents pass, with assembly and without, and give the same bytes as ever.

### A file with a password

`testdata/encrypted` was made with qpdf 12.4.3 (`--static-id`), with the passwords `schlüssel` for
the user and `owner` for the owner.

## 2. Fuzzing

Go's own fuzzer, with real files of every kind to start from. For whole documents a run fails if
there is a caught panic, if the result is not a sound document (each entry of the table and each
length has to be right to the byte), if three goroutines give something else than one, or if
flattening the result again does not keep all pages and end in a fixed form. The decoders are
compared with a second implementation where there is one: with Go's library for DEFLATE, with a
decoder that follows the standard step by step for arithmetic code, with the way that makes pixels
for fax images.

Million runs with the last version of each package. None failed:

|                             | with assembly, on the machine of the benchmarks | in Go, on an Apple M3 |
| --------------------------- | ----------------------------------------------- | --------------------- |
| whole documents             | running                                         | running               |
| DEFLATE decoder             | 49.8                                            | 40.5                  |
| DEFLATE encoders            | 31.6                                            | 11.5                  |
| CCITT                       | 49.5                                            | running               |
| arithmetic decoder          | 70.7                                            | 37.3                  |
| JBIG2                       | 6.7                                             | 6.2                   |
| JPEG 2000                   | 14.0                                            | 24.9                  |
| Brotli, which is only in Go | 59.3                                            | 28.1                  |

Versions before that had about 1.3 billion more. Four files for JPEG 2000 that made them fail or run
for minutes are part of `go test` now.

What no other test had found:

- **Endless progressions in JPEG 2000.** If the headers of packets are elsewhere in the file, empty
  packets cost nothing. A file of 200 bytes could keep the decoder busy for hours. Now there is a
  budget for going over packets.
- **Resolution levels without columns.** The vector code took the address of the first sample of an
  empty row. That mistake was made twice, in two kernels, and the second one came after the fuzzing
  of the first. So: fuzz after the last change.
- **A segment of arithmetic code that starts with 0xFF 0x80.** That leads to a state which the flow
  charts of the standard do not expect. Go and assembly went on differently.
- **JBIG2 regions of enormous height without data.** Work that uses up no input is limited now.
- **A minute for 371 bytes.** A JPEG 2000 image with 65,535 tiles of one pixel, 32 components, and
  32 levels passed the limit, which counted samples. But setting up a resolution of a tile takes as
  long as 256 samples. Now that counts, and so do the rows of each tile
  ([experiments.md](experiments.md#77-work-that-the-limit-did-not-count)).
- **The 17th digit.** A box of 12611.971653543307 points changed a little each time when the result
  was flattened again. Long numbers were read digit by digit with ordinary arithmetic, which is off
  in the last place. Now they are read exactly. It took the fuzzer 14 minutes, in a run that was
  only meant to confirm the version before.
- **A last tile-part of 12 bytes** whose header ends with what reads like the end of the image. The
  document failed with a caught panic. 58 million runs had not found it, and then four minutes did.

The fuzzer seemed to hang at times: by default it spends a minute on making each interesting input
smaller. `-fuzzminimizetime 1x` avoids that. With `1s` its processes are stopped and started again
all the time, and half as many new inputs are found.

## 3. Conformance and other decoders

- **JPEG 2000**: of the files of T.803, 45 decode to the same samples as the reference images, 11
  differ by at most 1, and one is not supported because it has 257 components. Of the 34,680
  different streams in the corpora all but four are the same as from OpenJPEG 2.5.4 or differ by 1.
  The four have 16 bits and the 9-7 transform. They differ by up to 3, because OpenJPEG's constant
  for 2/K is not exact. 5 streams are decoded only here, and about 636 by neither.
- **JBIG2**: all files of the suite, the way they are and embedded in PDF, compared with MuPDF and
  jbig2dec where those support them.
- **CCITT**: 474 documents with 9542 pages look the same in MuPDF as before the decoder was
  rewritten to skip pixels, and 2243 pages in Poppler.
- **Brotli**: 31,500 streams made with ten settings of the reference encoder.
- **Same results everywhere**: the 34,680 JPEG 2000 streams, in two output formats, were decoded by
  one reader, by 8 readers in slabs of 8 rows in random order, by 3 readers in slabs of 32 rows, and
  by the pure Go version with 4 readers. The digests are the same.

## 4. Whole documents

`bench/corpus` flattens files, has qpdf check the result, and compares pages with other renderers.
Those programs read files from unknown sources, so they run in bubblewrap without network, home
directory, or a place to write.

### Every document of the corpora

All 47,525 PDF files of the corpora, 46.8 GB:

|                                                          | documents |
| -------------------------------------------------------- | --------- |
| flattened                                                | 47,109    |
| refused: no pages                                        | 168       |
| refused: password needed                                 | 158       |
| refused: not a PDF                                       | 78        |
| refused: encrypted for certificates or in an unknown way | 12        |

- Each was flattened by one, by two, and by five goroutines, with the same bytes each time. No input
  file was changed, and there was no caught panic.
- 1087 were so damaged that a new table of their objects had to be made by scanning them. 1307 were
  decrypted.
- qpdf finds no fault with any result whose input it accepts. It complains about 636 results and
  about the inputs of the same 636: damaged Flate and JPEG data, mistakes in the content of pages,
  and dictionaries with the same key twice, all of which are passed on as they are.
- qpdf, MuPDF, Poppler, and Ghostscript refuse 350 of the 416, too. Of the other 66, 22 are web
  pages that end in `.pdf`, which MuPDF can draw. The remaining 44 show nothing but blank pages in
  the programs that open them. One of those was destroyed when it was signed; only the version
  before that, which is still in the file, has a page with a word on it.

### Pages before and after

Each page is drawn from the input and from the result, by the same program at 40 dpi, and the two
are compared. A pixel differs if one of its colors is off by more than 8 of 255. A page with more
than 0.2% of such pixels is looked at.

MuPDF drew all 47,109 results and their originals, 1.87 million pages:

|                                             | documents |
| ------------------------------------------- | --------- |
| no pixel differs by more than 8 of 255      | 45,390    |
| less than 0.2% of the pixels of any page do | 469       |
| more do on some page                        | 928       |
| another size of a page                      | 73        |
| another number of pages                     | 235       |
| not finished within two minutes             | 14        |

Poppler and Ghostscript drew the 5,176 documents that come from the tests of other projects, the
1,094 of the rest that MuPDF showed another way or did not finish in its first run, and a random
sample of 4,000 from the others.

The sample, 65,386 pages, is there to show what MuPDF alone may have missed. Poppler sees more than
0.2% of a page change in 46 of its documents, Ghostscript in 16. All of them were looked at. In 19
of the 46 the reason is a layer, a field, or a note that only the screen shows: with
`Options.Screen` they look the same. Most of the others have the border of a link a fraction of a
pixel elsewhere, or the ends of a highlight, which Poppler makes round. Ghostscript mostly leaves
out fields and pictures of the original that the two others draw, opens the windows of comments, and
prints layers that say they are not to be printed. No mistake of the result was among them. So of
the 40,800 that the sample stands for, less than 0.075% have one that MuPDF does not see but the two
others would, with a confidence of 95%. That could still be 30 documents.

Another number of pages mostly means that a program cannot open the damaged original, but the
result: MuPDF in 208 documents, Poppler in 148, and Ghostscript in 269. In 42 documents a program
shows _more_ pages for the original. Those stand for entries of the page tree that lead to nothing.
Drawn by themselves they are blank, and qpdf, which lists only pages that exist, never has more than
the result, but for one document that is there twice, with 516 instead of 515: the last page stands
inside the data of a stream.

Every group of differences was looked at, with the original and the result side by side in all three
programs. What is left has one of these reasons:

- **Screen and paper.** `pdftoppm` draws what the screen shows, and the result is what prints. Of
  the 137 documents of the small corpora that differ much in Poppler alone, only 52 still do with
  `Options.Screen`.
- **Things that a program adds by itself.** MuPDF draws a "SIGN" mark into signature fields without
  an appearance. Fields and shapes without an appearance look a bit different in each program, and
  the result has the look that this library gives them.
- **Scaling.** At 40 dpi images are made much smaller, and MuPDF does that differently for JPEG 2000
  and JBIG2 than for Flate and JPEG.
- **Images that a program cannot decode** but this library can: extended templates of JBIG2 in
  Poppler, damaged or oddly separated fax rows in all three.
- **Damaged files** in which the programs find other pages or objects than this library, and other
  ones than each other. In a few, the result goes against the others on purpose, see
  [below](#where-the-result-differs-on-purpose).
- **Documents made by fuzzers**, with numbers beyond 2^32 and fonts of random bytes.

### What looking at pages found

Flattened files had passed qpdf and all tests by then. The comparison had run before, too, but on a
sample of the large corpora, and not every page that it flagged had been looked at. Looking at all
of them brought these mistakes, all fixed:

| what was wrong                                                                                                         | documents that changed                                                                 |
| ---------------------------------------------------------------------------------------------------------------------- | -------------------------------------------------------------------------------------- |
| after a clip by the even-odd rule, MuPDF dropped the next annotation; each form is followed by an empty clip now       | 3028, of which four look different                                                     |
| page trees with nodes that are named twice, tables that miss pages, trees overwritten by a page                        | 52: 13 have more pages, 6 had failed with "no pages", and 2 turned out to be encrypted |
| check boxes and buttons with an empty appearance or one without a bounding box, in documents that want new ones        | 33                                                                                     |
| streams without an end, which hid the objects behind them                                                              | 31, of which 7 had failed with "no pages"                                              |
| strings in hexadecimal with other characters in between, which readers understand in different ways                    | 11                                                                                     |
| leftovers of a longer file behind a shorter one                                                                        | 5                                                                                      |
| a resource dictionary that is at the same time a node of the page tree or a content stream: fonts and images were gone | 4 (617 others lost entries that mean nothing in such a dictionary)                     |
| fax rows that are separated in another way than the parameters say                                                     | 3                                                                                      |
| content that shows only while a layer is off, on scans with a second version of the text                               | 3                                                                                      |
| `Decode` for a JPEG 2000 image with a palette inside                                                                   | 2                                                                                      |
| gray JPEG 2000 images with an unnamed second component, which is opacity                                               | 2                                                                                      |
| AES keys of 256 bits in name only                                                                                      | 1                                                                                      |

The numbers come from flattening all files once with each version. The two corrections of limits and
of tile-parts in JPEG 2000, which fuzzing had asked for, changed none.

### Where the result differs on purpose

- **A short document that was saved over a longer one.** `PDFBOX-4084-1` begins with a whole
  document of 8 pages, and behind it is the rest of an older one with 11. The table at the end
  belongs to the older one, so viewers show its 11 pages. Several are blank because their contents
  have been overwritten. The result has the 8 pages that were saved. `TIKA-3224-1` is the same:
  viewers mix the pages of two documents, the result has the 44 of the newer one in their order.
- **An object twice, once inside a damaged stream.** In `poppler-101366-0` MuPDF and Ghostscript
  draw a grid, and the result is blank: the second object 1 stands inside a stream that has lost its
  end, and it replaces the first one. A rule against that would repair this document, but it loses a
  page of another one and changes six more.

### What this taught

Three things: a sample does not find what is in 3 of 47,525 documents. A difference is only
explained once the two pictures have been seen. And a program that agrees with the result proves
nothing if it shares the mistake, so the original was always looked at in all three.

### One file that covers all fax parameters

GHOSTSCRIPT-702896-2.pdf of the stress corpus has the same page 24 times, with its Group 3 rows
separated in six ways and four combinations of the parameters `EndOfLine` and `EncodedByteAlign`.
Pages that look right:

| Poppler | MuPDF | Ghostscript | this library before | now |
| ------- | ----- | ----------- | ------------------- | --- |
| 12      | 14    | 12          | 12                  | 24  |

### Files beyond 4 GiB

A document of 5.45 GB, 13 images of 400 MB with object offsets beyond 2^32, comes out with all data
and offsets right, through `File` and through standard input and output. The corpora have one of 6.0
GB. It takes 0.6 s, qpdf finds nothing wrong with the result, and MuPDF draws all of its 2,000 pages
as before.

### Every buffer beside forbidden memory

For one run, every buffer from the library's pools, every row of JPEG 2000 coefficients, and every
JBIG2 bitmap was replaced by memory of its own that is full of 0xA5 and ends right before a page
that cannot be accessed. All 47,525 documents came out the same to the byte, and nothing crashed. So
no code reads or writes behind these buffers, and none uses memory that it has not written. (138
documents had to run in a process of their own, because the kernel allows no more than 1,048,576
mappings.)

### Flattening twice

A result that is flattened again must stay the same, because nothing is left to change. That holds
for 46,907 of the 47,102 documents that need no password, compared object by object. In 194 of the
others something is missing in the input. It is written as `null`, and the second pass drops the
entry. The last one has a space more in an array.

### Comparison across versions

After each change, results were compared with those of the version before, by their bytes where the
change should have none, otherwise object by object with all streams decoded: 6630 documents. That
found, for example, a wrong last bit in some JPEG files, which no viewer shows and no test had
covered. For the corrections in the table above, the results of all documents were compared, so that
each only changed what it was meant to.

## 5. What a review found

An agent that had not worked on the code read the finished branch and ran its checks. It found one
mistake, and a look around that place brought four more. All are about data that cannot be
converted:

| what was wrong                                                                                                                                                                                                       | now                                                                       |
| -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------- |
| A stream whose filter failed lost its parameters, and a JBIG2 image the data that it shares with others, so no other program could decode it either. Unknown filters came out with the name `Unknown`                | filters and parameters stay, shared data goes in front of the image's own |
| Data that takes more than `MaxStream` was cut there, without a word                                                                                                                                                  | the stream stays as it is                                                 |
| Fax images that take more came out blank                                                                                                                                                                             | the same                                                                  |
| A fax image with a `Height` of 100 million allocated memory for it before the size was compared with the limit. A file of 698 bytes ended the whole process that way, because Go cannot recover from `out of memory` | the size is compared first                                                |
| A JPEG 2000 image in a color space with `/N -1` made the whole document fail with a caught panic                                                                                                                     | the image's own colors are used, as for any number that does not fit      |

`Report.Unconverted` counts such streams, so that a caller knows about them. The corpora have 56 in
31 documents: filters with misspelled names such as `FlateDec4` and `PlateDecode`, JBIG2 and JPEG
2000 data that no program decodes, LZW and JBIG2 data that unpacks to more than 1 GiB, a fax image
of absurd height, and a stream behind nine filters. These 31 documents are the only ones whose
results differ from those of the version before. In all three programs they show what the original
shows, or more.

Why nothing had shown them: the test for unknown filters expected the wrong name. The fuzzer
compares results with each other, and all of them were cut at the same place. And no image of the
corpora that any program shows is larger than the limit.

**Is what stays really usable?** To find out, a build that converts no JBIG2, CCITT, LZW, or JPEG
2000 at all flattened the 909 documents below 1.5 MB that have such data. Its results were drawn
like the others. They differ only where those of the normal version do, too, but for one:
Ghostscript does not find `JPXDecode` in an array with one element, so a single filter is written as
a name now.

The agent then checked the repairs and found one more: a stream behind more than eight filters came
out with only the first eight, and whoever decoded those got garbage. An unknown filter in front of
them says now that nobody should try.

## 6. Documents made to do harm

The limit for each stream was there from the beginning. The review led to another question: what can
a _small_ document make the library hold, write, or do over and over? The answers were bad. These
documents were made for it, and flattened by the command, before anything was done about them
(`06f1bef`) and now, on the machine of the benchmarks:

| document                                                                                | size   | before                                   | now                                   |
| --------------------------------------------------------------------------------------- | ------ | ---------------------------------------- | ------------------------------------- |
| 4,000 pages that share a list of 100,000 contents                                       | 958 KB | 4.4 s, 21.3 GB of memory, 3.6 GB written | refused after 0.7 s, 3.4 GB of memory |
| 2,000 pages that share a dictionary of 100,000 graphics states, each with an annotation | 1.3 MB | 2.2 s, 6.8 GB, 2.2 GB written            | refused, 0.5 s, 1.9 GB                |
| 1,300 pages that share 10,000 annotations                                               | 173 KB | 20.6 s, 22.7 GB, 2.4 GB written          | refused, 0.2 s, 0.3 GB                |
| one page that names the same 16 MB of content a hundred times, and has an annotation    | 34 KB  | 6.2 s, 6.5 GB                            | refused, 1.1 s, 4.7 GB                |
| 200 object streams that unpack to 104 MB each                                           | 68 KB  | 3.3 s, 35.0 GB                           | refused, 0.2 s, 1.9 GB                |
| a page that is in the tree 9 million times                                              | 54 MB  | 1.9 s, 5.5 GB, 1.1 GB written            | refused, 0.4 s, 1.9 GB                |
| 50,000 streams that begin one inside the other                                          | 4 MB   | 9.6 s, 62.6 GB written                   | refused, 0.0 s                        |
| 2,000 damaged images that share 1 MB                                                    | 619 KB | 0.5 s, 3.2 GB, 2.0 GB written            | refused, 0.1 s, 1.0 GB                |
| 2,000 streams with unknown filters that share 100,000 parameters                        | 1.3 MB | 2.0 s, 11.2 GB, 1.8 GB written           | refused, 1.0 s, 7.1 GB                |
| 2,000 pages that share 100,000 output intents                                           | 788 KB | 19.7 s, 36.7 GB, 10.6 GB written         | refused, 1.8 s, 3.1 GB                |
| 20,000 pages that share 13 MB of content with a hidden layer in it                      | 2.6 MB | killed after 55 s, with 92 GB            | refused, 0.4 s, 2.6 GB                |
| 1,000 forms with 13 MB of content each and a hidden layer in it                         | 421 KB | 45.3 s, 23.5 GB                          | refused, 1.9 s, 0.9 GB                |
| 100 JBIG2 images, each with a letter of 40,000 x 40,000 pixels                          | 77 KB  | 4.5 s, 43.7 GB                           | refused, 0.7 s, 5.8 GB                |
| 17,000 object streams without an end                                                    | 924 KB | 2.7 s, 5.3 GB                            | refused, 0.1 s, 1.3 GB                |
| a font with 2,000 ranges of 65,536 characters                                           | 92 KB  | 15.7 s                                   | fine, 0.1 s                           |
| a font with 20,000 ranges of widths for 65,536 characters                               | 290 KB | 32.4 s                                   | fine, 0.0 s                           |
| 20,000 `trailer` dictionaries without an end                                            | 240 KB | 1.9 s                                    | fine, 0.0 s                           |

What a document keeps in memory, adds to the result, or has looked up again and again counts against
one limit now: `MaxStream` plus 64 times the size of the file. Beyond it, the document fails with
`ErrTooLarge`. (That more than 1 GiB of memory is in use then has two reasons: buffers double when
they grow, and the command lets the garbage collector run seldom.)

Is that too strict for honest documents? Of the corpora, half count 1.01 times their size, 99% less
than 4.6 times, and 99.9% less than 12 times. The one that comes closest to the default limit
reaches 13% of it. With the default, none of the corpora is refused, nor with a `MaxStream` of 10
MB. With 1 MB one is, with 100 KB four are, and even with a `MaxStream` of 1 byte only 19. Those
that share a lot, with their 1,000 fields below one parent or a form dictionary of 334 KB, became
faster on the way ([experiments.md](experiments.md#2-finding-and-copying-objects)).

### Hostile variants of real documents

A program takes a real document apart and changes it in ways that random bytes hardly ever hit:
numbers become negative, zero, or larger than 2^64, names and types trade places, references lead
somewhere else, streams get the data of others or break off, keys are inserted. The result is a
document with a valid table, so the changes arrive where they hurt. Each variant is flattened by one
and by several goroutines, for paper or for the screen, with a random limit between 4 KB and 64 MB.
The checks are those of fuzzing.

The first 75,000 variants had one that never came to an end, see [below](#loops-and-growth). The
next 6 million had two JBIG2 images of 1.4 KB that took 23 and 40 seconds. They move the template in
a way that has every pixel decoded by itself. Such pixels have a limit of their own now, and the two
take 0.03 and 1.6 s.

`TestVariants` made 4.9 million more, 1,622,200 with each of three seeds, from the 40,555 documents
up to 1 MB. 37,326 were refused, and the slowest took 4.5 s for the five times that each is
flattened. It found one mistake: when a document is refused, the report said how many streams had
not been converted so far, which depended on the number of goroutines. Now it is empty.

### Low limits

No document of the corpora has a stream beyond 1 GiB that any program shows. So all these searches
ran with a limit that never mattered, and what happens at the limit was tested with a few streams
made by hand. Then 41,473 documents up to 3 MB were flattened with limits of 30 KB to 2 MB as well,
165,892 times, and each result was compared with the normal one. (The harness split names at spaces,
so it missed 2,922 more, nearly all of the veraPDF corpus. `TestVariants` has them.)
`Report.Unconverted` has to count what is different. It did not always:

| what was cut or left out without a word                                | results                                                                 |
| ---------------------------------------------------------------------- | ----------------------------------------------------------------------- |
| objects behind the limit in an object stream: fonts, images, pages     | 305                                                                     |
| regions of a JBIG2 image that did not fit, though the image itself did | 3 (of 4,038 from 673 documents with such images, with six other limits) |
| rows of a fax image whose height is not known                          | none there; 2 documents with limits of 4 and 16 KB                      |

By default this takes an object stream or a fax image of more than 1 GiB. But whoever follows the
advice to lower `MaxStream` for files from strangers would have met it. `TestVariants` compares each
result with that of a limit 16 times as high now. It made 356,376 of them from 44,547 documents,
with limits from 4 KB on, and every difference is counted. The one exception is meant: a lossless
JPEG 2000 image with more samples than the limit becomes a JPEG.

The repair of the second row had a mistake of its own. It gave images four times `MaxStream` for all
their parts, and that was cut back for large limits because of the time it can take. Two documents
came out different then, though nothing should have changed: scans in which a fuzzer had flipped
some bits. One region of the page was 4,198,979 rows high and lay 520,000 pixels beside the page.
Drawing it took 1.5 GB for nothing. Now only those rows of a region are decoded that are on the
page. To see whether that is always right, each JBIG2 image of the corpora was decoded again with a
page that was made shorter, 169,549 comparisons. It was not: data for halftones can leave out what
is outside of the _region_, so its size matters. Those are decoded as a whole. Six differences are
left, in two documents that refine the page itself: there a shorter page is another page to start
from.

### Loops and growth

The one hang that the search for hostile variants found, once in 75,000 of them, was a JBIG2 image
that names itself as the data it shares: it waited for itself forever. Chance is a slow way to find
that. So there are two more kinds of changes, for all documents up to 60 KB:

- **Loops**: a reference leads to its own object, to those that lead to it, or to streams, or such
  references are put into dictionaries under the keys that the library follows. 739,640 variants of
  18,491 documents, all with an end. With the version that had the hang, the test finds it at once.
- **Growth**: the elements of up to three lists or texts are repeated thousands of times, which
  makes work visible that grows with the square or cube of the size. 147,928 variants of the same
  documents. The slowest took 6.6 s for the five times that each is flattened, with all cores busy.

| what growth found                                                           | size   | before                | now                      |
| --------------------------------------------------------------------------- | ------ | --------------------- | ------------------------ |
| an expression for the visibility of a layer that contains itself            | 2 KB   | no end                | 0.0 s                    |
| lists of layers that name the same ones over and over                       | 8 KB   | 12.6 s                | 0.1 s                    |
| a list field whose 1,000 choices are the same text of 100 KB                | 100 KB | 100 MB for each field | counts against the limit |
| a character map that unpacks to 10 MB, read again for each field            | 22 KB  | 13 ms for each        | once                     |
| pages that share fields, with a text of 30 KB in the dictionary of the form | 97 KB  | 140 s                 | 2 s                      |

Both also led to a mistake in a repair: fonts were kept by their dictionary, so a font that two
references lead to had the number of whichever goroutine came first, and the result was not always
the same. That never left the branch.

A second review, of all that this section describes, found one more mistake in the same place: when
several goroutines asked for a font at the same time, each of them read it and counted that against
the limit. The results were right. But close to the limit, the number of goroutines decided whether
a document was refused. A build that prints what each document counted shows it: with eight
goroutines instead of one, one file counted more. Now the counts are the same for all 47,511 files
below 100 MB, in three runs for paper and one for the screen.

## 7. What is not covered

- **Time** has no limit of its own. The slowest small documents that the search for growth found
  take some seconds with the default `MaxStream`, and less with a lower one. A document with
  thousands of streams that all stay below the limits takes as long as it takes, and a running call
  cannot be cancelled.
- **Negative generation numbers** are not read. In one document, made by hand, that hides an object:
  Poppler and Ghostscript show its text, MuPDF and the result a blank page.
- **AES-GCM** (ISO/TS 32003) follows the text of the specification. No file from another program was
  found to test with.
- **Windows** compiles and is checked by `go vet`, but nothing was run there. 32-bit platforms do
  not compile.
- **Intel processors** were not at hand. What the code does there was checked with emulated ones,
  how fast it is was not measured.
- **Microsoft Print to PDF** was not run for comparison.
- **What Acrobat shows** is known only from the standard and from files that Acrobat made.
