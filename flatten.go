// Package flatten rewrites a PDF as a static set of pages, the way a print-to-PDF driver would.
//
//	out, err := flatten.Bytes(in, flatten.Options{})
//
// What a page shows stays as it is: text stays text, and lines stay lines. Annotations and form
// fields that print are drawn into the page. Metadata, tags, outlines, links, scripts,
// attachments, hidden layers, encryption, and old revisions are dropped. JBIG2, JPEG 2000, CCITT,
// LZW, and Brotli data is converted to the two filters that every reader has: Flate and DCT, which
// is JPEG.
//
// The result is a PDF 1.7 file that depends only on the input and the [Options]. It has no dates
// and no random IDs, and it is the same for any number of goroutines.
//
// [Bytes] and [Append] return the result, [Write] hands it on while it is made, and [File] goes
// from one file to another. Several goroutines can call them at the same time. They neither change
// the input nor keep it.
//
// # Printing or viewing
//
// Annotations, form fields, and layers can show only on paper, or only on the screen. The result
// has what the document prints. With Screen set in the [Options], it has what a viewer shows.
//
// # Damaged documents
//
// Damage is worked around the way viewers do it. If the table of objects is wrong, the file is
// scanned for its objects. A stream that breaks off keeps what came before, and one that cannot be
// decoded at all stays as it is. The [Report] says whether the file was scanned, and how many
// streams could not be converted.
//
// A document that cannot be used is refused with one of the errors of this package, such as
// [ErrPassword]. If a document brings out a mistake in the package itself, that is an error for
// this document, too, and not a panic.
//
// # Untrusted documents
//
// A small file can be made to take much memory and time. MaxStream in the [Options] limits both,
// but its default leaves room for large documents: the worst files that were made to test it take
// 1.6 GB, or a minute. A call cannot be cancelled. So for files from strangers, set MaxStream to
// 64 MiB, which is enough for nearly all real documents, and Workers to 1 or 2. Do the work in a
// process that has a memory limit and can be ended.
//
// # Memory
//
// Most documents need a few MB besides the input, and hardly any needs more than 100 MB. Fewer
// Workers need less. So do [Write] and [File], which hand on what is finished, where [Bytes] and
// [Append] hold all of it. The package leaves the settings of the garbage collector alone. Where
// memory is scarce, set [runtime/debug.SetMemoryLimit] to 16 MB less than what the process may
// have.
//
// # Limits
//
//   - Encryption for certificates is not supported, only that with passwords.
//   - Forms that consist of XFA alone come out as the page that other viewers show, which usually
//     asks for Adobe Reader.
//   - JPEG XL and HTJ2K images stay as they are, and so do the small images that are written into
//     the content of a page.
//   - Fonts that are not embedded stay that way.
//   - Arabic, Chinese, Japanese, and Korean text is lost in fields and comments that come without
//     an appearance.
//
// # Platforms
//
// The package needs a 64-bit platform. On amd64, the loops that take most of the time are in
// assembly for AVX2 and AVX-512, chosen when the program runs. The build tag purego leaves the
// assembly out. The results are the same.
//
// How it works, how fast it is, and how it was tested is in the directory docs of the repository.
package flatten

import (
	"io"
	"runtime"
	"sync"

	"github.com/jeiang/pdf-flattener-go/internal/pool"
)

// Options says how to flatten a document. The zero value is ready to use.
type Options struct {
	// Password opens an encrypted document, as its user or owner password. Nothing else is
	// tried, so a wrong one is refused even for a document that opens without any.
	Password string

	// Workers is the most goroutines that work on one document, but never more than
	// GOMAXPROCS. 0 leaves the number to the package, which goes by what there is to do. The
	// result does not depend on it.
	Workers int

	// Screen keeps what a viewer shows on the screen. By default the result has what the
	// document prints, which can differ in annotations, form fields, and layers.
	Screen bool

	// MaxStream is the most bytes that one stream or image may unpack to, against small files
	// that unpack to far more than they are worth. 0 means 256 MiB. A stream that would take
	// more stays as it is, and Report.Unconverted counts it. Only a lossless JPEG 2000 image
	// becomes a JPEG instead, which is not counted.
	//
	// The document as a whole has limits, too. It fails with ErrTooLarge if it has to keep
	// more than MaxStream plus 4 times its size in memory, or if what it unpacks to and the
	// result exceed MaxStream plus 32 times its size. While large streams are converted, all of
	// them together can take three times MaxStream in addition.
	MaxStream int
}

// Report says what flattening did to a document. It is empty if that failed.
type Report struct {
	// Pages is the number of pages.
	Pages int

	// Objects is the number of objects in the result.
	Objects int

	// Rebuilt says that the table of objects in the input was damaged, so that the file was
	// scanned for its objects instead.
	Rebuilt bool

	// Decrypted says that the input was encrypted. The result is not.
	Decrypted bool

	// Incomplete counts form fields and comments that come without an appearance and
	// have text that no font at hand can show, such as Arabic. The rest of them is drawn.
	Incomplete int

	// Unconverted counts streams that had to stay as they are, because their filter is
	// unknown, their data is damaged, or MaxStream is too small for them.
	Unconverted int
}

