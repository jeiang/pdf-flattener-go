package flatten

import (
	"bytes"
	"errors"
	"slices"
	"sync"
	"sync/atomic"

	"github.com/jeiang/pdf-flattener-go/internal/flate"
	"github.com/jeiang/pdf-flattener-go/internal/pool"
)

// The errors that say why a document cannot be flattened. Test for them with [errors.Is]. Any other
// comes from reading or writing, or from a mistake in this package.
var (
	// ErrNotPDF reports input in which no PDF objects can be found.
	ErrNotPDF = errors.New("flatten: not a PDF file")
	// ErrNoPages reports a document without a single usable page.
	ErrNoPages = errors.New("flatten: document has no pages")
	// ErrPassword reports an encrypted document that Options.Password does not open.
	ErrPassword = errors.New("flatten: password required")
	// ErrEncryption reports an encryption scheme this package does not know.
	ErrEncryption = errors.New("flatten: unsupported encryption")
	// ErrTooLarge reports a document that needs far more memory or work, or leads to a far
	// larger result, than its size and MaxStream justify, or a result beyond the 10 GB that a
	// classic cross-reference table can address.
	ErrTooLarge = errors.New("flatten: document too large")
	// ErrChanged reports that the input became shorter while it was read.
	ErrChanged = errors.New("flatten: input changed while it was read")
)

// maxObject bounds object numbers, so that a tiny file cannot ask for a huge table.
const maxObject = 1<<23 - 1

// An xref entry holds its kind in the low two bits. Offsets keep the generation in
// bits 2-17 and the offset above; members of object streams keep the index in bits
// 2-33 and the stream's object number above.
type entry uint64

const (
	entryNone = iota
	entryFree
	entryOffset
	entryMember
)

func offsetEntry(off, gen int) entry { return entry(off)<<18 | entry(uint16(gen))<<2 | entryOffset }
func memberEntry(stm, idx int) entry { return entry(stm)<<34 | entry(uint32(idx))<<2 | entryMember }

func (e entry) kind() int { return int(e & 3) }

// doc is a parsed input file. After load it is safe for concurrent reads.
type doc struct {
	source
	base    int // offset of the header, which some files' offsets are relative to
	xref    []entry
	trailer val
	root    val
	crypt   *crypt
	limit   int             // most bytes one stream may decode to
	screen  bool            // show what viewers show, not what they print
	off     map[uint32]bool // hidden optional content groups, nil if the document has no groups

	broken  atomic.Bool // an object was not where the table says
	rebuilt bool
	lacking bool         // the page tree names objects that do not exist
	kept    atomic.Int64 // streams that stay as they are because they cannot be converted
	held    atomic.Int64 // bytes, see hold
	spent   atomic.Int64 // likewise, see spend

	mu     sync.Mutex
	large  int             // sum of the limits above the usual that are in use, see attempt
	change sync.Cond       // of that
	stms   map[int]*objStm // nil hides members of object streams, see flat
	shared map[uint32]*sharedJBIG2
	bufs   [][]byte // decoded data to recycle in release
	scans  [2]endScan
	flat   *doc // see structure

	// What has been read of dictionaries that many share.
	faces  sync.Map // of func() *face, by object number or first byte
	fields sync.Map // of map[string]val, by first byte, see field
}

type objStm struct {
	source
	once sync.Once
	nums []uint32
	offs []uint32
	ends []uint32 // where the next object after each starts
}

func newDoc(data []byte, limit int) *doc {
	d := &doc{limit: limit}
	d.source = source{data, d}
	return d
}

func (d *doc) release() {
	for _, b := range d.bufs {
		pool.Put(b)
	}
	d.bufs = nil
}

func (d *doc) keep(b []byte) []byte {
	d.mu.Lock()
	d.bufs = append(d.bufs, b)
	d.mu.Unlock()
	return b
}

// hold counts n more bytes that stay in memory until the document is finished, and gives up once
// that is too much for a document of its size.
func (d *doc) hold(n int) {
	if d.held.Add(int64(n)) > int64(d.most()) {
		panic(ErrTooLarge)
	}
	d.spend(n)
}

func (d *doc) most() int { return max(d.limit, usual) + 4*len(d.data) }

