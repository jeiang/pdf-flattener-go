# Benchmarks

All numbers are from 31 December 2026. The speed of the library was measured with commit `9506f9c`,
the memory and speed of the command with `8d14903`, and control groups with `9561af2`, unless a
table says otherwise. What came after each of these changes nothing that was measured with it.

- **Machine**: AMD Ryzen 7 7800X3D (Zen 4, 8 cores, no SMT, 32 KB L1 and 1 MB L2 for each core, 96
  MB L3), 93 GB of memory, Linux 7.4.0, Go 1.27.5. Nothing else ran, apart from an idle game server
  that uses less than 1% of one core.
- **Corpora**: _govdocs_, 1681 documents of US agencies, 1121 MB, 47,150 pages, many of them scans.
  _Common Crawl_, 7961 documents of the web, 12,181 MB, 113,333 pages. See
  [research.md](research.md#5-corpora).
- **Method**: `bench/speed` holds the documents in memory and flattens all of them in each round,
  after one round that does not count. The best round counts for the elapsed time, the average for
  CPU time. `scripts/benchmark.sh CORPORA OUT` measures sections 1, 2, and 5,
  `scripts/compare-tools.sh CORPORA` section 3, and the programs in `bench/native` section 4. The
  raw output is in [data](data).

## 1. In short

| in memory, all 8 cores                          | govdocs         | Common Crawl     |
| ----------------------------------------------- | --------------- | ---------------- |
| elapsed                                         | **0.466 s**     | **3.98 s**       |
| input                                           | 2.41 GB/s       | 3.06 GB/s        |
| documents                                       | 3608/s          | 1999/s           |
| pages                                           | 101200/s        | 28500/s          |
| CPU time, user mode                             | 3.70 s          | 31.55 s          |
| CPU time, kernel                                | 0.02 s          | 0.25 s           |
| the first complete version, elapsed (user mode) | 2.62 s (19.5 s) | 15.3 s (113.6 s) |
| without assembly (`-tags purego`), elapsed      | 2.07 s          | 15.4 s           |

| govdocs, other ways to use it                     | elapsed |
| ------------------------------------------------- | ------- |
| one core                                          | 3.58 s  |
| one document at a time, 8 cores                   | 0.84 s  |
| from file to file on tmpfs, 8 documents at a time | 0.52 s  |
| from file to file on btrfs, 8 documents at a time | 0.60 s  |

Documents that need no conversion only cost their structure: 657 of them (48 MB, 6045 pages) take
20.9 ms on one core and 2.8 ms on eight, which is 2.3 and 17 GB/s, or 32 us for each on one core.

What limits it is section 5: all cores are busy, 99% of that in user mode, and the loops that take
most of the time run close to what the processor can do with their instructions.

The work on memory, which came last, cost little of this. Measured in turn with the version before
it, govdocs takes 1.5% longer and Common Crawl 3.5% less, and on one core both need some more
cycles, 4.0% and 2.3% ([experiments.md](experiments.md#119-what-it-cost)).

## 2. This library

### 2.1 Cores

As many documents at a time as there are cores, with `taskset`. The largest documents are still
divided between cores, as nothing else is left for these at the end.

| cores | govdocs, elapsed | times as fast | Common Crawl, elapsed | times as fast |
| ----- | ---------------- | ------------- | --------------------- | ------------- |
| 1     | 3.582 s          | 1.00          | 29.80 s               | 1.00          |
| 2     | 1.794 s          | 2.00          | 15.10 s               | 1.97          |
| 4     | 0.906 s          | 3.95          | 7.72 s                | 3.86          |
| 6     | 0.612 s          | 5.85          | 5.26 s                | 5.66          |
| 8     | 0.468 s          | 7.66          | 4.06 s                | 7.35          |

CPU time in user mode grows from 3.55 to 3.71 s and from 29.5 to 31.6 s. A part of that is the
clock, which falls from 5.04 GHz with one busy core to 4.89 GHz with eight. The rest is the L3 cache
and the memory, which all cores share.

### 2.2 One document at a time

Here the eight cores have to work on the same document. No program can be faster than an eighth of
the time on one core, and none can divide the longest single chain of codes in it: a fax image, a
JBIG2 region, or an LZW stream has to be read from its start. "Bound" is the larger of both, summed
up over the documents.

| govdocs, time on one core | documents | one core, s | eight cores, s | bound, s |
| ------------------------- | --------- | ----------- | -------------- | -------- |
| below 0.5 ms              | 1379      | 0.125       | 0.112          | 0.022    |
| 0.5 to 2 ms               | 121       | 0.125       | 0.068          | 0.033    |
| 2 to 10 ms                | 116       | 0.531       | 0.149          | 0.109    |
| 10 to 100 ms              | 60        | 1.615       | 0.308          | 0.238    |
| more                      | 5         | 1.116       | 0.192          | 0.140    |
| all                       | 1681      | 3.513       | **0.829**      | 0.541    |

| Common Crawl, the first 996 documents, time on one core | documents | one core, s | eight cores, s | bound, s |
| ------------------------------------------------------- | --------- | ----------- | -------------- | -------- |
| below 0.5 ms                                            | 873       | 0.063       | 0.058          | 0.010    |
| 0.5 to 2 ms                                             | 54        | 0.051       | 0.031          | 0.008    |
| 2 to 10 ms                                              | 44        | 0.187       | 0.066          | 0.039    |
| 10 to 100 ms                                            | 20        | 0.797       | 0.178          | 0.117    |
| more                                                    | 5         | 2.262       | 0.304          | 0.283    |
| all                                                     | 996       | 3.359       | **0.636**      | 0.457    |

Short documents are far from the bound: waking a thread takes 50 us, so there is little to gain
below half a millisecond. What was done for the others is in
[experiments.md](experiments.md#91-one-document-at-a-time).

### 2.3 From file to file

The "floor" is a program that reads the same files and writes the finished results, without anything
in between. It shows what the kernel and the file system need.

|                                                    | elapsed, s | user, s | kernel, s | floor, s | floor, kernel, s |
| -------------------------------------------------- | ---------- | ------- | --------- | -------- | ---------------- |
| 869 small documents (63.9 MB), one core, in memory | 0.074      | 0.076   | 0.000     |          |                  |
| the same, tmpfs                                    | 0.114      | 0.082   | 0.034     | 0.029    | 0.029            |
| the same, btrfs                                    | 0.137      | 0.086   | 0.092     | 0.092    | 0.078            |
| govdocs, 8 at a time, in memory                    | 0.466      | 3.701   | 0.019     |          |                  |
| the same, tmpfs                                    | 0.523      | 3.688   | 0.440     | 0.093    | 0.702            |
| the same, btrfs                                    | 0.600      | 3.770   | 0.776     | 0.310    | 1.116            |

### 2.4 Memory

The most that the process of the command has, in MB, for each of the 9,642 documents of both corpora
by itself. The input does not count if it is mapped, which files from 1 MB on are, because the
system can drop its pages whenever it needs memory. A Go program that does nothing has 5 to 7.5 MB.
`8c9d616` is the version before the [work on memory](experiments.md#11-memory):

| goroutines | version   | half of the documents | 90% | 99% | 99.9% | the most |
| ---------- | --------- | --------------------- | --- | --- | ----- | -------- |
| 1          | `8c9d616` | 7.3                   | 9.3 | 38  | 106   | 310      |
|            | this one  | 7.5                   | 9.7 | 20  | 37    | 65       |
| 2          | `8c9d616` | 7.3                   | 11  | 50  | 153   | 322      |
|            | this one  | 7.5                   | 11  | 26  | 49    | 89       |
| 8          | `8c9d616` | 7.3                   | 13  | 89  | 317   | 667      |
|            | this one  | 7.5                   | 14  | 48  | 91    | 190      |

With the mapped input, the most is 233, 235, and 239 MB.

What happens if there is less? The 200 documents that need most, each in a control group with a
limit and without swap, where the input counts but can be dropped. So many of them fail:

| goroutines | 64 MB | 96 MB | 128 MB | 192 MB | 256 MB |
| ---------- | ----- | ----- | ------ | ------ | ------ |
| 1          | 0     | 0     | 0      | 0      | 0      |
| 2          | 2     | 0     | 0      | 0      | 0      |
| 8          | 41    | 7     | 2      | 0      | 0      |

With 64 MB this changes from run to run, since some need almost as much: a second run had 1 and 4 in
the first two rows. `docs/data/limits.txt` has one more, with 192 MB, where `systemd-run` itself
failed.

A process that goes on with the next document keeps its buffers and takes what it is given. All of
govdocs in one process, and the first 996 documents of Common Crawl. "Go's own" settings are
`GOGC=100` and no limit, which is what another program has that uses the library and sets nothing:

| documents at a time | goroutines for each | settings            | govdocs, MB | s    | Common Crawl, MB | s    |
| ------------------- | ------------------- | ------------------- | ----------- | ---- | ---------------- | ---- |
| 1                   | 1                   | `GOMEMLIMIT=48MiB`  | 49          | 3.89 | 49               | 3.74 |
| 1                   | 1                   |                     | 80          | 3.87 | 79               | 3.73 |
| 1                   | 1                   | Go's own            | 101         | 3.90 | 70               | 3.75 |
| 1                   | 2                   |                     | 94          | 2.37 | 95               | 2.17 |
| 1                   | 8                   |                     | 192         | 1.20 | 188              | 1.02 |
| 1                   | 8                   | Go's own            | 305         | 1.19 | 283              | 1.01 |
| 2                   | 1                   | `GOMEMLIMIT=64MiB`  | 64          | 1.97 | 64               | 2.08 |
| 2                   | 1                   |                     | 160         | 1.94 | 144              | 2.06 |
| 8                   | 1                   | `GOMEMLIMIT=128MiB` | 127         | 0.61 | 124              | 1.72 |
| 8                   | 1                   |                     | 217         | 0.59 | 249              | 1.70 |
| 8                   | 8                   |                     | 358         | 0.53 | 350              | 0.51 |
| 8                   | 8                   | Go's own            | 285         | 0.53 | 305              | 0.52 |

In a control group, the pages of files count as well. All of govdocs in one process, written to a
disk, fit into 64 MB with `GOMEMLIMIT=48MiB` and one goroutine, into 96 MB without that setting, and
into 144 MB with `GOMEMLIMIT=128MiB` and eight documents at a time, and so do the 996 documents of
Common Crawl, in five of five runs each. So 16 MiB are needed beyond what Go's limit counts. That
takes 4.3 instead of 3.8 s with one goroutine, because results go to the disk
[at once](experiments.md#1110-results-that-wait-for-the-disk) then.

The largest file of all corpora is `PDFBOX-1226-0.7z-0.pdf`, a file of 408 MB: 519 MB and 1.1 s with
one goroutine, 467 MB and 0.6 s with eight, for 925,354 pages and 1,850,712 objects. What a document
made for it can take is in [testing.md](testing.md#6-documents-made-to-do-harm).

### 2.5 Start-up

From start to end, a process takes 0.78 ms for a document with one page. `true` takes 0.44 ms.

## 3. Other tools

Forty documents of each class, one process for each document, on one core, with results in memory.
Seconds for all forty. The loop alone, without any program, is in the first row. The lists are in
[data](data), the options in `scripts/compare-tools.sh`.

|                              | small    | text     | photos   | lzw       | ccitt    | jbig2     | jpx      |
| ---------------------------- | -------- | -------- | -------- | --------- | -------- | --------- | -------- |
| only the loop                | 0.12     | 0.12     | 0.12     | 0.12      | 0.12     | 0.12      | 0.12     |
| **pdfflatten**               | 0.20     | 0.20     | 0.22     | 0.23      | 0.60     | 4.33      | 5.35     |
| **pdfflatten**, 8 cores      | 0.23     | 0.24     | 0.26     | 0.24      | 0.35     | 1.16      | 1.09     |
| qpdf 12.4.3                  | 0.27     | 0.34     | 0.41     | 1.04      | 0.43     | 0.53      | 0.91     |
| mutool clean 1.28.5          | 0.28     | 0.35     | 0.43     | 0.29      | 0.41     | 0.51      | 1.31     |
| mutool convert               | 0.57 (3) | 0.74 (4) | 0.88 (4) | 0.56 (20) | 0.77 (1) | 1.56 (2)  | 2.62 (4) |
| pdfcpu 0.16.4 optimize       | 0.32 (1) | 0.50     | 0.46     | 0.40 (1)  | 0.44 (1) | 0.59      | 1.44     |
| pdftocairo 26.11.0           | 2.38     | 4.16     | 8.91     | 2.99      | 22.8     | 213.5 (1) | 102.7    |
| Ghostscript 10.08.1 pdfwrite | 2.65     | 5.67     | 5.27     | 4.00      | 12.3     | 100.9     | 70.7     |

In parentheses: documents for which the program failed or took more than two minutes. MB written:

|                              | small | text | photos | lzw | ccitt | jbig2 | jpx |
| ---------------------------- | ----- | ---- | ------ | --- | ----- | ----- | --- |
| **pdfflatten**               | 2     | 13   | 75     | 7   | 67    | 205   | 245 |
| qpdf 12.4.3                  | 2     | 14   | 75     | 7   | 45    | 62    | 134 |
| mutool clean 1.28.5          | 2     | 14   | 75     | 9   | 45    | 62    | 132 |
| mutool convert               | 6     | 33   | 79     | 13  | 54    | 118   | 162 |
| pdfcpu 0.16.4 optimize       | 2     | 13   | 75     | 8   | 45    | 60    | 131 |
| pdftocairo 26.11.0           | 2     | 13   | 75     | 8   | 49    | 91    | 898 |
| Ghostscript 10.08.1 pdfwrite | 2     | 8    | 75     | 5   | 89    | 285   | 130 |

The most memory that a process held, in MB, the median of the forty and the largest. The mapped
input is part of it:

|                              | small  | text   | photos  | lzw    | ccitt   | jbig2   | jpx     |
| ---------------------------- | ------ | ------ | ------- | ------ | ------- | ------- | ------- |
| **pdfflatten**               | 7, 7   | 7, 8   | 7, 25   | 7, 11  | 9, 15   | 13, 69  | 19, 49  |
| **pdfflatten**, 8 cores      | 7, 9   | 7, 10  | 9, 28   | 7, 19  | 21, 38  | 23, 200 | 56, 105 |
| qpdf 12.4.3                  | 7, 8   | 7, 10  | 8, 14   | 7, 11  | 7, 9    | 7, 15   | 8, 41   |
| mutool clean 1.28.5          | 10, 11 | 10, 11 | 11, 14  | 10, 12 | 10, 11  | 10, 13  | 10, 25  |
| mutool convert               | 13, 41 | 13, 17 | 14, 47  | 13, 16 | 12, 34  | 13, 36  | 17, 56  |
| pdfcpu 0.16.4 optimize       | 20, 25 | 23, 29 | 21, 53  | 19, 28 | 21, 42  | 23, 54  | 26, 105 |
| pdftocairo 26.11.0           | 25, 31 | 26, 78 | 48, 153 | 26, 48 | 85, 219 | 87, 231 | 51, 341 |
| Ghostscript 10.08.1 pdfwrite | 34, 44 | 37, 50 | 34, 54  | 35, 47 | 32, 50  | 39, 64  | 61, 129 |

These programs do not all do the same:

- **qpdf, mutool, and pdfcpu** keep images as they are. JBIG2, CCITT, and JPEG 2000 are still in
  their results, so for the last three classes they copy what the others convert. They are here
  because they show how fast a document can be read and written.
- **pdftocairo and Ghostscript** interpret every page and write it anew. Ghostscript is the only
  other one of them that leaves none of the old compressions behind.
- **pdfflatten** converts all of them. For documents without such images it does a similar amount of
  work as qpdf.

## 4. The decoders against native libraries

One thread, the same streams for both, best of three. The native libraries are built with
`-O3 -march=native`; the programs are in `bench/native`. `libtiff` and `jbig2dec` produce pixels,
while this library can go straight to compressed rows.

|                                          |                                    | this library, ms | native, ms            | faster     |
| ---------------------------------------- | ---------------------------------- | ---------------- | --------------------- | ---------- |
| CCITT, govdocs, to pixels                | 12326 images, 142 MB               | 2361             | 4756 (libtiff)        | 2.0 times  |
| the same, only what changes between rows |                                    | 974              |                       | 4.9 times  |
| CCITT, Common Crawl, to pixels           | 20418 images, 297 MB               | 4830             | 10155 (libtiff)       | 2.1 times  |
| the same, only what changes between rows |                                    | 1849             |                       | 5.5 times  |
| JBIG2, govdocs, one by one               | 757 images, 19 MB                  | 1888             | 11608 (jbig2dec)      | 6.1 times  |
| the same, 16 at a time                   |                                    | 804              |                       | 14.4 times |
| JBIG2, Common Crawl, one by one          | 4243 images, 58 MB                 | 9267             | 62624 (jbig2dec)      | 6.8 times  |
| the same, 16 at a time                   |                                    | 6771             |                       | 9.2 times  |
| JPEG 2000, scanned books                 | 90 images, 920.6 million samples   | 456              | 2565 (OpenJPEG 2.5.4) | 5.6 times  |
| JPEG 2000, web documents                 | 426 images, 1280.9 million samples | 1508             | 6608 (OpenJPEG 2.5.4) | 4.4 times  |

DEFLATE, Brotli, AES, and RC4 are compared in [experiments.md](experiments.md): this library decodes
DEFLATE at 73% of the speed of libdeflate, which it hardly has to do, decrypts AES twice as fast as
OpenSSL, and RC4 1.4 times as fast.

## 5. What limits it

### 5.1 All cores work, and nearly only on this

If time were lost to waiting, to locks, or to the operating system, it would show here:

|                                                                                                   | govdocs | Common Crawl |
| ------------------------------------------------------------------------------------------------- | ------- | ------------ |
| CPU time divided by elapsed time, of 8                                                            | 8.0     | 8.0          |
| share of it in user mode                                                                          | 99.5%   | 99.2%        |
| share of that in the Go runtime, with garbage collection, but without copying and clearing memory | 0.9%    | 0.8%         |
| share of that in assembly, with copying and clearing memory                                       | 76.5%   | 67.7%        |

The last two are sums over `functions-*.tsv` in [data](data). From file to file, the kernel's part
is what the floor of section 2.3 needs, too: opening, mapping, and writing files.

### 5.2 What the cores do

Zen 4 can start six operations in every cycle. These are the shares of the six places, from the
processor's counters:

|                                                        | govdocs | Common Crawl |
| ------------------------------------------------------ | ------- | ------------ |
| work that counts                                       | 44.3%   | 44.2%        |
| work behind a branch that went the other way           | 11.1%   | 9.7%         |
| empty, no instructions yet, mostly after such a branch | 12.6%   | 10.5%        |
| empty, waiting for a load                              | 18.5%   | 19.2%        |
| empty, waiting for a result or a free unit             | 13.5%   | 16.5%        |

That is 2.66 and 2.65 operations in each cycle, most of them on 32 or 64 bytes. The loads that are
waited for come from the L1 and L2 caches: they are links in chains, such as the table look-up that
tells where the next code begins.

The memory is not what they wait for:

- It delivers 1.8 and 2.7 GB/s during these runs, and 57 GB/s if all cores do nothing but read
  (copying 29, clearing 78).
- A document that is flattened several times in a row comes from the L3 cache. On one core, all of
  govdocs take 3.513 s that way and 3.548 s when 1.1 GB of other documents have been in between:
  1.0% more. For the first 996 documents of Common Crawl it is 3.359 and 3.394 s, 1.0% more.

### 5.3 Loop by loop

For each loop that matters: its share of the CPU time, what it takes, and the least that it could
take, with the reason. Numbers of cycles for steps are from the profile of whole corpora, the others
from the measurements that the sections of [experiments.md](experiments.md) describe.

| loop                                  | govdocs | Common Crawl | takes                                            | at least   | because of                                                                                                                                                                                       |
| ------------------------------------- | ------- | ------------ | ------------------------------------------------ | ---------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| fax: codes to changes                 | 28.0%   | 5.7%         | 1230 million cycles for the test set             | 1070       | 58 million look-ups of 8 cycles that wait for each other, 15.7 million mispredictions that are in the data, 7.9 million horizontal codes, ends of rows ([4.4](experiments.md#44-what-limits-it)) |
| fax: changes to bytes                 | 3.4%    | 0.8%         | 27.5 cycles for 16 changes                       | 20         | instructions that only two of the four pipes execute                                                                                                                                             |
| JBIG2: 16 images in step              | 15.7%   | 5.3%         | 651 and 650 cycles for a chunk of 16 x 12 pixels | 572 to 590 | the same instructions without any dependency or data ([6.6](experiments.md#66-what-limits-it))                                                                                                   |
| JBIG2: one image                      | 3.3%    | 10.1%        | 10.4 cycles for a decision                       | 9.5        | a decoder that is told all contexts ([5.1](experiments.md#51-one-stream))                                                                                                                        |
| JPEG 2000: cleanup, 16 blocks in step | 3.7%    | 10.1%        | 90 and 90 cycles for a step                      | 52 to 54   | the same instructions without any dependency or data ([7.2](experiments.md#72-sixteen-blocks-in-step))                                                                                           |
| JPEG 2000: significance, the same     | 2.4%    | 6.5%         | 64 and 68 cycles for a step                      | 47 to 49   | the same                                                                                                                                                                                         |
| JPEG 2000: refinement, the same       | 0.8%    | 2.0%         | 70 and 62 cycles for a step                      | 20 to 21   | the same                                                                                                                                                                                         |
| wavelet, along rows                   | 0.9%    | 2.6%         | 14 cycles for 32 samples                         | 13         | the only unit that adds and shuffles 64 bytes                                                                                                                                                    |
| wavelet, between rows                 | 0.5%    | 1.5%         | 0.37 cycles for a sample                         | 0.25       | instructions                                                                                                                                                                                     |
| JPEG: cosine transform                | 1.0%    | 3.4%         | 53.5 cycles for a block                          | 36         | instructions                                                                                                                                                                                     |
| JPEG: codes                           | 0.2%    | 0.8%         | 1.32 cycles for a code                           | about 1    | instructions that only two of the four pipes execute                                                                                                                                             |
| DEFLATE: codes for scans              | 3.6%    | 1.2%         | 2.32 cycles for a changed byte                   | about 1.6  | instructions                                                                                                                                                                                     |
| DEFLATE: search                       | 2.2%    | 1.8%         | 1.81 cycles for a position                       | 1.41       | a loop that only does the loads ([3.2](experiments.md#32-the-general-encoder))                                                                                                                   |
| DEFLATE: decoder, in Go               | 0.2%    | 2.0%         | 1257 MB/s                                        | 1717 MB/s  | libdeflate                                                                                                                                                                                       |
| copies                                | 2.5%    | 4.0%         |                                                  |            | every byte of the result is written once; all cores together can copy 29 GB/s                                                                                                                    |
| all of these                          | 68.4%   | 57.9%        |                                                  |            |                                                                                                                                                                                                  |

The least values are not reachable with real data. They leave out cache misses, the states that have
to be stored, and the code that moves a lane from one block or image to the next, which alone is
4.2% of govdocs and 7.0% of Common Crawl. Even so, if every loop ran at its limit, govdocs would
take 12% less CPU time and Common Crawl 13% less.

The rest are some hundred functions. The largest without a known limit:

- govdocs: `flate.scanWordsAVX2` 1.8%, `ccitt.(*Decoder).row2D` 1.6%, `jbig2.laneRow` 1.4%,
  `rc4.groups` 1.1%, `codec.(*lzwDecoder).run` 1.0%, `flate.tallyAVX512` 0.7%, `flate.(*List).Each`
  0.7%, `jpeg.tokensAVX512` 0.7%
- Common Crawl: `jpeg.tokensAVX512` 2.1%, `mq.refinedBMI2` 1.7%, `jbig2.(*lines).decode` 1.4%,
  `runtime.memclrNoHeapPointers` 1.3%, `flate.scanWordsAVX2` 1.3%, `jbig2.laneRow` 1.0%,
  `jbig2.integer` 0.9%, `jpx.laneWords` 0.9%

### 5.4 What is left

No profile and no counter shows a single obstacle anymore. Ideas that would still bring something
are in [experiments.md](experiments.md#13-not-done). Each is expected to save 2% of the CPU time of
Common Crawl or less. Some of these numbers are measured, some are upper bounds, some are estimates,
and for one idea there is none. For govdocs, decoding fax images in step might save up to 4%, if two
untested ideas worked.

How much could it be in all? For the instructions that run now, there is an answer:

- If all loops of section 5.3 ran at their limits, which real data does not allow, it would be the
  12% and 13% given there.
- The other functions have 32% of the CPU time of govdocs and 42% of Common Crawl. No limit was
  worked out for any of them by itself: they are many, and the largest has 2.1%. But the counters
  give one for all of them. Zen 4 starts six operations in a cycle, and loses 11 to 18 cycles to a
  branch that was guessed wrong (_Software Optimization Guide for the AMD Zen4 Microarchitecture_,
  publication 57647, sections 2.8 and 2.9.8). If these functions lost 11 cycles each time and waited
  for nothing else, no load and no result, it would be 14% of the CPU time of govdocs and 19% of
  Common Crawl.

So these algorithms with these instructions cannot do with less than 75% of the CPU time of govdocs
and 67% of that of Common Crawl, however they are arranged. Fewer instructions for the same result
could, and nothing here excludes that: it would take other algorithms, or another processor. That is
as far as the proof goes.

## 6. From the first version to this one

Every version was built again and measured in one go, the best of four rounds for govdocs and one
round for Common Crawl. What each step was is in [experiments.md](experiments.md). "Output" shows
that speed was not bought with larger files.

| commit  | what it brought                                                 | govdocs, s | user, s | Common Crawl, s | user, s | output, MB  |
| ------- | --------------------------------------------------------------- | ---------- | ------- | --------------- | ------- | ----------- |
| 631a666 | all image formats, decoders in Go                               | 2.620      | 19.52   | 15.25           | 113.6   | 1176, 12251 |
| 882a170 | annotations, form fields, layers                                | 2.641      | 19.68   | 15.27           | 114.9   | 1179, 12347 |
| 7b17897 | Brotli                                                          | 2.635      | 19.54   | 15.08           | 113.5   | 1179, 12347 |
| a75dfa2 | vector code for wavelets, cosine transform, colors, checksums   | 2.399      | 18.16   | 11.70           | 88.0    | 1179, 12347 |
| d3b7e26 | JBIG2: runs of pixels, windows of contexts                      | 1.547      | 12.13   | 11.16           | 84.1    | 1179, 12347 |
| c040781 | arithmetic decoder: both next states looked up                  | 1.544      | 12.11   | 11.16           | 84.0    | 1179, 12347 |
| fa6bb87 | JPEG 2000: code-blocks in assembly                              | 1.437      | 11.36   | 9.13            | 67.8    | 1179, 12347 |
| e66f37e | scans compressed row by row                                     | 1.065      | 8.37    | 7.85            | 58.8    | 1132, 12190 |
| a4c1811 | fax to compressed rows without pixels                           | 0.851      | 6.65    | 7.40            | 55.7    | 1130, 12183 |
| 48c8550 | each dictionary read once                                       | 0.810      | 6.33    | 7.01            | 53.3    | 1130, 12183 |
| 5735273 | work divided by its cost, also inside images                    | 0.810      | 6.42    | 7.22            | 55.6    | 1130, 12184 |
| c75efd0 | JPEG 2000: a row transformed in one pass                        | 0.772      | 6.11    | 6.29            | 48.9    | 1130, 12184 |
| 899684a | AES and RC4                                                     | 0.772      | 6.09    | 6.33            | 49.2    | 1131, 12186 |
| 7675024 | JBIG2: runs of any length                                       | 0.759      | 6.01    | 6.30            | 48.9    | 1131, 12186 |
| 13c40d9 | JPEG 2000: 16 code-blocks in step                               | 0.707      | 5.61    | 5.17            | 40.0    | 1131, 12186 |
| dc4073a | JBIG2: 16 images in step                                        | 0.567      | 4.49    | 4.85            | 37.2    | 1131, 12186 |
| d94e8df | fax: spans with AVX-512                                         | 0.557      | 4.41    | 4.81            | 37.1    | 1131, 12186 |
| d5447ab | scans written with AVX-512; more fax rows in vector code        | 0.515      | 4.06    | 4.72            | 36.4    | 1131, 12186 |
| fb03397 | LZW, run lengths                                                | 0.517      | 4.08    | 4.67            | 36.1    | 1131, 12186 |
| 2b9618c | DEFLATE: search and codes with vectors                          | 0.482      | 3.83    | 4.52            | 35.0    | 1131, 12182 |
| 0dc7420 | JBIG2: refinement a word at a time                              | 0.485      | 3.81    | 4.48            | 34.6    | 1131, 12182 |
| 94b7af0 | JPEG: codes 64 at a time                                        | 0.480      | 3.79    | 4.44            | 34.1    | 1131, 12182 |
| 506db34 | JBIG2 text; tables from fewer samples; less between the kernels | 0.468      | 3.70    | 4.24            | 32.8    | 1131, 12183 |
| 982dc4e | JPEG 2000: two rows at a time                                   | 0.468      | 3.68    | 4.19            | 32.3    | 1131, 12183 |
| 8c9d616 | corrections only                                                | 0.463      | 3.67    | 4.21            | 32.4    | 1131, 12183 |
| 9506f9c | less memory, limits for hostile files, corrections              | 0.467      | 3.70    | 4.06            | 31.6    | 1131, 12183 |

## 7. What was not measured

- **Other processors.** All of this is one AMD Zen 4 processor with a large L3 cache. On Intel's,
  64-byte instructions behave differently, and on processors without AVX-512 the images of a
  document are decoded one by one. `scripts/test-cpus.sh` checks that the results are right there,
  not how fast they come.
- **ARM** runs the version in Go. Its speed against the assembly on the same machine is in
  section 1.
- **A cold disk.** Files were in the page cache. With one that reads 5 GB/s, reading govdocs takes
  0.2 s.
- **Microsoft Print to PDF** itself.
