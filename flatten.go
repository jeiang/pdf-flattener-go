// Package flatten rewrites a PDF as a static set of pages, the way a print-to-PDF
// driver would: what a page draws is kept as it is, everything interactive or
// descriptive is dropped, and image and stream encodings are reduced to the two
// every reader has, Flate and DCT.
//
// Several goroutines can use it at the same time. The input is neither changed nor kept.
package flatten

import (
	"io"
	"runtime"
	"sync"

	"github.com/jeiang/pdf-flattener-go/internal/pool"
)

// Options adjusts flattening. The zero value is ready to use.
type Options struct {
	// Password opens an encrypted document, as its user or owner password.
	Password string

	// Workers bounds the goroutines working on one document. 0 picks up to
	// GOMAXPROCS by the size of the document; the output does not depend on it.
	Workers int

	// Screen keeps what a viewer shows on the screen. By default the result is what
	// it prints, which can differ in annotations, form fields, and layers.
	Screen bool

	// MaxStream bounds the bytes a single stream or image may decode to, against
	// inputs that unpack to far more than they are worth. Those that would take more
	// stay as they are, only lossless JPEG 2000 images become JPEG instead. A document
	// fails with ErrTooLarge if it has to keep more than this plus 4 times its size in
	// memory, or if what it decodes to and the result exceed this plus 32 times its size.
	// While large streams are converted, all of them together can take three times as much
	// memory in addition. 0 means 256 MiB.
	MaxStream int
}

// Report describes what flattening did. It is empty if that failed.
type Report struct {
	Pages     int
	Objects   int  // objects in the output
	Rebuilt   bool // the cross-reference data was damaged and was reconstructed
	Decrypted bool

	// Incomplete counts form fields and comments that come without an appearance and
	// have text that no font at hand can show, such as Arabic. The rest of them is drawn.
	Incomplete int

	// Unconverted counts streams that had to stay as they are, because their filter is
	// unknown, their data is damaged, or MaxStream is too small for them.
	Unconverted int
}

// Bytes returns the flattened form of the PDF in src.
func Bytes(src []byte, o Options) ([]byte, error) {
	out, _, err := Append(nil, src, o)
	return out, err
}

// Append appends the flattened form of the PDF in src to dst, which may be reused
// between calls to avoid allocation.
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

// Write writes the flattened form of the PDF in src to w, as it is produced. After an error, w
// may have the beginning of it.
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