// spend counts n more bytes that are decoded or go into the result, and gives up in the same way.
// What only takes time counts as if it left a byte for every one or two nanoseconds, if it can
// come up many times.
func (d *doc) spend(n int) {
	if d.spent.Add(int64(n)) > int64(d.limit+32*len(d.data)) {
		panic(ErrTooLarge)
	}
}

// read counts the reading of n bytes of syntax if they are many, since much can lead there.
func (d *doc) read(n int) {
	if n > 256 {
		d.spend(n)
	}
}

// toil counts n nanoseconds that go into the data of a stream. They weigh less, because real
// images take up to some microseconds for each byte.
func (d *doc) toil(n int) { d.spend(n / 128) }

// usual is how many bytes a stream may take however many others are converted.
const usual = 16 << 20

// attempt calls f to convert a stream with a limit for the bytes that this takes. Unless least
// says that it takes more, the first one is the usual. After f returns false it comes again with
// four times as much, up to the limit of the document. f must not wait for anybody who may be
// about to call attempt.
func (d *doc) attempt(least int, f func(limit int) bool) {
	for limit := min(usual, d.limit); ; limit = min(4*limit, d.limit) {
		last := limit == d.limit
		if (last || limit >= least) && d.among(limit, f) || last {
			return
		}
	}
}

// among calls f as soon as the others that have more than the usual leave so much of the limit
// of the document, for the memory that it needs not to grow with the number of such streams.
func (d *doc) among(limit int, f func(limit int) bool) bool {
	if limit <= usual {
		return f(limit)
	}
	d.mu.Lock()
	if d.change.L == nil {
		d.change.L = &d.mu
	}
	for d.large > 0 && d.large+limit > d.limit {
		d.change.Wait()
	}
	d.large += limit
	d.mu.Unlock()
	defer func() {
		d.mu.Lock()
		d.large -= limit
		d.mu.Unlock()
		d.change.Broadcast()
	}()
	d.hold(0) // the others may have been too much
	return f(limit)
}

// structure returns the same file seen without object streams, to read those that it consists
// of. They cannot stay as they are, so what limits them is only what may stay in memory.
func (d *doc) structure() *doc {
	f := newDoc(d.data, d.most())
	f.base, f.xref = d.base, d.xref
	return f
}

var decoders = sync.Pool{New: func() any { return new(flate.Decoder) }}

// index makes the parsed cross-reference data available for object lookups.
func (d *doc) index(password string) error {
	d.stms = make(map[int]*objStm)
	d.flat = d.structure()
	c, err := d.flat.openCrypt(d.trailer, password)
	d.crypt, d.flat.crypt = c, c
	return err
}

// load reads the cross-reference data and finds the catalog.
func (d *doc) load(password string) error {
	if ok, err := d.open(password); ok || err != nil {
		return err
	}
	return d.rebuild(password)
}

// open uses the tables that the file has and reports whether they lead to a page tree.
func (d *doc) open(password string) (ok bool, err error) {
	if i := bytes.Index(d.data[:min(len(d.data), headerWithin)], []byte("%PDF-")); i > 0 {
		d.base = i
	}
	if !d.readXrefs() {
		return false, nil
	}
	if err := d.index(password); err != nil {
		if d.flat.broken.Load() {
			err = nil
		}
		return false, err
	}
	d.root = d.get(d.trailer, "Root")
	return d.get(d.root, "Pages").isDict() && !d.broken.Load(), nil
}

// headerWithin is how many bytes may stand in front of a document.
const headerWithin = 4096

