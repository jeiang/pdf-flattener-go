# Experiments

Everything that was tried to make this library fast or right, what it did, and what became of it.
Failures are here too. Measurements are from the machine and corpora described in
[benchmarks.md](benchmarks.md) unless an entry says otherwise. "kept" and "dropped" say whether the
idea is in the code.

Times for whole corpora are CPU time in user mode for all documents once, with eight documents at a
time, unless they say "wall". Times for a single codec are for one thread.

## 1. Reading and writing files

Median times of a loop that only moves data (`bench/iostrategy`), in GB/s. "tmpfs" is /dev/shm,
"btrfs" the disk with a warm page cache.

| strategy, tmpfs          | 64 KB | 256 KB | 1 MB | 8 MB | 64 MB | 512 MB |
| ------------------------ | ----- | ------ | ---- | ---- | ----- | ------ |
| read + write             | 4.1   | 5.4    | 5.6  | 5.8  | 3.6   | 3.6    |
| mmap + write             | 3.3   | 4.8    | 5.5  | 5.8  | 4.7   | 4.3    |
| copy_file_range          | 4.4   | 5.9    | 6.2  | 6.5  | 4.6   | 4.4    |
| mmap + pwrite, 8 threads | 2.8   | 4.4    | 5.4  | 4.6  | 4.0   | 3.8    |
| mmap both, 8 threads     |       |        |      | 6.2  | 10.0  | 9.8    |

| strategy, btrfs | 64 KB    | 256 KB   | 1 MB     | 8 MB     | 64 MB    | 512 MB  |
| --------------- | -------- | -------- | -------- | -------- | -------- | ------- |
| read + write    | 18.5 us  | 26.3 us  | 78.6 us  | 532 us   | 8.1 ms   | 76.9 ms |
| mmap + write    | 21.9 us  | 26.9 us  | 65.1 us  | 364 us   | 4.9 ms   | 47.2 ms |
| copy_file_range | 16-19 us | 16-19 us | 16-19 us | 16-19 us | 16-19 us | 27 us   |

- **Parallel writes to one file do not help** (dropped): `pwrite` from eight threads is as fast as
  one writer on btrfs and slower on tmpfs. The kernel locks the inode.
- **Mapping the output** (dropped) is twice as fast for huge files on tmpfs, but far slower on
  btrfs.
- **Mapping the input from 1 MB on, reading it below** (kept): that is where the lines cross.
- **`copy_file_range` with shared extents** (not done): on btrfs it costs the same 20 us for any
  size, because nothing is copied. It needs source and target offsets that are equal modulo 4096, so
  the output would need padding, and it helps only where the file system can share.
- **Package os against direct system calls** (direct calls kept): for each small document package os
  added 7.6 `fcntl`, 2 `epoll_ctl`, and 1 `lstat`. For 869 documents of 73 KB on average, one at a
  time: tmpfs 0.1384 s user + 0.0457 s kernel to 0.1335 + 0.0402; btrfs 0.1493 + 0.0980 to 0.1358 +
  0.0968. The floor, a program that reads the same files and writes finished results, needs 0.0259 s
  kernel on tmpfs and 0.0754 s on btrfs.

## 2. Finding and copying objects

- **Only what pages need is visited** (kept). Copying starts at the pages and follows references. Of
  the rest, only the table of objects is looked at, so its size hardly matters.
- **Looking up keys with a scan for each** (dropped): `val.raw` was 35% of the time for documents
  that need no conversion, and the lookup of `Type` alone 25%. Now one pass over a dictionary notes
  everything of interest, and what is skipped is passed character by character with a table of the
  few characters that matter instead of token by token. 657 such documents: 30.2 ms to 21.0 ms, or
  46 us to 32 us for each, which is 2.29 GB/s and 288,000 pages/s on one core. The new skipping was
  compared with the old on 20 million random sequences of tokens, and the output of 14,887 files is
  the same to the byte.
