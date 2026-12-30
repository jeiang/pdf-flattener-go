# pdf-flattener-go

Turns any PDF into a static, standardized set of pages, the way a print-to-PDF driver would. Pure Go, no
dependencies.

* **Kept**: what the pages show. Text stays text, lines stay lines.
* **Drawn into the page**: annotations, form fields, and comments that print.
* **Dropped**: metadata, tags, outlines, links, scripts, attachments, hidden layers, encryption, old revisions.
* **Converted**: JBIG2, JPEG 2000, CCITT, LZW, Brotli, and the other rarer filters. Streams in the result are Flate or
  JPEG, readable everywhere.

The result is PDF 1.7 and depends only on the input and the options: no dates, no random IDs, the same bytes for any number of cores.

## Use it

```go
import flatten "github.com/jeiang/pdf-flattener-go"

out, err := flatten.Bytes(in, flatten.Options{})                     // in memory
r, err := flatten.File("out.pdf", "in.pdf", flatten.Options{})       // from file to file
r, err := flatten.Write(w, in, flatten.Options{Password: "secret"})  // to an io.Writer
buf, r, err := flatten.Append(buf[:0], in, flatten.Options{})        // into memory that is used again
```

| option | |
|---|---|
| `Password` | user or owner password of an encrypted document |
| `Screen` | keep what a viewer shows. Otherwise the result is what the document prints as, which can differ in annotations and layers |
| `Workers` | most goroutines for one document, by default as many as are worth it |
| `MaxStream` | most bytes that one stream or image may unpack to, by default 1 GiB |

The `Report` says how many pages and objects there are, whether the file was damaged or encrypted, and how many fields have text that no font at hand can show. `File` replaces its target in one step,
which stays as it was if anything fails.

```sh
go build ./cmd/pdfflatten
./pdfflatten in.pdf out.pdf
./pdfflatten -o directory *.pdf
```

## What to expect

* **Speed**: @@SPEED@@. Conversion of scans is what takes time; a document without any takes @@PASS@@ on average.
* **Damaged and hostile files**: of @@FILES@@ documents of all kinds, @@OK@@ come out as sound documents. The others need a password, have no pages, or are no PDF. No input may crash the
  program that uses the library or make it use unlimited memory.
* **Not supported**: encryption for certificates, forms that consist of XFA alone, JPEG XL, and HTJ2K. Fonts that are not embedded stay that way.
* **Platforms**: 64-bit only. On amd64 the hot loops are in assembly for AVX2 and AVX-512, chosen at run time; elsewhere and with `-tags purego` everything is Go, with the same results.

How it works, what it was tested with, how fast it is, and why it is not faster is in [docs](docs/README.md).