// front returns the length of a document at the start of the file that is whole, while most
// objects that the last table looks for in there are elsewhere: a shorter document was saved
// over a longer one and left the rest of it. It returns 0 if there is no such document.
func (d *doc) front() int {
	b := d.data
	if len(d.xref) == 0 {
		return 0
	}
	i := bytes.LastIndex(b, []byte("startxref"))
	for range 8 {
		if i = bytes.LastIndex(b[:max(i, 0)], []byte("startxref")); i < 0 {
			break
		}
		n := bytes.Index(b[i:min(i+64, len(b))], []byte("%%EOF"))
		if n < 0 {
			continue
		}
		end := i + n + len("%%EOF")
		r := newDoc(b[:end:end], d.limit)
		if !r.readXrefs() || !r.whole() {
			continue
		}
		inside, known := 0, 0
		for num, e := range d.xref {
			if e.kind() == entryOffset && int(e>>18) < end {
				inside++
				if num < len(r.xref) && r.xref[num] == e {
					known++
				}
			}
		}
		if inside <= 2*known || bytes.Contains(b[end:min(end+headerWithin, len(b))], []byte("%PDF-")) {
			break // an update of it, or another document behind it
		}
		return end
	}
	return 0
}

// whole reports whether all objects are where the table says.
func (d *doc) whole() bool {
	for num, e := range d.xref {
		if e.kind() == entryOffset {
			if n, _, _, ok := d.header(min(int(e>>18), len(d.data))); !ok || n != num {
				return false
			}
		}
	}
	return true
}

func (d *doc) set(num int, e entry) {
	if num < 0 || num > maxObject {
		return
	}
	if num >= len(d.xref) {
		d.growXref(num + 1)
	}
	if d.xref[num] == 0 {
		d.xref[num] = e
	}
}

func (d *doc) growXref(n int) {
	if n <= cap(d.xref) {
		d.xref = d.xref[:n]
		return
	}
	bigger := make([]entry, n, max(n, 2*cap(d.xref)))
	copy(bigger, d.xref)
	d.xref = bigger
}

// readXrefs follows the chain of cross-reference sections from startxref.
func (d *doc) readXrefs() bool {
	tail := d.data[max(0, len(d.data)-2048):]
	i := bytes.LastIndex(tail, []byte("startxref"))
	if i < 0 {
		return false
	}
	i += len(d.data) - len(tail) + len("startxref")
	pos, end := scanUint(d.data, skipSpace(d.data, i))
	if end == i {
		return false
	}
	if !d.xrefAt(pos) {
		if d.base == 0 || !d.xrefAt(pos+d.base) {
			return false
		}
	} else {
		d.base = 0
	}
	seen := make([]int, 0, 8)
	for section := 0; ; section++ {
		pos += d.base
		for _, s := range seen {
			if s == pos {
				return !d.trailer.isNull()
			}
		}
		if len(seen) > 4096 {
			return false
		}
		seen = append(seen, pos)
		trailer, ok := d.readSection(pos)
		if !ok {
			return false
		}
		if d.trailer.isNull() && !trailer.raw("Root").isNull() {
			d.trailer = trailer
		}
		if hybrid, ok := trailer.raw("XRefStm").integer(); ok {
			d.readSection(hybrid + d.base)
		}
		pos, ok = trailer.raw("Prev").integer()
		if !ok || pos <= 0 {
			return !d.trailer.isNull()
		}
	}
}

func (d *doc) xrefAt(pos int) bool {
	if pos < 0 || pos >= len(d.data) {
		return false
	}
	i := skipSpace(d.data, pos)
	ok := hasAt(d.data, i, "xref")
	if !ok {
		_, _, i, ok = d.header(i)
	}
	d.read(i - pos) // which many tables can lead to
	return ok
}

// readSection reads the table or cross-reference stream at pos and returns its trailer.
func (d *doc) readSection(pos int) (val, bool) {
	if !d.xrefAt(pos) {
		return val{}, false
	}
	i := skipSpace(d.data, pos)
	if hasAt(d.data, i, "xref") {
		return d.readTable(i + 4)
	}
	_, _, i, _ = d.header(i)
	v := val{src: &d.source, i: skipNear(d.data, i), end: len(d.data)}
	return v, v.isDict() && d.readXrefStream(v)
}

