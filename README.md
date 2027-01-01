# pdf-flattener-go

Turns any PDF into a static, standardized set of pages, the way a print-to-PDF driver would. Pure
Go, no dependencies.

- **Kept**: what the pages show. Text stays text, lines stay lines.
- **Drawn into the page**: annotations and form fields that print.
- **Dropped**: metadata, tags, outlines, links, scripts, attachments, hidden layers, encryption, old
  revisions.
- **Converted**: JBIG2, JPEG 2000, CCITT, LZW, and other rare filters become Flate or JPEG, which
  every reader has.

The same input always gives the same bytes.

## Library

```sh
go get github.com/jeiang/pdf-flattener-go
```

```go
import flatten "github.com/jeiang/pdf-flattener-go"

out, err := flatten.Bytes(in, flatten.Options{})                    // in memory
report, err := flatten.File("out.pdf", "in.pdf", flatten.Options{}) // from file to file
```

The [documentation](https://pkg.go.dev/github.com/jeiang/pdf-flattener-go) explains the options, the
report, and the errors.

## Command

The [latest release](https://github.com/jeiang/pdf-flattener-go/releases/latest) has it for Linux,
macOS, and Windows. With Go, `go install github.com/jeiang/pdf-flattener-go/cmd/pdfflatten@latest`
builds it.

```sh
pdfflatten in.pdf out.pdf
pdfflatten -o directory *.pdf                        # into a directory that exists
pdfflatten -workers 1 -max-stream 64 in.pdf out.pdf  # little memory, or files from strangers
```

## What to expect

- **Speed**: on 8 cores (Ryzen 7 7800X3D), 3,600 documents of US government sites each second, and
  2,000 of Common Crawl ([benchmarks](docs/benchmarks.md)).
- **Memory**: a few MB besides the input for most documents, and hardly ever more than 100
  ([how much, and with which settings](docs/benchmarks.md#24-memory)).
- **Files from strangers**: a call cannot be cancelled, and a file made for it can take a minute.
  Lower `MaxStream`, and use a process that can be ended.
- **Not supported**: encryption for certificates, forms that consist of XFA alone, JPEG XL, and
  HTJ2K ([all limits](docs/design.md#limits)).
- **Platforms**: 64-bit only.

Design, benchmarks, tests, and everything that was tried are in [docs](docs/README.md).

## License

[MIT](LICENSE). These parts come from others:

- `internal/brotli/dictionary.bin`, which every build contains: [MIT](internal/brotli/LICENSE), by
  the Brotli Authors.
- `internal/jbig2/testdata`: [BSD-2-Clause](internal/jbig2/testdata/README), by the SerenityOS
  developers.
- `internal/jpx/testdata`: images that may only be used to test or claim conformance with JPEG 2000,
  under [terms of their own](internal/jpx/testdata/COPYRIGHT).
