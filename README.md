# pdf-flattener-go

Turns any PDF into a static, standardized set of pages, the way a print-to-PDF driver would. Pure
Go, no dependencies.

- **Kept**: what the pages show. Text stays text, lines stay lines.
- **Drawn into the page**: annotations, form fields, and comments that print.
- **Dropped**: metadata, tags, outlines, links, scripts, attachments, hidden layers, encryption, old
  revisions.
- **Converted**: JBIG2, JPEG 2000, CCITT, LZW, Brotli, and the other rarer filters. Streams in the
  result are Flate or JPEG, readable everywhere. What cannot be decoded stays as it is, and the
  report counts it. Small images that are written into the content of a page keep their filters,
  too.

The result is PDF 1.7 and depends only on the input and the options: no dates, no random IDs, the
same bytes for any number of cores.

## Use it

```go
import flatten "github.com/jeiang/pdf-flattener-go"

out, err := flatten.Bytes(in, flatten.Options{})                     // in memory
r, err := flatten.File("out.pdf", "in.pdf", flatten.Options{})       // from file to file
r, err := flatten.Write(w, in, flatten.Options{Password: "secret"})  // to an io.Writer
buf, r, err := flatten.Append(buf[:0], in, flatten.Options{})        // into memory that is used again
```

| option      |                                                                                                                                                                                                                               |
| ----------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `Password`  | user or owner password of an encrypted document                                                                                                                                                                               |
| `Screen`    | keep what a viewer shows. Otherwise the result is what the document prints as, which can differ in annotations and layers                                                                                                     |
| `Workers`   | most goroutines for one document, by default as many as are worth it                                                                                                                                                          |
| `MaxStream` | most bytes that one stream or image may unpack to, by default 1 GiB. Larger ones stay as they are, with [exceptions](docs/design.md#harmful-files) for JBIG2 and JPEG 2000. Lower it, and `Workers`, for files from strangers |

The `Report` says how many pages and objects there are, whether the table of objects was damaged and
made anew, whether the document was encrypted, how many fields and comments have text that no font
at hand can show, and how many streams could not be converted. `File` replaces its target in one
step, which stays as it was if anything fails.

```sh
go build ./cmd/pdfflatten
./pdfflatten in.pdf out.pdf
./pdfflatten -o directory *.pdf   # several at a time, into a directory that exists
```

## What to expect

- **Speed**: on the 8 cores of a Ryzen 7 7800X3D, 3,600 documents of US government sites each second
  (2.4 GB/s) and 1,900 of Common Crawl (3.0 GB/s), JBIG2, JPEG 2000, and fax images included.
  Converting such images is what takes time. A document without any takes 33 µs on one core.
- **Damaged files**: of 47,525 documents of all kinds, 47,109 come out as sound documents. The
  others need a password, are encrypted in a way that is not supported, have no pages, or are no
  PDF.
- **Hostile files**: no input may crash the program that uses the library, and memory and output are
  limited by `MaxStream` and the size of the file. Time is not, and a running call cannot be
  cancelled. If that matters, run it in a process that you can end
  ([more](docs/design.md#harmful-files)).
- **Not supported**: encryption for certificates, forms that consist of XFA alone, JPEG XL, and
  HTJ2K ([all limits](docs/design.md#limits)). Fonts that are not embedded stay that way.
- **Platforms**: 64-bit only. On amd64 the hot loops are in assembly for AVX2 and AVX-512, chosen at
  run time; elsewhere and with `-tags purego` everything is Go, with the same results.

How it works, what it was tested with, how fast it is, and why it is not faster is in
[docs](docs/README.md).