func (d *doc) readTable(i int) (val, bool) {
	b := d.data
	for {
		i = skipSpace(b, i)
		if hasAt(b, i, "trailer") {
			v := valueAt(b, skipSpace(b, i+len("trailer")))
			return v, v.isDict()
		}
		first, end := scanUint(b, i)
		if end == i {
			return val{}, false
		}
		i = skipSpace(b, end)
		count, end := scanUint(b, i)
		if end == i {
			return val{}, false
		}
		i = skipSpace(b, end)
		if n := min(count, (len(b)-i)/19); n > 0 && first <= maxObject {
			d.growXref(max(len(d.xref), min(first+n, maxObject+1)))
		}
		for k := 0; k < count; k++ {
			off, gen, kind, next := tableEntry(b, i)
			if next < 0 {
				return val{}, false
			}
			i = next
			switch {
			case kind == 'f':
				d.set(first+k, entryFree)
			case off == 0:
				d.set(first+k, entryFree)
			default:
				d.set(first+k, offsetEntry(off+d.base, gen))
			}
		}
	}
}

// tableEntry reads "oooooooooo ggggg n" at i and returns the start of the next one.
func tableEntry(b []byte, i int) (off, gen int, kind byte, next int) {
	if len(b)-i >= 20 && b[i+10] == ' ' && b[i+16] == ' ' && b[i+17]|8 == 'n' && class[b[i+19]] == chSpace {
		high, ok := eightDigits(b, i)
		gen, end := scanUint(b[:i+16], i+11)
		if ok && isDigit(b[i+8]) && isDigit(b[i+9]) && end == i+16 {
			return high*100 + int(b[i+8]-'0')*10 + int(b[i+9]-'0'), gen, b[i+17], i + 20
		}
	}
	off, end := scanUint(b, i)
	if end == i {
		return 0, 0, 0, -1
	}
	i = skipSpace(b, end)
	gen, end = scanUint(b, i)
	if end == i {
		return 0, 0, 0, -1
	}
	i = skipSpace(b, end)
	if i >= len(b) || b[i]|8 != 'n' {
		return 0, 0, 0, -1
	}
	return off, gen, b[i], skipSpace(b, i+1)
}

func eightDigits(b []byte, i int) (int, bool) {
	x := le64(b, i)
	if (x&0xf0f0f0f0f0f0f0f0)|((x+0x0606060606060606)&0xf0f0f0f0f0f0f0f0)>>4 != 0x3333333333333333 {
		return 0, false
	}
	x &= 0x0f0f0f0f0f0f0f0f
	x = x*10 + x>>8
	x = ((x&0x000000ff000000ff)*0x000f424000000064 + (x>>16&0x000000ff000000ff)*0x0000271000000001) >> 32
	return int(uint32(x)), true
}

// readXrefStream adds the entries of the cross-reference stream whose dictionary is v.
func (d *doc) readXrefStream(v val) bool {
	var w [3]int
	n := 0
	for e := range d.get(v, "W").elems() {
		x, ok := e.integer()
		if !ok || x < 0 || x > 8 || n == 3 {
			break
		}
		w[n] = x
		n++
	}
	size := w[0] + w[1] + w[2]
	if n < 3 || size == 0 {
		return false
	}
	s := d.structure()
	s.limit = min(s.limit, (maxObject+1)*size)
	data, err := s.streamBytes(v)
	defer pool.Put(data)
	d.spend(int(s.spent.Load()) / 2) // for the time this takes
	if err != nil && len(data) == 0 || tooLarge(err) {
		return false // which leads to a search for the objects themselves
	}
	total, _ := v.raw("Size").integer()
	add := func(first, count int) {
		count = min(count, len(data)/size)
		if first < 0 || first > maxObject || count <= 0 {
			return
		}
		d.growXref(max(len(d.xref), min(first+count, maxObject+1)))
		for k := range count {
			f := data[k*size:]
			kind := 1
			if w[0] > 0 {
				kind = bigEndian(f, 0, w[0])
			}
			a, b := bigEndian(f, w[0], w[1]), bigEndian(f, w[0]+w[1], w[2])
			switch kind {
			case 0:
				d.set(first+k, entryFree)
			case 1:
				d.set(first+k, offsetEntry(a+d.base, b))
			case 2:
				if a <= maxObject {
					d.set(first+k, memberEntry(a, b))
				}
			}
		}
		data = data[count*size:]
	}
	index := d.get(v, "Index")
	if !index.isArray() {
		add(0, total)
		return true
	}
	first, have := 0, false
	for e := range index.elems() {
		x, ok := e.integer()
		if !ok {
			return false
		}
		if have {
			add(first, x)
		}
		first, have = x, !have
	}
	return true
}

