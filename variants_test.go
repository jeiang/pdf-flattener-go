package flatten

import (
	"bytes"
	"flag"
	"fmt"
	"hash/fnv"
	"io/fs"
	"math/rand/v2"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

var (
	variantsOf  = flag.String("variants", "", "directory of documents that TestVariants changes")
	variantKind = flag.String("kind", "random", "how it changes them: random, loops, growth, or limits")
	variantSeed = flag.Uint64("seed", 1, "number of the first variant")
	variantEach = flag.Uint64("each", 10, "variants of each document")
	variantSize = flag.Int("largest", 60000, "bytes that a document may have")
)

// TestVariants takes documents apart and changes them in ways that random bytes hardly ever
// hit. What it makes is a document with a valid table, so that the changes arrive where they
// hurt. One that fails goes to the directory for artifacts, and so does one that has no end.
func TestVariants(t *testing.T) {
	change := map[string]func(*source, *rand.Rand) (source, string){
		"random": (*source).spoiled, "loops": (*source).looped, "growth": (*source).grown,
		"limits": func(s *source, _ *rand.Rand) (source, string) { return *s, "" },
	}[*variantKind]
	if *variantsOf == "" || change == nil {
		t.Skip("needs -variants and one of the kinds")
	}
	var names []string
	filepath.WalkDir(*variantsOf, func(name string, e fs.DirEntry, err error) error {
		if err == nil && e.Type().IsRegular() && strings.EqualFold(filepath.Ext(name), ".pdf") {
			names = append(names, name)
		}
		return nil
	})
	var next, documents, all, refused atomic.Int64
	var mu sync.Mutex
	var slowest time.Duration
	var slow string
	dir := t.ArtifactDir()
	try := func(name string, s *source, variant uint64) {
		h := fnv.New64a()
		h.Write([]byte(name))
		r := rand.New(rand.NewPCG(h.Sum64(), variant))
		v, what := change(s, r)
		o := Options{Workers: 2 + r.IntN(7), Screen: r.IntN(4) == 0, MaxStream: 1 << (12 + r.IntN(15))}
		what = fmt.Sprintf("%s, variant %d:%s, %+v", name, variant, what, o)
		b := v.assemble()
		save := func() string {
			file := filepath.Join(dir, fmt.Sprintf("%x-%d.pdf", h.Sum64(), variant))
			os.WriteFile(file, b, 0o666)
			return file
		}
		start := time.Now()
		late := time.AfterFunc(2*time.Minute, func() { panic(save() + " has no end: " + what) })
		if !t.Run("", func(t *testing.T) {
			if !verify(t, b, o) {
				refused.Add(1)
			}
		}) {
			t.Errorf("%s: %s", save(), what)
		}
		late.Stop()
		all.Add(1)
		mu.Lock()
		defer mu.Unlock()
		if took := time.Since(start); took > slowest {
			slowest, slow = took, what
		}
	}
	var wg sync.WaitGroup
	for range runtime.GOMAXPROCS(0) {
		wg.Go(func() {
			for i := next.Add(1) - 1; i < int64(len(names)); i = next.Add(1) - 1 {
				src, err := os.ReadFile(names[i])
				if err != nil || len(src) > *variantSize {
					continue
				}
				if s := takeApart(src); len(s.parts) > 0 {
					documents.Add(1)
					for k := range *variantEach {
						try(names[i], &s, *variantSeed+k)
					}
				}
			}
		})
	}
	wg.Wait()
	t.Logf("%d variants of %d documents, %d refused; the slowest took %v: %s", all.Load(), documents.Load(), refused.Load(), slowest, slow)
}

// verify flattens src and checks what comes out: a sound document, the same one with any
// number of goroutines, that stays as it is when it is flattened again. If a higher limit
// changes something, the report has to say so. It returns whether the document is accepted.
func verify(t *testing.T, src []byte, o Options) bool {
	t.Helper()
	was := bytes.Clone(src)
	one := o
	one.Workers = 1
	out, r, err := Append(nil, src, one)
	var b bytes.Buffer
	if r2, err2 := Write(&b, src, o); fmt.Sprint(err2) != fmt.Sprint(err) || r2 != r || err == nil && !bytes.Equal(b.Bytes(), out) {
		t.Fatalf("%d goroutines write something else: %+v, %v instead of %+v, %v", o.Workers, r2, err2, r, err)
	}
	if !bytes.Equal(src, was) {
		t.Fatal("the input has changed")
	}
	if err != nil {
		if strings.Contains(err.Error(), "internal") {
			t.Fatal(err)
		}
		return false
	}
	all := objects(t, out)

	more := one
	more.MaxStream *= 16
	if b, r2, err := Append(nil, src, more); err == nil && r2 == r && !bytes.Equal(b, out) {
		for i, o := range objects(t, b) {
			// Large JPEG 2000 images become JPEG, and what stays may do so with one filter less.
			if was := all[i]; o != was && !strings.Contains(was, "/Filter/DCTDecode") && !(stays(o) && stays(was)) {
				t.Fatalf("a limit of %d changes object %d and does not say so: %.200q instead of %.200q", one.MaxStream, i+1, was, o)
			}
		}
	}

	one.MaxStream = max(one.MaxStream, 1<<20)
	again, r2, err := Append(nil, out, one)
	if err != nil || r2.Pages != r.Pages || r2.Rebuilt {
		t.Fatalf("%v: %+v became %+v", err, r, r2)
	}
	if third, _, err := Append(nil, again, one); err != nil || !slices.Equal(objects(t, third), objects(t, again)) {
		t.Fatalf("does not stay the same: %v", err)
	}
	return true
}

// stays reports whether an object is a stream that could not be converted.
func stays(o string) bool {
	_, filter, ok := strings.Cut(o, "/Filter")
	return ok && !strings.HasPrefix(filter, "/FlateDecode") && !strings.HasPrefix(filter, "/DCTDecode")
}

// source is a document taken apart.
type source struct {
	parts   []object
	trailer []byte
	refs    []reference
	users   map[int][]int // which objects refer to an object
	streams []int
}

type object struct {
	num  int
	text []byte // without the data of a stream
	data []byte // nil if it is none
}

type reference struct {
	part       int
	start, end int // of the object number
}

func takeApart(src []byte) (s source) {
	defer func() {
		if recover() != nil {
			s = source{}
		}
	}()
	d := &doc{data: src[:len(src):len(src)], limit: 1 << 26}
	if d.load("") != nil {
		return s
	}
	defer d.release()
	s.users = make(map[int][]int)
	size := 0
	for num := range d.xref {
		v := d.object(num)
		if v.i >= len(v.b) {
			continue
		}
		end := skipValue(v.b, v.i)
		p := object{num: num, text: bytes.Clone(v.b[v.i:end])}
		if v.isDict() && d.xref[num].kind() == entryOffset {
			if kind := string(d.get(v, "Type").name()); kind == "ObjStm" || kind == "XRef" {
				continue
			}
			if data, ok := d.rawStream(v.b, end, v.raw("Length")); ok {
				p.data = append([]byte{}, data...)
				s.streams = append(s.streams, num)
			}
		}
		if size += len(p.text) + len(p.data) + 40; size > 8*len(src)+1<<20 {
			return source{} // objects that lie in each other
		}
		all := tokens(p.text)
		for i := 0; i+2 < len(all); i++ {
			if to, _, ok := scanRef(p.text, all[i][0]); ok {
				s.refs = append(s.refs, reference{len(s.parts), all[i][0], all[i][1]})
				s.users[to] = append(s.users[to], num)
			}
		}
		s.parts = append(s.parts, p)
	}
	for key, v := range d.trailer.entries() {
		switch string(key) {
		case "Root", "Encrypt", "ID", "Info":
			s.trailer = fmt.Appendf(s.trailer, "/%s %s", key, v.b[v.i:skipValue(v.b, v.i)])
		}
	}
	return s
}

func (s *source) assemble() []byte {
	b := []byte("%PDF-1.7\n")
	var table []int
	for _, p := range s.parts {
		table = append(table, make([]int, p.num+1-len(table))...)
		table[p.num] = len(b)
		b = fmt.Appendf(b, "%d 0 obj\n%s\n", p.num, p.text)
		if p.data != nil {
			b = fmt.Appendf(b, "stream\n%s\nendstream\n", p.data)
		}
		b = append(b, "endobj\n"...)
	}
	at := len(b)
	b = fmt.Appendf(b, "xref\n0 %d\n", len(table))
	for _, off := range table {
		if off == 0 {
			b = append(b, "0000000000 65535 f \n"...)
		} else {
			b = fmt.Appendf(b, "%010d 00000 n \n", off)
		}
	}
	return fmt.Appendf(b, "trailer\n<</Size %d%s>>\nstartxref\n%d\n%%%%EOF\n", len(table), s.trailer, at)
}

// tokens returns where those of b start and end.
func tokens(b []byte) (all [][2]int) {
	for i := skipSpace(b, 0); i < len(b); i = skipSpace(b, i) {
		end := i + 1
		switch c := b[i]; {
		case c == '(':
			end = stringEnd(b, i)
		case hasAt(b, i, "<<"), hasAt(b, i, ">>"):
			end = i + 2
		case c == '<':
			end = hexStringEnd(b, i)
		case c == '/' || class[c] == chRegular:
			end = regularEnd(b, i+1)
		}
		end = min(max(end, i+1), len(b))
		all = append(all, [2]int{i, end})
		i = end
	}
	return all
}

func pick[T any](r *rand.Rand, all []T) T { return all[r.IntN(len(all))] }

// spliced returns b with something else from i to end.
func spliced(b []byte, i, end int, by string) []byte {
	return slices.Concat(b[:i], []byte(by), b[end:])
}

var (
	oddNumbers = strings.Fields("-1 -1 0 0 1 2 3 4 5 7 8 9 16 32 255 256 1000 65535 65536 1000000 16777216 2147483647 2147483648 4294967295 4294967296 " +
		"9007199254740992 9223372036854775807 9223372036854775808 100000000000000000000 -2 -8 -2147483648 -2147483649 -9223372036854775808 0.5 -0.5 1e5 .000001 99999999999.5 --5 + . -")
	oddValues = strings.Fields("null [] <<>> true false (x) <41> /X [[[[]]]] [<<>>] [null] 0 -1 () <> [0] [0.0.0] <</Length>> >> ] [ << ( <")

	// Names of filters, color spaces, and types, and then the keys that this package looks for.
	oddNames = strings.Fields("FlateDecode Fl LZWDecode CCITTFaxDecode JBIG2Decode JPXDecode DCTDecode RunLengthDecode ASCIIHexDecode ASCII85Decode BrotliDecode Crypt Unknown " +
		"DeviceGray DeviceRGB DeviceCMYK CalRGB Lab ICCBased Indexed Separation DeviceN Pattern Image Form Page Pages Catalog Annot XObject ObjStm XRef OCG OCMD " +
		"Widget Highlight Underline Squiggly StrikeOut Square Circle Line Ink Polygon PolyLine FreeText Stamp Link Tx Ch Btn Sig Identity-H " +
		"A AF AP AS AcroForm Annots B BBox BE BG BS BaseFont BaseState BitsPerComponent BlackIs1 Border CA Category ColorSpace Colors Columns Contents Count CropBox D DA DR DW " +
		"Decode DecodeParms DescendantFonts DestOutputProfile Differences EarlyChange EncodedByteAlign Encoding Encrypt Event ExtGState F FDecodeParms FFilter FT Ff Fields Filter First FirstChar Font " +
		"FontDescriptor Group Height ImageMask Index InkList Interpolate JBIG2Globals K Kids L LE LL Length MK Mask Matrix Matte MaxLen MediaBox N Name NeedAppearances " +
		"OC OCGs OCProperties OFF ON Opt OutputIntents P Parent Predictor Prev Print Properties Q QuadPoints R Rect Resources Root Rotate Rows SMask SMaskInData Size Subtype " +
		"TI ToUnicode Type Usage UserUnit V VE Vertices View W Width Widths XFA XObject XRefStm")
)

// spoiled changes a few tokens and data.
func (s *source) spoiled(r *rand.Rand) (v source, what string) {
	v = source{slices.Clone(s.parts), s.trailer, nil, nil, nil}
	for range 1 + r.IntN(6) {
		p := &v.parts[r.IntN(len(v.parts))]
		how := ""
		if r.IntN(200) == 0 {
			v.trailer, how = s.spoilText(r, v.trailer)
		} else if p.data != nil && r.IntN(4) == 0 {
			p.data, how = s.spoilData(r, p.data)
		} else {
			p.text, how = s.spoilText(r, p.text)
		}
		what += fmt.Sprintf(" [%d %s]", p.num, how)
	}
	return v, what
}

func (s *source) spoilText(r *rand.Rand, b []byte) ([]byte, string) {
	all := tokens(b)
	if len(all) == 0 {
		return b, ""
	}
	at := pick(r, all)
	for range 6 { // numbers are what this is about most of all
		if isDigit(b[at[0]]) || r.IntN(4) == 0 {
			break
		}
		at = pick(r, all)
	}
	old, by := string(b[at[0]:at[1]]), ""
	switch n, err := strconv.Atoi(old); r.IntN(12) {
	case 0:
	case 1:
		by = old + " " + old
	case 2:
		by = pick(r, oddValues)
	case 3:
		by = fmt.Sprintf("%d 0 R", pick(r, s.parts).num)
	default:
		switch {
		case err == nil && r.IntN(3) == 0:
			by = strconv.Itoa(pick(r, []int{n - 1, n + 1, 2 * n, -n, n / 2, n * 8, n / 8, n * 1000}))
		case err == nil || old[0] == '-' || old[0] == '.':
			by = pick(r, oddNumbers)
		case old[0] == '/':
			by = "/" + pick(r, oddNames)
		default:
			by = pick(r, oddValues)
		}
	}
	return spliced(b, at[0], at[1], " "+by+" "), fmt.Sprintf("%.30q by %q", old, by)
}

func (s *source) spoilData(r *rand.Rand, b []byte) ([]byte, string) {
	if len(b) == 0 {
		return []byte("x"), "one byte of data"
	}
	i := r.IntN(len(b))
	switch r.IntN(8) {
	case 0:
		return b[:i], fmt.Sprintf("cut to %d", i)
	case 1:
		n := 1 + r.IntN(64)
		return spliced(b, i, min(len(b), i+n), ""), fmt.Sprintf("%d bytes missing at %d", n, i)
	case 2:
		n := r.IntN(1000)
		return spliced(b, i, max(0, i-n), ""), fmt.Sprintf("%d bytes again at %d", n, i)
	case 3, 4:
		if num := pick(r, s.streams); r.IntN(2) == 0 {
			k := slices.IndexFunc(s.parts, func(p object) bool { return p.num == num })
			return s.parts[k].data, fmt.Sprintf("data of %d", num)
		}
		b = bytes.Clone(b)
		i = r.IntN(min(len(b), 40))
		b[i] ^= 1 << r.IntN(8)
		return b, fmt.Sprintf("bit at %d", i)
	}
	b = bytes.Clone(b)
	n := 1 + r.IntN(8)
	for range n {
		b[r.IntN(len(b))] = byte(r.Uint32())
	}
	return b, fmt.Sprintf("%d other bytes", n)
}

// looped has references that lead back to where they are.
func (s *source) looped(r *rand.Rand) (v source, what string) {
	v = source{slices.Clone(s.parts), s.trailer, nil, nil, nil}
	target := func(num int) int { // an object that leads to num, or a stream
		switch n := r.IntN(6); {
		case n > 4 && len(s.streams) > 0:
			return pick(r, s.streams)
		case n > 3:
			return pick(r, s.parts).num
		case n > 1:
			for range 1 + r.IntN(3) {
				if u := s.users[num]; len(u) > 0 {
					num = pick(r, u)
				}
			}
		}
		return num
	}
	if len(s.refs) > 0 && r.IntN(3) > 0 {
		ref := pick(r, s.refs)
		p := &v.parts[ref.part]
		to := target(p.num)
		what = fmt.Sprintf(" object %d names %d instead of %s", p.num, to, p.text[ref.start:ref.end])
		p.text = spliced(p.text, ref.start, ref.end, strconv.Itoa(to))
		return v, what
	}
	for range 1 + r.IntN(3) {
		p := &v.parts[r.IntN(len(v.parts))]
		all := slices.DeleteFunc(tokens(p.text), func(t [2]int) bool { return !hasAt(p.text, t[0], "<<") })
		if len(all) == 0 {
			continue
		}
		at, by := pick(r, all)[1], fmt.Sprintf("%d 0 R", target(p.num))
		if r.IntN(3) == 0 {
			by = "[" + by + "]"
		}
		by = fmt.Sprintf("/%s %s", pick(r, oddNames), by)
		p.text = spliced(p.text, at, at, by)
		what += fmt.Sprintf(" object %d has %s", p.num, by)
	}
	return v, what
}

// grown repeats what is in lists and strings, for work to show that grows faster than they do.
func (s *source) grown(r *rand.Rand) (v source, what string) {
	v = source{slices.Clone(s.parts), s.trailer, nil, nil, nil}
	for range 1 + r.IntN(3) {
		p := &v.parts[r.IntN(len(v.parts))]
		all := slices.DeleteFunc(tokens(p.text), func(t [2]int) bool { return p.text[t[0]] != '[' && p.text[t[0]] != '(' })
		if len(all) == 0 {
			continue
		}
		i := pick(r, all)[0]
		end := skipValue(p.text, i)
		if end-i < 3 || end-i > 20000 {
			continue
		}
		inner := " " + string(p.text[i+1:end-1])
		n := min(5000, 30000/len(inner)+1)
		p.text = spliced(p.text, i+1, end-1, strings.Repeat(inner, n))
		what += fmt.Sprintf(" object %d has %.40q %d times", p.num, inner, n)
	}
	return v, what
}
