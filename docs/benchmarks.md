# Benchmarks

All numbers are from 29 December 2026 and commit 8c9d616 unless a table says otherwise.

- **Machine**: AMD Ryzen 7 7800X3D (Zen 4, 8 cores, no SMT, 32 KB L1 and 1 MB L2 for each core, 96
  MB L3), 93 GB of memory, Linux 7.4.0, Go 1.27.5. Nothing else ran, apart from an idle game server
  that uses about 5% of one core.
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
| elapsed                                         | **0.461 s**     | **4.11 s**       |
| input                                           | 2.43 GB/s       | 2.96 GB/s        |
| documents                                       | 3646/s          | 1937/s           |
| pages                                           | 102300/s        | 27600/s          |
| CPU time, user mode                             | 3.67 s          | 32.34 s          |
| CPU time, kernel                                | 0.03 s          | 0.62 s           |
| the first complete version, elapsed (user mode) | 2.60 s (19.3 s) | 15.1 s (112.7 s) |
| without assembly (`-tags purego`), elapsed      | 2.00 s          | 15.0 s           |

| govdocs, other ways to use it                     | elapsed |
| ------------------------------------------------- | ------- |
| one core                                          | 3.41 s  |
| one document at a time, 8 cores                   | 0.82 s  |
| from file to file on tmpfs, 8 documents at a time | 0.52 s  |
| from file to file on btrfs, 8 documents at a time | 0.60 s  |

Documents that need no conversion only cost their structure: 657 of them (48 MB, 6045 pages) take
21.7 ms on one core and 3.0 ms on eight, which is 2.2 and 16 GB/s, or 33 us for each on one core.

What limits it is section 5: all cores are busy, 99% of that in user mode, and the loops that take
most of the time run close to what the processor can do with their instructions.

**The last commit that changes code, `84848db`, is as fast.** What came after `8c9d616` are
corrections. Side by side, medians of six runs of each, in turn:

|              | govdocs, s | user, s | Common Crawl, s | user, s |
| ------------ | ---------- | ------- | --------------- | ------- |
| 8c9d616      | 0.464      | 3.68    | 4.07            | 32.23   |
| the last one | 0.463      | 3.69    | 4.06            | 32.17   |

## 2. This library

### 2.1 Cores

As many documents at a time as there are cores, with `taskset`. The largest documents are still
divided between cores, as nothing else is left for these at the end.

| cores | govdocs, elapsed | times as fast | Common Crawl, elapsed | times as fast |
| ----- | ---------------- | ------------- | --------------------- | ------------- |
| 1     | 3.408 s          | 1.00          | 29.51 s               | 1.00          |
| 2     | 1.730 s          | 1.97          | 15.24 s               | 1.94          |
| 4     | 0.889 s          | 3.83          | 7.84 s                | 3.76          |
| 6     | 0.597 s          | 5.71          | 5.34 s                | 5.53          |
| 8     | 0.462 s          | 7.37          | 4.19 s                | 7.05          |

CPU time in user mode grows from 3.38 to 3.68 s and from 28.9 to 32.2 s. A part of that is the
clock, which falls from 5.04 GHz with one busy core to 4.89 GHz with eight. The rest is the L3 cache
and the memory, which all cores share.

### 2.2 One document at a time

Here the eight cores have to work on the same document. No program can be faster than an eighth of
the time on one core, and none can divide the longest single chain of codes in it: a fax image, a
JBIG2 region, or an LZW stream has to be read from its start. "Bound" is the larger of both, summed
up over the documents.

| govdocs, time on one core | documents | one core, s | eight cores, s | bound, s |
| ------------------------- | --------- | ----------- | -------------- | -------- |
| below 0.5 ms              | 1370      | 0.126       | 0.109          | 0.022    |
| 0.5 to 2 ms               | 132       | 0.138       | 0.072          | 0.037    |
| 2 to 10 ms                | 114       | 0.527       | 0.146          | 0.106    |
| 10 to 100 ms              | 60        | 1.591       | 0.303          | 0.233    |
| more                      | 5         | 0.970       | 0.194          | 0.126    |
| all                       | 1681      | 3.352       | **0.824**      | 0.523    |