func bigEndian(b []byte, i, n int) int {
	v := 0
	for _, c := range b[i : i+n] {
		v = v<<8 | int(c)
	}
	return v
}

// object returns the value of an object, null when it does not exist. There is none with
// number 0.
func (d *doc) object(num int) val {
	if num <= 0 || !d.has(num) {
		return val{}
	}
	e := d.xref[num]
	switch e.kind() {
	case entryOffset:
		off := int(e >> 18)
		if off < len(d.data) {
			n, gen, i, ok := d.header(off)
			if ok = ok && (n == num || d.misnamed(n, off)); ok {
				i = skipSpace(d.data, spaceEnd(d.data, i))
			}
			if d.read(i - off); ok {
				return val{src: &d.source, i: i, end: len(d.data), key: objKey{uint32(num), uint16(gen)}}
			}
		}
		d.broken.Store(true)
	case entryMember:
		if d.stms == nil {
			break
		}
		s := d.stream(int(e >> 34))
		if s == nil {
			break
		}
		idx := int(uint32(e >> 2))
		if idx >= len(s.nums) || s.nums[idx] != uint32(num) {
			d.spend(len(s.nums)) // for the time this takes
			idx = -1
			for k, n := range s.nums {
				if n == uint32(num) {
					idx = k
				}
			}
		}
		if idx >= 0 {
			off := int(s.offs[idx])
			b := s.data[:min(int(s.ends[idx])+longText, len(s.data))] // offsets can be wrong by a little
			i := skipSpace(b, spaceEnd(b, off))
			d.read(i - off)
			return val{src: &s.source, i: i, end: len(b)}
		}
	}
	return val{}
}

// has reports whether there is an object num. If the table does not even call it free, something
// is wrong with the table, unless that is still being read.
func (d *doc) has(num int) bool {
	var e entry
	if num < len(d.xref) {
		e = d.xref[num]
	}
	if e == 0 && num > 0 && d.stms != nil {
		d.broken.Store(true)
	}
	return e.kind() >= entryOffset
}

// misnamed reports whether the object at off only claims to have the number n, as the table has
// the one with that number elsewhere.
func (d *doc) misnamed(n, off int) bool {
	if n >= len(d.xref) || d.xref[n].kind() != entryOffset {
		return false
	}
	at := min(int(d.xref[n]>>18), len(d.data))
	num, _, _, ok := d.header(at)
	return ok && num == n && at != off
}

// stream returns the decoded object stream num, nil when it is unusable.
func (d *doc) stream(num int) *objStm {
	d.mu.Lock()
	s := d.stms[num]
	if s == nil {
		s = new(objStm)
		d.stms[num] = s
	}
	d.mu.Unlock()
	s.once.Do(func() { d.loadStream(num, s) })
	if s.data == nil {
		return nil
	}
	return s
}

func (d *doc) loadStream(num int, s *objStm) {
	if num >= len(d.xref) || d.xref[num].kind() != entryOffset {
		return
	}
	v := d.flat.object(num)
	if !v.isDict() {
		d.broken.Store(true)
		return
	}
	n, ok1 := d.flat.get(v, "N").integer()
	first, ok2 := d.flat.get(v, "First").integer()
	data, err := d.flat.streamBytes(v)
	if tooLarge(err) {
		panic(ErrTooLarge)
	}
	if err != nil && len(data) == 0 || !ok1 || !ok2 || first < 0 || first > len(data) {
		d.broken.Store(true)
		return
	}
	d.keep(data)
	n = min(max(n, 0), first/2+1)
	d.hold(len(data) + 12*n)
	s.nums = make([]uint32, 0, n)
	s.offs = make([]uint32, 0, n+1)
	i, last, ordered := 0, -1, true
	for range n {
		num, end := scanUint(data[:first], skipSpace(data[:first], i))
		off, end := scanUint(data[:first], skipSpace(data[:first], end))
		if end == i {
			break
		}
		i = end
		if off += first; off > len(data) {
			off = len(data)
		}
		s.nums = append(s.nums, uint32(min(num, maxObject+1)))
		s.offs = append(s.offs, uint32(off))
		last, ordered = off, ordered && off > last
	}
	s.offs = append(s.offs, uint32(len(data)))
	s.ends = s.offs[1:]
	if !ordered {
		starts := slices.Sorted(slices.Values(s.offs))
		s.ends = make([]uint32, len(s.nums))
		for i := range s.ends {
			next, _ := slices.BinarySearch(starts, s.offs[i]+1)
			s.ends[i] = starts[min(next, len(starts)-1)]
		}
	}
	s.source = source{data, d}
}

