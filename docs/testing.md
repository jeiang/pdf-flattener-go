# Testing

How it was checked that the library is right, what that found, and what is not covered. Programs
named here are in `bench/`, corpora in [research.md](research.md#5-corpora).

The last commit that changes code is `572501c`. All tests were repeated with it, also with the race
detector, without assembly, and with the pool that checks its users, and all 47,525 documents of the
corpora were flattened again. The long searches of [section 6](#6-documents-made-to-do-harm) were
last made with `16afd2f`, before the corrections of the last day. The comparison of all pages in
section 4 was made with `8c9d616`. 316 results have changed since then, and those were compared
again, see [below](#comparison-across-versions).

## 1. Tests in the repository

`go test ./...` needs nothing but Go. There are tests where a mistake would lose data, open a hole,
or break the contract of the package. Plain wiring has none.

| what                                   | against what                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                       |
| -------------------------------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| DEFLATE decoder and encoders           | Go's standard library, with data of all kinds, limits, and streams that break off; code lengths for 20,000 sets of frequencies against the rules of the format                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                     |
| CCITT                                  | four files written by libtiff; 3000 random images from an encoder in the test, as they are and damaged; the way that skips pixels, in Go, with AVX2, and with AVX-512, against the one that does not; Group 3 rows with codes and zeros between them in every arrangement, under right and wrong parameters                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                        |
| arithmetic decoder                     | the test sequence of T.88 annex H, and a decoder that follows the flow charts of the standard word by word, stuffed bits included                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                  |
| JBIG2                                  | 116 files of the SerenityOS suite, which must all give the same image; the fast generic decoder, for one image and for 16 in step, against one that goes pixel by pixel, and so the one for refinement; images that end, stop, or fail while others go on; several goroutines at once; 21 small images that ask for too much memory or time, and what seven others count as time                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                   |
| JPEG 2000                              | 20 of the 57 files of the conformance suite T.803; every kernel in assembly against its version in Go; random code-blocks of all shapes, styles, and lengths, decoded in step against one by one; several readers of an image against one                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                          |
| JPEG encoder                           | Go's standard library reads what was written, at most 3 levels off with the finest tables; strips joined in any division give the same bytes; codes written 64 at a time against those written in pairs, with coefficients of every size                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                           |
| Brotli                                 | files with every kind of block, and a digest of the built-in dictionary                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                            |
| LZW, ASCII85, hexadecimal, run lengths | encoders in the test                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                               |
| AES in CBC mode, RC4                   | the standard library, for all lengths up to 1500 and 3000 bytes                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                    |
| whole documents                        | what stays and what goes; every conversion; values that are not well-formed; 18 documents whose page trees, tables, headers, or page contents are damaged; one that would unpack to 2^40 pages; a document encrypted in the seven ways that qpdf knows; that `File` leaves the old file alone if it fails; 69 small documents that each ask for too much in another way, and 14 more that must not even make the library ask the system for much memory; one that reaches its limit at each stage once; 19 streams that need more than a low limit, but not more than a high one; that large streams share one limit, until whoever reads them is done; 84 documents in which nothing closes strings, comments, arrays, or dictionaries; a megabyte each of six kinds of syntax that once took up to a minute; and a document in which each reference leads to each object in turn |

Everything with assembly is run at each level that the machine has, and again with `-tags purego`.
The Mac used for development has an ARM processor, so that covers the versions in Go on another
architecture, there also with the race detector. GitHub runs the tests for each pull request: on
Linux with both architectures, macOS, and Windows, with the race detector, and on the
[emulated processors](#other-processors).

Would a test notice if a limit were gone? In 151 places the code counts what a document or an image
asks for, tells a decoder its limit, or sees to it that something is read only once
([section 6](#6-documents-made-to-do-harm)). Each of them was removed in turn, three times while
there came to be more of them. The first tries were sobering: the tests noticed 3 of 19 places that
count, and 8 of 30 that pass on a limit. The second, with everything together, still had 24 of 114
that nobody missed, and of the 45 that came last, there were 14:

- Some were superfluous, because the same thing is checked in another place, and are gone. Without
  one of them, it showed that the other place was wrong: an image of 2^52 x 2^15 pixels has 0 bytes
  if the size is worked out with 64 bits.
- Most were needed, and have a test now. For some there had been one, but another limit stopped its
  document before that one could. A test for inline images without an end never read the page
  contents, because nothing was drawn on that page. The worst was a check in JPEG 2000 whether a
  tile has any resolution at all. Without it, a file of 3 KB takes 351 s, and all tests passed.
- 4 are left. One stops goroutines that wait for memory as soon as the document has failed, one ends
  the search in damaged fax data, one is for an estimate that divides the work, and one counts the
  size of a JPEG, for which the time that it takes counts more. Without them, the results are the
  same, and some take longer.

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

Large buffers come from a pool and go back to it. One that goes back too early has two owners, and
now and then a result is wrong. With `-tags poolcheck` the pool overwrites what comes back, and
looks whether that is still there when it hands the buffer out again. The program ends if somebody
has written to it in between, or if a buffer comes back twice. Whoever gets one finds it full of
another value, so code that forgets to write a part of it fails every time and not now and then.
Reading the code had found one such mistake before: a fax image of unknown height is decoded up to
four times, and an attempt went on to write to the buffer that the one before it had given back. The
tests with this build fail if that is put back, and all 47,525 documents come out the same with it.
That is less of a proof than it seems, as [another check](#every-buffer-beside-forbidden-memory)
showed.

### Pointers and data races

All tests also pass with Go's race detector, on both architectures. So did 460 real documents, with
one, two, and eight goroutines for each: 169 with JBIG2, 97 with JPEG 2000, 45 with CCITT, 31 with
LZW, 83 encrypted, and 100 with annotations.

That was not enough. A later run took all 44,816 files up to 3 MB, with a build that gives several
goroutines even to files of 2 KB, which otherwise get one. It found that the decoder for 16 JBIG2
images went back to its pool before its last cleanup. Another goroutine that took it in that moment
lost its images, and its document failed. Without the detector, 9 of 210 million calls crashed that
way with 32 goroutines, and none of 1,750 million since. Later versions have passed eight such runs,
with 2, 4, 8, and 16 goroutines, for paper and for the screen, with a low limit, and with files up
to 100 MB, the last commit one of them. All of them give the same bytes as one goroutine.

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

Million runs with the last version of each package, but for the two cells with a star. None found a
mistake:

|                             | with assembly, on the machine of the benchmarks | in Go, on an Apple M3 |
| --------------------------- | ----------------------------------------------- | --------------------- |
| whole documents             | 1.7                                             | 51.4\*                |
| DEFLATE decoder             | 9.0                                             | 57.4                  |
| DEFLATE encoders            | 2.1                                             | 15.6                  |
| CCITT                       | 5.3                                             | 59.2                  |
| arithmetic decoder          | 70.7                                            | 37.3                  |
| JBIG2                       | 2.1                                             | 32.4                  |
| JPEG 2000                   | 0.4                                             | 25.5                  |
| Brotli, which is only in Go | 4.0                                             | 28.1\*                |

The first column is a last round of three to four minutes for each with `572501c`. Only the
arithmetic decoder was not part of it, as it has not changed since its run. The stars: whole
documents were fuzzed there with `9506f9c`, three commits before the last, and Brotli before two
changes to how it keeps its buffers. Versions before that had more than 1.6 billion runs. Four files
for JPEG 2000 that made them fail or run for minutes are part of `go test` now.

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
- **A row too many.** If the height of a fax image is not known, one row more than the limit allows
  is decoded to find out whether the image fits. It was still in what the decoder returned with the
  error. Nothing uses that, so no document was affected. The mistake was two hours old: here, too,
  fuzzing had come before the last change.

The fuzzer seemed to hang at times: by default it spends a minute on making each interesting input
smaller. `-fuzzminimizetime 1x` avoids that. With `1s` its processes are stopped and started again
all the time, and half as many new inputs are found.

It also ends a call after 60 s and then reports that its process "hung or terminated unexpectedly".
In the last round JBIG2 failed that way, beside 35 other busy processes. The input is a known one
that reaches the limit for work. That is 0.35 s for one decoding, but the target makes twelve, and
the counters of the fuzzer make each four times as slow. Go hides what the process prints. With that
written to a file and a quarter of a processor for each worker, two of two runs ended the same way,
with `panic: deadlocked!` from Go's `internal/fuzz/worker.go`. The three inputs pass in 4 s, and the
first one also when it is given 134 s.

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
| flattened                                                | 47,113    |
| refused: no pages                                        | 164       |
| refused: password needed                                 | 157       |
| refused: not a PDF                                       | 78        |
| refused: encrypted for certificates or in an unknown way | 13        |

- Each was flattened by one, two, five, and eight goroutines, with the same bytes each time. No
  input file was changed, and there was no caught panic.
- 1,102 were so damaged that a new table of their objects had to be made by scanning them. 1,307
  were decrypted.
- qpdf finds no fault with any result whose input it accepts. It complains about 636 results and
  about the inputs of the same 636: damaged Flate and JPEG data, mistakes in the content of pages,
  and dictionaries with the same key twice, all of which are passed on as they are.
- qpdf, MuPDF, Poppler, and Ghostscript refuse 348 of the 412, too. Of the other 64, 22 are web
  pages that end in `.pdf`, which MuPDF can draw. The remaining 42 show nothing but blank pages in
  the programs that open them. One of those was destroyed when it was signed; only the version
  before that, which is still in the file, has a page with a word on it.

### Pages before and after

Each page is drawn from the input and from the result, by the same program at 40 dpi, and the two
are compared. A pixel differs if one of its colors is off by more than 8 of 255. A page with more
than 0.2% of such pixels is looked at.

MuPDF drew all 47,109 results of `8c9d616` and their originals, 1.87 million pages:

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
  the result has the look that this library gives them. That was a dangerous reason, because it also
  covered some that were wrong ([below](#what-looking-did-not-find)).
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

### What looking did not find

That every difference had been looked at was true, and still not enough. A page without its content
in a damaged file, or a field with an old value, had been seen, compared with three programs that
did not agree either, and explained. Then two programs asked a narrower question, not whether
anything is different, but whether something is missing:

- **Marks.** Each page is divided into blocks of 8 x 8 pixels at 40 dpi. Is there one in which a
  program draws something for the original, and nothing there or beside it for the result? If two of
  the three programs say so about the same place, it is reported. This ran for 2,720 documents:
  those in which MuPDF had shown any difference, however small, or another program more than 0.2%,
  and those that had changed since.
- **Characters.** `pdftotext` reads the original and the result of all documents, and the characters
  of both are counted, wherever they are.

Each document that was reported was looked at again, beside the drawings of all three programs. A
comparison with the results of older versions, and looking at what each correction changed, found
the rest:

| what was wrong                                                                                                                                                                                                                                                                  | documents that changed |
| ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ---------------------- |
| a piece of an object that the next one cuts off took the place of the whole object: a blank page in `REDHAT-1302365-1`                                                                                                                                                          | 8                      |
| fax rows that begin with runs of no pixels: pages 3 and 4 of `PDFIUM-962-0` had no top                                                                                                                                                                                          | 1                      |
| objects that the table does not know, or whose header has a wrong number; streams that are cut off; parameters in an array for a single filter; other things than streams among the contents; forms without data as appearances                                                 | 38                     |
| a layer that a membership dictionary shows and the list of hidden ones names by mistake                                                                                                                                                                                         | 2                      |
| annotations without a usable appearance: fields without room, buttons that look the same on and off, notes, free text that does not fit, lines of width 0, leader lines, captions, and Greek and Cyrillic letters, which Poppler drew on top of each other and MuPDF not at all | 117                    |
| annotations behind damaged contents, where MuPDF does not get to                                                                                                                                                                                                                | 10                     |

At least twelve of these documents had been in the list of the first comparison
(`docs/data/pages.tsv`), `PDFIUM-962-0` and `REDHAT-1302365-1` among them, and what was wrong with
them had been put down to the reasons above. The letters were found last, in the pictures of
documents that an earlier correction had changed, though they had been wrong from the first version
on.

What is left, for all 47,113 documents: 46,574 have exactly the characters of the original. 317 have
fewer, by 51,699 of 1.3 billion. With `Options.Screen`, 214 of those lose nothing: the rest are
notes, fields, and layers that do not print. The other 103 were looked at one by one:

- a sign in a check box or radio button that is drawn as a shape, or is another one of the same
  kind: 64 documents,
- a value that has no room in its field, or choices below the edge of a list: 14,
- damaged files in which programs show other pages, revisions, or objects than the result, among
  them the two that were [saved over a longer one](#where-the-result-differs-on-purpose): 16,
- layers that viewers show and that say themselves that they do not print, which `pdftotext`
  ignores: 2,
- and 7 others: two with fields that their flags hide, written as `6.0`, a font that the file does
  not have, a choice shown by its name and not by its code, a signature that only Poppler draws, and
  two in which Poppler reads the text of the original in another way.

273 have more, most of them because Poppler cannot read the original but the result.
`docs/data/characters.tsv` has all 539.

### Where the result differs on purpose

- **A short document that was saved over a longer one.** `PDFBOX-4084-1` begins with a whole
  document of 8 pages, and behind it is the rest of an older one with 11. The table at the end
  belongs to the older one, so viewers show its 11 pages. Several are blank because their contents
  have been overwritten. The result has the 8 pages that were saved. `TIKA-3224-1` is the same:
  viewers mix the pages of two documents, the result has the 44 of the newer one in their order.
- **An object twice, once inside a damaged stream.** In `poppler-101366-0` MuPDF draws a grid, and
  the result is blank, as it is in Poppler: the second object 1 stands inside a stream that has lost
  its end, and it replaces the first one, though its data is damaged after three characters. A rule
  against that would repair this document, but it loses a page of another one and changes six more.
- **A cut-off update.** The end of `PDFBOX-3797-0` is missing, and with it the table of its last
  change. The result has what is there of that change, viewers show the version before it.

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

For these runs, each buffer from the pool, each document, and what the first filter of a stream
reads is memory of its own. It is full of 0xA5, ends right before a page that cannot be accessed,
and disappears as soon as it is given back. So a read or write behind a buffer, or after its time,
stops the run on the spot, and what nobody has written shows in the result. A read of one byte too
many, put in to test the check, was noticed in 10 of 674 documents.

It found a mistake that everything else had missed. A JPEG 2000 image can say in its color profile
how many of its components are colors. If the image came through another filter or was encrypted,
the code looked there after the data with the profile had gone back to the pool. Two of the 47,525
documents have such an image. The checking pool had overwritten the profile in both, but three
components without a profile are three colors, too, so nothing changed. An image with four, of which
one is opacity, could have come out as CMYK, whenever another goroutine used that memory in between.
Now there is a test with one, which fails in the build with the checking pool if the mistake is put
back.

Since then all 47,525 documents give the same bytes this way, with assembly and without it. So they
do for screens with a limit of 1 MB, and 754,482 hostile variants of them
([section 6](#hostile-variants-of-real-documents)) ran without a fault, too.

### Flattening twice

A result that is flattened again must stay the same, because nothing is left to change. That holds
for 46,913 of the 47,106 results that need no password, compared object by object. In 192 of the
others something is missing in the input. It is written as `null`, and the second pass drops the
entry. The last one has a space more in an array.

### Comparison across versions

After each change, results were compared with those of the version before, by their bytes where the
change should have none, otherwise object by object with all streams decoded: 6630 documents. That
found, for example, a wrong last bit in some JPEG files, which no viewer shows and no test had
covered. For the corrections in the tables above, the results of all documents were compared, so
that each only changed what it was meant to.

Since `8c9d616`, whose pages were all drawn, 316 results have changed:

|                                                                        | documents |
| ---------------------------------------------------------------------- | --------- |
| the same data, compressed in another way                               | 104       |
| other data, but MuPDF and Poppler draw the same pages at 40 dpi        | 73        |
| other pages, each compared with the original and with the older result | 132       |
| flattened now, refused before                                          | 5         |
| refused now: `PDFBOX-4351-0`, in which no other program finds a page   | 1         |
| not drawn: `bomb_giant.pdf` unpacks to more than 8 GB                  | 1         |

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

`Report.Unconverted` counts such streams, so that a caller knows about them. The corpora had 56 in
31 documents then, and have 56 in 32 with the lower default of today: filters with misspelled names
such as `FlateDec4` and `PlateDecode`, JBIG2 and JPEG 2000 data that no program decodes, LZW and
JBIG2 data that unpacks to more than 1 GiB, a fax image of absurd height, and a stream behind nine
filters. These 31 documents are the only ones whose results differ from those of the version before.
In all three programs they show what the original shows, or more.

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
(`06f1bef`) and now (`572501c`), on the machine of the benchmarks:

| document                                                                                | size   | before                                   | now                      |
| --------------------------------------------------------------------------------------- | ------ | ---------------------------------------- | ------------------------ |
| 4,000 pages that share a list of 100,000 contents                                       | 958 KB | 4.4 s, 21.3 GB of memory, 3.6 GB written | refused, 0.2 s, 260 MB   |
| 2,000 pages that share a dictionary of 100,000 graphics states, each with an annotation | 1.3 MB | 2.2 s, 6.8 GB, 2.2 GB written            | refused, 0.1 s, 190 MB   |
| 1,300 pages that share 10,000 annotations                                               | 173 KB | 20.6 s, 22.7 GB, 2.4 GB written          | refused, 0.1 s, 74 MB    |
| one page that names the same 16 MB of content a hundred times, and has an annotation    | 34 KB  | 6.2 s, 6.5 GB                            | refused, 0.2 s, 260 MB   |
| 200 object streams that unpack to 104 MB each                                           | 68 KB  | 3.3 s, 35.0 GB                           | refused, 0.0 s, 230 MB   |
| a page that is in the tree 9 million times                                              | 54 MB  | 1.9 s, 5.5 GB, 1.1 GB written            | refused, 0.3 s, 700 MB   |
| 50,000 streams that begin one inside the other                                          | 4 MB   | 9.6 s, 62.6 GB written                   | refused, 0.0 s, 10 MB    |
| 2,000 damaged images that share 1 MB                                                    | 619 KB | 0.5 s, 3.2 GB, 2.0 GB written            | refused, 0.0 s, 190 MB   |
| 2,000 streams with unknown filters that share 100,000 parameters                        | 1.3 MB | 2.0 s, 11.2 GB, 1.8 GB written           | refused, 0.2 s, 250 MB   |
| 2,000 pages that share 100,000 output intents                                           | 788 KB | 19.7 s, 36.7 GB, 10.6 GB written         | refused, 0.2 s, 210 MB   |
| 20,000 pages that share 13 MB of content with a hidden layer in it                      | 2.6 MB | killed after 55 s, with 92 GB            | refused, 0.1 s, 360 MB   |
| 1,000 forms with 13 MB of content each and a hidden layer in it                         | 421 KB | 45.3 s, 23.5 GB                          | refused, 0.4 s, 160 MB   |
| 100 JBIG2 images, each with a letter of 40,000 x 40,000 pixels                          | 77 KB  | 4.5 s, 43.7 GB                           | refused, 0.0 s, 220 MB   |
| 17,000 object streams without an end                                                    | 924 KB | 2.7 s, 5.3 GB                            | fine, 0.0 s, below 10 MB |
| a font with 2,000 ranges of 65,536 characters                                           | 92 KB  | 15.7 s                                   | fine, 0.0 s, below 10 MB |
| a font with 20,000 ranges of widths for 65,536 characters                               | 290 KB | 32.4 s                                   | fine, 0.1 s, 12 MB       |
| 20,000 `trailer` dictionaries without an end                                            | 240 KB | 1.9 s                                    | fine, 0.0 s, below 10 MB |

What a document keeps in memory counts against one limit now, `MaxStream` plus 4 times the size of
the file. What it decodes, adds to the result, or has looked up again and again counts against
another one, `MaxStream` plus 32 times the size. Beyond either, the document fails with
`ErrTooLarge` ([design.md](design.md#harmful-files)).

### Filters in a row, and sizes that are only claimed

One more hole came to light by accident, in a search for buffers that do not come back to the pool.
In ASCII85 a single `z` stands for four bytes, and of all filters that expand only this one did not
know the limit. Behind Flate, a file of 254 KB took 3.6 GB. The review, the fuzzers, and the list
above had all missed it. So two programs made small documents for everything that is like it:

- each chain of up to three of Flate, LZW, RunLength, ASCII85, and ASCIIHex with which 4 MB or less
  unpack to 600 MB, once for an image and once for the content of a page that has to be read: 236
  documents,
- images that claim to have between 1 and 2,147,483,647 columns and rows, in all combinations: fax
  data of the three kinds, pages and regions of JBIG2, JPEG 2000 with up to 100 components in one
  tile or in many, and predictors for rows of that length: 2,835 documents.

With one image in each document, there was no other hole. The worst chain takes 0.7 GB and 0.6 s
now, the worst claim 0.5 GB and 0.3 s. But what one image may do, hundreds can do at the same time.
With 400 copies of each image and eight goroutines, two more came to light:

| 400 images                                                                                                                             | file   | before         | now                    |
| -------------------------------------------------------------------------------------------------------------------------------------- | ------ | -------------- | ---------------------- |
| JBIG2 that claims 45,000 x 45,000 pixels and has 8 x 8: what an image only claims was not part of the limit that they share            | 123 KB | 1.9 GB         | refused, 0.5 GB, 8.1 s |
| CCITT that claims 11,000 x 11,000 pixels in rows of eight: 15 million rows for each image that are not in the data, and nobody counted | 128 KB | more than 43 s | refused, 80 MB, 12 s   |

After that, none of 1,274 claims in such documents takes more than 0.5 GB, and the worst of 254
chains, with 24 images each, 0.8 GB.

### The slowest data

Time counts against the limits, but does it count right? The second mistake says that it did not. So
a program searched for data that takes long and counts little. It starts with data made by hand and
with what the fuzzers had collected, changes bytes, lengths, and parameters, keeps what takes the
most time for each byte that the document counts, and goes on from there, for 15 minutes on each
core. In nanoseconds for each counted byte, the slowest were:

| filter    | before  | now | what was wrong                                                                                                                 |
| --------- | ------- | --- | ------------------------------------------------------------------------------------------------------------------------------ |
| JBIG2     | 805,254 | 383 | a region of 62 million rows without a width, in 34 bytes                                                                       |
| CCITT     | 6,498   | 254 | rows that are not in the data, and the search for the place where damaged data goes on                                         |
| JPEG 2000 | 66,010  | 339 | packets: progressions without a resolution, code-blocks that each layer goes over again, precincts and bit planes without data |
| Brotli    | 373     | 188 | input that nothing comes out of: 1.7 us for each byte if all is about the codes and their maps                                 |
| Flate     | 999     | 876 | nothing: these are documents of less than a millisecond                                                                        |

It is the same mistake each time. What counted was what came out, and then nothing came out. Now
each filter is charged for its input before it runs, with the most that a byte took in this search,
and decoders say what they did beyond that.

The same search with whole documents, 476,000 of them in two hours of CPU time, found nothing above
300 ns but in files that are done after less than 0.2 ms.

In JPEG 2000, chance found only the precincts, with 2,755 ns. The others came from reading the code
([below](#reading-with-one-question)). An image of 3 KB with 9,000 progressions kept a core busy for
351 s and takes 0.1 s now. One of 600 bytes with 65,535 layers would have taken 4.6 minutes, and
takes 0.2 s.

### Reading with one question

After some hundred million runs with random data, all that was left was found by reading: each loop
and each function that reads something, with the question what multiplies it, and whether that
counts. The answers became documents, made by programs, so that nothing depends on having read well.

**What many share.** Thousands of objects can lead to the same one. If that is large, and is read
again for each of them, a small file takes long. 169 documents have 20,000 pages, annotations,
fields, fonts, images, or tables that share a string, number, name, list, dictionary, or stream of 2
MB, one document for each place where the library reads one. Most of the 2 MB is blank. At first
nothing of that counted, then values of more than 1 KB. The question found those that were not
values. On one core:

| 20,000 objects that share 2 MB                                              | before         | now            |
| --------------------------------------------------------------------------- | -------------- | -------------- |
| fonts whose widths are references, each to a reference, and so on, 30 times | more than 60 s | refused, 0.1 s |
| fields with an appearance that names a font over and over                   | more than 60 s | refused, 0.1 s |
| tables that lead to the same stream with a long dictionary                  | 38 s           | refused, 0.3 s |
| fields with the same text, for which a size has to be found                 | 32 s           | refused, 12 s  |
| images with the same blank parameters                                       | 16 s           | refused, 0.2 s |
| pages that take over resources with a lot of space in them                  | 16 s           | refused, 0.1 s |
| list boxes with the same choices                                            | 13 s           | refused, 0.7 s |
| annotations whose appearance has a lot of space in front of `endstream`     | 12 s           | refused, 0.1 s |

Now all that is read counts, from 256 bytes on, wherever it stands: also space in front of a value,
behind it, and between the parts of a reference, and what is only passed on the way to something
else. The slowest of the 169 is the one with the text. It gets 33 ns for each byte that counts, far
less than the worst image data. 90 of them are refused, and of 161 that are packed into files of 0.2
to 0.5 MB, 86.

**Two lists that multiply.** If a page has many marks and many hidden layers, is each mark compared
with each layer? 29 pairs of lists that meet somewhere became documents with 20,000 and 200,000
elements in each. That pair did multiply: 1.8 s for a file of 290 KB, which would be 3 minutes with
ten times as much. Now it takes 11 ms and 0.15 s. All others grow with the size of the file or are
refused, after 2.5 s at most.

**One thing that is very large.** 51 documents have a single string, name, array, or stream of 100
MB, and nothing else. Most are in an object stream, so the files have 2 KB to 26 MB. How much memory
does it take until the library knows that this is too much, or that it does not matter?

| what is large                                                 | size   | before                 | now                      |
| ------------------------------------------------------------- | ------ | ---------------------- | ------------------------ |
| the corners of a squiggly line                                | 255 KB | crash at 5.8 GB, 19 s  | refused, 440 MB, 0.8 s   |
| a name that 500 parameters of an unknown filter have as value | 70 KB  | crash at 5.0 GB        | refused, 490 MB, 0.1 s   |
| a text field with 100 million empty lines                     | 102 KB | refused, 2.4 GB, 3.9 s | fine, 290 MB, 0.2 s      |
| the name of a stamp                                           | 102 KB | refused, 2.0 GB, 6.0 s | fine, 330 MB, 0.1 s      |
| the corners of a polygon                                      | 153 KB | refused, 1.8 GB, 2.0 s | fine, 240 MB, 0.1 s      |
| a list of output intents                                      | 153 KB | refused, 1.7 GB, 2.9 s | refused, 560 MB, 0.7 s   |
| the choices of a list box                                     | 26 MB  | fine, 0.8 GB, 7.6 s    | fine, 260 MB, 0.2 s      |
| an appearance that names a font over and over                 | 153 KB | more than 100 s        | fine, below 10 MB, 0.0 s |
| the text that a character map has for 65,536 codes            | 2 KB   | more than 100 s        | fine, 18 MB, 0.0 s       |
| space behind the data of a stream                             | 2.1 MB | 47 s                   | fine, 71 MB, 0.1 s       |

What grew was held to the limit when it was complete. Now it counts while it grows. And of an
annotation that has to be drawn, no more than 262,144 numbers, choices, or bytes of text are read,
which is more than a page has room for. The most that one of the 51 takes is 715 MB, for 100 MB of
references. The slowest takes 2.6 s.

**A mistake without any harm in mind.** Members of an object stream cannot have data. If the word
`stream` stood behind one all the same, the library took data from the file, at the offsets that
belong to the object stream. That gave wrong data, or an index out of range and with it an error for
the whole document. 160 million documents from the fuzzer had not hit it, since the word has to
stand at the end of data that is compressed. Members have no data now, as with Poppler, MuPDF, and
PDFium.

### Honest documents

Is all that too strict for honest documents? A build that prints what counts said it for each
document of the corpora. 4 and 32 times its size are allowed beyond `MaxStream`. With the default,
no document keeps more than 1.4 times its size beyond it, or decodes more than 13.2 times. With 4
MiB it is 2.1 and 24.4 times. So none is refused. With 1 MB one is, a test file of qpdf that packs
400,000 times the word `null` into 4 KB; with 100 KB four are, and even with a `MaxStream` of 1 byte
only 19. Those that share a lot, with their 1,000 fields below one parent or a form dictionary of
334 KB, became faster on the way ([experiments.md](experiments.md#2-finding-and-copying-objects)).

### Time and large streams

Limits for memory do not limit time. The next documents have images that decode to nothing or to far
less than they cost, or streams that take a gigabyte to find out that they are too large. They are
made to stay just below the limits, `before` with the default `MaxStream` of 1 GiB that there was,
`now` with 256 MiB. In between, time was counted like bytes, but large streams were still converted
side by side:

| document                                                                         | size   | at first                | with time counted | now                           |
| -------------------------------------------------------------------------------- | ------ | ----------------------- | ----------------- | ----------------------------- |
| 200 JBIG2 images whose template is moved so that each pixel is decoded by itself | 270 KB | 51 s, 407 s of CPU time | 18 s, 140 s       | refused, 10.0 s, 40 s, 150 MB |
| 2,000 halftones                                                                  | 553 KB | 23 s, 181 s             | 6.5 s, 52 s       | refused, 1.9 s, 15 s, 12 MB   |
| 2,000 JPEG 2000 images with tiles of one pixel                                   | 621 KB | 67 s, 520 s, 7.7 GB     | refused at once   | refused, 0.0 s, 16 MB         |
| 1,000 JBIG2 images with a region of 30,000 x 30,000 pixels that they do not use  | 3.9 MB | 90 s, 717 s, 4.5 GB     | 65 s, 513 s       | refused, 9.9 s, 9.8 s, 120 MB |
| 100 streams that Flate twice and LZW unpack to 1 GiB                             | 232 KB | killed, with 95 GB      | 42 s, 95 GB       | refused, 3.5 s, 4.9 s, 580 MB |
| 20 streams that Flate twice unpacks to large JBIG2 dictionaries                  | 82 KB  | killed, with 94 GB      | 60 s, 95 GB       | refused, 2.1 s, 3.1 s, 620 MB |

Three rules brought that down. Time counts against the second limit, estimated from the work that is
done: pixels, code-blocks, letters, bytes that a later filter leaves nothing of. All large streams
together may take `MaxStream`, so there are fewer of them at the same time the larger they are. And
a low default helps against both.

What is left is time in proportion to `MaxStream`. The slowest data that is known costs 0.4 us of
CPU time for each byte that counts, which is 100 s with the default. The longest document that is
known keeps a core busy for 58 s: 200 JPEG 2000 images whose precincts are sorted by position, in a
file of 54 KB. With a `MaxStream` of 64 MiB the same file takes 0.05 s, because its images need more
than that and stay as they are. A service for files from strangers needs a clock of its own
([design.md](design.md#harmful-files)).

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
up to 1 MB. It found one mistake: when a document is refused, the report said how many streams had
not been converted so far, which depended on the number of goroutines. Now it is empty. `16afd2f`
has passed as many with a fourth seed. 12,362 of those were refused, and the slowest took 3.0 s.

### Low limits

The default was 1 GiB then, and no document of the corpora has a larger stream that any program
shows. So all these searches ran with a limit that never mattered, and what happens at the limit was
tested with a few streams made by hand. Then 41,473 documents up to 3 MB were flattened with limits
of 30 KB to 2 MB as well, 165,892 times, and each result was compared with the normal one. (The
harness split names at spaces, so it missed 2,922 more, nearly all of the veraPDF corpus.
`TestVariants` has them.) `Report.Unconverted` has to count what is different. It did not always:

| what was cut or left out without a word                                | results                                                                 |
| ---------------------------------------------------------------------- | ----------------------------------------------------------------------- |
| objects behind the limit in an object stream: fonts, images, pages     | 305                                                                     |
| regions of a JBIG2 image that did not fit, though the image itself did | 3 (of 4,038 from 673 documents with such images, with six other limits) |
| rows of a fax image whose height is not known                          | none there; 2 documents with limits of 4 and 16 KB                      |

With that default it took an object stream or a fax image of more than 1 GiB. But whoever follows
the advice to lower `MaxStream` for files from strangers would have met it. `TestVariants` compares
each result with that of a limit 16 times as high now. It made 712,768 of them from 44,548
documents, with limits from 4 KB on, and every difference is counted. The one exception is meant: a
lossless JPEG 2000 image with more samples than the limit becomes a JPEG.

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

Two gigabytes for 800 KB of data came from another gap: only pixels counted. The contexts of a
dictionary, its code tables, and lists of symbols did not. Now all memory that a JBIG2 image takes
counts while it has it, and `TestMemory` checks that with 13 images made for it
([experiments.md](experiments.md#118-hostile-documents)).

### Loops and growth

The one hang that the search for hostile variants found, once in 75,000 of them, was a JBIG2 image
that names itself as the data it shares: it waited for itself forever. Chance is a slow way to find
that. So there are two more kinds of changes, for all documents up to 60 KB:

- **Loops**: a reference leads to its own object, to those that lead to it, or to streams, or such
  references are put into dictionaries under the keys that the library follows. 1,479,280 variants
  of 18,491 documents, all with an end, after 0.2 s at most. With the version that had the hang, the
  test finds it at once.
- **Growth**: the elements of up to three lists or texts are repeated thousands of times, which
  makes work visible that grows with the square or cube of the size. 887,568 variants of the same
  documents. The slowest takes 1.5 s now.
- **Repetition**: pieces of syntax are drawn at random, joined, and repeated until they fill 16 KB,
  256 KB, and 2 MB, in 22 places of a document made by hand: between objects, in page contents, in
  strings, widths, functions, and so on. The time for each byte must not grow with the size. That is
  no change of a real document, and it found what those had not.

| what growth found                                                           | size   | before                | now                      |
| --------------------------------------------------------------------------- | ------ | --------------------- | ------------------------ |
| an expression for the visibility of a layer that contains itself            | 2 KB   | no end                | 0.0 s                    |
| lists of layers that name the same ones over and over                       | 8 KB   | 12.6 s                | 0.1 s                    |
| a list field whose 1,000 choices are the same text of 100 KB                | 100 KB | 100 MB for each field | counts against the limit |
| a character map that unpacks to 10 MB, read again for each field            | 22 KB  | 13 ms for each        | once                     |
| pages that share fields, with a text of 30 KB in the dictionary of the form | 97 KB  | 140 s                 | 2 s                      |

| what repetition found                                                          | size   | before | now    |
| ------------------------------------------------------------------------------ | ------ | ------ | ------ |
| `trailer%` over and over: each trailer was read up to the end of its line      | 2 MB   | 90 s   | 0.01 s |
| inline images without a space before `EI`: each looked for one up to the end   | 2 MB   | 283 s  | 0.02 s |
| lines that begin with `%` and hold the heads of objects                        | 2 MB   | 59 s   | 0.5 s  |
| 20,000 pages, each with a string that nothing closes (found by thinking of it) | 1.5 MB | 14 s   | 0.15 s |

After that, 1.7 million more repetitions found nothing.

Both also led to a mistake in a repair: fonts were kept by their dictionary, so a font that two
references lead to had the number of whichever goroutine came first, and the result was not always
the same. That never left the branch.

**A crash, after everything had passed.** When the work on memory was done, all of this ran once
more, and variant 570 of growth ended the program. Before the first stream is converted, the work is
divided among the goroutines, which needs the size of each image from its dictionary. That took
place just outside of the function that turns a panic into an error. A document that used up its
limit exactly there took the whole program down, and so would a mapped file that somebody cut short
in that moment. The gap was a few microseconds wide: the 739,640 variants with loops, the 356,376
with low limits, and the 1.6 million random ones of the same run had not hit it. Now one guard
surrounds everything that reads the document. The test for it has a document that is flattened again
and again with a limit that is a little higher each time, so that it is reached at each stage once.

A second review, of all that this section describes, found one more mistake in the same place: when
several goroutines asked for a font at the same time, each of them read it and counted that against
the limit. The results were right. But close to the limit, the number of goroutines decided whether
a document was refused. A build that prints what each document counted shows it: with eight
goroutines instead of one, one file counted more. Now the counts are the same for all 47,511 files
below 100 MB, in three runs for paper and one for the screen.

Two more reviews covered what came after that. One noticed that of the two passes over a fax image
only one counted. The other ran the tests with the race detector, where one document took more
memory, and two more time, than the tests allowed. The bounds were at fault, and are measured from
the same start now, whatever the pool holds. But the search for the reason also led to a command
that did nothing but collect garbage
([experiments.md](experiments.md#114-the-pool-and-the-garbage-collector)).

## 7. What is not covered

- **Time** is limited only by the size of the file and by `MaxStream`: a hostile file of 54 KB can
  take 58 s ([above](#time-and-large-streams)). A running call cannot be cancelled.
- **Negative generation numbers** are not read. In one document, made by hand, that hides an object:
  Poppler and Ghostscript show its text, MuPDF and the result a blank page.
- **AES-GCM** (ISO/TS 32003) follows the text of the specification. No file from another program was
  found to test with.
- **Windows** has only seen the tests in the repository, and no corpus. 32-bit platforms do not
  compile.
- **Intel processors** were not at hand. What the code does there was checked with emulated ones,
  how fast it is was not measured.
- **Microsoft Print to PDF** was not run for comparison.
- **What Acrobat shows** is known only from the standard and from files that Acrobat made.