| Common Crawl, the first 996 documents, time on one core | documents | one core, s | eight cores, s | bound, s |
| ------------------------------------------------------- | --------- | ----------- | -------------- | -------- |
| below 0.5 ms                                            | 873       | 0.066       | 0.059          | 0.010    |
| 0.5 to 2 ms                                             | 55        | 0.055       | 0.033          | 0.009    |
| 2 to 10 ms                                              | 43        | 0.187       | 0.065          | 0.040    |
| 10 to 100 ms                                            | 20        | 0.783       | 0.168          | 0.116    |
| more                                                    | 5         | 2.187       | 0.309          | 0.273    |
| all                                                     | 996       | 3.277       | **0.633**      | 0.448    |

Short documents are far from the bound: waking a thread takes 50 us, so there is little to gain
below half a millisecond. What was done for the others is in
[experiments.md](experiments.md#91-one-document-at-a-time).

### 2.3 From file to file

The "floor" is a program that reads the same files and writes the finished results, without anything
in between. It shows what the kernel and the file system need.

|                                                    | elapsed, s | user, s | kernel, s | floor, s | floor, kernel, s |
| -------------------------------------------------- | ---------- | ------- | --------- | -------- | ---------------- |
| 869 small documents (63.9 MB), one core, in memory | 0.076      | 0.076   | 0.000     |          |                  |
| the same, tmpfs                                    | 0.116      | 0.082   | 0.037     | 0.029    | 0.029            |
| the same, btrfs                                    | 0.138      | 0.083   | 0.095     | 0.096    | 0.081            |
| govdocs, 8 at a time, in memory                    | 0.461      | 3.666   | 0.029     |          |                  |
| the same, tmpfs                                    | 0.520      | 3.630   | 0.501     | 0.099    | 0.761            |
| the same, btrfs                                    | 0.602      | 3.709   | 0.819     | 0.300    | 1.158            |

### 2.4 Memory and start-up

The command on each of the 9642 documents by itself, eight goroutines: the most memory that the
process ever held is 7.5 MB in the median, 18 MB for 90%, 97 MB for 99%, and 325 MB for 99.9% of
them. The largest needed 727 MB (200 JBIG2 scans of 8400 x 6900 pixels, of which each goroutine
decodes several at a time). Pages of a mapped input count, too.

From start to end, a process takes 0.73 ms for a document with one page. `true` takes 0.70 ms.

## 3. Other tools

Forty documents of each class, one process for each document, on one core, with results in memory.
Seconds for all forty. The loop alone, without any program, is in the first row. The lists are in
[data](data), the options in `scripts/compare-tools.sh`.

|                              | small    | text     | photos   | lzw       | ccitt    | jbig2     | jpx      |
| ---------------------------- | -------- | -------- | -------- | --------- | -------- | --------- | -------- |
| only the loop                | 0.14     | 0.13     | 0.13     | 0.14      | 0.13     | 0.14      | 0.14     |
| **pdfflatten**               | 0.23     | 0.22     | 0.24     | 0.25      | 0.61     | 4.02      | 5.29     |
| **pdfflatten**, 8 cores      | 0.25     | 0.26     | 0.28     | 0.27      | 0.37     | 1.24      | 1.20     |
| qpdf 12.4.3                  | 0.30     | 0.34     | 0.36     | 1.06      | 0.41     | 0.48      | 0.79     |
| mutool clean 1.28.5          | 0.32     | 0.36     | 0.46     | 0.31      | 0.43     | 0.54      | 1.28     |
| mutool convert               | 0.60 (3) | 0.76 (4) | 0.89 (4) | 0.57 (20) | 0.79 (1) | 1.58 (2)  | 2.65 (4) |
| pdfcpu 0.16.4 optimize       | 0.38 (1) | 0.52     | 0.48     | 0.41 (1)  | 0.46 (1) | 0.61      | 1.46     |
| pdftocairo 26.11.0           | 2.46     | 4.20     | 8.94     | 3.00      | 22.5     | 213.5 (1) | 102.6    |
| Ghostscript 10.08.1 pdfwrite | 2.70     | 5.70     | 5.29     | 4.04      | 12.4     | 100.8     | 70.7     |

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
| CCITT, govdocs, to pixels                | 12326 images, 142 MB               | 2339             | 4732 (libtiff)        | 2.0 times  |
| the same, only what changes between rows |                                    | 973              |                       | 4.9 times  |
| CCITT, Common Crawl, to pixels           | 20418 images, 297 MB               | 4813             | 10157 (libtiff)       | 2.1 times  |
| the same, only what changes between rows |                                    | 1884             |                       | 5.4 times  |
| JBIG2, govdocs, one by one               | 757 images, 19 MB                  | 1776             | 11627 (jbig2dec)      | 6.5 times  |
| the same, 16 at a time                   |                                    | 696              |                       | 16.7 times |
| JBIG2, Common Crawl, one by one          | 4243 images, 58 MB                 | 9017             | 62712 (jbig2dec)      | 7.0 times  |
| the same, 16 at a time                   |                                    | 6534             |                       | 9.6 times  |
| JPEG 2000, scanned books                 | 90 images, 920.6 million samples   | 445              | 2553 (OpenJPEG 2.5.4) | 5.7 times  |
| JPEG 2000, web documents                 | 426 images, 1280.9 million samples | 1451             | 6590 (OpenJPEG 2.5.4) | 4.5 times  |

DEFLATE, Brotli, AES, and RC4 are compared in [experiments.md](experiments.md): this library decodes
DEFLATE at 73% of the speed of libdeflate, which it hardly has to do, decrypts AES twice as fast as
OpenSSL, and RC4 1.4 times as fast.

## 5. What limits it

### 5.1 All cores work, and nearly only on this

If time were lost to waiting, to locks, or to the operating system, it would show here:

|                                                                                                   | govdocs | Common Crawl |
| ------------------------------------------------------------------------------------------------- | ------- | ------------ |
| CPU time divided by elapsed time, of 8                                                            | 8.0     | 8.0          |
| share of it in user mode                                                                          | 99.2%   | 98.1%        |
| share of that in the Go runtime, with garbage collection, but without copying and clearing memory | 1.1%    | 1.4%         |
| share of that in assembly, with copying and clearing memory                                       | 78.8%   | 68.6%        |

The last two are sums over `functions-*.tsv` in [data](data). From file to file, the kernel's part
is what the floor of section 2.3 needs, too: opening, mapping, and writing files.

### 5.2 What the cores do

Zen 4 can start six operations in every cycle. These are the shares of the six places, from the
processor's counters:

|                                                        | govdocs | Common Crawl |
| ------------------------------------------------------ | ------- | ------------ |
| work that counts                                       | 42.0%   | 42.1%        |
| work behind a branch that went the other way           | 10.9%   | 9.3%         |
| empty, no instructions yet, mostly after such a branch | 12.0%   | 10.2%        |
| empty, waiting for a load                              | 20.5%   | 21.5%        |
| empty, waiting for a result or a free unit             | 14.5%   | 16.9%        |

That is 2.52 and 2.53 operations in each cycle, most of them on 32 or 64 bytes. The loads that are
waited for come from the L1 and L2 caches: they are links in chains, such as the table look-up that
tells where the next code begins.

The memory is not what they wait for:

- It delivers 2.8 and 4.0 GB/s during these runs, and 57 GB/s if all cores do nothing but read
  (copying 29, clearing 78).
- A document that is flattened several times in a row comes from the L3 cache. On one core, all of
  govdocs take 3.352 s that way and 3.394 s when 1.1 GB of other documents have been in between:
  1.3% more. For the first 996 documents of Common Crawl it is 3.277 and 3.337 s, 1.8% more.

### 5.3 Loop by loop

For each loop that matters: its share of the CPU time, what it takes, and the least that it could
take, with the reason. Numbers of cycles for steps are from the profile of whole corpora, the others
from the measurements that the sections of [experiments.md](experiments.md) describe.

| loop                                  | govdocs | Common Crawl | takes                                            | at least   | because of                                                                                                                                                                                       |
| ------------------------------------- | ------- | ------------ | ------------------------------------------------ | ---------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| fax: codes to changes                 | 28.2%   | 5.6%         | 1230 million cycles for the test set             | 1070       | 58 million look-ups of 8 cycles that wait for each other, 15.7 million mispredictions that are in the data, 7.9 million horizontal codes, ends of rows ([4.4](experiments.md#44-what-limits-it)) |
| fax: changes to bytes                 | 3.4%    | 0.7%         | 27.5 cycles for 16 changes                       | 20         | instructions that only two of the four pipes execute                                                                                                                                             |
| JBIG2: 16 images in step              | 17.5%   | 6.3%         | 702 and 719 cycles for a chunk of 16 x 12 pixels | 572 to 590 | the same instructions without any dependency or data ([6.6](experiments.md#66-what-limits-it))                                                                                                   |
| JBIG2: one image                      | 2.6%    | 9.9%         | 10.4 cycles for a decision                       | 9.5        | a decoder that is told all contexts ([5.1](experiments.md#51-one-stream))                                                                                                                        |
| JPEG 2000: cleanup, 16 blocks in step | 3.8%    | 9.8%         | 91 and 90 cycles for a step                      | 52 to 54   | the same instructions without any dependency or data ([7.2](experiments.md#72-sixteen-blocks-in-step))                                                                                           |
| JPEG 2000: significance, the same     | 2.5%    | 6.2%         | 66 and 67 cycles for a step                      | 47 to 49   | the same                                                                                                                                                                                         |
| JPEG 2000: refinement, the same       | 0.8%    | 2.0%         | 70 and 62 cycles for a step                      | 20 to 21   | the same                                                                                                                                                                                         |
| wavelet, along rows                   | 0.9%    | 2.6%         | 14 cycles for 32 samples                         | 13         | the only unit that adds and shuffles 64 bytes                                                                                                                                                    |
| wavelet, between rows                 | 0.5%    | 1.5%         | 0.37 cycles for a sample                         | 0.25       | instructions                                                                                                                                                                                     |
| JPEG: cosine transform                | 1.0%    | 3.2%         | 53.5 cycles for a block                          | 36         | instructions                                                                                                                                                                                     |
| JPEG: codes                           | 0.3%    | 0.8%         | 1.32 cycles for a code                           | about 1    | instructions that only two of the four pipes execute                                                                                                                                             |
| DEFLATE: codes for scans              | 3.7%    | 1.2%         | 2.32 cycles for a changed byte                   | about 1.6  | instructions                                                                                                                                                                                     |
| DEFLATE: search                       | 2.2%    | 1.7%         | 1.81 cycles for a position                       | 1.41       | a loop that only does the loads ([3.2](experiments.md#32-the-general-encoder))                                                                                                                   |
| DEFLATE: decoder, in Go               | 0.2%    | 2.0%         | 1257 MB/s                                        | 1717 MB/s  | libdeflate                                                                                                                                                                                       |
| copies                                | 3.1%    | 4.4%         |                                                  |            | every byte of the result is written once; all cores together can copy 29 GB/s                                                                                                                    |
| all of these                          | 70.9%   | 57.9%        |                                                  |            |                                                                                                                                                                                                  |

The least values are not reachable with real data. They leave out cache misses, the states that have
to be stored, and the code that moves a lane from one block or image to the next, which alone is
4.7% of govdocs and 8.3% of Common Crawl. Even so, if every loop ran at its limit, govdocs would
take 13% less CPU time and Common Crawl 13% less.

The rest are some hundred functions. The largest without a known limit:

- govdocs: `jbig2.laneRow` 1.8%, `ccitt.(*Decoder).row2D` 1.4%, `flate.scanWordsAVX2` 1.3%,
  `rc4.groups` 1.1%, `codec.(*lzwDecoder).run` 1.0%, `runtime.memclrNoHeapPointers` 0.8%,
  `jpeg.tokensAVX512` 0.7%, `flate.tallyAVX512` 0.7%
- Common Crawl: `jpeg.tokensAVX512` 2.0%, `runtime.memclrNoHeapPointers` 1.7%, `mq.refinedBMI2`
  1.7%, `jbig2.laneRow` 1.4%, `jbig2.(*lines).decode` 1.3%, `flate.scanWordsAVX2` 1.3%,
  `jbig2.integer` 0.9%, `jpx.laneFloats` 0.8%

### 5.4 What is left

No profile and no counter shows a single obstacle anymore. Ideas that would still bring something
are in [experiments.md](experiments.md#12-not-done). Each is expected to save 2% of the CPU time of
Common Crawl or less. Some of these numbers are measured, some are upper bounds, some are estimates,
and for one idea there is none. For govdocs, decoding fax images in step might save up to 4%, if two
untested ideas worked. If all loops ran at the limits of section 5.3, which real data does not
allow, 13% would be saved. Bigger steps would need fewer instructions for the same decisions, that
is, other algorithms or another processor.

## 6. From the first version to this one

Every version was built again and measured in one go, the best of four rounds for govdocs and one
round for Common Crawl. What each step was is in [experiments.md](experiments.md). "Output" shows
that speed was not bought with larger files.

| commit  | what it brought                                                 | govdocs, s | user, s | Common Crawl, s | user, s | output, MB  |
| ------- | --------------------------------------------------------------- | ---------- | ------- | --------------- | ------- | ----------- |
| 631a666 | all image formats, decoders in Go                               | 2.595      | 19.32   | 15.07           | 112.7   | 1176, 12251 |
| 882a170 | annotations, form fields, layers                                | 2.635      | 19.51   | 15.18           | 114.2   | 1179, 12347 |
| 7b17897 | Brotli                                                          | 2.597      | 19.39   | 15.17           | 113.0   | 1179, 12347 |
| a75dfa2 | vector code for wavelets, cosine transform, colors, checksums   | 2.408      | 17.99   | 11.82           | 87.5    | 1179, 12347 |
| d3b7e26 | JBIG2: runs of pixels, windows of contexts                      | 1.530      | 12.01   | 11.31           | 83.9    | 1179, 12347 |
| c040781 | arithmetic decoder: both next states looked up                  | 1.533      | 12.02   | 11.24           | 83.7    | 1179, 12347 |
| fa6bb87 | JPEG 2000: code-blocks in assembly                              | 1.427      | 11.26   | 9.28            | 67.6    | 1179, 12347 |
| e66f37e | scans compressed row by row                                     | 1.060      | 8.32    | 8.12            | 59.0    | 1132, 12190 |
| a4c1811 | fax to compressed rows without pixels                           | 0.848      | 6.60    | 7.71            | 55.7    | 1130, 12183 |
| 48c8550 | each dictionary read once                                       | 0.801      | 6.28    | 7.07            | 53.1    | 1130, 12183 |
| 5735273 | work divided by its cost, also inside images                    | 0.805      | 6.38    | 7.51            | 55.5    | 1130, 12184 |
| c75efd0 | JPEG 2000: a row transformed in one pass                        | 0.767      | 6.07    | 6.24            | 48.7    | 1130, 12184 |
| 899684a | AES and RC4                                                     | 0.759      | 6.03    | 6.25            | 48.6    | 1131, 12186 |
| 7675024 | JBIG2: runs of any length                                       | 0.750      | 5.97    | 6.23            | 48.4    | 1131, 12186 |
| 13c40d9 | JPEG 2000: 16 code-blocks in step                               | 0.701      | 5.58    | 5.13            | 39.8    | 1131, 12186 |
| dc4073a | JBIG2: 16 images in step                                        | 0.565      | 4.45    | 4.79            | 36.9    | 1131, 12186 |
| d94e8df | fax: spans with AVX-512                                         | 0.557      | 4.40    | 4.76            | 36.7    | 1131, 12186 |
| d5447ab | scans written with AVX-512; more fax rows in vector code        | 0.515      | 4.07    | 4.69            | 36.2    | 1131, 12186 |
| fb03397 | LZW, run lengths                                                | 0.512      | 4.05    | 4.62            | 35.7    | 1131, 12186 |
| 2b9618c | DEFLATE: search and codes with vectors                          | 0.481      | 3.80    | 4.52            | 34.8    | 1131, 12182 |
| 0dc7420 | JBIG2: refinement a word at a time                              | 0.482      | 3.82    | 4.48            | 34.4    | 1131, 12182 |
| 94b7af0 | JPEG: codes 64 at a time                                        | 0.477      | 3.77    | 4.37            | 33.7    | 1131, 12182 |
| 506db34 | JBIG2 text; tables from fewer samples; less between the kernels | 0.467      | 3.68    | 4.24            | 32.7    | 1131, 12183 |
| 982dc4e | JPEG 2000: two rows at a time                                   | 0.467      | 3.68    | 4.17            | 32.2    | 1131, 12183 |
| 8c9d616 | corrections only                                                | 0.464      | 3.66    | 4.16            | 32.2    | 1131, 12183 |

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