// endScan remembers the last search for a word, so that a file full of unterminated
// streams is not searched over and over.
type endScan struct {
	mu       sync.Mutex
	from, at int
	valid    bool
}

// find returns where the word that s is for is next in the file from i on, or else its length.
func (d *doc) find(s *endScan, i int, word string) int {
	s.mu.Lock()
	from, at, valid := s.from, s.at, s.valid
	s.mu.Unlock()
	end := len(d.data)
	switch {
	case !valid || i > at:
		at = end
	case i >= from:
		return at
	default: // from there on the last search has looked
		end = min(from+len(word)-1, end)
	}
	if n := bytes.Index(d.data[i:end], []byte(word)); n >= 0 {
		at, end = i+n, i+n
	}
	d.read((end - i) / 8) // which takes less time than most reading
	s.mu.Lock()
	s.from, s.at, s.valid = i, at, true
	s.mu.Unlock()
	return at
}

// isStream reports whether v is the dictionary of a stream.
func (d *doc) isStream(v val) bool {
	if !v.isDict() {
		return false
	}
	end := skipValue(v.buf(), v.i)
	d.read(end - v.i)
	return d.dataAt(v.buf(), end) > 0
}

// dataAt returns the position behind the keyword that follows the dictionary of a stream, which
// ends at end in b, or 0 if there is none. Only the file has any, no object stream.
func (d *doc) dataAt(b []byte, end int) int {
	i := skipNear(b, end)
	if len(b)-i < 6 || string(b[i:i+6]) != "stream" || &b[0] != &d.data[0] {
		return 0
	}
	return i + 6
}

// rawStream returns the undecoded data of the stream whose dictionary ends at end in b,
// without the dictionary's Length being trusted.
func (d *doc) rawStream(b []byte, end int, length val) ([]byte, bool) {
	i := d.dataAt(b, end)
	if i == 0 {
		return nil, false
	}
	start := i
	for i < len(b) && b[i] == ' ' {
		i++
	}
	d.read(i - start)
	if i < len(b) && b[i] == '\r' {
		i++
	}
	if i < len(b) && b[i] == '\n' {
		i++
	}
	if n, ok := d.deref(length).integer(); ok && n >= 0 && n <= len(b)-i {
		j := skipEOL(b, i+n)
		d.read(j - i - n)
		if len(b)-j >= 9 && string(b[j:j+9]) == "endstream" {
			return b[i : i+n], true
		}
	}
	e := d.find(&d.scans[0], i, "endstream")
	if e == len(b) {
		e = d.find(&d.scans[1], i, "endobj")
	}
	if e > i && b[e-1] == '\n' {
		e--
	}
	if e > i && b[e-1] == '\r' {
		e--
	}
	return b[i:e], true
}

func skipEOL(b []byte, i int) int {
	for i < len(b) && class[b[i]] == chSpace {
		i++
	}
	return i
}

// streamBytes returns the decrypted and fully decoded data of the stream object
// whose dictionary is v and which is no image, in a buffer the caller owns.
func (d *doc) streamBytes(v val) (out []byte, err error) {
	d.attempt(0, func(limit int) bool {
		if out, err = d.decoded(v, limit); tooLarge(err) && limit < d.limit {
			pool.Put(out)
			return false
		}
		return true
	})
	return out, err
}

// whileDecoded calls f with what streamBytes would return, for f alone and until it returns. All
// that time the data counts among the large streams, so f must not call attempt.
func (d *doc) whileDecoded(v val, f func(data []byte, err error)) {
	d.attempt(0, func(limit int) bool {
		data, err := d.decoded(v, limit)
		defer pool.Put(data)
		if tooLarge(err) && limit < d.limit {
			return false
		}
		f(data, err)
		return true
	})
}