// Bytes returns the flattened form of the PDF in src. It is [Append] without a buffer and
// without the [Report].
func Bytes(src []byte, o Options) ([]byte, error) {
	out, _, err := Append(nil, src, o)
	return out, err
}

// Append appends the flattened form of the PDF in src to dst, which must not overlap it. Many
// documents can share one buffer: pass the last result, cut to length 0, as dst of the next. If
// Append fails, it returns dst as it was, but may have written to the capacity behind its end.
func Append(dst, src []byte, o Options) ([]byte, Report, error) {
	out := dst
	r, err := run(src, o, func(e *engine) (err error) {
		out, err = e.appendTo(dst)
		return err
	})
	if err != nil {
		return dst, r, err
	}
	return out, r, nil
}

// Write writes the flattened form of the PDF in src to w while it is made, so that it does not
// have to hold all of it. Only one goroutine at a time calls w, with pieces that can be as small
// as a few bytes. After an error, w may have the beginning of the result.
func Write(w io.Writer, src []byte, o Options) (Report, error) {
	return run(src, o, func(e *engine) error { return e.writeTo(stream{w}) })
}

type stream struct{ w io.Writer }

func (s stream) write(pieces [][]byte) error {
	for _, p := range pieces {
		if _, err := s.w.Write(p); err != nil {
			return err
		}
	}
	return nil
}

var scratches = sync.Pool{New: func() any { return new(scratch) }}

var walkerPool = sync.Pool{New: func() any { return new(walker) }}

// walkerKeeps is how many bytes a walker may take to be used again. In a busy program, one from a
// large document would otherwise stay in memory for good.
const walkerKeeps = 4 << 20

// run flattens src and has finish put the result where it belongs.
func run(src []byte, o Options, finish func(*engine) error) (Report, error) {
	defer pool.Use()()
	limit := o.MaxStream
	if limit <= 0 {
		limit = 1 << 28
	}
	d := newDoc(src[:len(src):len(src)], min(limit, 1<<40))
	d.screen = o.Screen
	defer d.release()
	e := &engine{d: d, limit: runtime.GOMAXPROCS(0)}
	if o.Workers > 0 {
		e.limit = min(e.limit, o.Workers)
	}
	// Copying is quick, so what other goroutines could take over has to be large.
	e.workers = max(1, min(e.limit, len(src)>>18))
	defer func() {
		for _, w := range e.walkers {
			w.reset(nil, nil, false)
			if cap(w.out)+12*cap(w.refs)+100*cap(w.recs) < walkerKeeps {
				walkerPool.Put(w)
			}
		}
	}()
	var err error
	e.parallel(1, func(int) { err = e.plan(o.Password) })
	if err == nil {
		err = e.err()
	}
	if err == nil {
		err = finish(e)
	}
	if err != nil {
		return Report{}, err
	}
	r := Report{Pages: len(e.pages), Objects: len(e.offs) - 1, Rebuilt: d.rebuilt, Decrypted: d.crypt != nil, Unconverted: int(d.kept.Load())}
	for _, w := range e.walkers {
		r.Incomplete += w.lost
	}
	return r, nil
}

// plan does all that comes before the first stream is converted. Reading the document can panic,
// so this is for parallel to call, like everything else that does it.
func (e *engine) plan(password string) error {
	if err := e.d.load(password); err != nil {
		return err
	}
	for {
		e.collect(password)
		if err := e.err(); err != nil {
			return err
		}
		if !e.d.broken.Load() || e.d.rebuilt {
			break
		}
		// An object was not where the table says: start over with a table made
		// from the objects themselves.
		if err := e.d.rebuild(password); err != nil {
			return err
		}
	}
	if len(e.pages) == 0 {
		return ErrNoPages
	}
	if err := e.assign(); err != nil {
		return err
	}
	e.split()
	return nil
}

// collect finds the pages and copies them with all they need.
func (e *engine) collect(password string) {
	d := e.d
	d.loadLayers()
	e.pages, e.nodes = d.collectPages()
	if d.lacking && !d.rebuilt && d.hidesPages(len(e.pages), password) {
		d.broken.Store(true)
		return
	}
	if len(e.pages) == 0 && !d.rebuilt {
		d.broken.Store(true)
		return
	}
	if len(e.pages) == 0 || d.rebuilt && len(e.nodes) < 2 { // no usable tree
		if loose := d.loosePages(); len(loose) > len(e.pages) {
			e.pages, e.nodes = loose, nil
		}
	}
	if d.broken.Load() && !d.rebuilt {
		return
	}
	d.hold(400 * len(e.pages)) // which is what a page takes besides its dictionary
	e.mark = make([]uint32, len(d.xref))
	for len(e.walkers) < e.workers {
		e.walkers = append(e.walkers, walkerPool.Get().(*walker))
	}
	for _, w := range e.walkers {
		w.reset(d, e.mark, e.workers > 1)
	}
	e.copyPages()
}
