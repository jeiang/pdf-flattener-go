# Documentation

How to use the library is in its Go documentation: `go doc -all github.com/jeiang/pdf-flattener-go`.
This directory has the rest.

|                                  |                                                                                                |
| -------------------------------- | ---------------------------------------------------------------------------------------------- |
| [design.md](design.md)           | what flattening keeps and drops, how a document passes through, how the cores are used, limits |
| [benchmarks.md](benchmarks.md)   | how fast it is, against what, and what limits it                                               |
| [experiments.md](experiments.md) | everything that was tried, what it brought, failures included                                  |
| [testing.md](testing.md)         | how it was checked, what that found, what is not covered                                       |
| [research.md](research.md)       | specifications, techniques, facts about files in the wild, corpora                             |
| [data](data)                     | raw output of the measurements, lists of the documents they used                               |

## Running it again

The programs that everything is compared with come from the development shell
`nix develop .#verify`.

```sh
scripts/fetch-corpus.sh CORPORA            # 48 GB
scripts/benchmark.sh CORPORA OUT           # this library: corpora, cores, files, counters, profiles
scripts/compare-tools.sh CORPORA           # qpdf, MuPDF, Poppler, pdfcpu, Ghostscript
go run ./bench/corpus -h                   # flatten and check whole directories with other PDF software
go test ./... && go test -tags purego ./...
```