// decoded does so with no more than limit bytes.
func (d *doc) decoded(v val, limit int) ([]byte, error) {
	d.spend(1000)
	raw, ok := d.rawStream(v.buf(), skipValue(v.buf(), v.i), v.raw("Length"))
	if !ok {
		return nil, errNotStream
	}
	chain := d.filters(v)
	for _, f := range chain.list() {
		if f.id == filterJBIG2 {
			return nil, errFilter // an image, which could share this very stream
		}
	}
	raw, owned := d.decrypt(raw, v, &chain)
	out, err := d.decodeAll(raw, &chain, v, limit)
	if owned {
		pool.Put(raw)
	}
	d.spend(len(out))
	return out, err
}

var errNotStream = errors.New("not a stream")

// forget drops all that was read.
func (d *doc) forget() {
	d.base = 0
	d.trailer, d.root = val{}, val{}
	clear(d.xref)
	d.xref = d.xref[:0]
	d.stms, d.crypt, d.shared, d.bufs = nil, nil, nil, nil
	d.faces.Clear()
	d.fields.Clear()
	d.scans[0].valid, d.scans[1].valid = false, false
	d.broken.Store(false)
	d.kept.Store(0)
	d.held.Store(0)
	d.spent.Store(0)
}

// rebuild makes a new table by scanning the whole file for objects.
func (d *doc) rebuild(password string) error {
	d.rebuilt = true
	if n := d.front(); n > 0 {
		d.data = d.data[:n:n]
		d.forget()
		if ok, err := d.open(password); ok || err != nil {
			return err
		}
	}
	d.forget()
	b := d.data
	all := valueAt(b, 0)

	var members []int  // object streams, in file order
	var pieces []entry // objects that the next one or the end of the file cuts off
	var catalog int
	for i := 0; i < len(b); {
		n := bytes.Index(b[i:], []byte("obj"))
		t := i
		if n < 0 {
			d.scanTrailers(b, t)
			break
		}
		at := i + n
		i = at + 3
		num, gen, start, ok := headerBefore(b, at)
		if !ok {
			continue
		}
		d.scanTrailers(b[:start], t)
		if num > maxObject {
			continue
		}
		if num >= len(d.xref) {
			d.growXref(num + 1)
		}
		before := d.xref[num]
		d.xref[num] = offsetEntry(start, gen)
		cut := func() bool { // it is only a piece, so what was there stays
			if before.kind() == entryOffset {
				d.xref[num] = before
				return true
			}
			pieces = append(pieces, d.xref[num])
			return false
		}
		v := all.at(skipNear(b, i))
		if !v.isDict() {
			continue
		}
		end := skipValue(b, v.i)
		if n := bytes.Index(b[v.i:end], []byte("endobj")); n >= 0 {
			end = v.i + n // a damaged string can hide the end
		}
		i = max(i, end)
		if string(b[end-2:end]) != ">>" && !hasAt(b, end, "endobj") && cut() {
			continue
		}
		v.end = end
		kind := v.raw("Type").name()
		switch string(kind) {
		case "Catalog":
			catalog = num
		case "ObjStm":
			members = append(members, num)
		case "XRef":
			if !v.raw("Root").isNull() {
				d.trailer = v
			}
		}
		length := v.raw("Length")
		if length.ref() != 0 {
			length = val{} // the target may not be known yet
		}
		if data, ok := d.rawStream(b, end, length); ok {
			from := len(b) - cap(data) // the input has no spare capacity
			next := from + len(data)
			if n, ok := length.integer(); !ok || n != len(data) {
				// It may have lost its end, and then go on into the objects that follow.
				switch {
				case !v.raw("Filter").isNull():
					next = objectWithin(b, from, next)
				case ok:
					next = objectWithin(b, min(from+max(n, 0), next), next)
				}
			}
			if skipEOL(b, next) == len(b) || next < from+len(data) {
				cut()
			}
			i = max(i, next)
		}
	}
	d.broken.Store(false)
	if len(d.xref) == 0 {
		return ErrNotPDF
	}
	if err := d.index(password); err != nil {
		return err
	}
	// A piece is better than nothing, but not than what an object stream has.
	for _, e := range pieces {
		if num, _, _, _ := d.header(int(e >> 18)); d.xref[num] == e {
			d.xref[num] = 0
		}
	}
	for _, num := range members {
		at := d.xref[num]
		s := d.stream(num)
		if s == nil {
			continue
		}
		for idx, n := range s.nums {
			if int(n) > maxObject {
				continue
			}
			if int(n) >= len(d.xref) {
				d.growXref(int(n) + 1)
			}
			// A later definition in the file wins over an earlier one.
			if e := d.xref[n]; e.kind() != entryOffset || e < at {
				d.xref[n] = memberEntry(num, idx)
			}
		}
	}
	for _, e := range pieces {
		if num, _, _, _ := d.header(int(e >> 18)); d.xref[num] == 0 {
			d.xref[num] = e
		}
	}
	d.broken.Store(false)
	d.root = d.get(d.trailer, "Root")
	if d.get(d.root, "Pages").isDict() {
		return nil
	}
	if catalog != 0 {
		d.root = d.object(catalog)
		if d.get(d.root, "Pages").isDict() {
			return nil
		}
	}
	for num := range d.xref {
		v := d.object(num)
		if v.isDict() && string(v.raw("Type").name()) == "Catalog" && d.get(v, "Pages").isDict() {
			d.root = v
		}
	}
	d.broken.Store(false)
	return nil
}

