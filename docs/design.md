# Design

## What flattening means here

The result is what a "print to PDF" driver gives: a fixed set of pages. Text stays text and lines
stay lines; nothing is turned into pixels. Everything that is not on the page goes away, and what is
left uses only filters that every reader has.

| in the input                                                                                                                              | in the output                                                                                                                                                                                                            |
| ----------------------------------------------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| page content, fonts, images, patterns, shadings, transparency                                                                             | kept                                                                                                                                                                                                                     |
| resource dictionaries                                                                                                                     | the seven kinds of entries that content can refer to: `XObject`, `Font`, `ColorSpace`, `Pattern`, `Shading`, `ExtGState`, `Properties`                                                                                   |
| MediaBox, CropBox, Rotate, UserUnit, transparency group of a page                                                                         | kept; inherited ones are written into each page                                                                                                                                                                          |
| output intents with their color profile                                                                                                   | kept, because they decide what device colors look like                                                                                                                                                                   |
| annotations and form fields                                                                                                               | drawn into the page if they print, then dropped                                                                                                                                                                          |
| annotations without an appearance                                                                                                         | drawn from their dictionary: shapes, lines, ink, markup, stamps, free text, notes, links with a border, field values                                                                                                     |
| layers                                                                                                                                    | content of hidden ones is cut out, the rest stays without the layer                                                                                                                                                      |
| Info, XMP metadata, ID, tags, outlines, names, page labels, JavaScript, actions, embedded files, thumbnails, private data of applications | dropped                                                                                                                                                                                                                  |
| encryption                                                                                                                                | removed (needs the password if there is one to open the file)                                                                                                                                                            |
| object streams, cross-reference streams, incremental updates                                                                              | one classic table, one revision                                                                                                                                                                                          |
| LZW, ASCII85, ASCIIHex, RunLength, Brotli                                                                                                 | Flate                                                                                                                                                                                                                    |
| CCITT, JBIG2                                                                                                                              | Flate behind PNG row filters                                                                                                                                                                                             |
| JPEG 2000                                                                                                                                 | Flate if it was lossless or if JPEG cannot hold it (palettes, masks, two components, more than 65,500 pixels along a side), baseline JPEG otherwise. A lossless one with more samples than `MaxStream` becomes JPEG, too |
| Flate, JPEG (DCT)                                                                                                                         | the same bytes                                                                                                                                                                                                           |
| filters that nobody here knows, data that cannot be decoded, or that takes more than `MaxStream`                                          | left as it is, see [below](#damaged-files)                                                                                                                                                                               |

The output is PDF 1.7 with a classic cross-reference table. It depends only on the input and the
options, not on the number of workers, and has no dates or random IDs in it.

### Printing or viewing

By default the result is what the document prints as: an annotation without the Print flag is gone,
and a layer follows the print settings. `Options.Screen` gives what a viewer shows instead.

If a document says that viewers must make the appearances of its fields again (`NeedAppearances`),
these are drawn again: text fields and combo boxes whose appearance shows something else than their
value or has no room, list boxes that show nothing, and buttons whose appearance is missing, empty,
without a bounding box, or the same on and off. Appearances that are right stay as they are, because
they usually look better than new ones, and so do those of fields without a value. Text that no font
at hand can show, such as Arabic in a field without an appearance, is left out and counted in
`Report.Incomplete`.

Each annotation becomes a form that the page draws after its content, in a graphics state of its
own. The call ends with an empty clip and an empty path (`0 0 m W n`): MuPDF otherwise carries the
clipping rule and a path that was never painted from one form into the next.

A layer can also be shown only _while others are hidden_, by its membership dictionary. Scanners use
that for a second version of a page, so visibility is worked out for each membership even if no
layer is off.

### Why JPEG for JPEG 2000

Only Flate and DCT are in every reader. Flate would make photographs five to ten times as large. A
second lossy step costs quality, so its tables follow the first one: at each frequency, half of the
step the image was quantized with, and at most what JPEG calls quality 75. The measurements are in
[experiments.md](experiments.md#74-what-to-turn-it-into).

## How a document passes through

```mermaid
flowchart LR
  A[load: cross-reference table, encryption, layers] --> B[list the pages]
  B --> C[copy pages and what they refer to, on several goroutines]
  C --> D[number the objects]
  D --> E[convert streams and render objects, on several goroutines]
  E --> F[write in order]
```

1. **Load** (`doc.go`). Reads the table of the last revision and those before it. If an object is
   not where the table says, everything starts over with a table made by scanning the file for
   objects ([below](#damaged-files)).
2. **List** (`pages.go`). Walks the page tree with loops, not recursion, and notes where the
   interesting entries of each page are.
3. **Copy** (`walk.go`). A walker starts at a page, copies its dictionary token by token into an
   arena, and queues what that refers to. References are noted by position, because the new numbers
   are not known yet. One bit for each object and way to read it says who has it already, so several
   walkers can share the work.
4. **Number** (`write.go`). Pages first, the rest in the order of the input. This makes the output
   independent of who copied what.
5. **Convert and render**. Objects are cut into parts of similar cost. Among the next few, the most
   expensive go first, as soon as there is [room](#memory) for them. Stream data that needs no
   change is never copied: the output points into the input.
6. **Write**. Parts are handed on in order, for files with `writev` straight from the mapped input.

What a page does not refer to is never read. That makes files with a long history or large
attachments as fast as their pages alone.

## Using the cores

There are four levels:

- **Documents.** A caller with many of them runs several at once. The command does that with `-j`.
- **Conversions.** `split` estimates what each stream costs from its filter and size (`nsPerByte` in
  `stream.go`, measured on 32,000 streams) and starts as many goroutines as the sum is worth. A
  small document gets one and pays nothing for the others.
- **Batches** (`batch.go`). JBIG2 images are decoded up to 16 at a time on _one_ core, see
  [below](#many-streams-in-one-register). So images that follow one another in the output form a
  batch, and whoever gets to one of them converts the batch, most data first. As many goroutines
  take part as there are cores for the document, so that each has enough images to fill its lanes.
  The results of a batch have to wait for each other, so it ends where they are expected to take 4
  MB for each goroutine.
- **Inside one conversion** (`crew.go`). A goroutine without work of its own joins a conversion that
  can be divided:
  - A JPEG 2000 image is cut into slabs of a 16th of its height, at least 16 and at most 128 rows.
    Each slab runs its own wavelet transform and starts a few rows early. The lifting steps reach
    four rows at most, so from then on the values are exactly those of a transform of the whole
    image. Every code-block is decoded once, those first that the image needs first. A goroutine
    that would have to wait for one decodes others in the meantime, also for the slabs of others
    once none is left to begin.
  - The JPEG encoder turns slabs into symbols independently, and once the codes are settled also
    into bits, eight rows at a time. Only the first DC difference of a slab depends on the one
    before. It is put in when the slabs are joined, which shifts the finished bits to their place.
  - Data for DEFLATE is cut every 64 KiB. Each piece is compressed on its own and ends at a byte.

  A single JBIG2 or CCITT Group 4 image cannot be divided: each symbol depends on the one before.

The cuts are the same for any number of workers, so the output is, too.

Goroutines that wait for each other inside an image yield up to a thousand times before they go to
sleep, because waking a thread takes 50 to 100 us. Converting a whole slab can take less.

## Memory

Besides its input, a call holds about 12 bytes for each object of the input and 120 for each object
of the result, the dictionaries that go into the result, and the stream data that is being converted
or waits for its turn in the file. With many goroutines that last part is the largest.
[benchmarks.md](benchmarks.md#24-memory) says how much it is, and
[experiments.md](experiments.md#11-memory) what each of these measures brought:

- **Rows instead of images.** JPEG 2000 images are converted in slabs. Coefficients are freed with
  the last slab that needs them, and they have 16 bits if they fit, which nearly all do. Fax images
  never exist as pixels. LZW data and run lengths go through 1 MB at a time. Only JBIG2 needs the
  whole image. There, a large region is kept as the list of bytes that change from one row to the
  next, with 3 bytes for each. For most scans that is much less than the pixels.
- **Results in order.** `Write` and `File` only hold what has to wait for something in front of it.
  A part begins if all parts that are not yet written, with this one, are expected to take less than
  8 MB for each goroutine. If a result is larger than expected, its goroutine waits until the others
  are written. Those who cannot begin with a part help with the images of others. `Bytes` and
  `Append` hold the whole result, because they return it.
- **Results in pieces.** A slice that doubles when it is full takes three times its size for a
  moment. So compressed data stays in the pieces in which it was made, and a piece that is much
  smaller than its slice moves to a smaller one.
- **One pool for all buffers** (`internal/pool`). There are four sizes for each power of two, so
  what one kind of data no longer needs is there for any other. While a document is in progress, the
  garbage collector leaves the pool alone. It gets what nobody has used while 64 MB of new memory
  were needed, and what lies idle beyond 64 MB and one larger buffer for each document. After the
  last document, it may have everything. In a busy program there may never be a last one, so the end
  of each document also gives back what nobody has used for a second.
- **The garbage collector** has little to do then. The command lets it run only when the heap is
  five times as large as what was in use the last time, and more often beyond a limit of 64 MiB for
  each document that is converted at the same time and 16 MiB for each of its goroutines. If the
  documents need more than that, the limit moves along, a sixteenth above what is in use, because Go
  would otherwise collect garbage without a pause. `GOGC` and `GOMEMLIMIT` replace these settings.
  The library leaves them alone. A program that sets a memory limit should choose more than its
  documents hold, or let it move, too.

A call takes less with fewer `Workers`, with `File` or `Write` instead of `Bytes` and `Append`, and
with a lower `MaxStream` if the input can be hostile. `File` also maps the input, so that the system
can take its pages back.

## Codecs

All of them are part of the module, in `internal`. The module has no dependencies.

| package        | does                                                                                                   |
| -------------- | ------------------------------------------------------------------------------------------------------ |
| `flate`        | DEFLATE decoder, general encoder, and encoder for images with two colors                               |
| `ccitt`        | Group 3 and 4, to pixels or straight to the bytes that change from row to row                          |
| `mq`           | the arithmetic decoder of JBIG2 and JPEG 2000 for one stream                                           |
| `jbig2`        | all of T.88 that can be embedded, including Huffman, refinement, halftones, and the extended templates |
| `jpx`          | JPEG 2000 Part 1 with the parts of JP2 that matter in PDF                                              |
| `jpeg`         | baseline encoder                                                                                       |
| `brotli`       | decoder, with large windows                                                                            |
| `codec`        | LZW, ASCII85, ASCIIHex, RunLength, predictors                                                          |
| `cbc`, `rc4`   | decryption; both do several steps at once, unlike the standard library                                 |
| `cpu`, `guard` | which instructions there are; memory with forbidden surroundings for the tests                         |

The hot loops have assembly for amd64: for AVX2 with BMI2, some also for AVX-512 as Ice Lake and Zen
4 have it, and for AES. What the processor has is found out when the program starts. The build tag
`purego` leaves the assembly out. Everything has a version in Go that gives the same results to the
bit, which the tests check.

### Many streams in one register

Arithmetic decoding, the heart of JBIG2 and JPEG 2000, is a chain: each decision depends on the
state the last one left, and a fifth of them surprise the branch predictor. One stream cannot be
made much faster than it was. But 16 independent streams can be decoded _in step_, each in a lane of
an AVX-512 register of 32-bit numbers. Nothing has to be predicted there, since every lane computes
both outcomes and selects one.

- **JPEG 2000** (`internal/jpx/lanes_amd64.*`): the streams are code-blocks. 64 slots hold blocks.
  The loop picks up to 16 whose next pass is of the same kind, and lanes that need something other
  than a decision wait for a service routine that takes several of them at once. To have enough
  blocks, a slab decodes those of the slabs after it too.
- **JBIG2** (`internal/jbig2/lanes_amd64.*`, `together.go`): the streams are images of different
  pages. Each image is decoded by a coroutine that stops when it comes to a large region. When 16
  regions are waiting, one loop decodes them, 12 pixels of each at a time, until one is complete.
  Contexts and changed states stay in registers within these 12 pixels. With fewer than six images,
  or small regions, the plain decoder is faster and does the work.
- **CCITT** was tried the same way and is not worth it
  ([experiments.md](experiments.md#43-sixteen-images-in-step-dropped)).

Both need the data without the bits that the encoders stuff behind each 0xFF. `mq.Bits` takes them
out beforehand.

### Writing DEFLATE and JPEG

Most of what is written comes from images, so that has its own way through.

- **Images with two colors** are never compressed as a whole. PNG's Up filter leaves zeros wherever
  a row equals the one above, so the encoder gets a list of the other bytes: from the CCITT decoder
  without any pixels in between, from JBIG2 by comparing rows. Each byte in the list becomes two
  codes, one for the way from the last byte and one for its value. Regular patterns, for which this
  is a poor choice, are noticed by the length of the list and go to the general encoder.
- **Everything else** goes through the general encoder in pieces of 64 KiB. It looks up 256 places
  at a time, and the entries of its table have 16 more bits of the hash, so that it seldom compares
  strings in vain. It takes the first match of at least five bytes.
- **Code lengths** come from the logarithms of the frequencies instead of Huffman's algorithm, for
  DEFLATE and JPEG. They are 0.08% longer on average, but nothing has to be sorted.
- **Bits.** With AVX-512, all three writers take 64 symbols at a time: look up the codes in
  registers, join those of one 64-bit lane, find out by prefix sums where each lane belongs, and
  move the full bytes together with one instruction.

### What JPEG 2000 images say about themselves

Such an image has its own color space, palette, and opacity, and the dictionary around it can say
something else. The rules are those that viewers follow, also where the standard differs:

- The `ColorSpace` of the dictionary wins. That of the image counts if there is none, if the image
  has fewer components than it needs, or if the palette of the image yields more.
- A palette inside the image becomes an indexed color space, or is applied if that is not possible.
- `Decode` is kept for colors, although ISO 32000 says to ignore it. For numbers of palette colors
  it is applied to the numbers.
- An extra component is opacity if `SMaskInData` says so. With two components and no color space at
  all, the second one is.

## Damaged files

They are the rule in the wild. Damage is worked around the way viewers do it, and further where that
is possible.

- **The table.** The file is scanned for objects if one that a page needs is not where the table
  says, if the table does not know it at all, or if the tree leads to no page. An object that the
  table calls free stays deleted. One with another number in its header than in the table is right
  if the table has that number elsewhere. In a scan, the last definition of a number wins. But a
  mere piece, which the next object or the end of the file cuts off, replaces neither an earlier
  definition nor a member of an object stream. Three more traps are known:
  - A stream whose length is wrong ends at the next `endstream`. That can belong to another stream
    if it has lost its own. So the scan goes on with the first object that starts in between, if the
    data is behind a filter and cannot contain one by itself, or if the object is beyond the length.
  - A string, comment, array, or dictionary that nothing closes ends with its object: at `endobj`,
    or where the next object starts. For a string or comment that is the case if no end comes within
    4 KB and one of these does.
  - A short file that was saved over a longer one leaves the end of the old one behind, with a table
    that is no longer true. If the file starts with a document that is whole, and most objects that
    the last table looks for inside it are elsewhere, that document is the one to read.
- **The page tree.** Pages that do not exist are left out. Before that, a table is made by scanning,
  and used if it leads to more pages. A node that is in the tree more than once counts each time, up
  to the number of pages that the tree says it has. Without a usable tree, all page objects of the
  file are taken in the order of their numbers.
- **Streams.** One that breaks off keeps what came before. If nothing can be decoded, or the filter
  is unknown, the stream stays as it is: filters under the names they had, with those of their
  parameters that are numbers, names, or booleans. A JBIG2 image gets the data that it shares with
  others put in front of its own, because the other stream does not come along. `Report.Unconverted`
  counts these streams.
- **Page contents.** If annotations are drawn after damaged contents, the page gets what could be
  decoded of them, because MuPDF reads nothing behind the damage. And only streams are named as
  contents: with anything else in the list, some programs show nothing of the page.
- **Group 4 fax images.** Each row is coded by its difference to the one above, so a damaged row
  makes all later ones meaningless. Decoding goes on behind the next blank rows, where the codes
  make sense again, and the rows between stay blank
  ([experiments.md](experiments.md#45-damaged-data)).
- **Group 3 fax images.** There are three ways to put zeros between rows, and the parameters of the
  image often name the wrong one. If the rows do not make sense the way the parameters say, the
  others are tried, and the one with the fewest faults counts
  ([experiments.md](experiments.md#46-rows-separated-in-other-ways)).

## Harmful files

- **Panics** end as an error of that document: everything that reads it, from the table of its
  objects to the last stream, runs under the same guard (`engine.parallel`). So do **faults** when a
  mapped input file is cut short by someone else (`ErrChanged`).
- **Bombs**: a stream or image may decode to at most `Options.MaxStream` bytes, 256 MiB by default
  and 1 TiB at most. Larger ones are not cut but stay as they are, and `Report.Unconverted` counts
  them. For images, the size that they claim is compared with the limit before any memory is
  allocated. So a low limit never changes a result without a word, but for one case that is
  described below. `TestVariants` checks that ([testing.md](testing.md#low-limits)). Two decoders
  need rules of their own:
  - _JBIG2_ puts an image together from regions and symbols, which can be larger than the image and
    many. Whatever the decoder has in memory counts from the moment it is taken until it is given
    back, and may take `MaxStream`. All bitmaps that it makes, one after another, may have 16 times
    as much, but no more than 256 MiB unless `MaxStream` is larger. Of a region that goes straight
    to the page, only the rows on the page are decoded. Two rare kinds of pixels are decoded one at
    a time, at 10 to 22 ns each; an image may have 2^28 of them, twice a page at 1200 dpi.
  - _JPEG 2000_ images are converted a few rows at a time, so they may have more samples than
    `MaxStream`, up to 256 for each byte of their data. What the decoder needs for its tables and
    rows is worked out before it begins, and may take `MaxStream`, or 16 MiB if that is more. A
    lossless image with more samples than `MaxStream` becomes a JPEG with the finest tables, which
    `Report` does not count, because Flate can leave them as large as they are. Each row of a tile
    and each resolution of a tile counts like the samples that take as long.
- **Many large streams**: a stream may take 16 MiB without asking. One that turns out to need more
  starts again with four times as much, up to `MaxStream` (`doc.attempt`). Of these, only as many
  are converted at the same time as have `MaxStream` together, whatever the number of goroutines.
  The contents of a page that have to be read count as one of them until that is done. Of the 47,525
  documents of the corpora, 26 have such streams.
- **Small things that many share**: pages can share an array of a million contents, and streams can
  begin one inside the other. So there are two limits for a document as a whole. It fails with
  `ErrTooLarge` beyond either:
  - What it keeps in memory (`doc.hold`) may take `MaxStream`, or 16 MiB if that is more, plus 4
    times the size of the file. The largest need in the corpora is 1.4 times the size beyond the
    default `MaxStream`, and 2.1 times beyond any lower one. What grows in steps, such as the
    records of what is written, counts while it grows and not when it is complete.
  - What it decodes, writes, or reads again (`doc.spend`) may be `MaxStream` plus 32 times the size
    of the file. Reading counts from 256 bytes on, each time and whatever it is, a value, a
    dictionary that is passed on the way, or the space between two numbers, because thousands of
    objects can lead to the same place. Time counts, too: a byte for every one or two nanoseconds,
    or for every 128 where it goes into the data of a stream. It is worked out from what is done,
    never measured, so whether a document is refused does not depend on the machine. A filter counts
    its input before it runs, since nothing may come out of it, and what its decoder says about its
    work afterwards. The largest need is 13.2 times the size beyond the default, and 24.4 times
    beyond a `MaxStream` of 4 MiB.
- **Annotations without an appearance** are drawn from at most 262,144 numbers, choices, or bytes of
  text each.
- **What the document consists of**, its object streams and cross-reference streams, cannot stay as
  it is. Only the first of these two limits counts for them. If an object stream needs more, the
  document fails; a table that needs more is treated like a damaged one. A table is not decoded
  beyond the highest object number.
- **Loops**: page trees, fields, layers, and streams can contain themselves. Each walk has a limit
  of its own, and the tests lead every reference to every object.
- **How much that is together**: what the document keeps, up to three times `MaxStream` for its
  large streams, which have an input, an output, and buffers that grow, and for each goroutine as
  much for one of up to 16 MiB. The garbage collector adds what is no longer in use. The worst files
  that were made to find out take 0.8 GB with the command, 0.6 GB if `-max-stream` is 64, and 1.6 GB
  in a program that does not set a memory limit
  ([testing.md](testing.md#6-documents-made-to-do-harm), `docs/data/hostile.txt`).
- **Time** ends with the second limit, but that can be far away: a file of 54 KB takes 58 s with the
  default `MaxStream`. A running call cannot be cancelled. Whoever flattens the files of strangers
  should lower `MaxStream` and `Workers`, set a memory limit, and do it in a process that can be
  ended. One that is killed leaves its temporary file `.flatten-*` behind.
- **Nesting** ends at 256 levels, object numbers at 8,388,607.
- **Assembly** is tested with input and output next to memory that cannot be accessed
  ([testing.md](testing.md)).

## Files

On Linux, `File` reads an input below 1 MiB, maps a larger one, and writes with `writev`. Elsewhere
it uses package os. The result goes to a new file in the directory of the target, which then gets
its name. So the target is always complete, also if both are the same file. A target that is a
symbolic link is replaced itself. Permission bits of an existing target are kept. There is no
`fsync`: after a crash of the machine the file can be missing, but not after one of the program.

What the disk does not have yet counts as memory of the control group. In a small one, the kernel
stops or kills a process that writes faster than the disk. So in a group that may have less than 4
GiB, `File` starts to write each part to the disk when it is finished, without waiting for it
([experiments.md](experiments.md#1110-results-that-wait-for-the-disk)).

## Limits

- Certificate (public key) encryption is not supported, only passwords.
- Forms that consist of XFA alone come out as the page that such files have for other viewers. It
  usually says "Please wait" or asks for Adobe Reader.
- JPEG 2000 Part 15 (HTJ2K) and JPEG XL are left as they are.
- Content that takes more than `MaxStream` keeps its hidden layers.
- A stream behind more than eight filters is not decoded. The result names an unknown filter in
  front of the others, so that nobody decodes only a part of them.
- A portfolio, which is a cover page with documents attached, comes out as the cover page.
- Inline images keep their filters, which can be CCITT, LZW, or ASCII85. Changing them means
  rewriting content streams, which is only done where layers or annotations require it.
- Fonts that are not embedded stay that way.
- An image with two colors and a regular pattern in which less than half of the bytes change from
  row to row can take up to 22 times the space that a general DEFLATE encoder needs (86 KB instead
  of 4 KB for a page).
- References to objects that do not exist become `null`. Generation numbers of references are
  ignored.
- If a dictionary has the same key twice, both are copied. Readers differ in which one they use.
- Without an appearance, all notes get the same icon, attached files and sounds get none, and cloudy
  borders are drawn as plain ones.
- Text in Arabic, Chinese, Japanese, or Korean in fields and comments without an appearance is lost,
  since no font for it is included, and so are combining marks. A field with an old appearance keeps
  that, even if the value is another one by now. The widths of Greek and Cyrillic letters are only
  about right.
- Of annotations without an appearance, only the first 262,144 numbers, choices, or bytes of text
  are drawn.
- JPEG 2000 images with more than 64 components are left as they are.
- In a damaged file, a string or comment of more than 4 KB ends early if it has `endobj` or the
  start of an object inside. An object with a comment between its number and `obj` is not found if
  the file has to be scanned.
- Pages with annotations get resources of their own, even if they share them with others in the
  input. For 1,000 pages with 2,600 names each, 192 KB become 38 MB. In the corpora it is 1.4 MB for
  all documents together.
- Flate streams that are passed on keep damaged checksums and what stands behind their end.
- It needs a 64-bit platform.