- **Fonts, and what fields inherit, are read once** (kept). For each annotation, the font it is
  drawn with was read again, and so were the fields above it and the dictionary of the form. Nobody
  had noticed, because few documents have many annotations without a good appearance. The search for
  documents that take suspiciously long ([testing.md](testing.md#loops-and-growth)) led there:

  | form                                                                   | before | now    |
  | ---------------------------------------------------------------------- | ------ | ------ |
  | 1,000 fields below one parent                                          | 16 ms  | 7.5 ms |
  | 4,000                                                                  | 422 ms | 30 ms  |
  | 16,000                                                                 | 6.39 s | 0.22 s |
  | `GHOSTSCRIPT-689839-0.pdf`, 440 annotations, form dictionary of 334 KB | 135 ms | 6 ms   |
  | `GHOSTSCRIPT-689839-1.pdf`, 374 annotations                            | 113 ms | 3.5 ms |

  Those two were the only real ones: in the other documents of at least 20 KB, all lookups together
  go through at most eight times the size of the file, and for all corpora through 0.77 GB in files
  of 46.8 GB. A round of Common Crawl makes 4.5 million allocations instead of 7.1 million, but
  takes as long as before.

- **What nothing closes ends with its object** (kept). A string without its last bracket was read up
  to the end of the file, and so was the one of every object behind it. 20,000 pages like that, 1.3
  to 1.8 MB, took 9 to 20 s, depending on what was left open: strings, strings within strings,
  comments, arrays. Now a text is read in pieces of 4 KB, and one that did not end in a piece is
  searched for `endobj` and for the head of another object. These documents take 0.08 to 0.16 s, and
  the same ones with all brackets 0.02 s. Of the 47,525 documents, 20 come out different, all of
  them damaged on purpose by fuzzers: seven gain pages that other programs show as well, two lose a
  page.
- **A piece of an object does not replace the object** (kept). The rule above had made one more page
  blank, the second one of `REDHAT-1302365-1`, and that showed only in the last comparison of
  versions. In that file, pieces like `1 0 obj <</Rect[187.9` stand in the middle of a form field,
  each cut off by the next one. The last definition of a number wins, so the page, object 1, was
  gone. Now a dictionary that the next object cuts off counts only if nothing else has its number. 8
  documents changed, and each has more of what its original shows. In two of them a page had been
  blank with every version until then. Later the same rule came for a stream that the next object or
  the end of the file cuts off, and for a piece against a member of an object stream. A test for the
  first showed that a line end behind such a stream made it count as whole.
- **What else a damaged table hides** (kept). Comparing the characters of all documents before and
  after ([testing.md](testing.md#what-looking-did-not-find)) found blank pages whose contents were
  there:
  - A reference leads to an object that the table does not know, not even as a free one. That says
    that the table is wrong, so a new one is made. 54 look-ups in about 32 documents are like that,
    and in three of these documents the file has the object. If the table calls it free, it was
    deleted, and stays so.
  - The object at the place that the table names has another number in its header. That was taken
    for a wrong table. But if the table has the object with that number at another place, only the
    header is wrong. 102 look-ups in 68 documents meet such a header, in 6 of these documents that
    is so.
- **The last `startxref`, wherever it is** (dropped). Readers look for it in the last 1,024 or 2,048
  bytes. If there is none, one further in front could still lead to a sound table. That repairs
  `poppler-85919-0`, and changes 23 other documents. Most of them lose pages, `PDFBOX-3449-1` 8 of
  14: the pages came with later changes, whose table is what is missing. The rule about streams that
  are cut off repaired that one document, too.
- **Long values count each time they are read** (kept), because thousands of objects can lead to the
  same one ([testing.md](testing.md#reading-with-one-question)). For no document of the corpora is
  that more than 1.4% of what it may take.
- **What that did to the speed.** Both rules sit in the innermost loops, and took 0.8% of the cycles
  for govdocs at first, though no real document needs them. What that is made of, step by step,
  against the version without the rules:

  | govdocs                                                      | instructions | cycles |
  | ------------------------------------------------------------ | ------------ | ------ |
  | a function for blanks and comments that deals with all cases | +1.3%        | +0.8%  |
  | the same, small enough to be inlined where there is no blank | +1.3%        | +0.65% |
  | a loop for blanks in front of it, a call only for comments   | +0.85%       | +0.35% |
  | the head of an object read in one go, not searched for a `%` | +0.4%        | +0.3%  |
  | operators of page contents filled in place, not returned     | +0.25%       | +0.05% |
  | **a value has four words instead of seven** (kept with all)  | +0.06%       | -0.75% |

  The first lesson is about calls. Go inlines functions up to a cost of 80, and any call in them
  counts as 57 or more. The function for blanks had grown from below 80 to 94, and with that, every
  blank between two words became a call. The second one is about registers. The compiler keeps a
  struct in registers if it has at most four words and four fields. A larger one is written to
  memory in pieces of 8 bytes and copied with loads of 16, and such a load waits until both stores
  have left the store buffer. In the function that follows references, 54% of all time was spent on
  that, in the one that finds the entries of a page 96%. A value was a slice, a position, the number
  of an object, and a pointer. Now it points to its source, which has the rest. Reading the
  structure of a document went from 10.35 to 9.56% of all cycles.

- **Garbage collection** (kept in the command, not in the library): with `GOGC=400` 869 small
  documents take 0.1230 s instead of 0.1335 s user and 0.0374 s instead of 0.0402 s kernel time.
- **Pooled buffers** (kept): allocation for one round of govdocs went from 3,415 MB to 1,850 MB when
  JBIG2 decoding reused its memory, for Common Crawl from 30,535 MB to 17,457 MB.

## 3. DEFLATE

### 3.1 Decoding

Real streams out of PDF files (`bench/streampack`), MB/s of output:

|                     | govdocs, 2090 streams, 86.5 MB | pdf.js tests, 1060 streams, 4.35 MB |
| ------------------- | ------------------------------ | ----------------------------------- |
| this library        | 1257                           | 1466                                |
| Go standard library | 427                            | 636                                 |
| libdeflate 1.27     | 1717                           | 1863                                |
| zlib-ng 2.3.3       | 1269                           | 1847                                |
| zlib 1.4            | 597                            | 565                                 |

Decoding DEFLATE is 1 to 2% of the time of either corpus, because Flate streams are passed on as
they are, so this was left at pure Go. The bit reader is one of Fabian Giesen's variants.

### 3.2 The general encoder

It compresses what is neither an image in two colors nor DEFLATE already: text that was LZW,
lossless images in color, and the parts of scans that section 3.3 gives up on. That is 103 MB in a
round of govdocs, where half of the calls have less than 4 KB, and 1067 MB for Common Crawl. For
each position it looks up the last one with the same hash, takes the first match that is long
enough, and writes each block in the smallest of the three forms.

The first version went from position to position in Go. The current one looks up groups of positions
with AVX2 and writes with AVX-512. Cycles for each byte of input, measured for the search alone, for
the rest alone, and for both together:

| step                                                                          | govdocs              | Common Crawl         |
| ----------------------------------------------------------------------------- | -------------------- | -------------------- |
| one position after the other                                                  | 14.2                 | 7.45                 |
| 32 positions looked up at once                                                | 4.96, 2.69, 7.62     | 3.03, 1.33, 4.35     |
| entries of the table with 16 more bits of the hash                            | 4.79, 2.71, 7.47     | 2.83, 1.32, 4.14     |
| the next 256 looked up while the matches among the last 256 are chosen (kept) | 3.83, 2.92, **6.70** | 2.71, 1.46, **4.16** |

The output became 2.6% smaller for govdocs and 2.9% for Common Crawl. With the faster tables of
section 3.4 the corpora went from 4.06 s to 3.82 s and from 35.9 s to 34.95 s.

- **Look-ups are bound by memory operations.** A position needs its bytes, its entry, a store of the
  new entry, and a look at the candidate. The processor finishes one store to a new cache line in a
  cycle. Cycles for each position, without choosing any match:

  |                                                                     | cycles       |
  | ------------------------------------------------------------------- | ------------ |
  | Go                                                                  | 5.9          |
  | hashes in vectors, candidates compared one by one                   | 2.63 to 2.75 |
  | candidates compared in vectors                                      | 2.45 to 2.53 |
  | four candidates loaded into one register                            | 2.19 to 2.36 |
  | no look at the candidate, but 16 more bits of the hash in the entry | 1.90         |
  | hashes read back two with each load (kept)                          | **1.81**     |
  | nothing but the stores, nothing but the loads                       | 1.13, 1.41   |

  Where these 16 bits are the same, the strings nearly always are, too. When the hash was a single
  multiplication, 2.8 to 4.3% were not; now the fifth byte has a factor of its own.

- **A match that ends unexpectedly throws away the look-ups behind it.** With 32 positions at a time
  there were 0.43 mispredictions for each match, and each made the look-ups wait. Now they belong to
  another group, and there are 0.25. Doing all look-ups first and then choosing takes 4.78 cycles
  instead of 3.75.
- **Large groups cost nothing**: with 32, 64, 128, 256, and 512 positions the output is 68.18,
  68.03, 67.92, 67.85, and 67.82 MB for two rounds of govdocs.
- **Which matches to take** (output against the first version, from a model):

  |                                                                  | govdocs        | Common Crawl   |
  | ---------------------------------------------------------------- | -------------- | -------------- |
  | the first one of at least 4 bytes                                | -2.57%         | -2.51%         |
  | the first one of at least 5 bytes (kept)                         | -2.77%         | -3.90%         |
  | the better one of two in a row, at least 4 bytes                 | -3.98%         | -3.77%         |
  | the better one of two in a row, at least 5 bytes                 | -3.84%         | -4.74%         |
  | the first one, 4 bytes only if nearer than 4096                  | -3.53%         | -4.12%         |
  | the first one of at least 5 bytes, only even positions looked up | -0.66%         | -2.93%         |
  | a table of 2^13 entries, of 2^15 instead of 2^14                 | -2.18%, -3.18% | -3.55%, -4.17% |

- **The size of a match guessed from the entries** (dropped): if the next positions have candidates
  at the same distance, the match goes on. That is right in 57 to 63% of all cases for govdocs and
  69 to 75% for Common Crawl. Ending matches where that run ends, so that no bytes have to be
  compared, made the output 7.2% and 1.8% larger.
- **Buffers aligned to cache lines** (dropped): no change.
- **In Go**, for other processors, the new search first was slower than the old one: 16.7 cycles for
  govdocs. Collecting the bits of 64 positions in a register instead of in memory gave 14.45, one
  loop variable instead of three 13.2. Common Crawl takes 8.64 cycles instead of 7.45. On an Apple
  M3 it is 4.13 instead of 4.46 ns for each byte of govdocs.

**PNG filters for lossless color images**, measured with the first version (148 images, 263 MB raw,
72.3 MB as JPEG 2000):

| filter                      | MB    | ns/byte |
| --------------------------- | ----- | ------- |
| none, without a filter byte | 127.1 | 3.26    |
| none                        | 127.2 | 4.60    |
| sub                         | 96.7  |         |
| up (kept)                   | 93.8  | 4.26    |
| average                     | 93.3  |         |
| paeth                       | 90.3  | 6.31    |
| adaptive                    | 89.5  | 16.6    |

### 3.3 Images with two colors, row by row

Scans dominate the time of both corpora, and they come out as DEFLATE. The general encoder needs 340
ms for 321 MB of such rasters and gives 33.0 MB. Rows of a scan differ from the row above in few
places. So the encoder looks only at those: it takes the row XOR the one above (PNG's Up filter),
lists the bytes that are not zero, and codes the zeros between them as matches of distance 1.

Test sets: bi-gov, 1504 decoded images from govdocs, 321.2 MB; bi-cc, 1020 from Common Crawl, 395.2
MB.

|                                                         | bi-gov MB      | ms         | bi-cc MB       | ms   |
| ------------------------------------------------------- | -------------- | ---------- | -------------- | ---- |
| general encoder                                         | 33.039         | 340        | 35.348         | 363  |
| Up, then general encoder                                | 34.873         |            | 36.759         |      |
| Up, runs of at least 4 to 8 zeros                       | 29.19 to 28.50 | 267        | 30.58 to 29.76 |      |
| no filter, runs of 4                                    | 34.053         | 196        | 36.284         | 217  |
| rows, pure Go                                           | 28.805         | 217 to 228 | 30.042         |      |
| rows, AVX2                                              | 28.805         | 79.5       | 30.042         | 81.1 |
| a code table for each 64 KB part (kept)                 | 28.727         | 70.4       | 29.986         | 69.1 |
| parts like halftones left to the general encoder (kept) | 28.679         | 75.1       |                |      |

Details that were measured:

- **Size of the parts that share code tables**: 4 KB 29.387 MB and 110.2 ms, 8 KB 29.040 and 89.1,
  16 KB 28.858 and 78.5, 32 KB 28.776 and 73.2, **64 KB 28.744 and 70.6**, 128 KB 28.742 and 69.2.
- **Counting only some symbols for the tables**: all 28.631 MB and 84.0 ms, every second 28.644 and
  77.4, every fourth 28.673 and 72.7, every eighth 28.744 and 70.4, every sixteenth 28.887 and 68.8,
  **an eighth in runs of 32 28.727 and 70.4**.
- **Listing positions with 2, 4, 6, 8, or 12 at a time**: 87.3, 86.5, 86.9, 87.9, 96.6 ms. The
  technique is simdjson's.
- **Halftones** are the weak spot: where most bytes change from row to row, but in a regular
  pattern, the general encoder finds matches that this one cannot. So a part with more than half of
  its bytes listed goes back to the general encoder. With a threshold of a third the result is
  28.733 MB in 80.4 ms, two fifths 28.744 and 79.4, **one half 28.679 and 75.1**, none 28.727 and
  72.1. Synthetic images show what the guard is for: without it a flat Bayer grey comes out 28.8
  times as large as from the general encoder, a checkerboard 20.2 times, a gradient 12.6 times. With
  it, the worst case left is a pattern that changes less than half of the bytes: a flat clustered
  screen takes 86 KB instead of 4 KB.

- **Room for the worst case** (gone): a listed byte can take 8 bytes of output, though it takes 1.2,
  and codes were written for up to 4097 of them at a time. The buffer for a small fax image never
  has that much room left, so nearly every one of those got a new one, which Go clears, and which
  was too odd in size to be used again. Now as many bytes are written at a time as surely fit. A
  round of govdocs allocates 680 instead of 1210 MB, and 0.65% of the time is gone.

What each step did for whole corpora is in the table by commit in [benchmarks.md](benchmarks.md).

### 3.4 Writing what changed

For one round of govdocs this encoder writes 252 million listed bytes in 14,555 parts. Each byte
becomes two codes, one for the way from the byte before and one for its value, 9.8 bits together.
Half of all ways are 1, 14% are 2, 7% are 3, and 5% are longer than 64. Cycles for each listed byte:

| version                                                                                   | cycles   |
| ----------------------------------------------------------------------------------------- | -------- |
| one after the other with BMI2, 35 instructions                                            | 5.9      |
| AVX-512 makes the codes for 16, general instructions append them, in one loop             | 6.2      |
| the same as two loops                                                                     | 3.65     |
| codes for ways below 64 out of registers instead of a gather                              | 3.0      |
| places in the output by prefix sums, then eight single stores                             | 3.1      |
| full bytes moved together with `VPCOMPRESSB`, then one store                              | 2.56     |
| four groups of 16 interleaved                                                             | 2.4      |
| a gather for 8 instead of 16 codes, where a way is 64 or longer (26% of the groups; kept) | **2.32** |

The first row stays for processors without AVX-512 and for codes of a single bit.

**Tables.** Making them took 46,000 cycles for each part at first, 29,000 with better Go code, and
takes 15,000 now: 8,600 to count, 3,800 for the codes and the header, and 2,600 for the tables of
the writer.

- **Code lengths from logarithms** (kept). Huffman's algorithm sorts the frequencies and then joins
  the two smallest again and again, each time after a comparison that nobody can predict. Instead,
  each symbol first gets a share of the space for codes as if its frequency were the power of two
  below it. The rest of the space goes to those whose frequency is furthest above that, which the
  four bits behind the highest one tell. The codes become 0.08% longer: 56.162 instead of 56.116 MB
  for two rounds of govdocs, 331.63 instead of 331.35 for Common Crawl. Nothing has to be sorted, so
  all symbols can go through vectors together. Cycles for lengths, codes, and header:

  |                                                                                 | general encoder, govdocs | parts of scans | general encoder, Common Crawl |
  | ------------------------------------------------------------------------------- | ------------------------ | -------------- | ----------------------------- |
  | Huffman's algorithm                                                             | 14,531                   | 20,569         | 17,296                        |
  | logarithms, in Go                                                               | 13,176                   | 15,201         | 13,816                        |
  | AVX-512 for lengths and codes                                                   | 4,284                    | 5,120          | 4,706                         |
  | runs of equal lengths found eight lengths at a time                             | 3,845                    | 4,278          | 4,146                         |
  | ends of runs as bits of a word; the header written like any other tokens (kept) | **3,361**                | **3,830**      | **3,641**                     |

  The JPEG encoder uses the same code.

- **Four counters for each symbol that take turns** (kept). An increment has to wait for the last
  one to the same counter, and half of all ways are 1. Vectors make the 64 indexes, but with single
  counters that only took 12,600 cycles for each part instead of 14,300. With four it is 8,600, or
  2.8 cycles for each sampled byte with its way, where two stores need at least 2.
- **Counting the way 1 at rotating places in Go** (dropped): 5.86 instead of 4.7 cycles for each
  byte. A branch for the way 1: 4.93.
- **How much to count.** Output compared with counting all, for govdocs and Common Crawl: all of up
  to 4,096 listed bytes and an eighth of longer parts (kept) 0.36 and 0.29% more; an eighth from
  2,048 on 0.45 and 0.31%; from 1,024 on 0.51 and 0.34%. For parts of a fixed number of samples: 512
  4.0%, 1,024 1.8%, 2,048 0.84%, 4,096 0.41%, 8,192 0.20%. Samples in runs of 64 instead of 32 bytes
  are worse (1.07 instead of 0.84%), of 16 a little better (0.75%).

govdocs went from 4.38 s to 4.16 s by the writer and the first round of work on the tables. LZW and
run lengths ([section 8](#8-brotli-lzw-and-run-lengths)) came next and took it to 4.06 s. The second
round is part of the step to 3.82 s in section 3.2.

## 4. CCITT fax

22,018 images of Common Crawl and 14,241 of govdocs are CCITT, nearly all of them Group 4.

### 4.1 From codes to compressed rows without pixels

A Group 4 row is coded as the changes against the row above. The encoder of section 3.3 wants the
bytes of the row XOR the one above. So the pixels are a detour: every code says where the two rows
differ, and the filtered bytes of a row are the signed sum of what each moved, removed, or added
change contributes.

Decoding and listing, one thread. fax-gov: 2847 images, 37.25 MB coded, 569 MB of pixels. fax-cc:
2751 images, 46.50 MB coded, 800 MB of pixels.

| step                                                                     | fax-gov ms | fax-cc ms |
| ------------------------------------------------------------------------ | ---------- | --------- |
| decoder to pixels in Go (plus 130 to 140 ms for finding the differences) | 577.0      | 677.2     |
| direct listing, reference in Go                                          | 1030       | 1084      |
| first asm version                                                        | 329.7      | 335.3     |
| spans of changed bits, converted with vectors afterwards                 | 300.0      | 306.5     |
| three codes for each refill of the bit buffer                            | 282.3      | 286.1     |
| tables for both runs of a horizontal code read at once                   | 275.5      | 281       |
| long spans inside the vector routine                                     | 269.3      | 283       |
| a single test for the end of the row                                     | 260.5      | 264       |
| rows that equal the one above left in place instead of copied (dropped)  | 260        | 264       |
| 16 spans at a time with AVX-512 instead of 8 with AVX2 (kept)            | **244.8**  | **247.6** |

Whole corpora: govdocs 8.25 s to 6.44 s, Common Crawl 58.3 s to 55.0 s for the direct way, and
another 2.4% and 0.6% for the last step.

**16 spans at a time.** A span is a run of pixels that differ from the row above. It adds to the
byte with its first pixel and, if that is another, to the one with its last. Of 48.8 million spans
in fax-gov 44.3 million lie within one byte, 4.2 million within two neighbors, and 0.3 million are
longer. 9.9 million share a byte with the span before. The new loop looks up what 16 spans add with
`VPERMB`, sums that up over the vector, and packs the entries whose position changes with
`VPCOMPRESSD` and `VPCOMPRESSB`. It takes 27.5 cycles for 16 spans instead of 64. By the two
execution ports that its instructions need it cannot be below 20.

**Rows that leave the vector code** cost about 1 us each, because the plain decoder has to be set up
in the middle of a row. In govdocs there were 40,527. A counter for each reason showed what to do:

- Most had a last run of exactly the length left and a second one of 0. With the two checks in the
  other order, 16,439 rows were left.
- A run that goes beyond the end of the row now ends with the row. Before, that took the detour, and
  a run of more than 2^25 pixels counted as a fault.
- The first row of an image was built pixel by pixel, 2 us each. It goes through the same writer as
  the others now.
- Images whose rows begin at full bytes had been left to the plain decoder.
- 49 images with fine patterns are refused by the encoder of section 3.3, because more than half of
  their bytes change. They were decoded a second time in Go, 2.3% of the time of govdocs. Now the
  pixels are made from the bytes already listed, if the encoder refuses with the first part of them.

What is left are 22,552 rows at the very end of the data, where a vector load would run over it, and
140 with faults. Padding a copy of the end would save at most 0.15%. govdocs went from 4.18 s to
4.05 s, Common Crawl from 4.608 s to 4.581 s wall. The output is the same to the byte.

### 4.2 Statistics that drove the design

For fax-gov and fax-cc: 1.63 and 1.73 million rows and 0.33 and 0.88 million blank ones; 288,000 and
195,000 equal the row above. Vertical codes 82.5 and 94.8 million (61% with offset 0), horizontal
7.95 and 7.77 million, pass 4.97 and 5.17 million. 81% of the horizontal codes insert a new run;
both of their run lengths fit 12 bits in 76%.

### 4.3 Sixteen images in step (dropped)

Decoding 16 images at the same time, each in its own lane of the vector registers, is what made
JBIG2 and JPEG 2000 fast (sections 6.2 and 7.2). So the same was built for Group 4, four times.
Every version decodes all images of both sets correctly, except seven with codes beyond the edge of
the image, which it hands back.

| version                                                                       | fax-gov ms | fax-cc ms  | cycles for a step of 16 lanes |
| ----------------------------------------------------------------------------- | ---------- | ---------- | ----------------------------- |
| in use: one image at a time, with output                                      | 244.8      | 247.6      |                               |
| 1: vectors for the common codes, Go for the others                            | 325        | 335        | 118                           |
| 2: ends of rows, inserted runs, and crossings in the vector code              | 238        | 239        | 124                           |
| 3: codes cut off by the changes that are left above; 32-bit words             | 215 to 221 | 214 to 224 | 116                           |
| 4: two steps share one load of changes and data; spans only listed, no output | **161**    | **160**    | 92                            |

Those sets hold thousands of images. A real batch is the images of one document, and lanes run dry
at its end. So version 4 was run on each document of the corpora by itself, against the decoder in
use. When fewer than five lanes are busy the rest goes to the plain decoder:

| images in the document | govdocs: documents | in use, ms | version 4, ms | Common Crawl: documents | in use, ms | version 4, ms |
| ---------------------- | ------------------ | ---------- | ------------- | ----------------------- | ---------- | ------------- |
| 1 to 3                 | 156                | 22.5       | 22.5          | 208                     | 59.8       | 59.8          |
| 4 to 7                 | 50                 | 84.9       | 104.1         | 70                      | 91.9       | 120.3         |
| 8 to 15                | 45                 | 187.7      | 190.5         | 45                      | 136.1      | 136.4         |
| 16 to 31               | 38                 | 184.7      | 146.5         | 41                      | 182.4      | 138.7         |
| 32 to 127              | 29                 | 231.9      | 188.6         | 48                      | 589.8      | 387.5         |
| 128 and more           | 21                 | 200.8      | 144.3         | 22                      | 750.7      | 547.6         |

Version 4 lacks the output, which takes the decoder in use 14% of its time. With that added, 16
lanes for documents with at least 16 images save 52 of 912 ms in govdocs and 236 of 1811 ms in
Common Crawl. That is **1.6% and 0.8% of all work**. If long run lengths were decoded without
leaving the vector code and a step took 75 cycles, it would be 4% and 1.5%. For that the library
would get 1500 more lines of assembly that parse data from strangers. Not worth it.

**What a step is made of.** Version 4 was taken apart in a loop without data, in cycles for two
steps:

|                                                   | cycles     |
| ------------------------------------------------- | ---------- |
| as it is                                          | 185        |
| instructions reordered by several list schedulers | 170 to 181 |
| all dependencies between steps cut                | 186 to 203 |
| latencies alone (critical path)                   | 79         |
| **the same instructions without any dependency**  | **136**    |
| the same with constants in registers              | 107        |

So it is not waiting that makes it slow, but the number of operations: 443 vector operations on four
ports, of which those on 64-byte registers take two places, and 38 loads of 64 bytes with one cycle
each. Distances between lists, the size of the log, store forwarding, and jumps that lead back to
the operation cache were tried as well and changed nothing.

**One image with vectors.** Runs of vertical and pass codes could be handled as a group, since their
positions do not depend on each other. But a horizontal code, the end of a row, or a crossing ends
such a group after 8.8 codes on average, which are 3.75 steps of the plain decoder or about 30
cycles. Finding the codes in 64 bits with vectors alone has a latency of 35.

### 4.4 What limits it

The decoder in use needs 1230 million cycles for fax-gov. A look-up handles all unchanged pixels up
to and including one other code. The next look-up needs its length, which makes a chain of shift,
table load, and shift: 8 cycles, about 58 million times. There are 15.7 million mispredictions, one
for every third such code, at about 22 cycles. 7.9 million horizontal codes take 18 cycles more.
These three sum up to 950 million cycles, the ends of 1.9 million rows and 2 million crossings to
another 120. 42.7% of the pipeline slots retire, 18.1% are lost to branches, 19.7% wait for memory
(the table loads), 6.7% for the core, 12.4% for the front end.

`perf` counts 100 million failed store forwards for each round (`ls_bad_status2.stli_other`), one
for each code. They cost nothing. A loop that stores 32 bytes and loads 4 of them right after gets
three such events and one successful forward for each round of 2 cycles: a load that comes a moment
too early tries again. Removing the overlapping stores from the decoder removed the events and saved
no time.

### 4.5 Damaged data

Group 4 codes each row against the one above, so a single wrong bit spoils everything behind it. Of
862 files whose images are all CCITT, two showed other pixels than libtiff: 111/1111488.pdf of
Common Crawl, which has nothing left to save, and 555/555731.pdf of govdocs, a fax with 30 damaged
pages out of 122. MuPDF stops at the first fault, Ghostscript soon after. Poppler, PDFium, and
libtiff read on with a wrong row above and paint noise.

Text has blank lines, and a blank row above is a state that can be guessed. So the decoder looks
behind a fault for a place where decoding from a blank row makes sense. To measure that, one bit was
flipped in each of 400 scans of both sets. "Saved" is the share of rows with ink behind the damage
that come back within 64 rows of their place, "noise" the wrong ink relative to the right one.

|                                                                | saved, govdocs | saved, Common Crawl | noise       |
| -------------------------------------------------------------- | -------------- | ------------------- | ----------- |
| stop at the fault                                              | 18.6%          | 17.8%               | 2.9%, 7.4%  |
| go on, the rest of the row white                               | 21.6%          | 21.7%               | 111%, 149%  |
| go on, the row above repeated                                  | 23.1%          | 23.9%               | 131%, 168%  |
| go on from a blank row right away                              | 20.5%          | 20.1%               |             |
| go on where 12 blank rows follow and then 500 good bits        | 25.9%          | 32.6%               |             |
| the same with 2,000 and with 8,000 good bits                   | 35.8%, 44.4%   | 47.0%, 62.4%        |             |
| 6 blank rows, good up to the end                               | 51.0%          | 68.7%               |             |
| **6 blank rows, good up to the end or for 16,384 bits** (kept) | **51.7%**      | **67.9%**           | 9.2%, 23.0% |

With three flipped bits it saves 34.8% and 49.6%, and stopping 6.4% and 7.7%. If the codes are good
up to the end, the number of rows from there is known, and so is the exact place on the page. The
search takes about 4 ms for a damaged image. All 30 pages of the fax are nearly complete now; one of
them had 66 of 660 rows before.

The search may read at most 64 times the data, and at most 2^28 bits, which take two seconds. In all
corpora, 59 images need it. It reads 3.6 million bits for one of them at most, and no more than 14.5
times the data. The second limit came late: a file with 1 MB of codes in which no place is right
took 3.7 s, and nothing of that counted ([testing.md](testing.md#the-slowest-data)).

Three mistakes on the way: a trial that stopped as soon as it had read enough lost the exact place
(41% and 51%). Trials with too many rows were accepted (48% and 62%). And after a search without
result the row above was garbage.

### 4.6 Rows separated in other ways

Group 3 data can have an end-of-line code between rows and any number of zeros before it. Rows can
also begin at full bytes (`EncodedByteAlign`). With both, the standard leaves open where the zeros
go, and encoders disagree: some let the code begin at a full byte, some the row behind it. And some
images say one thing and do another. A wrong guess smears the page.

The first version did what the parameters say, in one of the ways. A file of the stress corpus that
has the same page in all 24 combinations showed that this is right for 12 of them, no better than
Poppler, MuPDF, and Ghostscript with 12, 14, and 12. Two real documents were smeared only here.

Now the image is decoded as the parameters say, and if anything looks odd, in the two other ways,
too. The one with the least that is odd counts (kept). All 24 pages are right, and only the images
that would have been wrong pay for it.

- **Faults alone do not tell the ways apart.** A wrong way can decode for many rows without an
  invalid code. Other signs count as well: a row longer than the image, rows that are missing at the
  end, and end-of-line codes behind some of the rows but not all.
- **Zeros that are out of place look like the end of the data**, which is marked by two codes in a
  row. A wrong way could stop there without any fault. Counting missing rows catches that.
- 440,000 random images, in every arrangement and with every combination of parameters, come out
  exactly.

Of all images in the files of the corpora, shown or not, 1,362 are Group 3 and 99,985 are Group 4,
64,014 of these in the stress corpus. Three documents changed.

### 4.7 Rows that begin with nothing

A row in two dimensions can begin with a white and a black run of no pixels, and some encoders write
that. The decoder has read a code then, but still stands in front of the first pixel. That matters
for the next code, which looks for a change of the row above to the right of that place: one at the
first pixel counts. Here it was skipped, as if the first pixel had been passed, and everything was
wrong up to the next blank rows. Pages 3 and 4 of `PDFIUM-962-0` had no top. 1 documents changed.
440,000 random images had not shown it, because the encoder of the test never wrote such rows. It
does now.

## 5. The arithmetic decoder (MQ)

JBIG2 and JPEG 2000 share it. It decodes one binary decision at a time, and the next depends on the
state that the last one leaves.

### 5.1 One stream

- **State as an index with tables for both outcomes, looked up before the decision is known**
  (kept): the look-up is out of the dependency chain. By itself, in Go, the new state encoding was
  slower (3929 instead of 3789 ms for the text set of section 6.1), and only paid off in assembly.
- **A branch on renormalization, but none on which symbol came** (kept): 17.8% of decisions
  renormalize and 7.3% are the less probable symbol. The fast path has 3 cycles of latency. A
  misprediction costs about 21 cycles and the slow path 15 to 20.
- **Single threshold for both tests** (kept): after David Taubman's software convention.
- **Stuffed bits taken out before decoding** (kept): after a byte 0xFF only 7 bits of the next one
  count. Data without them can be taken in without looking at it. That made JBIG2 1.2 to 1.7% faster
  and is what lanes need.

How fast can it get? An **oracle** answers that: a program that has the contexts of all decisions
from an earlier run, so that only the arithmetic decoder is left. No decoder that also has to form
the contexts can be faster. For 94 JBIG2 images with 69.4 million decisions, one stream, in ns for
each decision:

|                                                            | ns         |
| ---------------------------------------------------------- | ---------- |
| the JBIG2 decoder of that time as a whole                  | 3.80       |
| oracle, branch on renormalization                          | 1.86       |
| oracle without branches                                    | 2.66       |
| oracle, two streams in one loop, with and without branches | 1.87, 2.20 |

The oracle spends its 9.5 cycles mostly on 0.206 mispredictions for each decision. Those are in the
data. Two streams in one loop do not help, because the misprediction of one throws away the work of
the other.

### 5.2 Sixteen streams in step

The first version of these notes said that neither vectors nor more cores help here. That is true
for one stream. With 16 independent streams, one in each lane of a vector register, nothing has to
be predicted: every lane computes both outcomes and selects one. On recorded contexts of JPEG 2000
blocks (ns for each decision):

|                                  | cleanup                      | significance | refinement |
| -------------------------------- | ---------------------------- | ------------ | ---------- |
| oracle, one stream               | 3.74                         | 4.44         | 4.93       |
| oracle, one stream, no branches  | 3.36                         | 2.87         | 4.60       |
| oracle, two streams, no branches | 2.55                         | 2.42         | 3.24       |
| oracle, **16 lanes, AVX-512**    | 0.52 to 0.585 for all passes |              |            |

What was left to find out is where 16 independent streams come from and how to form 16 contexts at
once. Code-blocks of JPEG 2000 are independent by design. JBIG2 images are if they are on different
pages. Sections 6.2 and 7.2 tell the rest.

## 6. JBIG2

Sets: text, 970 scanned pages with 6079 million pixels in 20.9 MB; black, 48 images with 404
million, mostly black; stress, 2071 images with 20,872 million pixels.

### 6.1 One image

In ms:

| step                                              | text     | black     | stress |
| ------------------------------------------------- | -------- | --------- | ------ |
| Go, pixel by pixel with templates                 | 3789     | 884       | 12,586 |
| new state encoding of the decoder by itself       | 3929     | 1065      | 13,374 |
| Go, context windows made for every word (dropped) | 10,322   | 856       | 34,885 |
| windows and decoder loop in AVX2                  | 3702     | 262       | 12,721 |
| windows only near ink, constant ones in runs      | 2898     | 201.5     | 9703   |
| next state looked up for both outcomes            | 2861     | 203       |        |
| shorter code for the less probable symbol         | 2671     | 173.2     | 9024   |
| pixels put into their word without a branch       | 2632     | 171.5     | 9018   |
| the loop writes whole rows                        | 2604     | 169.0     | 8883   |
| the Go code around it in one function             | 2587     | 167.3     | 8825   |
| conditional moves in the slow path                | 2563     | 166.4     | 8767   |
| stuffed bits taken out before                     | 2532     | 165.0     | 8647   |
| no needless clearing and copying of bitmaps       | **2545** | **153.7** |        |

- **Windows**: the pixels of the context that come from finished rows are gathered for a whole row
  before it is decoded. That leaves the loop with the decision and one shift.
- **Runs**: where the context is all white, the decoder only has to find out how many decisions pass
  until its interval gets too small. A run of at least 16 such pixels is worth the detour. Tried 11,
  13, 16, 19: 2930, 2921, 2898, 2886 ms for text and 205, 210, 201, 214 for black. The stress set
  skips 9.78 billion of its 20.9 billion pixels that way.
- **A loop of its own for rows of up to 64 pixels**, which stay in registers (kept, for letters): no
  change for these images.
- **Straight from the bitmap to the encoder** (kept): the page is the region if one covers it, and
  the encoder reads the decoder's big-endian words. Filling, clearing, combining, and converting
  bitmaps go away. govdocs 6.63 s to 6.37 s, Common Crawl 55.8 s to 53.5 s.

A model that counted only latencies promised ten times the gain of the windows. It ignored
mispredictions, of which there are 0.19 for each pixel that is decoded.

One stream ends here: a pixel takes 3.1 to 3.3 ns with everything, 10.4 cycles in the loop itself,
and the oracle of section 5.1 needs 9.5.

### 6.2 Sixteen images in step

**Is there enough to do?** The first estimate said 4 to 6%, because it looked at one kernel with
gather and scatter instructions. Counting where the pixels are said over 20% for govdocs: 624 of 633
million decoded pixels are in regions of at least 2 million pixels. They come from 18 documents with
806 images. Unexpectedly, most of them are _symbols_: an encoder had put whole pages into symbol
dictionaries.

**Prototypes.** 189 images, longest first, all steps checked against the plain decoder. The plain
one takes 466 ms.

| version                                                   | cycles for a chunk of 16 x 16 pixels | why                                                                           |
| --------------------------------------------------------- | ------------------------------------ | ----------------------------------------------------------------------------- |
| state of a context stored in every step                   | 1363                                 | 350 loads for each chunk could not take their data from the store before them |
| changes of the chunk kept in registers, stored at its end | 1157                                 | the code came from the instruction decoder, not the operation cache           |
| a jump at every step, which leads back to the cache       | 945                                  |                                                                               |
| 32 lanes of 32 bits in two registers                      | 1650 for 32                          | 151.7 ms in all instead of 145.8 with 16 lanes: too few images to fill them   |

| pixels of a row in one chunk | 8     | 10    | **12**    | 14    | 16    |
| ---------------------------- | ----- | ----- | --------- | ----- | ----- |
| cycles                       | 669   | 796   | 857       | 973   | 1091  |
| thousand chunks              | 1174  | 974   | 824       | 735   | 670   |
| ms                           | 158.7 | 156.7 | **142.7** | 144.4 | 147.7 |

Shorter chunks waste less at the ends of rows and spans, longer ones share more of the fixed cost.
Beyond 12 pixels, too many lanes run out of bits in the middle.

**In the library** (ms, one thread, no other changes between the columns):

| set                    | one by one | in step  |
| ---------------------- | ---------- | -------- |
| images of govdocs      | 1771       | **679**  |
| images of Common Crawl | 5290       | **4047** |
| text                   | 2545       | **1784** |
| black                  | 153.7      | **56.3** |

| whole corpora, CPU time                                            | govdocs  | Common Crawl |
| ------------------------------------------------------------------ | -------- | ------------ |
| before                                                             | 5.59 s   | 39.86 s      |
| up to 16 images of a batch in step                                 | 4.69     | 37.64        |
| fewer workers for a batch than cores, so that each fills its lanes | 4.63     | 37.52        |
| bitmaps shared, pooled, and not cleared (section 6.3)              | **4.49** | **37.14**    |

How an image gives up its place in the middle of decoding: each one runs in a coroutine
(`iter.Pull`). When it reaches a region that is large enough, it hands the region over and sleeps.
Once 16 regions wait, or no more images can come, the loop runs until one of them is done. Regions
go back to the plain decoder only at the end of a row: going back in the middle got 5 of 38 images
wrong, as the state at that point is not one that the plain loop has.

What stays with the plain decoder, for one round of Common Crawl: regions of up to 64 pixels in
width, 1.5 billion pixels in 1.1 million regions, mostly letters in symbol dictionaries; regions of
less than 65,536 pixels, 0.8 billion; documents with fewer than six images, 2.2 billion; and what is
left over at the end of a batch, 1.6 billion.

### 6.3 Memory for bitmaps

- **A page that consists of one symbol takes over the pixels of the symbol** (kept) instead of
  copying them, and copies only if something is drawn over them.
- **Large bitmaps come from a pool and are not cleared** (kept) if a generic region writes every row
  anyway. Common Crawl had allocated 1.64 GB of bitmaps in each round.

What both bring together is the last row of the table above.

### 6.4 Refinement

Some encoders code a letter by what changes in an earlier one. A context then has pixels of both. 18
of the 7961 documents of Common Crawl do that, and none of govdocs, but one of them 124 million
times. In all there are 163 million such pixels in 326,000 symbols, 21 by 24 pixels on average, and
12.7% of the decisions renormalize.

| cycles for each pixel, everything included    |        |
| --------------------------------------------- | ------ |
| Go, with a call of the decoder for each pixel | 31     |
| 32 rows at a time in one loop (kept)          | **17** |

The part of the contexts that comes from the reference is made by vectors before. The pixels above
are bits of the history of decisions, which has to go back only one row. So that no row ends in the
middle of the loop, a pixel follows each one that has a context of its own whose state is always
white and costs nothing. Two smaller steps in the slow path: the size of the interval in a register
before it is needed, and the comparison of the two signs in one operation, together 6%.

The 18 documents take 2.05 s instead of 2.49 s on one core, all of Common Crawl 34.62 s instead of
34.98 s. The loop still needs 14 cycles for each pixel, because 0.14 mispredictions come with it.
Looking up the state of the next pixel for both outcomes, as the loop of section 6.1 does, would
save some more; it was not worth it for one document in 400.

### 6.5 Text regions

A text region draws letters of a dictionary at places that are coded as differences. A round of
Common Crawl has 11.3 million such numbers with 78.8 million decisions, 5 million symbol IDs with
56.2 million, and 4.9 million letters with 111 million rows. No single function stood out in a
profile. Cycles for each unit did: 29 for a decision of a number or an ID and 17.5 for a row of a
letter, which mostly is one OR of 64 bits.

- **The decoder's interval in a local variable** (kept) instead of in memory between any two
  decisions: 15.5 cycles for a decision, without the slow path.
- **Rows of letters without a look at the edges** (kept): where a letter begins and ends in its
  first and last word is the same for all rows. 10.2 cycles for a row. Rows of more than one word,
  which halftones and large symbols have, go through a loop of their own.

Images one by one: 5154 to 5059 ms for the set of Common Crawl, 2481 to 2435 for text, 589 to 580
for refinement. The corpora went from 34.32 s to 33.93 s and from 3.805 s to 3.764 s.

### 6.6 What limits it

The loop for 16 images takes 860 cycles for a chunk with 12 pixels in each lane: 122 to form the
contexts, 18 to 55 for each of the 12 steps, 81 for runs and for writing pixels, 95 to store changed
states. For 16 lanes without work, which never miss the cache and change no state, it is 604 to 641
cycles for 1,508 instructions.

Could another order of the instructions, or shorter chains, make that faster? Three programs answer
it. They are made from the loop by renaming registers, so they have the same instructions but
compute nonsense (section 7.2 has the same for JPEG 2000):

|                                                                      | cycles for a chunk |
| -------------------------------------------------------------------- | ------------------ |
| as it is                                                             | 604 to 641         |
| no pixel depends on the one before                                   | 628 to 676         |
| no vector instruction depends on any other                           | 572 to 590         |
| half of the instructions that only two of the four pipes can execute | 384                |

So it hardly waits for results. 90% of the time goes into executing these instructions at all, and
only a loop with fewer of them would be faster.

In documents 220 to 260 cycles come on top: 25 states for each chunk that have to be stored, tables
of contexts that do not fit into the L1 cache, and 2.6 mispredictions. Those are at the ends of the
three loops that store the states, which nobody can foresee.

- **One list instead of three loops** (dropped). `VPCOMPRESSB` packs the numbers of the changed
  states into one list, and eight are stored at a time, with harmless ones behind the last. That
  leaves 0.65 mispredictions for each chunk, and the loop became 4% slower, 2981 instead of 2869
  million cycles for the images of govdocs. The end of a chunk has enough other work to hide a
  misprediction, and the list has to wait for the last pixel where the first loop did not. On the
  way 25 of 753 images came out wrong: the harmless place was the context of the pixels behind the
  end of a row, whose state must never change.
- **Where the loop starts** (kept). A change elsewhere in the library made JBIG2 slower, without
  touching it. The linker had moved the loop, which has 11.3 KB of code. Eight places in steps of 8
  bytes were tried: at the start of a cache line, the loop takes 5.5% fewer cycles for govdocs and
  3.9% fewer for Common Crawl than at the place it had then, so it always starts there now. Ten
  other loops do not react, or by less than 1%.

## 7. JPEG 2000

### 7.1 Blocks, one at a time

90 images from scanned books (a12), 426 from web documents (w8), and 23 of the latter (w), in ms:

| step                                         | w8     | a12   | w     |
| -------------------------------------------- | ------ | ----- | ----- |
| Go, words of 64 coefficients in scan order   | 3558   | 478.1 | 269.7 |
| three passes in AVX2/BMI2 assembly           | 1756   | 237.3 | 132.8 |
| neighbors computed once for each pass (kept) | 1711.7 | 236.7 | 131.4 |

The third step was meant to remove failed store forwards. It did, from 1.86 billion to 378 million,
and gained 2%. A latency model had promised 14%.

At that point 41.4% of the slots retired, 19.6% were lost to branches, 21.4% waited for memory, 3.8%
for the core, and 13.6% for the front end; 60 instructions and 0.3 mispredictions for each decision.
More than half of the mispredictions are decisions of the data itself: 40.5 million of 114 million
significance decisions, 11.4 million of 99 million in cleanup. So one stream was near its end, as
section 5.1 shows.

### 7.2 Sixteen blocks in step

An image has hundreds of code-blocks, all independent. A quarter of the blocks of Common Crawl's
images: 78,009 blocks, 118.6 million decisions, 9.2 passes for each block, 52,000 of 32 x 32, 16,000
of 16 x 16, and 5000 of 64 x 64 samples.

Each of the 16 lanes has a block. All lanes are in the same kind of pass (significance, refinement,
or cleanup), while planes, places, and shapes differ. A _step_ decodes one decision in every lane.
Lanes that need something else, such as the next column with work, new data, or the next pass, wait
until enough of them do and are then _served_ by general instructions.

| version                                                                   | ns for each decision at 64, 128, 256 blocks |
| ------------------------------------------------------------------------- | ------------------------------------------- |
| one block at a time                                                       | 5.16                                        |
| first: 64-bit windows of coefficients, a gather for each refill           | 1.71 at 128                                 |
| second: 32-bit lanes, a marker bit instead of a counter for the data left | 1.44, 1.31, **1.25**                        |

| slots for blocks, in batches of 256 | 24    | 32    | 48    | **64** | 96    | 128   | 192   |
| ----------------------------------- | ----- | ----- | ----- | ------ | ----- | ----- | ----- |
| ms                                  | 127.1 | 116.8 | 108.3 | 103.8  | 103.3 | 101.7 | 105.2 |

More slots make it easier to find 16 lanes for the same pass, but 64 take 852 KB, and the L2 cache
has 1 MB.

- **First time or best time?** Repeating a measurement on the same blocks trains the branch
  predictor on them. It hides 0.15 to 0.4 ns for each decision. From then on only the first pass
  over new data counted.
- **Blank units in the cleanup pass**: a loop over them costs 36 cycles for each step, by
  mispredictions. Handling a whole run of them at once with `PDEP` halved that.
- **The order of the instructions** hardly matters. Random valid orders of the loop take 54.1 to
  55.4 cycles, the best one that a search found 52.9. The pipes for vectors are 85% busy.
- **Batches across slabs** (kept): an image is decoded in slabs of rows, and a slab alone has too
  few blocks. Now it takes those of later slabs along. In real documents 10.2 to 11.9 of 16 lanes
  are busy.
- **Blank rows** (kept): 46% of the rows of code-blocks in Common Crawl have no data. Those are
  neither decoded nor cleared.

| whole corpora, CPU time                  | govdocs  | Common Crawl |
| ---------------------------------------- | -------- | ------------ |
| one block at a time                      | 6.00 s   | 48.80 s      |
| 16 in step                               | 5.67     | 41.9         |
| batches across slabs, blank rows skipped | **5.61** | **39.92**    |

**What limits the steps.** The same question as in section 6.6, with the same three programs. All
lanes are idle, so there are no cache misses. Cycles for a step of 16 lanes, from three runs each:

|                                                                      | significance | cleanup      | refinement   |
| -------------------------------------------------------------------- | ------------ | ------------ | ------------ |
| instructions                                                         | 105          | 119          | 46           |
| as it is                                                             | 55.7 to 56.1 | 58.1 to 59.8 | 28.9 to 29.4 |
| no step depends on the one before                                    | 51.6 to 57.9 | 57.4 to 61.3 | 23.0 to 23.4 |
| no vector instruction depends on any other                           | 47.2 to 48.7 | 52.2 to 53.5 | 19.5 to 20.7 |
| half of the instructions that only two of the four pipes can execute | 38           | 40           | 20           |

Shifts, bit counts, compares, multiplications, and permutations run on only two of the four pipes,
and an instruction on 64 bytes takes two places. The first two passes run at 85 and 90% of what the
processor can do with these instructions. Refinement has few of them and waits for its chain: the
state that a decision leaves chooses the next interval. It is 2% of the time for Common Crawl, so at
most 0.6% is in that.

**What the steps cost in documents.** Counted for one round of Common Crawl:

|                                                                          | significance | cleanup | refinement |
| ------------------------------------------------------------------------ | ------------ | ------- | ---------- |
| million steps                                                            | 123.3        | 144.0   | 41.9       |
| lanes that have a block, of 16                                           | 12.5         | 12.2    | 10.4       |
| lanes that change to another unit (8 columns of a stripe), for each step | 0.67         | 1.12    | 1.54       |
| cycles for a step                                                        | 79           | 104     | 74         |
| more than without work                                                   | 23           | 45      | 45         |

The difference is 7% of all time for Common Crawl. It is the general code that takes a lane from one
unit to the next: it writes the old one back, finds the next one with work, and loads it, about 160
instructions in the cleanup pass. What would make that faster was asked by making it slower on
purpose. Cleanup passes of 122,638 blocks took this much longer:

| for each change of a unit                                                   |      |
| --------------------------------------------------------------------------- | ---- |
| 24 more instructions                                                        | 0.6% |
| 12 more cycles in the chain from the old unit to the new one                | 1.3% |
| 24 more cycles                                                              | 4.8% |
| (for each step) 8 more shifts of 64 bytes, which take 8 cycles of two pipes | 1.3% |

And when each batch was decoded 32 times in a row, so that the processor learned a third of the
branches, a misprediction less saved only 10 cycles in the cleanup pass, 5 in the significance pass,
and 22 in refinement. So there is no single cause to remove. Half of the slots retire, 16% are lost
to branches and the front end, 36% wait for one of several queues, and the instruction decoder is
never needed (0.6%).

### 7.3 Wavelets and colors

Vector code for the transform, the color transform, and rounding, against OpenJPEG 2.5.4 (-O3
-march=native), one thread, before the block decoder was in assembly:

|                                          | Go ms | vectors ms | OpenJPEG ms |
| ---------------------------------------- | ----- | ---------- | ----------- |
| books, 149 million samples               | 651   | 207        | 455         |
| web, 70.9 million samples                | 498   | 334        | 411         |
| dense, 66.6 million samples at 2.31 bits |       | 1909       | 1914        |

After that, the time outside of the block decoder was attacked with a set of 60 documents that are
mostly JPEG 2000. Billions of cycles for each round over it:

| step                                                                          | G cycles |
| ----------------------------------------------------------------------------- | -------- |
| before                                                                        | 69.0     |
| a row transformed in one pass out of place, coefficients written with vectors | 64.5     |
| memory for rows of code-blocks recycled between images                        | 62.9     |
| memory for sources allocated at once (26% fewer allocations)                  | 63.0     |
| AVX-512 for both directions of the 9-7 transform                              | 62.3     |

- **Several steps in one pass** (kept). The two halves of a row used to be interleaved first, then
  came one pass for each of the four lifting steps of the 9-7 transform. That took 27 cycles for 16
  samples. Now the steps follow each other on the way from the halves to the finished row.
- **One pass is not what AVX2 wants.** By its instructions, one pass should take about 6 cycles for
  16 samples. It took 15.7. The steps form a chain, so most instructions wait for a long time in the
  scheduler of the vector unit, which has 2 x 32 places, and they are full after two rounds of the
  loop. The sum of all waiting times divided by 64 gives 14 cycles. Two passes with two steps each
  have shorter chains and win, although they load and store everything twice. With AVX-512, half as
  many instructions wait, and one pass is best. Cycles for 16 samples:

  | samples in a row         | 64   | 196  | 638  | 2550 |
  | ------------------------ | ---- | ---- | ---- | ---- |
  | AVX2, one pass           | 22.8 | 17.0 | 16.2 | 15.7 |
  | AVX2, two passes (kept)  | 23.1 | 14.6 | 12.5 | 12.1 |
  | AVX-512, one pass (kept) | 18.2 | 9.8  | 8.0  | 7.3  |

  The AVX-512 loop needs 13 of its 14 cycles for 32 samples on the one unit that both adds and
  shuffles 64 bytes. It is at the limit of that.

- **The steps in reverse order** (dropped), which breaks the chain in a round: 12.5 instead of 14.1
  cycles, but three more rounds for each row. Rows have 196 samples on average.
- **Between rows** the 9-7 transform has the same four steps. Once an odd row is there, each step
  changes one of the four rows before it. Its instructions would need 0.25 cycles for each sample,
  and it took 0.42 to 0.94. Cycles for each sample, with all rows in the L1 cache:

  | samples in a row                              | 64       | 128      | 256      | 640      | 2560     |
  | --------------------------------------------- | -------- | -------- | -------- | -------- | -------- |
  | the steps for one odd row in one pass         | 0.94     | 0.65     | 0.51     | 0.42     | 0.49     |
  | in two passes with two steps each (dropped)   | 1.00     | 0.68     | 0.54     | 0.45     | 0.53     |
  | the steps for two odd rows in one pass (kept) | **0.72** | **0.51** | **0.42** | **0.37** | **0.38** |

  What helps along the rows does not help here: the chain is not what it waits for. The scheduler is
  hardly ever full, but the queue for stores is, in a third of the cycles. Rows that begin at cache
  lines change nothing (0.424 and 0.425). Two odd rows at a time keep the two rows that both change
  in registers, which saves a quarter of the loads and stores. The transform must know the last row
  that a slab needs, or it would wait for one that the slab does not decode. Common Crawl went from
  32.46 s to 32.11 s.

- **The distance between rows in memory**: if it brings the store to one row and the load from the
  next to the same place modulo 4096, the loop takes 0.49 instead of 0.42 cycles. Few widths do
  that. Avoiding them would save less than 0.2% (not done).
- **Copying the output of a resolution level** (gone): a level reads the rows of the one below where
  they are. Every row has 8 spare elements in front and 32 behind, so vectors may run over its ends,
  and the two mirrored elements that a step needs are written there once.
- **Coefficients with vectors** (kept): a decoded block is written 64 values at a time, with its
  zeros. So its memory can be used again without clearing it, which took 3% of the time.
- **Memory of strips and lists of jobs kept between images** (kept): Common Crawl allocates 7.4 GB
  in each round instead of 8.7 and takes 4.540 s instead of 4.572 s wall. A copy when an image is
  stretched to its place on the page is left, 0.65%.
- **Not done**: 30% of the samples of the horizontal 9-7 transform in Common Crawl come from two
  halves that are blank. Passing that on would save about 1% of the time for JPEG 2000.
- **Skipping low bit planes that the JPEG quantization drops anyway** (dropped): only 5 to 9% of the
  bytes of lossy images are in planes that the output cannot show.

### 7.4 What to turn it into

Lossless images become Flate. The others become baseline JPEG, because Flate would be five to ten
times larger. The question is how much more loss that adds.

- **A fixed quality**: relative to the JPEG 2000 size, quality 75 takes 3.39 times the bytes, 85
  4.35, 92 5.69, 95 7.21 for book scans, and 1.57, 2.02, 2.63 (75, 85, 92) for web images. It wastes
  bytes on coarse images and harms fine ones.
- **Half of the source's own step at every frequency, at most quality 75** (kept): 4.04 times for
  books with a median of 51.0 dB between decoded and recoded image, 2.46 times for web images with
  47.7 dB.

  Against originals that were compressed with known rates, the additional loss in dB (median, 95th
  percentile, largest):

  | rate of the source | matched       | bytes | quality 92      | bytes |
  | ------------------ | ------------- | ----- | --------------- | ----- |
  | 0.05 bits/sample   | 0.1, 0.6, 1.0 | 5.30x | 0.1, 0.3, 0.6   | 7.48x |
  | 0.25               | 0.4, 1.0, 1.3 | 2.98x | 0.6, 2.6, 9.4   | 2.05x |
  | 0.5                | 0.7, 1.9, 2.7 | 2.39x | 2.0, 6.0, 11.7  | 1.19x |
  | 1                  | 1.3, 2.8, 4.2 | 1.85x | 5.2, 11.7, 17.8 | 0.72x |
  | 2                  | 2.5, 3.4, 4.2 | 1.59x | 7.6, 16.6, 18.9 | 0.55x |

- **Chroma at half resolution** (dropped): 1 of 34,680 real streams has it, so it would add loss to
  all others.

### 7.5 The JPEG encoder

It takes what the wavelet transform yields as float32 values, so there is no rounding in between.
1390 images of Common Crawl have 25.2 million blocks and 280 million tokens (a run of zeros with the
value behind it): 11.1 for each block and 5.1 bits for each. In 48% of the blocks nothing is left
but the mean, 21% have a coefficient in the second half of the zigzag order, and 0.12% need a code
for 16 zeros.

- **AVX-512 for whole strips** (kept). A pair of blocks is transformed, quantized, and put in zigzag
  order at once; then the tokens of a block are made by compressing the places that are not zero.
  Before, a block took about 340 cycles: 87 for the transform, 102 for the tokens, 107 for counting
  and writing codes. 150 documents with JPEG 2000 images: 655.9 G to 593.3 G cycles, 5.84 to 5.09 G
  mispredictions.
- **Columns and rows of the transform in loops of their own** (kept). By its instructions a block
  needs 36 cycles, and one loop for both took 60. There the scheduler of the vector unit was full in
  76% of all cycles, because a round of the loop is longer than what fits into it. Two loops with
  room for 1, 2, 4, 8, or 16 pairs of blocks between them take 67, 54, **53.5**, 53.5, and 54.5
  cycles. That is 0.2% for Common Crawl.
- **Tokens of four bytes** (kept) with table, symbol, and extra bits together, and a table of codes
  that already has room for the extra bits. Two tokens go into one 64-bit write.
- **64 tokens at a time** (kept). Common Crawl has 908 million tokens in a round, and looking up and
  joining two of them in general registers took 4.75 cycles for each. Now three tables of bytes for
  each kind of component give both halves of the codes and their sizes, four codes are joined to one
  of up to 57 bits, and prefix sums and `VPCOMPRESSB` put them together, as in section 3.4. The
  tables have no place for coefficients of more than 7 bits, and the lanes none for tokens of more
  than 16. One of these is in 5.2% of the groups. Leaving those to the old loop gave 1.47 cycles.
  Gathering their codes from the large table instead gives **1.32**. About 1 cycle is the least for
  that many shuffles and shifts.
- **Huffman tables from the first 262,144 tokens** (kept). Smaller images get the best tables they
  can have, the others start writing before the whole image is decoded. Counting a token takes 1.85
  cycles, more than writing it. All of Common Crawl, where JPEG data makes up 558 of the 12,182 MB:

  | tokens counted | CPU time | output   |
  | -------------- | -------- | -------- |
  | 1,048,576      | 33.01 s  |          |
  | 262,144 (kept) | 32.79    | + 1.4 MB |
  | 131,072        | 32.70    | + 3.6 MB |
  | 65,536         | 32.60    | + 7.3 MB |

### 7.6 Between the kernels

By now two thirds of the time went into assembly, and what was left in Go was a long list of
functions with less than 1% each. Together they are a tenth of Common Crawl for JPEG 2000 alone.
Dividing the cycles of each by the number of times it does its work showed which of them take longer
than they should.

- **An array of six pointers** cost as much as the vertical transform it was made for. Go fills such
  an array with six stores of 8 bytes and then copies it with three loads of 16 bytes. A load that
  needs two stores waits until both have left the queue, and in front of them were the last vectors
  that the call before had stored. Now the pointers are arguments. In the profile that was worth
  1.1%, in time 0.4%: the stores still have to be done, and what follows waits for them instead.
- **Tag trees** (kept) are read from the first node that is not settled down, not from the root.
- **Code-blocks sorted by counting** (kept) into 128 classes by the work they have left: 1100 cycles
  for each pass over 43 blocks. Sorting them exactly by insertion took 2100.
- **Stuffed bits** in the data of code-blocks (kept) are looked for in 8 bytes at a time, and what
  comes before one is taken at once: 1.05 instead of 1.42 G cycles in a round of Common Crawl.
- **Lists of code-blocks and data that start with their usual size** (kept), and the parts of a tile
  joined without clearing the memory first.
- **Which streams are copied next to their dictionary** instead of being written from where they
  are: up to 16 KB (kept), 8, 4, or 2 KB made no difference.
- **Data of code-blocks joined in memory that is not cleared** (dropped): at most 0.3%, and only by
  changing the bytes behind a string.

Common Crawl went from 33.60 to 33.46 s with the first and to 33.01 s with the others.

### 7.7 Work that the limit did not count

What a JPEG 2000 image may cost is limited, and the first limit counted its samples. Fuzzing found
an image of 371 bytes that took a minute: 65,535 tiles of one pixel, 32 components, and 32
resolution levels, which are 65,535 samples in all but 69 million resolutions of tiles. Setting up
one of these takes about 0.9 us, as long as 256 samples. Nanoseconds for each unit of the limit:

| images without data                                | samples and rows counted | rows and resolutions of each tile counted, too (kept) |
| -------------------------------------------------- | ------------------------ | ----------------------------------------------------- |
| one tile, code-blocks of all sizes                 | 0.3 to 2.0               | the same                                              |
| tiles that are one pixel wide                      | 227 to 305               | 0.6 to 3.3                                            |
| tiles of one pixel, up to 32 components and levels | 23,000                   | 0.7 to 1.4                                            |
| one row of 8 million samples                       | 16.5                     | the same                                              |

Of 33 extreme shapes, 10 are refused with a limit of 1 GiB, and the slowest of the others takes 1.5
s. No real image comes near the limit: the results for all documents of the corpora are the same.

## 8. Brotli, LZW, and run lengths

**Brotli**, MB/s of output for the packs of section 3.1, one thread. Where there are two numbers,
the first is for govdocs and the second for the tests of pdf.js, otherwise it is for govdocs:

| encoder setting | this library | reference decoder, -O3 -march=native |
| --------------- | ------------ | ------------------------------------ |
| quality 0       | 530          | 733                                  |
| 5               | 577 / 672    | 830 / 577                            |
| 9               | 511          | 837                                  |
| 11              | 499 / 515    | 668 / 487                            |

Brotli in PDF is new and rare. The decoder is plain Go on purpose.

**LZW** has 7,014 streams in govdocs: 17.2 million codes that stand for 3.7 bytes each. The decoder
ran at a good 3.6 instructions per cycle, so no profile pointed at it. But a code took 27.5 cycles
and about 100 instructions. Cycles for each code:

| step                                                                                                        | cycles  |
| ----------------------------------------------------------------------------------------------------------- | ------- |
| two tables of 32 KB, start and length of each string; a branch for single bytes; every check for every code | 27.5    |
| one table, as a string ends where the next one begins; checks for four codes at once                        | 15.6    |
| the loop in a function of its own, so that its variables stay in registers                                  | 12.8    |
| the mask for a code made once for each width; a conditional move for single bytes                           | 9.9     |
| the end of the loop computed once (kept)                                                                    | **9.6** |

For Common Crawl, where a code stands for 7.1 bytes, it went from 29.7 to 16.6. That is 1.93 GB/s,
still in Go. Assembly might get to 6 cycles, which would save 0.4% for govdocs.

**Run lengths** went from 10 to 1.3 cycles for each byte of output by copying and filling 16 bytes
at a time: runs are short, 3 different or 15 equal bytes on average.

Both together: govdocs 4.126 s to 4.054 s, Common Crawl 36.09 s to 35.91 s.

## 9. Cores

| workers for each document, eight documents at a time | govdocs, wall |
| ---------------------------------------------------- | ------------- |
| 1                                                    | 1.2787 s      |
| 2                                                    | 0.9278 s      |
| 4                                                    | 0.8446 s      |
| 8                                                    | 0.8441 s      |

With one worker the last large document keeps one core busy while the others have nothing to do.

### 9.1 One document at a time

This is where the library was far from what the machine can do. Each document of govdocs by itself,
with eight workers, summed up:

|                                                                                 | s    |
| ------------------------------------------------------------------------------- | ---- |
| one worker                                                                      | 6.06 |
| eight workers, work divided by the size of the input                            | 2.57 |
| eight workers, if every conversion had a core as soon as one is free (computed) | 1.07 |
| eight workers, if images could be divided at will (computed)                    | 0.78 |

The cause was the estimate of the work: a document was cut into chunks by the size of its streams,
and those of JPEG 2000 images were counted as nothing. 44 of them ended up in one chunk.

What a conversion costs was measured on 32,000 of them. Coded bytes predict it well: 112 ns for each
byte of JBIG2, 75 for JPEG 2000 plus 1.5 for each sample, 10 for CCITT, 12 for LZW. The 95th
percentile of the error is a factor of 1.2 to 2.

| each document by itself, eight workers, summed up                              | govdocs | every eighth of Common Crawl |
| ------------------------------------------------------------------------------ | ------- | ---------------------------- |
| one worker                                                                     | 5.840 s | 5.146 s                      |
| an eighth of that, which cannot be beaten                                      | 0.730   | 0.643                        |
| work divided by the size of the input (94bad6a)                                | 2.577   |                              |
| work divided by its estimated cost, images in slabs (c75efd0)                  | 1.155   | 0.890                        |
| readers that do not wait, smaller slabs and segments, JPEG written in parallel | 1.123   | 0.856                        |
| JBIG2 images in batches, each worker with its own 16                           | 0.966   |                              |

### 9.2 One image on several cores

A JPEG 2000 image is decoded in slabs of rows, and several workers take slabs. A slab needs
code-blocks that its neighbors need, too. Smaller slabs should spread the work better. They did not:

| rows in a slab, smallest part of the output | govdocs | Common Crawl |
| ------------------------------------------- | ------- | ------------ |
| 128, 1 MB                                   | 1.154 s | 0.888 s      |
| 64, 256 KB                                  | 1.145   | 0.891        |
| 32, 128 KB                                  | 1.138   | 0.902        |
| 16, 128 KB                                  | 1.148   | 0.916        |

There were two causes. Workers waited for a block that another one was decoding: for 30 of 114 ms of
CPU time in one document. And each such wait put a thread to sleep, and it took 50 to 100 us until
it ran again. Profiles of blocking do not show the second one, because it is not time spent blocked:
the goroutine is ready and has no thread. Only the trace of the scheduler did: 177 ms in five rounds
over one document.

What was done, in ms for each document with eight workers. Documents with seven digits are from
Common Crawl, the two others from govdocs:

|                                                                          | 3333423 | 7777319 | 1111719 | 6666055 | 2222951 | 0000591 | 333466   | 444149   |
| ------------------------------------------------------------------------ | ------- | ------- | ------- | ------- | ------- | ------- | -------- | -------- |
| slabs of 128 rows, waiting                                               | 45.35   | 14.23   | 11.73   | 10.91   | 23.17   | 29.92   | 8.84     | 5.64     |
| decode blocks needed later instead of waiting, at the start of a slab    | 43.05   | 11.81   | 11.17   | 8.97    | 22.85   | 29.9    | 8.83     | 5.63     |
| everywhere                                                               | 44.1    | 10.70   | 11.29   | 8.52    | 20.43   | 29.6    | 8.72     | 5.62     |
| yield instead of sleeping; slabs of a 16th of the height, 16 to 128 rows | 42.45   | 10.27   | 11.34   | 8.67    | 19.96   | 14.82   | 3.32     | 2.58     |
| write the JPEG data of finished strips in parallel                       | 42.86   | 10.30   | 10.27   | 8.26    | 19.97   | 14.71   | 3.44     | 2.60     |
| decode blocks for the slabs of others when none is left (all kept)       | 42.9    | 10.21   | 10.14   | 8.21    | 20.2    | 14.77   | **2.45** | **2.09** |

The last two documents are single images that take 15.9 and 13.6 ms on one core. An eighth of that
is 1.99 and 1.70 ms.

- **Slabs of 32 instead of 128 rows** cost one worker 0.15% more cycles.
- **Parts of 64 KB instead of 1 MB for lossless images** (kept): each part has its own code tables
  and cannot refer back. 150 documents with JPEG 2000 grow from 1024.9 to 1026.2 MB, govdocs from
  1130.418 to 1130.472 MB. There is no difference in time for one worker.
- **Writing JPEG data in parallel** (kept): strips are encoded with their own bit positions and
  joined by shifting. One worker needs as long as before (187.5 and 187.7 G cycles), and 1.35
  instead of 2.1 million allocations.

### 9.3 What is left

For govdocs, the sum of the times beyond an eighth is 0.393 s. By how long a document takes on one
core: 94.5 ms are in those below 0.5 ms, 156 ms in 0.5 to 10 ms, 121 ms in 10 to 100 ms, and 21.5 ms
in those above.

- **Streams that cannot be divided.** One CCITT image is one chain of codes, and one JBIG2 region is
  one chain of decisions. 111999.pdf has a fax image of 23 ms, 111559.pdf one of 14 ms, 333024.pdf a
  JBIG2 image of 7 ms. That is a property of the formats.
- **Documents that take less than 1 ms.** Waking a thread costs 50 us, so eight cores cannot make
  100 us into 12.
- **Documents with many small objects.** Objects are found by following references, which one worker
  does. A document with 18,788 of them takes 7.4 ms on one core and 5.8 on eight.

## 10. Decryption

293 encrypted documents of the corpora can be opened, 381 MB, most of them with RC4. RC4 was 11% of
their time.

**AES in CBC mode.** Each block needs only the one before it, still encrypted, so many can be
decrypted at once. The standard library does one after the other. MB/s for keys of 256 bits:

|                                | 64 bytes | 1 KB | 16 KB  | 256 KB |
| ------------------------------ | -------- | ---- | ------ | ------ |
| standard library               | 404      | 1432 | 1950   | 2045   |
| 8 blocks at once, AES-NI       | 437      | 4740 | 10,380 | 11,230 |
| 16 blocks at once, VAES (kept) | 455      | 5890 | 19,140 | 22,360 |

Zen 4 does two rounds on 32 bytes in each cycle, and a block takes 14 rounds. At 4.95 GHz that is
22.6 GB/s, so this is 99% of it. OpenSSL 3.5.10 decrypts 11,250 MB/s.

**RC4** swaps two bytes of its state for each byte of output, and which ones depends on all steps
before. In the simple loop each step loads what the last one may just have stored. Cycles for each
byte, 256 KB:

|                                                                              | cycles   |
| ---------------------------------------------------------------------------- | -------- |
| standard library                                                             | 6.4      |
| four places loaded at once, checked for clashes before any is changed, in Go | 5.3      |
| the same, but a group ends at the first clash                                | 5.7      |
| the same in assembly, clashes loaded again; loads wait for the last swap     | 4.1      |
| loads do not wait for it                                                     | 3.7      |
| each byte of output shifted to its place instead of rotated in               | 3.45     |
| eight places at once                                                         | 2.96     |
| clashes found by table, two operations fewer for each byte (dropped)         | 2.96     |
| a state of bytes instead of 32-bit words (kept)                              | **2.84** |
| OpenSSL 3.5.10                                                               | 3.9      |

OpenSSL's `rc4-x86_64.pl` loads one place ahead. The state of bytes was tried because each step
stores to two places, and stores to the same cache line can be written together: 4 lines are hit
twice more often than 16. Why it helps was not measured further. Setting up a key takes 290 ns
instead of 900 with groups of four, which matters because every string and stream has its own.

|        | all 293 | 131 below 200 KB |
| ------ | ------- | ---------------- |
| before | 3.217 s | 42.6 ms          |
| AES    | 3.165   | 41.1             |
| RC4    | 3.015   | 36.8             |

## 11. Memory

The first goal was time. Memory was measured but not looked after: `8c9d616` took up to 667 MB for
one of 9,642 documents, and hostile files took tens of GB. This library is to run where memory is
scarce, so that became the second goal. None of what follows changes a result, but for one document
of the 47,525 ([11.8](#118-hostile-documents)).

### 11.1 How it was measured

- **Own memory**: the most that the process of the command ever has, as Linux reports it, minus the
  input if that is mapped, which files from 1 MB on are. The system can take back the pages of a
  mapped file whenever it needs them. A program that does nothing has 5 to 7.5 MB.
- **All 9,642 documents** of govdocs and Common Crawl for the distribution, and **the 200 that need
  most** to compare versions. "20/47/63" are the median, 99%, and the largest of these 200, in MB.
  Each document is converted by a process of its own.
- **Who holds it**: a version of the pool that notes who asked for each buffer and lists all that
  are in use in the moment when they are most. Sums over the 200 documents, in MB.
- **What does not come back**: a version that lists the buffers that are still out when a document
  is done.
- **What a limit does**: control groups in which the kernel ends a process that takes more
  ([benchmarks.md](benchmarks.md#24-memory)).

### 11.2 Step by step

Every version of the command, measured again in one go, with the garbage collector as Go sets it
(`GOGC=100`):

| commit    | what                                                                     | 1 goroutine | 2 goroutines | 8 goroutines | CPU with 8, s | govdocs on one core, 10^9 cycles | Common Crawl, 996 documents |
| --------- | ------------------------------------------------------------------------ | ----------- | ------------ | ------------ | ------------- | -------------------------------- | --------------------------- |
| `8c9d616` | the version before this work                                             | 29/174/321  | 41/261/328   | 81/392/667   | 34.0          | 17.06                            | 16.55                       |
| `2016ea6` | corrections; time counts against the limits                              | 29/174/315  | 41/264/333   | 77/396/665   | 34.0          | 17.18                            | 16.59                       |
| `7992f7f` | buffers of the size that is needed                                       | 29/138/263  | 39/174/269   | 76/319/577   | 33.8          | 17.14                            | 16.57                       |
| `d638ca7` | LZW and run lengths in pieces of 1 MB                                    | 29/138/263  | 38/190/277   | 74/301/563   | 33.7          | 17.10                            | 16.57                       |
| `e0e1e29` | a limit for the JBIG2 pixels that a goroutine holds                      | 29/102/179  | 39/158/205   | 75/287/382   | 34.0          | 17.14                            | 16.56                       |
| `de8d36d` | JBIG2 regions as lists                                                   | 29/80/159   | 39/125/190   | 72/257/306   | 33.5          | 17.49                            | 16.65                       |
| `2588e48` | JPEG 2000: slabs that need two rows of blocks; blank rows without memory | 29/96/161   | 37/121/190   | 68/296/312   | 33.2          | 17.57                            | 16.72                       |
| `f136245` | begin with a part only if there is room                                  | 29/98/155   | 37/138/171   | 68/278/298   | 33.2          | 17.39                            | 16.72                       |
| `01df230` | one pool for all kinds of data                                           | 22/86/115   | 31/92/133    | 57/172/212   | 32.3          | 17.48                            | 16.68                       |
| `0363e9c` | large results in order for `Append`, too                                 | 23/85/115   | 30/87/135    | 57/166/210   | 32.2          | 17.43                            | 16.64                       |
| `06b2330` | one limit for all memory of a document                                   | 23/85/115   | 30/88/137    | 57/160/211   | 32.3          | 17.30                            | 16.66                       |
| `3a00358` | JPEG symbols of a strip instead of the whole run                         | 20/87/115   | 28/94/135    | 51/158/211   | 32.3          | 17.51                            | 16.71                       |
| `84cb090` | results in pieces                                                        | 20/53/115   | 27/79/135    | 51/149/212   | 32.2          | 17.45                            | 16.68                       |
| `c3af074` | smaller batches: 8 MB of results for each goroutine                      | 19/49/86    | 27/83/113    | 51/199/258   | 31.9          | 17.42                            | 16.69                       |
| `21534c4` | contents of a page only once                                             | 20/48/77    | 27/75/113    | 51/215/256   | 31.8          | 17.44                            | 16.71                       |
| `7dbec4d` | JPEG 2000: blocks in the order in which the image needs them             | 20/47/71    | 28/75/113    | 51/205/260   | 31.7          | 17.35                            | 16.62                       |
| `82bab7e` | JPEG 2000: coefficients of 16 bits                                       | 19/45/75    | 24/75/113    | 45/203/258   | 32.0          | 17.42                            | 16.86                       |
| `8e16957` | batches: 4 MB for each goroutine                                         | 18/46/59    | 25/67/93     | 47/153/217   | 32.3          | 17.59                            | 16.93                       |
| `b24005a` | JPEG 2000: one buffer for a row of coefficients                          | 19/47/59    | 24/65/95     | 45/157/217   | 32.5          | 17.66                            | 16.92                       |
| `8722d7e` | packed lists                                                             | 19/47/61    | 25/58/87     | 46/118/200   | 32.2          | 17.70                            | 16.93                       |
| `15120fb` | large buffers that nobody uses are given back                            | 19/47/67    | 25/58/93     | 45/121/198   | 32.2          | 17.79                            | 16.96                       |
| `4af48d7` | all limits for hostile files                                             | 19/48/61    | 25/59/89     | 46/120/206   | 32.3          | 17.69                            | 16.90                       |

The last two columns are what each version costs with `-workers 1`: cycles in user mode, the mean of
two runs, which differ by 1.3% at most (`docs/data/memory-steps.tsv`).

The first two rows are corrections from before memory was a goal, the last two are for hostile
files. With one goroutine nothing changed after the batches of 4 MB. With eight, the packed lists
took another quarter off the 99%. The first smaller batches (`c3af074`) helped with one goroutine
and did harm with eight, until they were halved. The last column is not only the work on memory:
other changes came in between.

### 11.3 Who holds it

In the moment when most is in use. `06b2330` is the first version in which all buffers came from one
pool, so that this could be seen, and "now" is `4af48d7`:

|                                                          | 1 goroutine, before | now | 8, before | now  |
| -------------------------------------------------------- | ------------------- | --- | --------- | ---- |
| JPEG 2000: coefficients                                  | 468                 | 158 | 1800      | 629  |
| JPEG: symbols that wait for their codes                  | 293                 | 84  | 972       | 192  |
| JPEG 2000: rows of the wavelet transform and other state | 104                 | 105 | 600       | 582  |
| results of all other conversions                         | 119                 | 89  | 365       | 338  |
| JBIG2: pages, letters, and other state                   | 106                 | 80  | 330       | 302  |
| JBIG2: lists of changed bytes                            | 77                  | 34  | 308       | 125  |
| JPEG: coded data and tables                              | 45                  | 101 | 188       | 466  |
| data that was decrypted or unpacked                      | 72                  | 72  | 175       | 172  |
| objects on their way into the file                       | 19                  | 18  | 148       | 149  |
| JBIG2: results that wait for the rest of the batch       | 252                 | 97  | 147       | 182  |
| what is too small for the list                           | 1                   | 3   | 131       | 168  |
| all                                                      | 1556                | 841 | 5163      | 3305 |

A third of what was in use with eight goroutines were coefficients of JPEG 2000, a fifth symbols
that waited for the codes of a JPEG. These wait as finished bits now. In `6666030.pdf`, which needs
most, it is letters: 51 MB of them, strips of 300 x 5000 pixels each, then 31 MB of results that
wait for their turn and 18 MB of pages.

### 11.4 The pool and the garbage collector

- **Buffers of the size that is needed** (kept). The pool had slices of 2^n bytes only, and results
  stayed in the slices in which they had grown: 181 MB for 14 MB of finished images in one document.
  Now there are four sizes for each power of two, and a result that is much smaller than its buffer
  moves.
- **One pool for all kinds of data** (kept) instead of a `sync.Pool` for each type and size. Go
  empties those with every second collection, and a document that keeps little in memory has many
  collections. So buffers were made again and again. With the input, the 200 documents took
  70/249/320 before and 66/233/240 after, and 5.92 instead of 6.05 s.
- **When to give memory back.** The pool drops what nobody has used while a certain amount of new
  memory was asked for. For real documents it makes no difference whether that is 64, 32, 16, 8, or
  4 MB. It does for hostile ones ([11.8](#118-hostile-documents)).
- **Leaks** (fixed). Go frees what is not given back, but until then the pool makes new buffers. In
  the 200 documents 234 MB of JBIG2 dictionaries that images share did not come back, 120 MB from
  decoders for single JBIG2 images, 20 MB of buffers that had grown while objects were written, 18
  MB of lists, 8 MB of fax rows, and 7 MB of decrypted data.
- **What a program keeps** (fixed). The buffers of the goroutines that copy objects went back to
  their pool whatever their size. After one document of 408 MB, 256 MB stayed for good. Now only
  small ones go back, and after each of the 200 documents 3.0 to 4.7 MB are left of a program that
  begins with 2.9.
- **What a busy program keeps** (fixed). The pool gave memory back when 64 MB of new memory were
  needed, and after the last document. A service in which documents overlap without a gap comes to
  neither. While four goroutines went on with small documents, one of 4 to 58 MB was converted, and
  48 to 145 MB stayed for good. Now the end of a document gives back what nobody has used for a
  second, and 3 to 4 MB are left two seconds later. It costs one look at the clock for each
  document.
- **Buffers of more than 64 MB** (kept). The pool left them to the garbage collector, which falls
  behind with that. A collection has to wait while such a buffer is being cleared, and this waiting
  counts as its own time, of which it may have half at most. After that, it leaves garbage where it
  is. 400 images that each needed 242 MB for a moment took up to 2.2 GB with one goroutine. Without
  a memory limit it was 1.0 GB, because then there are fewer collections. Now one of these buffers
  may lie idle for each document in progress: 0.25 GB, and 1.7 instead of 5.6 s. To keep 256 or 384
  MB of them took more in 8 of 27 hostile documents, up to 1,089 instead of 783 MB. To drop each one
  with the next search took about 80 MB less in 8, but 720 instead of 495 MB where they are needed
  again and again.
- **Growing by four** (kept). A slice that is full moves to one of twice the size, and until that is
  done there are both. What a filter unpacks has a known limit, so from 16 MB on the new one has
  four times the size there. Pages that nobody has written to are not there, so that costs nothing,
  and hostile documents need 5 to 25% less.
- **How often to collect garbage.** The rest of the memory is garbage or on its way there. With the
  final code, eight goroutines:

  | garbage collector                       | own memory | elapsed, s | CPU, s |
  | --------------------------------------- | ---------- | ---------- | ------ |
  | `GOGC=100`, which is Go's default       | 47/121/192 | 5.94       | 32.6   |
  | `GOGC=400`                              | 47/124/201 | 5.73       | 31.6   |
  | the same with a memory limit of 512 MiB | 47/126/209 | 5.71       | 31.6   |
  | the same with a memory limit of 256 MiB | 47/122/203 | 5.71       | 31.5   |
  | the same with a memory limit of 128 MiB | 47/119/172 | 5.80       | 32.4   |

  Before there was one pool, 400 instead of 100 cost 20 MB for the largest documents. A limit close
  to what a document needs does harm: with 50 MiB for `6666030.pdf`, an earlier version ran the
  collector all the time, took 3.8 instead of 1.2 s of CPU time, and 336 instead of 170 MB.

- **A memory limit that moves** (kept, for the command). While more is in use than the limit, each
  collection ends above it, so Go begins the next one at once. A hostile document may hold more than
  256 MiB, and memory that nobody has written to counts, too: one with a character map of 100 MB had
  20,995 collections and took 5.8 s instead of 0.9. Real documents of that size are rare. The
  largest, a file of 408 MB, took 2.1 instead of 1.1 s of CPU time, but for 465 instead of about
  1,000 MB of memory. Now the limit is at least a sixteenth more than what the last collection left
  (`keepBelow` in `cmd/pdfflatten`). 81 hostile documents, and 254 with 24 streams of 150 MB each
  behind up to three filters, every version in turn for each document:

  | memory limit                            | most, MB  | all, s       | CPU, s       |
  | --------------------------------------- | --------- | ------------ | ------------ |
  | 256 MiB                                 | 844 / 855 | 49.5 / 211.7 | 65.1 / 317.5 |
  | a sixteenth above what is in use (kept) | 712 / 785 | 42.8 / 203.7 | 52.0 / 311.9 |
  | the same and 16 MB                      | 700 / 948 | 40.1 / 202.1 | 48.1 / 311.3 |

  A quarter instead of a sixteenth took up to 1,125 MB, a fixed limit of 512 or 768 MiB up to 975
  and 988, and none at all 3,426. For the 200 documents nothing changes with any of these: they
  leave so little garbage that it does not matter when it is collected.

- **One limit for several documents at a time** (dropped). With `-j 8`, 256 MiB for all of them
  together make a list of JPEG 2000 documents take 1.99 instead of 1.19 s and one of JBIG2 documents
  2.43 instead of 1.65 s, for 359 and 385 instead of 624 and 683 MB. Each document at a time has a
  limit of its own.
- **A limit that grows with the goroutines** (kept, for the command). All of this was measured with
  one document in each process. A process that goes on with the next one keeps its buffers, and with
  256 MiB it took what it was given: up to 256 MB for all of govdocs, one document after the other.
  How much less is enough? The largest of the 200 documents and the CPU time for all of them, and
  all of govdocs in one process:

  | limit, MiB | 1 goroutine   | 2 goroutines  | 8 goroutines   | govdocs in one process, 1 goroutine | 8 goroutines   |
  | ---------- | ------------- | ------------- | -------------- | ----------------------------------- | -------------- |
  | 256        | 59 MB, 28.3 s | 86 MB, 29.1 s | 204 MB, 32.2 s | 180 MB, 3.88 s                      | 256 MB, 1.20 s |
  | 128        | 65 MB, 28.2 s | 82 MB, 28.9 s | 167 MB, 32.7 s | 128 MB, 3.87 s                      | 127 MB, 1.22 s |
  | 96         | 63 MB, 28.2 s | 92 MB, 29.0 s | 170 MB, 33.4 s | 96 MB, 3.87 s                       | 98 MB, 1.27 s  |
  | 64         | 59 MB, 28.1 s | 72 MB, 30.6 s | 171 MB, 38.9 s | 64 MB, 3.90 s                       | 99 MB, 1.41 s  |
  | 48         | 49 MB, 29.3 s | 70 MB, 31.1 s | 169 MB, 47.3 s | 49 MB, 3.91 s                       | 98 MB, 1.57 s  |

  With one goroutine, 64 MiB are as good as 256, with two it is 96, and with eight 128. So the first
  rule was 64 MiB for each document at a time and 8 MiB for each of its goroutines. That was too
  little for scans, which are rare among the 200: 40 documents with JBIG2 took 8% more time with
  eight goroutines, and 5.62 instead of 5.09 s of CPU time. With 12 MiB for each goroutine that was
  5.42 s, with 16 MiB 5.07 s. The largest of these documents and the CPU time for all of them, a
  mean of five rounds:

  | limit, MiB                    | 1 goroutine   | 2 goroutines  | 4 goroutines   | 8 goroutines   |
  | ----------------------------- | ------------- | ------------- | -------------- | -------------- |
  | 256                           | 65 MB, 4.16 s | 94 MB, 4.29 s | 136 MB, 4.47 s | 208 MB, 5.04 s |
  | 64, and 16 for each goroutine | 67 MB, 4.16 s | 92 MB, 4.29 s | 127 MB, 4.52 s | 188 MB, 5.07 s |
  | 48, and 16 for each goroutine | 62 MB, 4.17 s | 79 MB, 4.31 s | 116 MB, 5.00 s | 178 MB, 5.18 s |
  | 32, and 20 for each goroutine | 52 MB, 4.17 s | 73 MB, 5.08 s | 113 MB, 5.00 s | 189 MB, 5.12 s |

  Now the command sets 64 MiB for each document at a time and 16 MiB for each of its goroutines, but
  at most 256 MiB. All of govdocs in one process take 80 instead of 178 MB with one goroutine, 96
  instead of 241 with two, 129 instead of 245 with four, and 191 instead of 257 with eight, and at
  most 2% more time. With `-j 8` nothing changes: eight limits together are more than is needed.

- **Collect garbage sooner** (dropped): `GOGC=200` instead of 400 makes no difference that is larger
  than that between two runs. With `GOGC=100`, eight documents at a time take 275 instead of 330 MB
  and 1% more CPU time, but the 869 small documents one after another 0.12 instead of 0.11 s.

### 11.5 JPEG 2000

- **Cut the image 32 rows further down** (kept). A slab of 128 rows starts a few rows early, for the
  wavelet transform. That took it into the row of code-blocks before its own two. Now that border is
  inside of the first of them, and each slab needs two rows of blocks instead of three. For a page
  in color at 300 dpi, coefficients take 12 instead of 21 MB with one goroutine and 65 instead of
  105 with eight.
- **Coefficients of 16 bits** (kept) where a block has no more than 14 bit planes. Of all samples in
  the 200 documents, 63% are in rows that are blank, 11% in blocks without data, which take no
  memory now, 26% in blocks with up to 14 planes, and next to none in others. Rows of coefficients
  went from 496 to 160 MB with one goroutine and from 1,887 to 607 with eight, everything together
  from 1,284 to 997 and from 4,804 to 3,760. Time stayed the same: the vector code reads and writes
  half as many bytes, but has to widen them.
- **Blocks in the order in which the image needs them** (kept). A goroutine that had to wait decoded
  what was left of its own slab, one sub-band after the other. Now all take from one list. 7% less
  memory for coefficients with eight goroutines, and 0.7% less time.
- **One buffer for a row of coefficients** instead of one for each sub-band (kept): these had 149 MB
  of the 3,760, now an eighth of that.
- **Symbols of a strip instead of the whole run** (kept). The JPEG encoder collects symbols until
  the codes are known. After that, each strip of eight rows becomes bits before the next one is
  touched. 293 to 120 MB, 997 to 429 with eight goroutines.
- **Slabs of 64 or 32 rows** instead of up to 128 (dropped): 4,602 and 4,441 instead of 4,830 MB for
  0.9% and 2% more time.
- **Give a row of blocks to the next slab without the wait for the end of this one** (not done). It
  can help only where one goroutine works alone, and 1 to 2% of the memory is all there is to save.

### 11.6 JBIG2

A page at 600 dpi has 4 MB of pixels, and a goroutine decodes up to 16 at a time.

- **Lists instead of pixels** (kept). The encoder for images with two colors only wants to know
  which bytes differ from the row above. So the first large region of an image becomes a list of
  these while it is decoded, 32 rows at a time. A list takes a tenth to a third of the pixels.
- **Packed lists** (kept). An entry had 4 bytes for the position and one for the change, in a slice
  that doubled. Now it has 2 and 1, in runs of 4,096 entries that never move. For half of the images
  a list takes less than 5.1 to 5.9 times the size of the coded data, before 8 to 11 times. With
  eight goroutines, 99% of 127 documents with many JBIG2 images take less than 112 MB instead
  of 165. It costs 0.8% of the CPU time of govdocs, where the lists are short, and saves 1% in
  the 127.
- **A limit for the pixels that a goroutine holds** (16 MB, kept). It opens another image of its
  batch only if there is room. Elapsed time in s, eight documents at a time:

  | MB for each goroutine | 4     | 8     | 16    | 32    | no limit |
  | --------------------- | ----- | ----- | ----- | ----- | -------- |
  | govdocs               | 0.591 | 0.524 | 0.475 | 0.467 | 0.465    |
  | the 127 documents     | 1.86  | 1.76  | 1.670 | 1.651 | 1.646    |

  With packed lists 12 instead of 16 MB cost another 0.4 and 1.5%, 8 MB 5.5 and 8%, and the peaks
  were the same.

- **Smaller batches.** The images of a batch are converted together, those with the most data first.
  So their results have to wait for each other. Batches of 256 images became batches that end where
  the results are expected to take some MB for each goroutine. The 127 documents one at a time, 99%
  and the largest in MB, and seconds for all:

  | results for each goroutine | 8 MB             | 5 MB             | 4 MB (kept)      | 2 MB             |
  | -------------------------- | ---------------- | ---------------- | ---------------- | ---------------- |
  | 1 goroutine                | 46, 73, 12.85 s  | 43, 69, 12.95 s  | 43, 65, 12.99 s  | 43, 59, 13.84 s  |
  | 2 goroutines               | 75, 117, 6.99 s  | 75, 103, 7.18 s  | 69, 93, 7.26 s   | 65, 91, 7.72 s   |
  | 8 goroutines               | 215, 264, 2.60 s | 208, 220, 2.62 s | 153, 217, 2.66 s | 124, 210, 2.80 s |

  Eight documents at a time take the same time with all of them. Batches of a fixed number of images
  (128, 64, 32) had been worse: few large images and many small ones need different numbers.

- **A window that moves on** instead of batches that end (not done): as soon as the first image is
  written, another one could begin. It needs goroutines that write while others decode, or lanes
  that stop in the middle. Too much code for what is left.

### 11.7 Results on their way into the file

- **Begin with a part only if there is room** (kept). Goroutines went up to eight parts ahead of the
  one to be written next, whatever these took. Now all that is taken and not yet written may take 8
  MB for each goroutine, as estimated from the data. With 16, 8, 4, or 2 MB, a list of JPEG 2000
  documents takes 1.467, 1.485, 1.51, or 1.67 s, and one of JBIG2 documents 2.36, 2.38, 2.38, or
  2.49 s.
- **Pieces instead of one slice** (kept). A slice that doubles takes three times its size while it
  moves. Now results stay in the pieces in which they were made. With one goroutine, 99% of the 200
  documents take less than 57 instead of 85 MB.
- **LZW and run lengths go straight to the encoder** (kept), 1 MB at a time.
- **Contents of a page only once** (kept). Those of a page with annotations or hidden layers were
  copied up to five times on their way into the result. A page with 13 MB of them took 90 MB,
  now 48.
- **Large results in order for `Append`, too** (kept). It had held all of them, and then the file
  that it made of them.

### 11.8 Hostile documents

The documents of [testing.md](testing.md#6-documents-made-to-do-harm) that were made to take much:

- **What nobody uses was most of it.** One of them made 1,744 MB of buffers. No more than 571 MB
  were in use at any time, and 1.1 GB lay in the pool. A memory limit did not help, because the pool
  keeps them out of reach of the garbage collector while a document is in progress. Several rules
  were tried:

  | MB for four of these documents                                            |                               |
  | ------------------------------------------------------------------------- | ----------------------------- |
  | drop what was not used while half as much as is in use was asked for      | 1,336 / 1,506 / 1,210 / 1,616 |
  | drop what was not used while 64 MB were asked for, whatever the size      | 960 / 1,890 / 1,660 / 1,370   |
  | the same, but a large buffer counts as 8 MB                               | 1,375 / 1,506 / 1,242 / 1,220 |
  | of buffers from 1 MB on, only 64 MB may lie idle for each document (kept) | 569 to 804 for all            |

  The last one is with a memory limit, which works then. To count idle buffers of all sizes instead
  of only the large ones cost 0.3 to 1.1% of the CPU time.

- **One large stream at a time** (dropped). The memory that large streams take together must not
  grow with the number of goroutines. The first rule was that a stream which needs more than 32 MiB
  runs alone. A document with ten JBIG2 pages of 41 MB needed 2.8 instead of 0.43 s then. Now there
  are steps: 16 MiB without asking, then 64, then 256, and as many at the same time as have
  `MaxStream` together. For that document:

  |                                                  | ms    | MB  |
  | ------------------------------------------------ | ----- | --- |
  | no rule                                          | 434   | 267 |
  | above 16 MiB, one at a time                      | 2,765 | 148 |
  | steps; the pixels of a page count from the start | 2,774 | 412 |
  | steps; memory counts when it is taken (kept)     | 677   | 228 |

  Steps mean that a stream is decoded again from the start if it needs more than it has. 26 of the
  47,525 documents have such streams. The worst of them, a fax image of more than 64 MB, takes 628
  instead of 276 ms.

- **Count what is really there** (kept). JBIG2 images were charged with all their pixels, although
  most of them become lists, and not at all with what a dictionary needs besides pixels: contexts,
  code tables, and lists of symbols. Images made for it took 2,151 MB with a limit of 1 MB. And the
  estimate for JPEG 2000 left out what tiny tiles take: for 20,000 random headers it was as low as
  6% of the truth. Now it is 53% at worst, 69% for all but one in a thousand, and at least 165% for
  the images of the corpora.
- **What a JBIG2 image claims counts like what it has** (kept). A page of 8 x 8 pixels in an image
  that says it has 45,000 x 45,000 has to come out with that size, which took 253 MB for each
  goroutine: 1.9 GB for a file of 113 KB. Such images take turns now, as other large ones do, and
  need 0.5 GB.
- **What is decoded counts until it is read** (kept). The limit that large streams share ended when
  a stream was decoded. But page contents are read after that, and each goroutine can have some. 24
  pages with contents of 150 MB each, a file of 56 MB, took 1.0 GB, and could have taken 2 GB. An
  attempt that had failed also held on to its buffer while it waited for a larger limit. Now it
  takes 0.5 GB, and 0.46 instead of 0.25 s, because fewer are read at the same time.
- **Give back what an attempt has left behind before the next one begins** (dropped): 2 MB less in
  one of four documents, nothing in those that were made to do harm.
- **A default of 256 MiB instead of 1 GiB for `MaxStream`** (kept). It decides how much a hostile
  document can take. One document of the corpora has a stream that stays as it is with 256 MiB and
  is converted with 1 GiB. With 64 MiB 21 documents differ, with 32 MiB 43, with 16 MiB 89, with 4
  MiB 269, and with 1 MiB 1,013, of which one is refused.

### 11.9 What it cost

The version before this work and the last one in turn, six rounds each with eight cores and two with
one. The medians (`docs/data/last.tsv`):

|                              | version   | elapsed, s | user, s | kernel, s | MB allocated |
| ---------------------------- | --------- | ---------- | ------- | --------- | ------------ |
| govdocs                      | `8c9d616` | 0.463      | 3.68    | 0.05      | 706          |
|                              | this one  | 0.470      | 3.73    | 0.03      | 430          |
| Common Crawl                 | `8c9d616` | 4.206      | 32.4    | 0.96      | 9017         |
|                              | this one  | 4.057      | 31.7    | 0.46      | 3669         |
| 142 documents with JPEG 2000 | `8c9d616` | 1.192      | 9.48    | 0.03      | 1637         |
|                              | this one  | 1.190      | 9.43    | 0.01      | 722          |
| govdocs, one core            | `8c9d616` | 3.507      | 3.49    | 0.04      | 414          |
|                              | this one  | 3.611      | 3.58    | 0.03      | 181          |
| Common Crawl, one core       | `8c9d616` | 30.07      | 29.5    | 0.51      | 5428         |
|                              | this one  | 30.16      | 29.8    | 0.22      | 1789         |

With eight cores, govdocs takes 1.5% longer than before and Common Crawl 3.5% less. Of the 1.3 s of
CPU time that it saves there, 0.5 s are in the kernel, which has fewer pages to clear and to hand
out.

On one core, two runs of the same program can differ by 5%, and cycles say more than time: 4.0% more
for govdocs, and 2.3% more for the first 996 documents of Common Crawl. The columns at the end of
the [table above](#112-step-by-step) show where they come from. For govdocs it is 2.0% for the lists
of JBIG2 regions and 1.0% for the batches of 4 MB, for Common Crawl 1.4% for the coefficients of 16
bits.

### 11.10 Results that wait for the disk

A process with `GOMEMLIMIT=48MiB` ran in a control group of 80 MB, and the next time the kernel
killed it. It had 48 MB itself. The kernel's report said what the other 34 MB were: results on their
way to the disk. Such pages count as memory of the group, and cannot be dropped before the disk has
them. If too many come together, the kernel stops whoever writes for 2 to 4 s, and if there is still
nothing to drop, it ends the process. `cp` has the same trouble: beside a busy disk, it was killed
in a group of 16 MB. All files of govdocs, or 996 of Common Crawl, in one process that writes to an
SSD with btrfs. The median of three runs:

| goroutines, documents at a time | memory of the group | govdocs, left to the system | started at once | Common Crawl, left to the system | started at once |
| ------------------------------- | ------------------- | --------------------------- | --------------- | -------------------------------- | --------------- |
| 1, 1                            | 96 MB               | 6.11 s, 2 of 3 killed       | 4.29 s          | 6.90 s                           | 4.05 s          |
| 1, 1                            | 192 MB              | 7.86 s                      | 4.27 s          | 5.48 s                           | 4.06 s          |
| 1, 1                            | 384 MB              | 7.92 s                      | 4.27 s          | 4.05 s                           | 4.03 s          |
| 1, 1                            | 768 MB              | 7.90 s                      | 4.24 s          | 7.42 s                           | 4.03 s          |
| 1, 1                            | 1536 MB             | 7.94 s                      | 4.22 s          | 5.36 s                           | 4.00 s          |
| 1, 1                            | no limit            | 3.83 s                      | 4.20 s          | 3.62 s                           | 4.01 s          |
| 8, 8                            | 512 MB              | 0.60 s                      | 0.65 s          | 0.58 s                           | 0.63 s          |
| 8, 8                            | 1024 MB             | 2.50 s                      | 0.64 s          | 2.20 s                           | 0.63 s          |
| 8, 8                            | 2048 MB             | 0.55 s                      | 0.62 s          | 0.52 s                           | 0.61 s          |
| 8, 8                            | 4096 MB             | 0.54 s                      | 0.63 s          | 0.52 s                           | 0.60 s          |
| 8, 8                            | no limit            | 0.52 s                      | 0.62 s          | 0.50 s                           | 0.61 s          |

It is not because the groups were new: of 16 runs, eight in a row in each of two groups with 96 MB,
14 were killed.

- **Start to write each part to the disk at once** (kept, for groups with less than 4 GiB). `File`
  calls `sync_file_range`, which does not wait until the data is there. After that, none of 70 runs
  in groups of 64 to 160 MB was killed, and all took the same time. But the kernel does work now
  that would come later otherwise, or never, if the file is deleted soon. That is a tenth of the
  time with one goroutine and a fifth with eight. So it happens only where the kernel was seen to
  wait: with 2 GB it still did, with 4 GB not.
- **Only when a file is complete** (dropped). Files with tens of MB still made the kernel wait: 5.74
  instead of 4.08 s for Common Crawl in 80 MB.
- **After each part, up to its last byte** (dropped). The next part begins in the page where this
  one ends, and had to wait until that was written: 4.37 instead of 4.22 s for govdocs. Now whole
  megabytes go, and the rest with the last part.
- **Wait for what is more than 32 MB behind** (dropped): no difference.

## 12. Failures and wrong turns

What went wrong on the way, sorted by what it teaches. Mistakes that fuzzing found are in
[testing.md](testing.md#2-fuzzing).

### Measuring

- **Two sets of timings ran at once** and competed for the cores. Since then one set at a time, and
  a claim on the machine that keeps other work away.
- **A comparison after a failed build measured the old program**, twice. Builds stop the script now.
- **The comparison of rendered pages compared nothing at first**: the renderer's complaints were
  thrown away and both sides were empty. A digest run read no files because of a wrong directory.
  Every check now says how much it checked.
- **A loop to calibrate the clock** took two cycles for each round, not four. A memory benchmark
  read arrays that were never written, which are all the same page of zeros. Counters included the
  warm-up. A kernel overwrote its own loop counter and looked very fast.
- **Repeating a benchmark on the same data** trains the branch predictor on it. For blocks of JPEG
  2000 that hides up to 0.4 ns of 1.7 for each decision.
- **Time is not cycles.** One comparison was off by 13% because another program had lowered the
  clock. Counting cycles is not affected.
- **Profiles have blind spots.** One was empty because a pipe had been closed, one ended at 1 MB of
  output and looked complete. Profiles of blocking do not contain the time until a thread wakes up
  (section 9.2).
- **A loop that is busy can still do three times too much.** Counters show where the processor
  waits, not whether the work is needed. LZW retired 3.6 instructions in every cycle and needed a
  third of them. Only cycles for each unit of work, compared with what the unit needs, showed it.
- **The samples at a stall are not what removing it gains.** An instruction that waits for the
  stores before it to drain had 1.1% of all samples. Without it, 0.4% of the time was gone, because
  the stores still had to drain (section 7.6).
- **A profile of allocations ends at the last collection.** With few collections it left out most of
  what the program had allocated. The benchmark now collects before it writes the profile.
- **A sample of documents misses what is in few of them.** Pages had been compared for every 20th
  document, and nothing was left to explain. Looking at every difference in all 47,525 found ten
  more mistakes, most of them in 2 to 50 documents
  ([testing.md](testing.md#what-looking-at-pages-found)).
- **A comparison of pages compared their numbers.** MuPDF prints a digest of each page, and a script
  put those of two versions side by side. It took the wrong column, the one with the number of the
  page, and found that nothing had changed. Poppler's pictures, compared as files, said something
  else.
- **A difference that has an explanation can still be a mistake.** 1,548 documents in which a
  program had seen a page change were looked at one by one, and the original beside them in three
  programs. At least twelve were wrong and got past that. If the original is damaged, or the
  programs do not agree with each other, a reason is found too easily. What helped was a narrower
  question, whether something is _missing_, with two of three programs as witnesses, and counting
  characters ([testing.md](testing.md#what-looking-did-not-find)).
- **A random sample was none.** 4,000 documents were to be drawn by lot, and the same ones each
  time: `shuf --random-source=<(yes)`. But a source without chance gives a block of the list, and
  3,861 of them came from one part of the stress corpus. Counting the directories in the sample
  showed it. The next one was drawn by `awk` with a fixed seed.
- **Speed can change with code that nobody touched**, by where the linker puts a loop (section 6.6).
  Two builds are only comparable if that is out of the way: `-ldflags=-funcalign=64` shows whether
  it is. One of the last commits took 1.1% longer for govdocs, with the same number of operations,
  in a loop that had not changed. Two commits later that was gone.
- **A process starts with the memory of the one that started it.** The largest size that Linux
  reports for a process includes what its parent held in that moment. Measured from Python, half of
  all documents seemed to need 16 MB, and none less than 14.5. Started by a small program, they need
  7.5 and 5 MB.
- **What was left out does not complain.** One harness split names at spaces and missed nearly all
  of the veraPDF corpus. A file of 6.0 GB was taken for an archive because of its name,
  `poppler-44085-1.xz-0.pdf`, and is a document of 2,000 pages. Both showed only when the totals of
  different runs did not agree.
- **A clock in a test also measures the machine and the instrumentation.** A fuzz test called every
  image a failure that took more than 3 seconds, and later more than 20. Each time it found one that
  takes less than half a second. What the fuzzer adds to the code to see its branches makes the loop
  for such pixels ten times slower, and the laptop had 24 busy threads for 11 cores. Now images may
  only be a quarter as large in that test.
- **`perf` loses samples at high rates**, and not the same share in each run. Shares within one run
  can be compared, sums of samples across runs cannot.
- **A set of thousands of images is not a document.** The decoder for 16 fax images in step looked
  1.5 times as fast on the set and turned out to be worth 1.6% on real documents (section 4.3). It
  should have been tried on real batches first.

### Predicting

- **Counting operations or latencies always promised too much.** JBIG2 windows: ten times what came
  of it, because of mispredictions. Neighbors of JPEG 2000 coefficients: 14% promised, 2% gained.
  Fewer instructions in the JBIG2 loop: 10% promised, 1 to 2% gained. The step for 16 fax images: 55
  to 60 cycles predicted, then 118, 124, 116, and 92 measured.
- **One estimate promised too little**: 4 to 6% for JBIG2 images in step. Counting pixels in real
  documents instead of looking at one kernel said over 20%, and that is what came out.
- **The number of instructions did not see the best step of a series.** Values of four words need as
  many as those of seven, and 1% fewer cycles, because no load waits for a store (section 2).
- **"Vectors do not help arithmetic decoding"** was in these notes and true only for one stream.
- **What limits a kernel cannot be seen from its counters.** The fax step looked bound by latency:
  the scheduler was full, loads waited, the critical path was long. Cutting all dependencies changed
  nothing. The version without any dependency showed that the instructions alone need three quarters
  of the time. This should be the first experiment, not the last.
- **Half of the vector instructions of Zen 4 run on only two of its four pipes.** Counting
  instructions without their kinds hid that for a day.
- **Smaller parts do not balance better** if each has a fixed cost: smaller slabs of JPEG 2000
  images made things slower until waiting was removed (section 9.2).

### Assembly

- **The assembler takes instructions of AVX-512 in a function for AVX2** and says nothing.
  `VPSLLD $29, (DI), Y2` is one: before AVX-512, a shift by a constant cannot read memory. So every
  fax image ended with an illegal instruction on processors that have only AVX2. All tests had
  passed for that level, on a machine that has both, with AVX-512 switched off by a variable.
  Emulated processors that lack it showed the mistake at once
  ([testing.md](testing.md#other-processors)). They showed another one, too: DEFLATE was decoded
  wrongly on machines with the other byte order.
- **Go copies arrays with loads of 16 bytes**, also those that it has just filled with stores of 8.
  Such a load waits for all stores before it (section 7.6). Arguments do not have that problem.
  Structs of more than four words do (section 2).
- **A register that is used one symbol too early or too late** gives results that are nearly right.
  The JBIG2 loop looked ahead with the current symbol instead of the last. The version for lanes,
  written without being assembled, had two such mistakes.
- **`a | 1<<k - 1` in Go is `(a | 1<<k) - 1`.** That broke an edge mask, the last bits of JPEG
  files, and a flag in a test.
- **`NOTQ` sets no flags**, so groups of 64 changed bytes were lost.
- **Reading too far**: a fax loop loaded up to 8 bytes behind the data when it began. Only a test
  with an inaccessible page behind the data showed it.
- **Uninitialized memory from the pool** is fast and must never get into the output. Bits behind the
  last column of a row are part of the output.
- **Aligned loads fault** if a field moves. It happened twice, both times because a new field was
  not a multiple of 64 bytes.
- **Lanes without work** still compute. They took entries behind the end of a list for data,
  overwrote masks of others, or were served twice.
- **State that a lane keeps from the block before**: flags of stripes beyond a smaller block stayed
  set.
- **Clamping to the end of a row** made the contexts behind a chunk depend on pixels that did not
  exist. The result was right and four times as slow.

### Tests that tested nothing

- A planted fault was itself a no-op because of operator precedence. Since then, a planted fault has
  to be seen to fail.
- The first random images for JBIG2 in step never ran out of data in the middle of a chunk, so that
  path was not tested. Images with single pixels, made by an encoder, do.
- The reader inside a fuzz test was wrong twice, not the code it checked.
- **One goroutine, four times.** After the last corrections, all documents were flattened with 1, 2,
  5, and 8 goroutines, and the results were the same. Of course: there are two programs that do
  this, and the one that was used takes no number of goroutines and says nothing about being given
  one. It was noticed when its code was read for something else. The check was made again with the
  other one ([testing.md](testing.md#every-document-of-the-corpora)).
- The encoder in the test for LZW always started over before its table was full. A comparison with
  the old decoder on random codes found a fault right there, before it was committed. The test has
  encoders now that go on with a full table.
- `go vet .` does not look at the other packages of the module, and `bench/jpegquality` stayed
  broken for some commits.
- **A test can keep a mistake in place.** The one for unknown filters expected the name `Unknown` in
  the result, because that was what came out. What a reader needs is the name that was there
  ([testing.md](testing.md#5-what-a-review-found)).
- **Comparing results with each other does not show what all of them lack.** Fuzzing ran with a
  limit of 1 MiB from the start, and data beyond it was cut in every one of the results that were
  compared.
- **A limit that nothing reaches is not tested.** Later searches ran with limits between 4 KB and 64
  MB, but looked only for crashes and for results that differ from each other. What was missing in
  all of them showed when all documents were flattened with low limits and compared with the normal
  result: 308 results lacked something, and nothing said so ([testing.md](testing.md#low-limits)).
- **Whether a test needs a check shows when the check is taken away.** 19 places stop documents that
  ask for too much. Each had a document made for it, by hand, outside of the tests. The tests
  themselves noticed the loss of 3.
- **A repair can break what the one before it had made right.** The first correction for large JBIG2
  images gave them four times the limit, the second took that away again for most, and two documents
  came out unconverted. All tests passed. Comparing the results of all 47,525 documents, expected to
  be the same, showed it. So: compare all of them after the last change, whatever the change is.
- **"What is outside of the page need not be decoded"** seemed obvious for JBIG2. Trying it on every
  image of the corpora, with a page that was made shorter, found 13 where it is wrong: a halftone
  can leave out data for what is outside of the region.
- **Data from real documents hides what is behind a buffer**, because it usually lies in a larger
  one. A pointer to the byte behind the end was formed in every run, and only a build whose buffers
  all end where their memory ends showed it in documents
  ([testing.md](testing.md#pointers-and-data-races)).
- **A size from the document has to be compared with the limit before memory is allocated for it**,
  not when the result is there. For Go, running out of memory is not an error that can be caught.
- **A limit for each stream is not a limit for the document.** What a small file can make the
  program write, hold, or look up again needs one sum, and each place that does so has to add to it.
  Reading the code did not find all of them; a program that repeats the elements of lists and
  reports what takes long found the rest ([testing.md](testing.md#loops-and-growth)).
- **A limit has to count what takes time.** JBIG2 regions were limited by the memory for their
  pixels, which is an eighth of a byte for each. But where the template has been moved in an unusual
  way, pixels are decoded one at a time, for 10 to 22 ns each. Two files of 1.4 KB stayed within the
  limit and took 23 and 40 seconds. Such pixels have a limit of their own now, 2^28. The most that
  any document of the corpora has is 432,000.
- **Random changes find a loop by luck.** An image that shares data with itself hung once in 75,000
  variants of real documents. Making each reference lead back finds it in ten seconds.
- **A guard around most of the code is none.** Each stage ran in a function that turns a panic into
  an error, but for a short one between two of them, which reads the size of each image. A document
  that reached its limit there ended the program. All tests, searches, and the comparison of 47,525
  documents had passed, until 148,000 variants with grown lists ran once more after the last change
  ([testing.md](testing.md#loops-and-growth)). One guard surrounds all stages now.
- **The race detector finds only what runs at the same time.** 460 documents, chosen because each
  used a decoder of its own, passed. A decoder that went back to its pool a moment too early showed
  only when all documents ran with several goroutines each, which small ones do not normally get
  ([testing.md](testing.md#pointers-and-data-races)). `defer` runs after the last line of a
  function, so nothing on that line may give away what the deferred function still needs.
- **"In proportion to the size" was a belief.** Reading, scanning, and the search for the end of
  inline images were taken for linear, since each looks at a byte once. But an object that hides
  those behind it has them all read again, and so has the next one. Files of ten and a hundred times
  the size showed it at once, and random repetitions at three sizes found three more places
  ([testing.md](testing.md#loops-and-growth)).
- **What is safe once can be a hole four hundred times.** 2,835 images with absurd sizes and 236
  chains of filters were harmless, one in each document. With 400 copies and eight goroutines, two
  kinds of them were not
  ([testing.md](testing.md#filters-in-a-row-and-sizes-that-are-only-claimed)). After the repair the
  same was done with 24 copies, because it is faster, and all was well. With 400 once more, a third
  kind took up to 2.2 GB: garbage needs time to pile up.
- **What a hundred million random documents had not found, one question did**: what multiplies this
  loop, and does it count? It was asked for each loop and each function that reads something, and
  every answer became a document ([testing.md](testing.md#reading-with-one-question)). Random data
  finds what is wrong with one value, seldom what is wrong with twenty thousand that agree.
- **The most important check had no test.** A tile of a JPEG 2000 image can have no resolution at
  all. Without the check for that, a file of 3 KB takes 351 s. It was found by thinking, tried by
  hand, and committed with 44 others. Taking each of them away again showed that 14 had no test,
  this one among them.
- **A count that is too high is a mistake as well.** Each annotation counted for 1,000 bytes, twice
  what its time is worth. A page with 32,768 links was refused with a limit of 4 MiB. No test showed
  that, but a run over all documents that prints what each one counted.
- **A position that is off by a few bytes passed every test.** While reading was made linear, a
  function returned the place of the word `obj` instead of that of the number before it. For 62
  documents, the scan of files without a table ended in a caught panic, but in no test. The
  comparison of all results takes 45 seconds, and showed it in the first run.
- **What the first of several goroutines finds must not depend on which one that is.** Fonts were
  kept by the place of their dictionary, together with the reference that had led there. If two
  references lead to the same font, the result depended on who came first. Comparing 40 runs showed
  it, but only once the two references were in the first two batches of pages: 40 runs with other
  documents had been all the same. And whoever asked for a font while another one was still reading
  it read it, too. The result was the same, but the work counted twice against the limit. No
  comparison of results can show that, only one of the counts.

### Formats

- **T.88 has a typo** in table B.7, and its second amendment places pixels of a template in an
  unusual order.
- **JPEG 2000**: the color transform can be on in one tile and off in the next. OpenJPEG is slightly
  off in the region of interest and in the constant 2/K. Clearing what a damaged packet header
  announced made an endless chain.
- **RGB JPEG 2000 images with subsampled components** look like luma and chroma. But if the PDF
  names a color space, they are what it says.
- **Output intents** were dropped at first as metadata. They shift every CMYK color.
- **Annotations**: the RD entry is ordered left, bottom, right, top. Only free text with the intent
  FreeTextCallout has a callout. The color of rich text comes before the one in the default style,
  which comes before the default appearance, except for the border.
- **StandardEncoding** was off by one place in a table typed from memory. So was a length code of
  Brotli. Tables now come from the specifications or are checked against another program.
- **AES in a document of version 5 with a 128-bit filter** overran the key buffer.
- **LZW in TIFF and PDF** grows its codes one entry early, and the last code counts.
- **Fax runs without a code of their own length** made blank images 30 times larger until the
  encoder split them.
- **A limit of 1 GiB for each image** refused a real poster of 20,852 x 13,807 pixels in four
  colors. JPEG 2000 images are converted in slabs now and need little memory.
- **One object can be two things.** Some producers use a node of the page tree or a content stream
  as the resource dictionary of a page. Copying stopped because the object said it was a node, and
  fonts and images were gone.
- **A table can be wrong without a sign.** With `/Prev 0` in a trailer that has more revisions
  behind it, objects are just missing, and with them branches of the page tree. So a page tree that
  names objects that do not exist is now a reason to scan the file.
- **A string without an end** swallowed 40 objects behind it when a table was made by scanning. So
  did a stream that had lost its `endstream`: the next one belongs to somebody else.
- **A short file saved over a longer one** has the table of the old one at its end. The first idea
  to tell that from an update was that an update names the table before it with `Prev`. Wrong: seven
  real updates in the corpora have no `Prev`, a `Prev` of 0, or one that points at itself, and the
  title page of one would have been lost. What separates them is whether the last table is right
  about the objects _inside_ the document in front: in the leftovers it names 297, 60, 11, and 6
  places there, all wrong; in the updates none or right ones.
- **An object that stands inside a damaged stream** can be the later of two with the same number,
  and then replaces one that is intact (`poppler-101366-0`, a page that comes out blank). "One found
  inside a stream without an end does not replace one found outside" (dropped) repairs that
  document, but loses a page of `poppler-859-0.zip-0` and changes six more. The number of a damaged
  object says nothing about which of the two is right.
- **Ghostscript does not find `JPXDecode` in an array with one element.** Results that keep a filter
  write it as a name if it is the only one.
- **An image can name itself** as the JBIG2 data that it shares with others, or two such streams
  each other.
- **"No layer is hidden, so nothing has to be cut out"** is not true. Content can ask for the
  opposite, with the policies `AllOff` and `AnyOff` or the expression `Not`. Scans had a second,
  plain version of their text, which then showed below the one in color.
- **Buttons** whose appearance is there but empty, or has no bounding box, show nothing. Viewers
  draw them from the dictionary if the document wants new appearances. A radio button without a
  state takes that of its group only if it has one of that name.
- **JPEG 2000 with a palette inside**: `Decode` with `[0 255]` is about the numbers of the palette,
  not about colors. After the palette had been applied it turned soft shadows white.
- **JPEG 2000 with a gray and an unnamed component**, as cairo writes it, has opacity in the second.
- **MuPDF carries state over `q` and `Q`**: the rule of the last clip, and a path that was never
  painted. Two annotations with such paths cancelled each other's bounding box, and the second one
  was gone. Each form is now followed by an empty clip.
- **Letters that the standard fonts lack** have to be named, and no name works everywhere. MuPDF
  finds `Alpha` but not `uni0391`, Poppler lacks `Omega`, and Ghostscript `sigma1`, so a few keep
  the form with the number. Without `Widths`, Poppler gives such letters none and draws all of them
  in one place. A page with all Greek, Cyrillic, and other Latin letters under both kinds of names
  showed what to use.
- **Lines**: a width of 0 is the thinnest line, not no line. Positive leader lines go up if the line
  runs from left to right. `CO` moves the caption.
- **Appearances that are there and useless**: a check box that looks the same on and off, a field
  whose appearance leaves no room for its text, a form without data. Viewers make a new one for the
  first two if the document asks for it, and for the last one always. A field without a value keeps
  what it has.
- **An array of parameters for a single filter** is ignored by other programs. In the one document
  of the corpora in which such an array has anything in it, `PDFBOX-3932-0`, a prediction was undone
  that had never been made.
- **AES with keys of 256 bits in name only**: in a document of version 4, a filter called `AESV3`
  has a key of 128 bits, as version 4 always does.
- **Behind a `<` in a damaged object**, everything up to the next `>` is a string in hexadecimal,
  whatever it is. Copied as it was, readers disagreed about it. Now only its digits are written.

## 13. Not done

Each of these is expected to save 2% of the CPU time of Common Crawl or less. Some of the numbers
are measured, some are upper bounds, and some are estimates from profiles. For govdocs, 16 fax
images in step might bring more. The version that exists saves 1.6%, and one with two more ideas, if
they worked, 4% (section 4.3).

| idea                                                                                                                         | expected for Common Crawl                     |
| ---------------------------------------------------------------------------------------------------------------------------- | --------------------------------------------- |
| JBIG2: letters of symbol dictionaries in lanes, with a kernel that keeps rows in registers                                   | 2%                                            |
| JBIG2: a vector kernel for the last few images of a batch and for documents with few                                         | 1.6%                                          |
| JPEG 2000: serve lanes inside the step instead of between steps                                                              | 1.5 to 2%                                     |
| JPEG 2000: a transform that skips blank halves of rows and passes blank rows on                                              | 0.9%                                          |
| JPEG 2000: the last level of the transform writes into the image instead of a window of eight rows, for images with one tile | 0.4 to 0.8%                                   |
| JPEG 2000: AVX-512 for the 5-3 transform, four odd rows at a time for the 9-7 one                                            | 0.3%, 0.2%                                    |
| JPEG: two pairs of blocks interleaved in the transform                                                                       | 0.7%                                          |
| CCITT: 16 images in step                                                                                                     | 0.8%, at most 1.5% (govdocs 1.6%, at most 4%) |
| LZW in assembly                                                                                                              | below 0.1% (govdocs 0.4%)                     |
| the same image twice in a document converted once                                                                            | 0.3% (govdocs 0.2%)                           |
| a transparent huge page for each arena, reflinks for unchanged data                                                          | not measured                                  |