// objectWithin returns where the first object in b[i:end] starts, or else end.
func objectWithin(b []byte, i, end int) int {
	for at := i; ; at += 3 {
		n := bytes.Index(b[at:end], []byte("obj"))
		if n < 0 {
			return end
		}
		at += n
		_, _, start, ok := headerBefore(b, at)
		if ok && start > i && (b[start-1] == '\n' || b[start-1] == '\r') && valueAt(b, skipNear(b, at+3)).isDict() {
			return start
		}
	}
}

// scanTrailers keeps the last trailer dictionary with a Root in the gap between objects that
// ends with b and starts at i.
func (d *doc) scanTrailers(b []byte, i int) {
	word := []byte("trailer")
	n := bytes.Index(b[i:], word)
	for n >= 0 {
		i += n + len(word)
		v := valueAt(b, i)
		if n = bytes.Index(b[i:], word); n >= 0 {
			v.end = i + n
		}
		if v.i = skipSpace(v.buf(), i); v.isDict() && !v.raw("Root").isNull() {
			d.trailer = v
		}
	}
}

// header reads "N G obj" at or after i in the file and returns the position after it, or after
// what there is of it. One with a comment in it is counted, because headerBefore does not see
// it, so that others may be read past it each time.
func (d *doc) header(i int) (num, gen, end int, ok bool) {
	b := d.data
	i = skipSpace(b, spaceEnd(b, i))
	num, j := scanUint(b, i)
	if j == i {
		return 0, 0, i, false
	}
	at := spaceEnd(b, j)
	k := skipSpace(b, at)
	plain := k == at
	gen, j = scanUint(b, k)
	if j == k {
		return 0, 0, k, false
	}
	at = spaceEnd(b, j)
	k = skipSpace(b, at)
	if len(b)-k < 3 || string(b[k:k+3]) != "obj" || k == j && !hasAt(b, k, "obj") {
		return 0, 0, k, false
	}
	if !plain || k != at {
		d.toil(4 * len(b))
	}
	return num, gen, k + 3, true
}

// headerBefore reads backwards from "obj" at i over the generation and object numbers.
func headerBefore(b []byte, i int) (num, gen, start int, ok bool) {
	back := func(i int) (int, int) {
		for i > 0 && class[b[i-1]] == chSpace {
			i--
		}
		end := i
		for i > 0 && isDigit(b[i-1]) {
			i--
		}
		return i, end
	}
	g, gEnd := back(i)
	if g == gEnd {
		return 0, 0, 0, false
	}
	n, nEnd := back(g)
	if n == nEnd || nEnd == g {
		return 0, 0, 0, false
	}
	num, _ = scanUint(b, n)
	gen, _ = scanUint(b, g)
	return num, gen, n, true
}
