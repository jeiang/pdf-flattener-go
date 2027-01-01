# Research

What was read, what it said, and what that decided. Facts about files in the wild come from the
corpora at the end. "Verified" means that it was checked against files or other programs, as
described in [testing.md](testing.md).

## 1. What "flattening" means

The model is a print driver that writes PDF. Its output has text as text with embedded fonts, lines
as lines, images in a few common encodings, one page after the other, and nothing a reader could
click, edit, sign, or hide. That is general knowledge of such drivers; Microsoft Print to PDF itself
was not run for this work, since it needs Windows.

What the standard says about the parts that need a decision:

| question                                            | source                                                                                                                | decision                                                                                 |
| --------------------------------------------------- | --------------------------------------------------------------------------------------------------------------------- | ---------------------------------------------------------------------------------------- |
| which annotations print                             | ISO 32000, 12.5.3: Hidden, Print, NoView                                                                              | with Print and without Hidden; for `Options.Screen` without Hidden and NoView            |
| how an appearance maps to the page                  | ISO 32000, 12.5.5, the algorithm with the matrix A                                                                    | the same                                                                                 |
| NoRotate                                            | 12.5.3                                                                                                                | the upper left corner stays, the rest is turned                                          |
| which layers print                                  | 8.11.4: default configuration, usage application dictionaries with event Print, membership and visibility expressions | the same, with event View for `Options.Screen`                                           |
| what an annotation without an appearance looks like | 12.5.6 for each kind, 12.7.4 for fields                                                                               | drawn from the dictionary                                                                |
| which color a device color is                       | 14.11.5 output intents                                                                                                | kept, since dropping them shifts colors in readers that honor them (seen in Ghostscript) |

pdfium's `FPDFPage_Flatten` (`fpdfsdk/fpdf_flatten.cpp`, read, not used) draws annotations into the
page and leaves the rest of the document alone. qpdf has `--flatten-annotations=print|screen` and
does the same. Ghostscript's pdfwrite interprets each page and writes new content, which changes
fonts and images. None of them reduces the filters to those that every reader has without also
rewriting the content.

## 2. Filters

