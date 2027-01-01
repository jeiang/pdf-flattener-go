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

| option      |                                                                                                                                                                                                                            |
| ----------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `Password`  | user or owner password of an encrypted document                                                                                                                                                                            |
| `Screen`    | keep what a viewer shows. Otherwise the result is what the document prints as, which can differ in annotations and layers                                                                                                  |
| `Workers`   | most goroutines for one document, by default as many as are worth it                                                                                                                                                       |
| `MaxStream` | most bytes that one stream or image may unpack to, by default 256 MiB. Larger ones stay as they are, except that lossless JPEG 2000 becomes JPEG. It also limits the [memory](docs/design.md#harmful-files) for a document |

The `Report` says how many pages and objects there are, whether the table of objects was damaged and
made anew, whether the document was encrypted, how many fields and comments have text that no font
at hand can show, and how many streams could not be converted. `File` replaces its target in one
step, which stays as it was if anything fails.

```sh
go build ./cmd/pdfflatten
./pdfflatten in.pdf out.pdf
./pdfflatten -o directory *.pdf   # several at a time, into a directory that exists
./pdfflatten -workers 1 -max-stream 64 in.pdf out.pdf   # with little memory
```

## What to expect

- **Speed**: on the 8 cores of a Ryzen 7 7800X3D, 3,600 documents of US government sites each second
  (2.4 GB/s) and 2,000 of Common Crawl (3.1 GB/s), JBIG2, JPEG 2000, and fax images included.
  Converting such images is what takes time. A document without any takes 32 µs on one core.
- **Damaged files**: of 47,525 documents of all kinds, 47,113 come out as sound documents. The
  others need a password, are encrypted in a way that is not supported, have no pages, or are no
  PDF.
- **Hostile files**: no input may crash the program that uses the library. Memory, output, and time
  are limited by `MaxStream` and the size of the file ([more](docs/design.md#harmful-files)). A
  running call cannot be cancelled.
- **Not supported**: encryption for certificates, forms that consist of XFA alone, JPEG XL, and
  HTJ2K ([all limits](docs/design.md#limits)). Fonts that are not embedded stay that way.
- **Platforms**: 64-bit only. On amd64 the hot loops are in assembly for AVX2 and AVX-512, chosen at
  run time; elsewhere and with `-tags purego` everything is Go, with the same results.

## Where memory is scarce

The most that the process of the command has besides its input, in MB, for 9,642 documents of the
web and of US government sites, each in a process of its own:

| goroutines | half of the documents | 99% | 99.9% | the most |
| ---------- | --------------------- | --- | ----- | -------- |
| 1          | 7.5                   | 20  | 37    | 65       |
| 2          | 7.5                   | 26  | 49    | 89       |
| 8          | 7.5                   | 48  | 91    | 190      |

A program that does nothing has 5 to 7.5 MB. In a control group with a limit, the 200 documents that
need most are converted with 96 MB and one or two goroutines, and with 192 MB and eight.

A process that goes on with the next document keeps its buffers. All 1,681 documents of government
sites, 1.1 GB, in one process:

| documents at a time | goroutines for each | `GOMEMLIMIT` | MB  | seconds |
| ------------------- | ------------------- | ------------ | --- | ------- |
| 1                   | 1                   | 48MiB        | 49  | 3.9     |
| 1                   | 1                   |              | 80  | 3.9     |
| 8                   | 1                   | 128MiB       | 127 | 0.61    |
| 8                   | 8                   |              | 358 | 0.53    |

The first of these runs in a control group of 64 MB, where results that the disk does not have yet
count, too. `File` sends them there early if the group has little memory.

- **`Workers`** decides most. 1 or 2 are enough if several documents are converted at the same time.
- **`File` and `Write`** hand results on as they are finished. `Bytes` and `Append` hold all of it.
  `File` also maps its input, which the system can drop and read again.
- **`MaxStream`** decides what a hostile file can take. The worst ones that were made for the tests
  need 0.8 GB with the default and 0.6 GB with `64 << 20`, with which 21 of 47,525 documents come
  out different. Such a stream stays as it is, and `Report.Unconverted` counts it.
- **`GOMEMLIMIT`**, or `debug.SetMemoryLimit`, at 16 MB less than what the process may have. The
  library leaves the garbage collector alone. The command sets a limit of 64 MiB for each document
  at a time and 16 MiB for each of its goroutines, unless the variable is there.

What the memory is needed for, and what was done about it, is in [design.md](docs/design.md#memory)
and [experiments.md](docs/experiments.md#11-memory).

## More

How it works, what it was tested with, how fast it is, and why it is not faster is in
[docs](docs/README.md).