ISO 32000-2, 7.4, lists ten. Readers in browsers and embedded systems have trouble with JBIG2, JPEG
2000, CCITT, and Crypt; Flate and DCT work everywhere. The PDF Association's list of extensions adds
Brotli (<https://pdfa.org/extensions/>,
<https://pdfa.org/download-area/publications/pdf-extension-brotli.pdf>), which only new readers
know. ISO/TS 32003 adds AES-GCM.

| filter    | specification                                  | notes                                                                                                    |
| --------- | ---------------------------------------------- | -------------------------------------------------------------------------------------------------------- |
| Flate     | RFC 1950, RFC 1951                             | streams that break off or have a wrong checksum are common; readers use what is there                    |
| LZW       | ISO 32000, 7.4.4; TIFF 6.0                     | the code length grows one entry early by default (`EarlyChange`)                                         |
| CCITT     | ITU-T T.4, T.6                                 | rows that end early, missing end codes, and fill bits are common; some rows begin with runs of no pixels |
| JBIG2     | ITU-T T.88 (2000) with amendments 1 to 3       | see below                                                                                                |
| JPEG 2000 | ITU-T T.800 (2015), conformance files of T.803 | see below                                                                                                |
| DCT       | ITU-T T.81                                     | passed on as it is; the encoder has half the steps of the tables in annex K as a limit                   |
| Brotli    | RFC 7932, large windows of RFC 9841            | shared dictionaries are not supported                                                                    |

### JBIG2

- Table B.7 of the edition of 2000 has a typing error: the lowest range of one line starts at -33,
  not -32. Verified with the files of SerenityOS.
- The field for the adaptive pixels of the extended template (amendment 2) is called 32 bytes long,
  but twelve pixels take 24. Verified the same way.
- Encoders strip trailing 0x7F 0xFF pairs, and some strip more than allowed. A decoder has to go on
  with ones for a long time after the end of the data.
- Test files: the suite behind <https://nico.github.io/jbig2-bench/>, whose files are in the tests
  of SerenityOS (BSD 2-Clause), decodes to one and the same image in all variants. pdf.js issue
  20529 discusses the same files.

### JPEG 2000

- OpenJPEG 2.5.4 is the reference in practice. Two places differ from the standard: its constant for
  2/K in the 9-7 transform is slightly off, which shows only at 16 bits, and so is its threshold for
  regions of interest.
- In PDF, `ColorSpace` of the image dictionary wins over what the file says, except for the kind of
  a luma-chroma transform; `SMaskInData` selects an alpha channel inside the image (ISO 32000,
  7.4.9).
- Kinds of images in the corpora: see section 4.

### Encryption

Security handlers of revisions 2 to 6, and 7 of ISO/TS 32003. Passwords are in PDFDocEncoding up to
revision 4 and in UTF-8 after SASLprep (RFC 4013) from 5 on. Verified with files from qpdf for
revisions 2 to 6. AES-GCM follows the text of the specification; no file to verify it with was found
in the corpora.

## 3. Techniques

| technique                                                                  | from                                                                                        | used in                                                      |
| -------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------- | ------------------------------------------------------------ |
| bit reader that refills without a branch, literals in groups               | Fabian Giesen's articles on bit readers; libdeflate 1.27 (MIT)                              | `internal/flate`                                             |
| turning a bitmap of nonzero bytes into a list of positions                 | simdjson                                                                                    | `internal/flate/rows`                                        |
| one comparison for both exits of the arithmetic decoder                    | David Taubman's description of MQ software conventions, OpenJPEG                            | `internal/mq`                                                |
| lists of changes instead of pixels for fax                                 | xpdf and pdf.js                                                                             | `internal/ccitt`                                             |
| DCT with five multiplications                                              | Arai, Agui, Nakajima; libjpeg's `jfdctflt.c`                                                | `internal/jpeg`                                              |
| norms of the wavelet bases, to know what a step does to pixels             | OpenJPEG `dwt.c`                                                                            | choice of the JPEG tables                                    |
| 16 independent streams of arithmetic code in the lanes of vector registers | the way graphics processors run many threads; no source was read for it                     | `internal/jpx/lanes_amd64.s`, `internal/jbig2/lanes_amd64.s` |
| many blocks of AES-CBC at once                                             | FIPS 197, and that CBC decryption needs only the block before                               | `internal/cbc`                                               |
| RC4 with loads ahead of the swaps                                          | OpenSSL's `crypto/rc4/asm/rc4-x86_64.pl`, which looks one place ahead                       | `internal/rc4`                                               |
| what an instruction of Zen 4 costs, and on which pipes it runs             | measured here ([experiments.md](experiments.md)), for lack of a source that lists the pipes | all assembly                                                 |

No code was copied. Where an idea came from a program, the table names it.

Other Go implementations exist for some codecs (for example `gobig2` for JBIG2, `d-fuji/jpeg2000`
and `mrjoshuak/go-jpeg2000`). They were not used: the goal was few dependencies, and none was built
for speed. Go's standard library supplies MD5, SHA-2, AES for processors without instructions for
it, and the sorting and formatting functions.

## 4. What real files look like

43,390 documents with 1.84 million pages, counted with this library's parser:

|                                                                  | documents                                                                            |
| ---------------------------------------------------------------- | ------------------------------------------------------------------------------------ |
| encrypted                                                        | 1269                                                                                 |
| layers                                                           | 1516, of which 206 have some that are off, 37 a base state of off, 274 a print event |
| output intents                                                   | about 1220 with three colors, 377 with four                                          |
| forms whose appearances are to be made again (`NeedAppearances`) | 397                                                                                  |
| XFA                                                              | 305                                                                                  |
| dictionaries with the same key twice                             | about 284, with different values in 120                                              |
| inline images behind filters other than Flate                    | CCITT 180 (1.07 million images), DCT 43, ASCII or run length 45, LZW 4               |

1.68 million annotations, nearly all of them links. In all 47,525 documents, 160,754 annotations
print and have no appearance, in 4,023 documents: 114,322 links, 44,392 fields, 360 notes, 320
drawings in ink, 276 lines, 237 highlights, 207 free texts, 168 stamps, and a few others. In 186 of
the documents that ask for new appearances, 1,376 fields have one that no longer shows their value.

| images | Common Crawl, 7961 documents              | govdocs, 1681 documents |
| ------ | ----------------------------------------- | ----------------------- |
| CCITT  | 22,018, 6.3 GB of pixels (21,333 Group 4) | 14,241, 2.7 GB          |
| JBIG2  | 8,629, 5.3 GB                             | 806, 0.56 GB            |

What follows from that: scans dominate the work, not text.

## 5. Corpora

`scripts/fetch-corpus.sh DIR` downloads them: 47,525 PDF files with 46.8 GB, and 1.6 GB in other
files. Nothing of them is in this repository except files that carry a license for it, in `testdata`
directories.

| name                                                             | source                                                                    | what for                                                    |
| ---------------------------------------------------------------- | ------------------------------------------------------------------------- | ----------------------------------------------------------- |
| govdocs                                                          | Digital Corpora, govdocs1, zip files 000 to 777                           | real documents of US agencies                               |
| ccmain                                                           | CC-MAIN-2021-31-PDF-UNTRUNCATED (SafeDocs, Common Crawl), eight zip files | real documents of the web                                   |
| archive                                                          | 23 files of scanned books from the Internet Archive                       | JPEG 2000 and JBIG2 in layers                               |
| stress                                                           | `labs.pdfa.org/stressful-corpus`                                          | attachments of bug trackers, many of them broken or hostile |
| pdfjs, qpdf, pdfbox, pdfcpu, poppler                             | the tests of these programs                                               | features and bugs of readers                                |
| verapdf, pdf20examples, pdf-differences, safedocs, format-corpus | PDF Association and others                                                | PDF/A, PDF 2.0, disputed cases                              |
| jbig2-suite, serenity, openjpeg-data                             | see section 2                                                             | codecs                                                      |

The PDF Association keeps an index of such collections:
<https://github.com/pdf-association/pdf-corpora>.
