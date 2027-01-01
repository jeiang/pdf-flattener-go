package flatten

import (
	"bytes"
	"cmp"
	"compress/lzw"
	"compress/zlib"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"hash/crc32"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// document returns a PDF of the given objects, numbered from 1 on. The first is the catalog.
func document(objects ...string) []byte {
	b := []byte("%PDF-1.7\n")
	table := "0000000000 65535 f \n"
	for i, o := range objects {
		table += fmt.Sprintf("%010d 00000 n \n", len(b))
		b = fmt.Appendf(b, "%d 0 obj\n%s\nendobj\n", i+1, o)
	}
	n := len(objects) + 1
	return fmt.Appendf(b, "xref\n0 %d\n%strailer\n<</Size %d/Root 1 0 R/Info<</Title(T)>>/ID[(a)(b)]>>\nstartxref\n%d\n%%%%EOF\n", n, table, n, len(b))
}

func streamOf(dict, data string) string {
	return fmt.Sprintf("<<%s/Length %d>>\nstream\n%s\nendstream", dict, len(data), data)
}

// pack returns s as Flate data.
func pack(s string) string {
	var b bytes.Buffer
	w := zlib.NewWriter(&b)
	io.WriteString(w, s)
	w.Close()
	return b.String()
}

// long returns numbers of 32 bits the way JBIG2 and JPEG 2000 have them.
func long(v ...uint32) (s string) {
	for _, v := range v {
		s += string(binary.BigEndian.AppendUint32(nil, v))
	}
	return s
}

func unhex(s string) string {
	b, err := hex.DecodeString(s)
	if err != nil {
		panic(err)
	}
	return string(b)
}

// symbol is a JBIG2 dictionary with one symbol of 40000 x 100 pixels.
var symbol = unhex("000000000001000000002600010000000100000001f8000000c7c000137ebfe81030ffffffffffffffffffffffffff0040")

// objects takes a result apart by its cross-reference table, which has to fit exactly.
func objects(t *testing.T, b []byte) (all []string) {
	t.Helper()
	at, _ := strconv.Atoi(string(bytes.TrimSuffix(b[bytes.LastIndexByte(b[:max(0, len(b)-7)], '\n')+1:], []byte("\n%%EOF\n"))))
	tail := regexp.MustCompile(`(?s)^xref\n0 (\d+)\n(.*)trailer\n<</Size (\d+)/Root 1 0 R>>\nstartxref\n\d+\n%%EOF\n$`).FindSubmatch(b[at:])
	if tail == nil {
		t.Fatalf("no table at %d in %q", at, b[max(0, len(b)-200):])
	}
	n, _ := strconv.Atoi(string(tail[1]))
	table := tail[2]
	if string(tail[3]) != string(tail[1]) || len(table) != 20*n {
		t.Fatalf("bad table %q", b[at:])
	}
	offs := []int{at}
	for i := 1; i < n; i++ {
		off, _ := strconv.Atoi(string(table[20*i:][:10]))
		if string(table[20*i+10:][:10]) != " 00000 n \n" || off < len(header) || off > at {
			t.Fatalf("bad entry %q", table[20*i:][:20])
		}
		offs = append(offs, off)
	}
	sorted := slices.Sorted(slices.Values(offs))
	if sorted[0] != len(header) {
		t.Fatalf("the first object is at %d", sorted[0])
	}
	for i, off := range offs[1:] {
		next, _ := slices.BinarySearch(sorted, off)
		o := string(b[off:sorted[next+1]])
		o, ok1 := strings.CutPrefix(o, strconv.Itoa(i+1)+" 0 obj\n")
		o, ok2 := strings.CutSuffix(o, "\nendobj\n")
		if !ok1 || !ok2 {
			t.Fatalf("object %d is not all from %d to %d", i+1, off, sorted[next+1])
		}
		if m := regexp.MustCompile(`^<<[^\n(]*/Length (\d+)>>\nstream\n`).FindStringSubmatch(o); m != nil {
			if size, _ := strconv.Atoi(m[1]); len(o) != len(m[0])+size+len("\nendstream") || !strings.HasSuffix(o, "\nendstream") {
				t.Fatalf("the data of object %d has another length", i+1)
			}
		}
		all = append(all, o)
	}
	return all
}

// readable returns an object of a result with the data of its stream unpacked.
func readable(t *testing.T, o string) string {
	t.Helper()
	dict, data, found := strings.Cut(strings.TrimSuffix(o, "\nendstream"), "\nstream\n")
	if !found {
		return o
	}
	dict = regexp.MustCompile(`/Length \d+>>$`).ReplaceAllString(dict, ">>")
	if strings.Contains(dict, "/Filter/FlateDecode") {
		r, err := zlib.NewReader(strings.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(r)
		if err != nil || r.Close() != nil {
			t.Fatal(err)
		}
		data = string(b)
	}
	return dict + "\n" + data
}

func flattened(t *testing.T, src []byte, o Options) []byte {
	t.Helper()
	out, err := Bytes(src, o)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// written is what flattening makes of the catalog and the page tree in these tests.
const written = "<</Type/Catalog/Pages 2 0 R>>\n<</Type/Pages/Count 1/Kids[3 0 R]>>\n"

// check compares the objects of a result, from the page on.
func check(t *testing.T, out []byte, want string) {
	t.Helper()
	if got := contents(t, out); got != written+want {
		t.Errorf("got\n%q\nwant\n%q", got, written+want)
	}
}

// jbig2Page returns the first segment of a JBIG2 image.
func jbig2Page(side uint32, flags string) string {
	return long(0) + "\x30\x00\x01" + long(19, side, side, 0, 0) + flags + "\x00\x00"
}

// codestream returns a JPEG 2000 image of square tiles, with its coding parameters and what
// follows them.
func codestream(w, h, tile uint32, coding, rest string) string {
	return "\xff\x4f\xff\x51\x00\x29\x00\x00" + long(w, h, 0, 0, tile, tile, 0, 0) + "\x00\x01\x07\x01\x01" +
		"\xff\x5c\x00\x04\x40\xf0" + "\xff\x52" + coding + rest + "\xff\xd9"
}

// blankJPX returns one without any data.
func blankJPX(w, h, tile uint32) string {
	return codestream(w, h, tile, "\x00\x0c\x00\x00\x00\x01\x00\x00\x04\x04\x00\x01", "")
}

// box returns one of those that can be around a codestream.
func box(kind, body string) string { return long(uint32(8+len(body))) + kind + body }

// widths returns those of the pages in what contents returns.
func widths(contents string) (all string) {
	for _, m := range regexp.MustCompile(`/MediaBox\[0 0( \d+)`).FindAllStringSubmatch(contents, -1) {
		all += m[1]
	}
	return all
}

func contents(t *testing.T, out []byte) (all string) {
	t.Helper()
	for _, o := range objects(t, out) {
		all += readable(t, o) + "\n"
	}
	return all
}

func TestStaticPages(t *testing.T) {
	src := document(
		"<</Type/Catalog/Pages 2 0 R/OpenAction<</S/JavaScript/JS(x)>>/Outlines 12 0 R/Metadata 13 0 R/PageMode/UseOutlines"+
			"/AcroForm<</Fields[9 0 R]/DA(/Helv 10 Tf 0 g)>>/OCProperties<</OCGs[10 0 R 11 0 R]/D<</OFF[11 0 R]>>>>>>",
		"<</Type/Pages/Kids[3 0 R]/Count 1/MediaBox[0 0 200 100]/Rotate 90/Resources<</Font<</F 5 0 R>>/Properties<</A 10 0 R/B 11 0 R>>>>>>",
		"<</Type/Page/Parent 2 0 R/Contents 4 0 R/Annots[6 0 R 7 0 R 8 0 R 9 0 R]/AA<</O<</S/JavaScript/JS(x)>>>>"+
			"/Metadata 13 0 R/PieceInfo<</X<</Private 13 0 R>>>>/StructParents 0/Tabs/S>>",
		streamOf("", "BT /F 12 Tf 10 10 Td (Text) Tj ET\n/OC/A BDC 1 1 5 5 re f EMC\n/OC/B BDC 2 2 5 5 re f EMC"),
		"<</Type/Font/Subtype/Type1/BaseFont/Helvetica>>",
		"<</Type/Annot/Subtype/Stamp/Rect[20 20 40 30]/F 4/Contents(prints)/P 3 0 R/AP<</N 14 0 R>>>>",
		"<</Type/Annot/Subtype/Stamp/Rect[0 0 20 10]/F 0/Contents(shows)/AP<</N 14 0 R>>>>",
		"<</Type/Annot/Subtype/Stamp/Rect[20 20 40 30]/F 6/Contents(hidden)/AP<</N 14 0 R>>>>",
		"<</Type/Annot/Subtype/Widget/FT/Tx/T(field)/V(value)/Rect[50 50 100 70]/F 4>>",
		"<</Type/OCG/Name(A)>>",
		"<</Type/OCG/Name(B)>>",
		"<</Type/Outlines>>",
		streamOf("/Type/Metadata/Subtype/XML", "<x/>"),
		streamOf("/Type/XObject/Subtype/Form/BBox[0 0 10 10]/Matrix[1 0 0 1 5 5]", "0 0 10 10 re S"),
	)
	const page = "<</Type/Page/Parent 2 0 R/MediaBox[0 0 200 100]/Rotate 90/Resources<</Font<</F 4 0 R>>/Properties<</A<<>>/B<<>>>>/XObject"
	const objects = "<</Type/Font/Subtype/Type1/BaseFont/Helvetica>>\n" +
		"<</Type/XObject/Subtype/Form/BBox[0 0 10 10]/Matrix[1 0 0 1 5 5]>>\n0 0 10 10 re S\n" +
		"<</Type/XObject/Subtype/Form/BBox[50 50 100 70]/Resources<</Font<</F0<</Type/Font/Subtype/Type1/BaseFont/Helvetica/Encoding/WinAnsiEncoding>>>>>>/Filter/FlateDecode>>\n" +
		"1 0 0 1 50 50 cm\nq\n1 1 48 18 re\nW n BT\n0 g\n/F0 10 Tf\n1 0 0 1 2 6.4 Tm\n<76616c7565> Tj\nET Q\n\n" +
		"<</Filter/FlateDecode>>\nq\nBT /F 12 Tf 10 10 Td (Text) Tj ET\n/OC/A BDC 1 1 5 5 re f EMC\n/OC/B BDC 2 2 5 5 re n EMC\n\n0 0 m W n Q\n"
	check(t, flattened(t, src, Options{}), page+"<</Flat0 5 0 R/Flat1 6 0 R>>>>/Contents[7 0 R]>>\n"+objects+
		"q 2 0 0 1 10 15 cm /Flat0 Do 0 0 m W n Q\nq 1 0 0 1 0 0 cm /Flat1 Do 0 0 m W n Q\n\n")
	check(t, flattened(t, src, Options{Screen: true}), page+"<</Flat0 5 0 R/Flat1 5 0 R/Flat2 6 0 R>>>>/Contents[7 0 R]>>\n"+objects+
		"q 2 0 0 1 10 15 cm /Flat0 Do 0 0 m W n Q\nq 2 0 0 1 -10 -5 cm /Flat1 Do 0 0 m W n Q\nq 1 0 0 1 0 0 cm /Flat2 Do 0 0 m W n Q\n\n")
}

// TestConversions has an image of 128 by 400 pixels that are white, apart from those 8 to 15
// of each row, and a text in short filters.
func TestConversions(t *testing.T) {
	bits := "001" + "10011" + "000101" + "1" + strings.Repeat("111", 399) // T.6: runs of 8 white and 8 black, then no change
	fax := ""
	for bits += "0000000"; len(bits) >= 8; bits = bits[8:] {
		b, _ := strconv.ParseUint(bits[:8], 2, 8)
		fax += string([]byte{byte(b)})
	}
	// T.88: a page and a region coded like above, each behind the header of its segment.
	jbig2 := long(0) + "\x30\x00\x01" + long(19) + long(128, 400, 0, 0) + "\x00\x00\x00" +
		long(1) + "\x26\x00\x01" + long(uint32(18+len(fax))) + long(128, 400, 0, 0) + "\x00\x01" + fax
	const image = "/Type/XObject/Subtype/Image/Width 128/Height 400/BitsPerComponent 1/ColorSpace/DeviceGray"
	const rows = "/Filter/FlateDecode/DecodeParms<</Predictor 15/BitsPerComponent 1/Columns 128>>>>\n"
	above := strings.Repeat("\x02"+strings.Repeat("\x00", 16), 399)
	// ISO 15444-1: 8 by 8 pixels of four components without data, of which a profile says that three are colors.
	jp2 := box("jp2h", box("colr", "\x02\x00\x00"+strings.Repeat("\x00", 16)+"RGB "+strings.Repeat("\x00", 112))) + box("jp2c",
		"\xff\x4f\xff\x51\x00\x32\x00\x00"+long(8, 8, 0, 0, 8, 8, 0, 0)+"\x00\x04"+strings.Repeat("\x07\x01\x01", 4)+
			"\xff\x52\x00\x0c\x00\x00\x00\x01\x00\x00\x04\x04\x00\x01"+"\xff\x5c\x00\x04\x40\x40"+"\xff\xd9")
	white := "\x01\xff\x01\xff" + strings.Repeat("\x00", 13) + above
	black := "\x01\x00\xff\x01" + strings.Repeat("\x00", 13) + above

	for _, c := range []struct{ dict, data, want string }{
		{image + "/Filter/CCITTFaxDecode/DecodeParms<</K -1/Columns 128/Rows 400>>", fax, image + rows + white},
		{image + "/Filter[/CCITTFaxDecode]/DecodeParms[<</K -1/Columns 128/BlackIs1 true>>]", fax, image + rows + black},
		{image + "/Filter/JBIG2Decode", jbig2, image + rows + white},
		{"/Filter/RunLengthDecode", "\x02abc\x81d\x80", "/Filter/FlateDecode>>\nabc" + strings.Repeat("d", 128)},
		{"/Filter/ASCIIHexDecode", "46 6C6 17474656 E>", ">>\nFlatten"},
		{"/Filter/ASCII85Decode", "87cURD]i,\"\nEbo80~>", ">>\nHello World!"},
		{"/Filter/LZWDecode", "\x80\x0b\x60\x50\x22\x0c\x0c\x85\x01", ">>\n-----A---B"},
		{"/Filter[/AHx/RL]/DecodeParms[null null]", "00 41 80>", ">>\nA"},
		{"/Filter[/ASCIIHexDecode/DCTDecode]", "FFD8FFD9>", "/Filter/DCTDecode>>\n\xff\xd8\xff\xd9"},
		{"/Filter[/AHx/JPXDecode]", fmt.Sprintf("%x>", jp2), "/Width 8/Height 8/ColorSpace/DeviceRGB/BitsPerComponent 8/Filter/FlateDecode" +
			"/DecodeParms<</Predictor 15/Colors 3/BitsPerComponent 8/Columns 8>>>>\n\x00" + strings.Repeat("\x80", 24) + strings.Repeat("\x02"+strings.Repeat("\x00", 24), 7)},
	} {
		src := document("<</Type/Catalog/Pages 2 0 R>>", "<</Type/Pages/Kids[3 0 R]/Count 1/MediaBox[0 0 9 9]>>",
			"<</Type/Page/Parent 2 0 R/Resources<</XObject<</I 4 0 R>>>>>>", streamOf(c.dict, c.data))
		check(t, flattened(t, src, Options{}), "<</Type/Page/Parent 2 0 R/MediaBox[0 0 9 9]/Resources<</XObject<</I 4 0 R>>>>/Contents[]>>\n<<"+c.want+"\n")
	}
}

// TestUnconverted has a stream that has to stay as it is, and one that only it refers to.
func TestUnconverted(t *testing.T) {
	// A page of 8 x 8 pixels, and a part of it that has 65536 x 256.
	const large = "\x00\x00\x00\x01\x30\x00\x01\x00\x00\x00\x13" + "\x00\x00\x00\x08\x00\x00\x00\x08\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00" +
		"\x00\x00\x00\x02\x26\x00\x01\x00\x00\x00\x12" + "\x00\x01\x00\x00\x00\x00\x01\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x01"
	for _, c := range []struct{ dict, data, want string }{
		{"/Filter[/AHx/Unknown]/DecodeParms[null<</A 1/B/N/C false/D 5 0 R>>]", "61 73>", "/Filter/Unknown/DecodeParms<</A 1/B /N/C false>>>>\nas"},
		{"/Filter/JBIG2Decode/DecodeParms<</JBIG2Globals 5 0 R>>", " and damaged", "/Filter/JBIG2Decode/DecodeParms<<>>>>\nshared and damaged"},
		{"/Width 8/Height 8/Filter/JBIG2Decode", large, "/Width 8/Height 8/Filter/JBIG2Decode/DecodeParms<<>>>>\n" + large},
		{"/Filter/RunLengthDecode", strings.Repeat("\x81a", 9), "/Filter/RunLengthDecode/DecodeParms<<>>>>\n" + strings.Repeat("\x81a", 9)},
		{"/Filter/ASCII85Decode", strings.Repeat("z", 251), "/Filter/ASCII85Decode/DecodeParms<<>>>>\n" + strings.Repeat("z", 251)},
		{"/Filter[" + strings.Repeat("/AHx", 9) + "]", "61>", "/Filter[/Unknown" + strings.Repeat("/AHx", 7) + "]/DecodeParms[" + strings.Repeat("<<>>", 8) + "]>>\n61>"},
		{"/Width 8/Filter/CCITTFaxDecode/DecodeParms<</K -1/Columns 8>>", strings.Repeat("\xff", 200),
			"/Width 8/Filter/CCITTFaxDecode/DecodeParms<</K -1/Columns 8>>>>\n" + strings.Repeat("\xff", 200)},
		{"/Width 99999999/Height 99999999/Filter/CCITTFaxDecode/DecodeParms<</K -1/Columns 99999999>>", "fax",
			"/Width 99999999/Height 99999999/Filter/CCITTFaxDecode/DecodeParms<</K -1/Columns 99999999>>>>\nfax"},
		{"/Filter/CCITTFaxDecode/DecodeParms<</K -1/Columns 8/Rows 99999999>>", "fax",
			"/Filter/CCITTFaxDecode/DecodeParms<</K -1/Columns 8/Rows 99999999>>>>\nfax"},
		{"/Width 4503599627370496/Height 32768/Filter/JBIG2Decode", large[:30], // 2^64 bytes
			"/Width 4503599627370496/Height 32768/Filter/JBIG2Decode/DecodeParms<<>>>>\n" + large[:30]},
	} {
		src := document("<</Type/Catalog/Pages 2 0 R>>", "<</Type/Pages/Kids[3 0 R]/Count 1/MediaBox[0 0 9 9]>>",
			"<</Type/Page/Parent 2 0 R/Resources<</XObject<</I 4 0 R>>>>>>", streamOf(c.dict, c.data), streamOf("", "shared"))
		out, r, err := Append(nil, src, Options{MaxStream: 1000})
		if err != nil || r.Unconverted != 1 {
			t.Errorf("%s: %+v, %v", c.dict, r, err)
		}
		check(t, out, "<</Type/Page/Parent 2 0 R/MediaBox[0 0 9 9]/Resources<</XObject<</I 4 0 R>>>>/Contents[]>>\n<<"+c.want+"\n")
	}
}

// TestMaxStream has data that takes more than a low limit somewhere on its way through the filters.
// With a high one it is converted.
func TestMaxStream(t *testing.T) {
	const low, high = 1000, 64 << 20
	times := strings.Repeat
	var short bytes.Buffer
	w := lzw.NewWriter(&short, lzw.MSB, 8)
	io.WriteString(w, times(" ", 1500))
	w.Close()
	const image, sharing = "/Subtype/Image/Width 100/Height 100/ImageMask true", "/Filter/JBIG2Decode/DecodeParms<</JBIG2Globals 5 0 R>>"
	colored := "/ColorSpace[/DeviceN[" + times("/A", 32) + "]/DeviceGray 1 0 R]/Filter/JPXDecode"
	palette := box("jp2h", box("pclr", "\x00\x02\x20"+times("\x0f", 32)+times("\x00", 128)))
	for _, c := range []struct {
		dict, data, shared string
		err                error
	}{
		{"/Filter[/FlateDecode/AHx]", pack(times(" ", 1500)), "", nil},
		{"/Filter[/BrotliDecode/AHx]", "\x1f\xdb\x05\xf8\x25\x6c\xc2\xb1\x40\xa0\x32", "", nil},
		{"/Filter/LZWDecode/DecodeParms<</EarlyChange 0>>", short.String(), "", nil},
		{"/Filter[/LZWDecode/AHx]/DecodeParms[<</EarlyChange 0>>]", short.String(), "", nil},
		{"/Filter[/RunLengthDecode/AHx]", times("\x81 ", 12), "", nil},
		{"/Filter[/ASCII85Decode/AHx]", times("z", 400), "", nil},
		{"/Filter[/CCITTFaxDecode/AHx]/DecodeParms[<</K -1/Columns 8/BlackIs1 true>>]", times("\xff", 200), "", nil},
		{"/Filter[/CCITTFaxDecode/AHx]/DecodeParms[<</K -1/Columns 8/Rows 1500/BlackIs1 true>>]", times("\xff", 200), "", nil},
		{image + "/Filter/CCITTFaxDecode/DecodeParms<</K -1/Columns 100>>", times("\xff", 13), "", nil},
		{image + "/Filter/RunLengthDecode", times("\x81 ", 12), "", nil},
		{"/Width 8/Height 8/Filter[/JBIG2Decode/AHx]", jbig2Page(8, "\x04") + long(2) + "\x26\x00\x01" + long(18, 1<<16, 256, 0, 0) + "\x00\x01", "", nil},
		{image + "/Filter/JBIG2Decode", jbig2Page(8, "\x00"), "", nil},
		{sharing, jbig2Page(8, "\x00"), streamOf("", symbol), nil},
		{sharing, jbig2Page(8, "\x00"), streamOf("/Filter/FlateDecode", pack(long(0)+"\x3e\x00\x00"+long(1500)+times(" ", 1500))), ErrTooLarge},
		{"/Filter[/FlateDecode/JPXDecode]", pack(blankJPX(8, 8, 8) + times(" ", 1500)), "", nil},
		{"/Filter/JPXDecode", blankJPX(1400, 700, 1400), "", nil},
		{"/Filter/JPXDecode", blankJPX(1<<16, 100, 1<<16) + times(" ", 30000), "", nil},
		{colored, palette + box("jp2c", blankJPX(1024, 600, 1024)+times(" ", 3000)), "", nil},
		{colored, palette + box("jp2c", blankJPX(270000, 1, 270000)+times(" ", 35000)), "", nil},
	} {
		src := document("<</Type/Catalog/Pages 2 0 R>>", "<</Type/Pages/Kids[3 0 R]/Count 1/MediaBox[0 0 9 9]>>",
			"<</Type/Page/Parent 2 0 R/Resources<</XObject<</I 4 0 R>>>>>>", streamOf(c.dict, c.data), c.shared)
		if _, r, err := Append(nil, src, Options{MaxStream: low}); err != c.err || err == nil && r.Unconverted != 1 {
			t.Errorf("%s, low limit: %+v, %v", c.dict, r, err)
		}
		if _, r, err := Append(nil, src, Options{MaxStream: high}); err != nil || r.Unconverted != 0 {
			t.Errorf("%s, high limit: %+v, %v", c.dict, r, err)
		}
		// Between the two it has to ask for more, for all large streams to share the high one. LZW
		// data goes through in pieces, and JPEG 2000 images take another way.
		d := newDoc(src, high)
		if err := d.load(""); err != nil {
			t.Fatal(err)
		}
		v := d.object(4)
		j := &job{d: d, v: v, raw: []byte(c.data), chain: d.filters(v)}
		if last := j.chain.f[j.chain.n-1].id; last != filterLZW && last != filterJPX && j.try(new(scratch), nil, low) {
			t.Errorf("%s takes more than it was given", c.dict)
		}
	}

	tree := []string{"<</Type/Catalog/Pages 2 0 R>>", "<</Type/Pages/Kids[3 0 R]/Count 1/MediaBox[0 0 9 9]>>"}
	// Contents that are only read to find out how they end, one of them and all together.
	for _, contents := range []string{"5 0 R", "[" + times("6 0 R ", 40) + "]"} {
		src := document(append(tree, "<</Type/Page/Parent 2 0 R/Contents "+contents+"/Annots[4 0 R]>>", "<</Subtype/Square/F 4/Rect[0 0 9 9]>>",
			streamOf("/Filter/FlateDecode", pack(times(" ", 1<<17))), streamOf("", times(" ", 900)))...)
		if _, _, err := Append(nil, src, Options{MaxStream: low}); err != nil {
			t.Errorf("contents %s: %v", contents, err)
		}
	}
	// What the document consists of has limits that only the memory shows.
	zeros := pack(times("\x00", 1<<26))
	for dict, limit := range map[string]int{"/Type/XRef/W[1 0 0]/Size 1/Root 1 0 R": high, "/Type/ObjStm/N 1/First 9": low} {
		src := document(append(tree, "<</Type/Page/Parent 2 0 R/Contents 4 0 R>>")...)
		src = fmt.Appendf(src, "4 0 obj\n%s\nendobj\nstartxref\n%d\n%%%%EOF\n", streamOf(dict+"/Filter/FlateDecode", zeros), len(src))
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		Append(nil, src, Options{MaxStream: limit})
		runtime.ReadMemStats(&after)
		if n := after.TotalAlloc - before.TotalAlloc; n > 1<<26 {
			t.Errorf("%s: %d MB", dict, n>>20)
		}
	}
}

// patience is how long a test waits for what should take a fraction of a second.
var patience = 5 * time.Second

// TestTooLarge has small documents that take a lot of memory, time, or space in the result,
// because much of them unpacks to more, or leads to the same thing over and over.
func TestTooLarge(t *testing.T) {
	times := strings.Repeat
	list := func(first, n int) string {
		s := "["
		for i := range n {
			s += fmt.Sprintf("%d 0 R ", first+i)
		}
		return s + "]"
	}
	named := func(first, n int) string {
		s := "<<"
		for i := range n {
			s += fmt.Sprintf("/N%d %d 0 R", i, first+i)
		}
		return s + ">>"
	}
	tree := []string{"<</Type/Catalog/Pages 2 0 R>>", "<</Type/Pages/Count 60/Kids" + list(3, 60) + ">>"}
	pages := func(catalog, page string, others ...string) []byte { // others have the numbers from 100 on
		return document(slices.Concat([]string{tree[0][:len(tree[0])-2] + catalog + ">>", tree[1]},
			slices.Repeat([]string{"<</Type/Page" + page + ">>"}, 60), slices.Repeat([]string{"null"}, 37), others)...)
	}

	nested := []string{streamOf("", times("n", 1<<16))}
	for n, head := 1<<16, "<</Length 65536>>\nstream\n"; len(nested) < 800; nested = append(nested, head) {
		n += len("\nendobj\n100 0 obj\n" + head)
		head = fmt.Sprintf("<</Length %d>>\nstream\n", n)
	}
	slices.Reverse(nested)

	// A document with everything but the catalog in object streams, from number 100 on, and
	// with a gap in front of each object.
	inStreams := func(gap int, objects ...string) []byte {
		b := []byte("%PDF-1.7\n1 0 obj" + tree[0] + "endobj trailer<</Root 1 0 R>>")
		for i, o := range objects {
			b = fmt.Appendf(b, "\n%d 0 obj\n%s\nendobj\n", 100+i, streamOf(fmt.Sprintf("/Type/ObjStm/N 1/First %d/Filter/FlateDecode", 5+gap), pack(fmt.Sprintf("%2d 0 %s%s", 2+i, times(" ", gap), o))))
		}
		return b
	}

	// A table that has the 4000 members of an object stream at places where they are not.
	var members, table []byte
	entry := func(kind, at, index int) {
		table = binary.BigEndian.AppendUint64(table, uint64(kind)<<56|uint64(at)<<24|uint64(index))
	}
	entry(0, 0, 0)
	head, refs := "", ""
	for i := range 4000 {
		head += fmt.Sprintf("%d %d ", 4+i, 2*i)
		refs += fmt.Sprintf("/G %d 0 R", 4+i)
	}
	for i, o := range []string{tree[0], "<</Type/Pages/Kids[" + times("<<>>", 60) + "]/Resources<</ExtGState<<" + refs + ">>>>>>",
		streamOf(fmt.Sprintf("/Type/ObjStm/N 4000/First %d/Filter/FlateDecode", len(head)), pack(head+times("[]", 4000)))} {
		entry(1, len(members), 0)
		members = fmt.Appendf(members, "%d 0 obj\n%s\nendobj\n", i+1, o)
	}
	for range 4000 {
		entry(2, 3, 1<<24-1)
	}
	members = fmt.Appendf(members, "4004 0 obj\n%s\nendobj\nstartxref\n%d\n%%%%EOF\n",
		streamOf("/Type/XRef/W[1 4 3]/Size 4004/Root 1 0 R/Filter/FlateDecode", pack(string(table))), len(members))

	// Tables that hardly say anything, each behind the one before.
	tables := pages("", "")
	at := bytes.LastIndex(tables, []byte("xref\n0 "))
	for i, blank := 0, pack(times("\x00", 1<<20)); i < 60; i++ {
		prev := at
		at = len(tables)
		tables = fmt.Appendf(tables, "%d 0 obj\n%s\nendobj\n", 100+i,
			streamOf(fmt.Sprintf("/Type/XRef/W[1 4 3]/Index[0 1]/Size 1/Root 1 0 R/Prev %d/Filter/FlateDecode", prev), blank))
	}
	tables = fmt.Appendf(tables, "startxref\n%d\n%%%%EOF\n", at)

	var images, symbols []string // each with a dictionary of its own
	for i := range 60 {
		images = append(images, streamOf(fmt.Sprintf("/Filter/JBIG2Decode/DecodeParms<</JBIG2Globals %d 0 R>>", 161+i), "x"))
		symbols = append(symbols, streamOf("", symbol))
	}
	// 1024 x 1024 white pixels, with one of the template away from its usual place
	white := unhex("000000003000010000001300000400000004000000000000000000000000" +
		"0000000126000100000023000004000000040000000000000000000000" + "04fffdff02fefefeac01ff7fff7fffffac")

	// the same region for images to share
	shared := streamOf("", "\x00\x00\x00\x01\x24\x00\x00"+white[37:])
	blank := streamOf("/Subtype/Image/Filter/JPXDecode", blankJPX(1400, 700, 1400))
	fax := func(k string) string { // a million rows without any data
		return streamOf("/Width 8/Height 1000000/BitsPerComponent 1/Filter/CCITTFaxDecode/DecodeParms<</Columns 8/K "+k+">>", "x")
	}
	// Six blank rows and two more, over and over, with a fault behind each thousand bytes: any
	// place in it could be where the data goes on.
	search := streamOf("/Filter[/FlateDecode/CCITTFaxDecode]/DecodeParms[null<</K -1/Columns 8/Rows 60000>>]",
		pack(times(times(unhex("fcc71fe638ff31c7f98e3fcc71fe638ff31c7f98e3"), 50)+"\x00\x00", 60)))
	// JPEG 2000 images, packed
	jpx := func(n int, image string) []byte {
		image = streamOf("/Subtype/Image/Filter[/FlateDecode/JPXDecode]", pack(image))
		return pages("", "/Resources<</XObject 100 0 R>>", append([]string{named(101, n)}, slices.Repeat([]string{image}, n)...)...)
	}
	part := func(tile int, packets string) string {
		return "\xff\x90\x00\x0a" + string([]byte{byte(tile >> 8), byte(tile)}) + long(uint32(14+len(packets))) + "\x00\x01\xff\x93" + packets
	}
	tiles := ""
	for i := range 256 {
		tiles += part(i, "\x00")
	}
	// a thousand progressions: one that has no resolution, and one that goes by position
	const none, position = "\x01\x00\xff\xff\x01\x01\x00", "\x00\x00\x00\x01\x01\x01\x03"
	progressions := func(p string) string { return "\xff\x5f\x1b\x5a" + times(p, 1000) }
	// 63 components of 15 bits, and one of 16
	deep := strings.Replace(blankJPX(8, 8, 8), "\x00\x29\x00\x00", "\x00\xe6\x00\x00", 1)
	deep = strings.Replace(deep, "\x00\x01\x07\x01\x01", "\x00\x40"+times("\x0e\x01\x01", 63)+"\x0f\x01\x01", 1)
	deep = streamOf("/Subtype/Image/ColorSpace 101 0 R/Filter[/FlateDecode/JPXDecode]", pack(deep))
	// what a precinct with one code-block has, whose 30 bit planes take ten bytes
	const planes = "\xdf\xfb\x30\x28\x14\x00\x5c\xaf\xff\x7f\xe9\x89\x60\x8f"
	hex := streamOf("/Filter[/CCITTFaxDecode/ASCIIHexDecode]/DecodeParms[<</K -1/Columns 8/Rows 1000000>>null]", "x")
	const annots, layers = "/Annots[100 0 R]", "/OCProperties<</OCGs[100 0 R]/D<</OFF[100 0 R]>>>>"
	const layer, shape = "<</Type/OCG/Name(n)>>", "/F 4/Rect[0 0 9 9]>>"
	// a field whose appearance is read to see whether it shows the value
	const value, valued = "/AcroForm<</NeedAppearances true>>", "<</Subtype/Widget/FT/Tx/V(v)/AP<</N 101 0 R>>" + shape
	var comments []string // each in another font
	for i := range 10 {
		comments = append(comments, fmt.Sprintf("<</Subtype/FreeText/DA(/N%d 9 Tf)/Contents(t)", i)+shape)
	}
	// With a megabyte that nobody needs, a document may decode more than it may keep.
	padded := func(b []byte) []byte { return append(b, "\n%"+times("x", 1<<20)...) }
	// 60 images of a few bytes, with a quarter of a megabyte behind each that packs well
	trailing := func(filter, entries, start string) []byte {
		image := streamOf("/Subtype/Image/Filter[/FlateDecode"+filter+"]"+entries, pack(start+times("x", 1<<18)))
		return pages("", "/Resources<</XObject 100 0 R>>", append([]string{named(101, 60)}, slices.Repeat([]string{image}, 60)...)...)
	}
	// widgets below 25600 fields, each under 32 of them
	widgets, fields := "", make([]string, 25600)
	for i := range fields {
		fields[i] = fmt.Sprintf("<</Parent %d 0 R>>", 4+i)
		if i%32 == 0 {
			widgets += fmt.Sprintf("<</Subtype/Widget/Parent %d 0 R", 3+i) + shape
		}
	}
	// 60 pages with one annotation that leads to a value of 128 kB
	const most = 1 << 17
	lead := func(entry, value string) []byte {
		return inStreams(0, "<</Type/Pages/Kids["+times("<</Annots[3 0 R]>>", 60)+"]>>", "<<"+entry+" 4 0 R"+shape, value)
	}
	// the same with 60 tables, each with another besides that starts where behind does
	beside := func(behind string) []byte {
		b := pages("", "")
		at, prev := len(b), bytes.LastIndex(b, []byte("xref\n0 "))
		b = append(b, behind...)
		for range 60 {
			next := len(b)
			b = fmt.Appendf(b, "xref\n0 0\ntrailer<</Root 1 0 R/XRefStm %d/Prev %d>>\n", at, prev)
			prev = next
		}
		return fmt.Appendf(b, "startxref\n%d\n%%%%EOF\n", prev)
	}
	// 1500 streams without a length and 1500 without an end, whose contents take turns
	turns := "["
	for i := range 1500 {
		turns += fmt.Sprintf("%d 0 R %d 0 R ", 101+i, 1601+i)
	}
	endless := slices.Concat([]string{turns + "]"}, slices.Repeat([]string{"<<>>stream\nn\nendstream"}, 1500), slices.Repeat([]string{"<<>>stream\nn"}, 1500))
	// a reference to a reference, and so on
	chain := []string{"[" + times("102 0 R ", 100) + "]"}
	for i := range 30 {
		chain = append(chain, fmt.Sprintf("%d 0 R", 103+i))
	}
	// a megabyte in which an object has a comment in its header
	commented := pages("", "/Annots 101 0 R", "    <</Subtype/Square/F 2>>", "["+times("100 0 R ", 40)+"]", "("+times("x", 1<<20)+")")
	commented = bytes.Replace(commented, []byte("\n100 0 obj\n    "), []byte("\n100 %\n0 obj\n  "), 1)
	for what, src := range map[string][]byte{
		"contents":       pages("", "/Contents 101 0 R", streamOf("", "n"), "["+times("100 0 R ", 20000)+"]"),
		"nested streams": pages("", "/Contents 100 0 R", append([]string{list(101, 800)}, nested...)...),
		"what damaged images share": pages("", "/Contents 100 0 R", append([]string{list(102, 200), streamOf("/Filter/FlateDecode", pack(times("s", 1<<16)))},
			slices.Repeat([]string{streamOf("/Filter/JBIG2Decode/DecodeParms<</JBIG2Globals 101 0 R>>", "x")}, 200)...)...),
		"parameters": pages("", "/Contents 100 0 R", append([]string{list(102, 200), "<<" + times("/P 1", 10000) + ">>"},
			slices.Repeat([]string{streamOf("/Filter/What/DecodeParms 101 0 R", "x")}, 200)...)...),
		"symbols":                               pages("", "/Contents 100 0 R", slices.Concat([]string{list(101, 60)}, images, symbols)...),
		"pixels one at a time":                  pages("", "/Contents 100 0 R", append([]string{list(101, 60)}, slices.Repeat([]string{streamOf("/Filter/JBIG2Decode", white)}, 60)...)...),
		"shared pixels one at a time":           pages("", "/Contents 100 0 R", slices.Concat([]string{list(101, 60)}, images, slices.Repeat([]string{shared}, 8))...),
		"blank images":                          pages("", "/Resources<</XObject 100 0 R>>", append([]string{named(101, 300)}, slices.Repeat([]string{blank}, 300)...)...),
		"blank fax rows":                        pages("", "/Contents 100 0 R", append([]string{list(101, 60)}, slices.Repeat([]string{fax("-1")}, 60)...)...),
		"blank fax rows, group 3":               pages("", "/Contents 100 0 R", append([]string{list(101, 60)}, slices.Repeat([]string{fax("4")}, 60)...)...),
		"blank fax rows for another filter":     pages("", "/Contents 100 0 R", append([]string{list(101, 30)}, slices.Repeat([]string{hex}, 30)...)...),
		"what follows Flate data":               trailing("/FlateDecode/ASCIIHexDecode", "", pack(">")),
		"what follows fax data":                 trailing("/CCITTFaxDecode", "/DecodeParms[null<</K -1/Columns 8/Rows 8>>]", "\xff"),
		"what follows JBIG2 data":               trailing("/JBIG2Decode", "", jbig2Page(8, "\x00")),
		"what follows JPEG 2000 data":           trailing("/JPXDecode", "", blankJPX(8, 8, 8)),
		"photographs that unpack":               trailing("/DCTDecode", "", ""),
		"fax data that is searched for a start": pages("", "/Contents 100 0 R", search),
		"precincts without data":                jpx(60, codestream(256, 256, 256, "\x00\x0d\x01\x00\x00\x01\x00\x00\x04\x04\x00\x01\x00", part(0, "\x00"))),
		"precincts by position":                 jpx(60, codestream(16, 16, 16, "\x00\x0d\x01\x00\x00\x01\x00\x00\x04\x04\x00\x01\x00", progressions(position)+part(0, times("\x00", 256)))),
		"progressions":                          jpx(60, codestream(16, 16, 1, "\x00\x0c\x00\x00\xff\xff\x00\x00\x04\x04\x00\x01", progressions(none)+tiles)),
		"code-blocks without data":              jpx(60, codestream(1<<18, 1, 1<<18, "\x00\x0c\x00\x00\x00\x01\x00\x00\x00\x00\x00\x01", part(0, "\x00"))),
		"code-blocks in many layers":            jpx(20, codestream(256, 256, 256, "\x00\x0c\x00\x00\x01\xf4\x00\x00\x00\x00\x00\x01", part(0, times("\x80", 500)))),
		"bit planes":                            jpx(20, codestream(512, 512, 512, "\x00\x0d\x01\x00\x00\x01\x00\x00\x04\x04\x00\x01\x66", part(0, times(planes, 64)))),
		"tables for samples": pages("", "/Resources<</XObject 100 0 R>>", append([]string{named(102, 60), "[/DeviceN[" + times("/A", 64) + "]/DeviceGray 1 0 R]"},
			slices.Repeat([]string{deep}, 60)...)...),
		"what filters leave nothing of": pages("", "/Contents 100 0 R", append([]string{list(101, 100)},
			slices.Repeat([]string{streamOf("/Filter[/FlateDecode/FlateDecode/ASCIIHexDecode]", pack(pack(times(" ", 1<<20))))}, 100)...)...),
		"what the encoder leaves nothing of": pages("", "/Contents 100 0 R", append([]string{list(101, 80)},
			slices.Repeat([]string{streamOf("/Filter[/FlateDecode/RunLengthDecode]", pack(times("\x81n", 8000)))}, 80)...)...),
		"a large object stream":       padded(inStreams(22<<20, "<</Type/Pages/Kids["+times("<<>>", 60)+"]>>")),
		"object streams":              inStreams(1<<20, append([]string{tree[1]}, slices.Repeat([]string{"<</Type/Page>>"}, 60)...)...),
		"object streams that stay":    padded(inStreams(1<<19, append([]string{tree[1]}, slices.Repeat([]string{"<</Type/Page>>"}, 60)...)...)),
		"misplaced members":           members,
		"tables":                      tables,
		"nodes":                       inStreams(0, "<</Type/Pages/Kids["+times("<<>>", 60)+times("<</Kids[]>>", 5000)+"]>>"),
		"pages":                       inStreams(0, "<</Type/Pages/Kids["+times("<<>>", 5000)+"]>>"),
		"missing nodes":               padded(inStreams(0, "<</Type/Pages/Kids["+times("<<>>", 60)+times("9 0 R ", 210000)+"]>>")),
		"hidden annotations":          pages("", "/Annots 101 0 R", "<</Subtype/Square/F 2>>", "["+times("100 0 R ", 200)+"]"),
		"empty annotations":           pages("", "/Annots 101 0 R", "<</Subtype/Line"+shape, "["+times("100 0 R ", 15)+"]"),
		"a long name":                 lead("/Subtype", "/"+times("x", most)),
		"a long number":               lead("/Subtype/Square/F", "-"+times("0", most)+"4"),
		"a long text":                 lead("/Subtype/FreeText/DA", "("+times(" ", most)+")"),
		"a long hexadecimal text":     lead("/Subtype/FreeText/DA", "<"+times(" ", most)+">"),
		"a long array":                lead("/Subtype/Square/C", "["+times(" ", most)+"]"),
		"a long dictionary":           lead("/Subtype/Square/BS", "<<"+times(" ", most)+">>"),
		"a long list of names":        pages("", annots+"/Resources<</XObject 101 0 R>>", "<</Subtype/Square"+shape, "<<"+times(" ", most)+">>"),
		"what comes before an object": pages("", annots, times(" ", most)+"<</Subtype/Line"+shape),
		"what comes before a member":  lead("/Subtype/Line/BS", times(" ", most)+"<<>>"),
		"a header with a comment":     commented,
		"space behind a number":       lead("/Subtype/Square/F", "4"+times(" ", most)+"x"),
		"space before data":           pages(value, annots, valued, "<</BBox[0 0 9 9]/Length 1>>stream"+times(" ", most)+"\nn\nendstream"),
		"space behind data":           pages(value, annots, valued, "<</BBox[0 0 9 9]/Length 1>>stream\nn"+times(" ", most)+"endstream"),
		"space that pages inherit":    inStreams(0, "<</Type/Pages/Kids[<</Resources<<"+times(" ", most)+">>/Kids["+times("<<>>", 60)+"]>>]>>"),
		"space in parameters": pages("", "/Contents 100 0 R", append([]string{list(102, 60), "<<" + times(" ", most) + ">>"},
			slices.Repeat([]string{streamOf("/Filter/FlateDecode/DecodeParms 101 0 R", pack("n"))}, 60)...)...),
		"space in front of a table":       beside(times(" ", most)),
		"a table that many share":         beside("999 0 obj<</Type/XRef/W[1 1 1]/Size 1/Length 3" + times(" ", most) + ">>stream\nabc\nendstream endobj\n"),
		"contents with a long dictionary": pages("", "/Contents 100 0 R", "<<"+times(" ", most)+">>stream\nn\nendstream"),
		"streams without an end":          pages("", "/Contents 100 0 R", endless...),
		"references to references":        pages("", annots, append([]string{"<</Subtype/Square/C 101 0 R" + shape}, chain...)...),
		"what is no content":              pages("", annots+"/Contents 101 0 R", "<</Subtype/Square"+shape, "["+times("102 0 R ", 100)+"]", "<<>>"),
		"items of a list box":             pages("", annots, "<</Subtype/Widget/FT/Ch/DA(/Helv .01 Tf)/Opt 101 0 R"+shape, "["+times("(a)", 60)+"]"),
		"a text that has to fit":          lead("/Subtype/Widget/FT/Tx/Ff 4096/DA(/Helv 0 Tf)/V", "("+times("w ", 2500)+")"),
		"fonts of an appearance": pages(value, annots, valued,
			streamOf("/Subtype/Form/BBox[0 0 9 9]", times("/F 1 Tf ", 100))),
		"look-ups": pages("", annots, "<</Subtype/Line/X("+times("x", 40000)+")"+shape),
		"fields":   document(append([]string{tree[0], "<</Type/Pages/Kids[" + times("<<>>", 59) + "<</Annots[" + widgets + "]>>]>>"}, fields...)...),
		"options":  pages("", annots, "<</Subtype/Widget/FT/Ch/Opt["+times("101 0 R ", 100)+"]"+shape, "("+times("t", 1000)+")"),
		"appearances": pages(value, annots, valued,
			streamOf("/Subtype/Form/BBox[0 0 9 9]/Filter/FlateDecode", pack(times(" ", 1<<18)))),
		"codes of a font": pages("/AcroForm<</DR<</Font<</F 101 0 R>>>>>>", annots, "<</Subtype/FreeText/DA(/F 9 Tf)/Contents(t)"+shape,
			"<</Subtype/Type0/Encoding/Identity-H/ToUnicode 102 0 R>>", streamOf("", times("1 beginbfrange <0000><0fff><0100> endbfrange ", 240))),
		"codes of many fonts": padded(pages("/AcroForm<</DR<</Font "+named(110, 10)+">>>>", "/Annots"+list(100, 10), slices.Concat(comments,
			slices.Repeat([]string{"<</Subtype/Type0/Encoding/Identity-H/ToUnicode 120 0 R>>"}, 10), []string{streamOf("", "1 beginbfrange <0000><ffff><0100> endbfrange")})...)),
		"layers":            pages(layers, "/Resources 101 0 R", layer, "<</Properties<<"+times("/P 100 0 R", 600)+">>>>"),
		"layers of a layer": pages(layers, "/Resources 101 0 R", layer, "<</Properties<<"+times("/P 102 0 R", 60)+">>>>", "<</Type/OCMD/OCGs 103 0 R>>", "["+times("1 0 R ", 150)+"]"),
		"usage of layers": pages("/OCProperties<</OCGs[]/D<</AS 100 0 R>>>>", "", "["+times("101 0 R ", 400)+"]",
			"<</Event/Print/Category["+times("/P", 10)+"]/OCGs["+times("9 0 R ", 20)+"]>>"),
		"expressions": pages(layers, "/Resources 101 0 R", layer, "<</Properties<<"+times("/P 102 0 R", 5)+">>>>", "<</Type/OCMD/VE 103 0 R>>", "[/And 1 0 R 103 0 R 103 0 R]"),
	} {
		if _, r, err := Append(nil, src, Options{}); err != nil || r.Pages < 60 {
			t.Errorf("%s: %+v, %v", what, r, err)
		}
		if _, r, err := Append(nil, src, Options{MaxStream: 1 << 20}); err != ErrTooLarge {
			t.Errorf("%s, %d bytes: %+v, %v", what, len(src), r, err)
		}
	}
	// Much memory must not go into something before that turns out to be too much.
	one := func(page string, others ...string) []byte {
		return inStreams(0, append([]string{"<</Type/Pages/Kids[<<" + page + ">>]>>"}, others...)...)
	}
	single := func(page string, others ...string) []byte {
		return document(append([]string{"<</Type/Catalog/Pages 2 0 R>>", "<</Type/Pages/Kids[3 0 R]>>", "<</Parent 2 0 R" + page + ">>"}, others...)...)
	}
	const states = "/Resources<</ExtGState 3 0 R>>"
	many := ""
	for i := range 500 {
		many += fmt.Sprintf("/P%d 101 0 R", i)
	}
	distinct := []byte("[")
	for i := range 1 << 20 {
		distinct = fmt.Appendf(distinct, "(%d)", i)
	}
	for what, c := range map[string]struct {
		src []byte
		max int
	}{
		"numbers":               {one("/Annots[3 0 R]", "<</Subtype/PolyLine/Vertices 4 0 R"+shape, "["+times("0 ", 4<<20)+"]"), 0},
		"lines of a text":       {one("/Annots[3 0 R]", "<</Subtype/Widget/FT/Tx/Ff 4096/DA(/Helv .001 Tf)/V 4 0 R"+shape, "("+times("\n", 4<<20)+")"), 0},
		"a stamp":               {one("/Annots[3 0 R]", "<</Subtype/Stamp/Name 4 0 R"+shape, "/"+times("x", 8<<20)), 0},
		"options":               {one("/Annots[3 0 R]", "<</Subtype/Widget/FT/Ch/Opt 4 0 R"+shape, "["+times("(a)", 3<<20)+"]"), 0},
		"numbers of options":    {one("/Annots[3 0 R]", "<</Subtype/Widget/FT/Ch/V(a)/Opt[(a)]/I 4 0 R"+shape, "["+times("0 ", 4<<20)+"]"), 0},
		"references":            {one(states, "<</A["+times("9 0 R ", 2<<20)+"]>>"), 16 << 20},
		"what is no value":      {one(states, "<</A["+times("x ", 6<<20)+"]>>"), 16 << 20},
		"corners":               {pages("", annots, "<</Subtype/Squiggly/QuadPoints["+times("0 1 500 1 0 0 500 0 ", 2000)+"]"+shape), 1 << 20},
		"a long name for forms": {single("/Annots["+times("4 0 R ", 3000)+"]/Resources<</XObject<</Flat"+times("_", 1e5)+" 5 0 R>>>>", "<</Subtype/Stamp/AP<</N 5 0 R>>"+shape, streamOf("/BBox[0 0 9 9]", "")), 0},
		"names in parameters":   {pages("", "/Contents 100 0 R", streamOf("/Filter/What/DecodeParms<<"+many+">>", "x"), "/"+times("x", 1e5)), 1 << 20},
		"text of a stream":      {single("/Annots[4 0 R]", "<</Subtype/Widget/FT/Tx/Ff 4096/DA(/Helv .001 Tf)/V 5 0 R"+shape, streamOf("/Filter/FlateDecode", pack(times("\n", 4<<20)))), 8 << 20},
		"chosen options":        {one("/Annots[3 0 R]", "<</Subtype/Widget/FT/Ch/V 4 0 R"+shape, string(distinct)+"]"), 0},
		"a text for many codes": {pages("/AcroForm<</DR<</Font<</F 101 0 R>>>>>>", annots, "<</Subtype/FreeText/DA(/F 9 Tf)/Contents(t)"+shape,
			"<</Subtype/Type0/Encoding/Identity-H/ToUnicode 102 0 R>>", streamOf("", "1 beginbfrange <0000><ffff><"+times("0020", 1<<16)+"> endbfrange")), 0},
		"text that is shown": {pages("/AcroForm<</NeedAppearances true>>", annots, "<</Subtype/Widget/FT/Tx/V(v)/AP<</N 101 0 R>>"+shape,
			streamOf("/Subtype/Form/BBox[0 0 9 9]/Filter/FlateDecode", pack("/Helv 9 Tf("+times("x", 8<<20)+")Tj"))), 0},
	} {
		var before, after runtime.MemStats
		runtime.GC() // twice, so that no buffer is left from the last one
		runtime.GC()
		runtime.ReadMemStats(&before)
		_, _, err := Append(nil, c.src, Options{MaxStream: c.max})
		runtime.ReadMemStats(&after)
		// The largest take 62 MB, 70 with the race detector, and each at least 97 without its limit.
		if n := after.TotalAlloc - before.TotalAlloc; n > 80<<20 {
			t.Errorf("%s: %d MB, %v", what, n>>20, err)
		}
	}
	// Wherever a document is when it reaches the limit, that is an error.
	src := pages("", annots+"/Resources<</XObject<</I 101 0 R>>>>", "<</Subtype/Line/X("+times("x", 20000)+")"+shape,
		streamOf("/Subtype/Image/Width 999/Height 999/Filter/JBIG2Decode/X("+times("x", 40000)+")", "x"))
	for limit, err := 1, ErrTooLarge; err != nil; limit += 50000 {
		if _, _, err = Append(nil, src, Options{MaxStream: limit}); err != nil && err != ErrTooLarge {
			t.Fatalf("limit %d: %v", limit, err)
		}
	}
	// The limit for a stream is not for those that hold the objects of the document.
	src = padded(inStreams(0, "<</Type/Pages/Kids["+times(" ", 3000)+"<<>><<>>]>>"))
	if _, r, err := Append(nil, src, Options{MaxStream: 1000}); err != nil || r.Pages != 2 {
		t.Errorf("a large object stream: %+v, %v", r, err)
	}
	// A palette for more colors than an image can have does not get into the result.
	src = pages("", "/Resources<</XObject<</I 100 0 R>>>>", streamOf("/Subtype/Image/ColorSpace[/DeviceN["+times("/A", 10000)+"]/DeviceGray 1 0 R]/Filter/JPXDecode",
		box("jp2h", box("pclr", "\x01\x00\x01\x07"+times("\x00", 256))+box("cmap", times("\x00\x00\x01\x00", 10000)))+box("jp2c", blankJPX(8, 8, 8))))
	if _, r, err := Append(nil, src, Options{MaxStream: 1 << 20}); err != nil || r.Unconverted != 0 {
		t.Errorf("a palette for many colors: %+v, %v", r, err)
	}
	// What several goroutines ask for at once counts once.
	fonts := []string{streamOf("", times("x", 1<<21)), streamOf("", times("1 beginbfrange <0000><ffff><0100> endbfrange ", 15))}
	fonts = append(fonts, slices.Repeat([]string{"<</Subtype/Type0/Encoding/Identity-H/ToUnicode 101 0 R>>"}, 4)...)
	for i := range 4 {
		fonts = append(fonts, fmt.Sprintf("<</Subtype/FreeText/DA(/F%d 9 Tf)/Contents(t)", i)+shape)
	}
	src = pages("/AcroForm<</DR<</Font<</F0 102 0 R/F1 103 0 R/F2 104 0 R/F3 105 0 R>>>>>>", "/Annots"+list(106, 4), fonts...)
	for range 10 {
		if _, r, err := Append(nil, src, Options{MaxStream: 1 << 20, Workers: 4}); err != nil {
			t.Errorf("fonts that many pages share: %+v, %v", r, err)
		}
	}
}

// TestUnclosed has documents whose every object has something that nothing closes. It ends with
// its object then, or else each could hide all that follow, which takes long to go through.
func TestUnclosed(t *testing.T) {
	const n = 1000
	for _, open := range []string{"/T(x", "/T((x)", "/T<41", "%x", "/T[(x", "/T<</T[", "/T[1 2"} {
		for _, end := range []string{"endobj ", "\nendobj\n", " ", "\n"} {
			want, kids, all, members := "", "", "", ""
			var places []string
			for i := range n {
				kids += fmt.Sprintf("%d 0 R ", 3+i)
				page := fmt.Sprintf("<</Type/Page/MediaBox[0 0 %d 9]%s", 1+i, open)
				all += fmt.Sprintf("%d 0 obj%s%s", 3+i, page, end)
				places = append(places, fmt.Sprintf("%d %d ", 3+i, len(members)))
				members += page + " "
				want += fmt.Sprint(" ", 1+i)
			}
			ordered := strings.Join(places, "")
			slices.SortFunc(places, func(a, b string) int {
				return cmp.Compare(crc32.ChecksumIEEE([]byte(a)), crc32.ChecksumIEEE([]byte(b)))
			})
			stream := func(places string) string {
				return "9999 0 obj" + streamOf(fmt.Sprintf("/Type/ObjStm/N %d/First %d", n, len(places)), places+members)
			}
			for what, c := range map[string]struct {
				objects string
				max     int
			}{
				"objects":              {all, 1 << 20},
				"members":              {stream(ordered), 8 << 20},
				"members in any order": {stream(strings.Join(places, "")), 8 << 20},
			} {
				src := "%PDF-1.7\n1 0 obj<</Type/Catalog/Pages 2 0 R>>endobj\n2 0 obj<</Type/Pages/Kids[" + kids + "]>>endobj\n" +
					c.objects + strings.Repeat(" ", 1<<13) + "trailer<</Root 1 0 R>>"
				out, _, err := Append(nil, []byte(src), Options{MaxStream: c.max})
				if err != nil {
					t.Errorf("%s, %q, %q: %v", what, open, end, err)
					continue
				}
				if got := widths(contents(t, out)); got != want {
					t.Errorf("%s, %q, %q: got pages%.100s", what, open, end, got)
				}
			}
		}
	}
}

// TestProportion has a megabyte of what could be read from each place to the end, or to
// something that is far away, before it is known not to matter.
func TestProportion(t *testing.T) {
	var refs []byte
	for i := range 20000 {
		refs = fmt.Appendf(refs, "%d 0 R ", 4+i)
	}
	endless := document(append([]string{"<</Type/Catalog/Pages 2 0 R>>", "<</Type/Pages/Kids[3 0 R]>>", "<</Contents[" + string(refs) + "]>>"},
		slices.Repeat([]string{"<<>>stream\nq Q"}, 20000)...)...)
	document := func(content, rest string) []byte {
		return []byte("%PDF-1.7\n1 0 obj<</Type/Catalog/Pages 2 0 R>>endobj\n2 0 obj<</Type/Pages/Kids[3 0 R]>>endobj\n" +
			"3 0 obj<</Type/Page/MediaBox[0 0 9 9]/Contents[4 0 R 4 0 R]/Annots[<</Subtype/Square/F 4/Rect[0 0 9 9]>>]>>endobj\n4 0 obj" + streamOf("", content) + "endobj\n" + rest + "\ntrailer<</Root 1 0 R>>")
	}
	fill := func(s string) string { return strings.Repeat(s, 1<<20/len(s)) }
	for what, src := range map[string][]byte{
		"objects in comments":     document("", fill("%5 0 obj \n")),
		"streams in comments":     document("", fill("%5 0 obj<<>>\n")),
		"trailers in one comment": document("", fill("trailer%")),
		"streams without an end":  document("", fill("5 0 obj<<>>stream\n")),
		"contents without an end": endless,
		"images without an end":   document(fill("xEI BI ID "), ""),
	} {
		start := time.Now()
		if _, r, err := Append(nil, src, Options{}); err != nil || r.Pages != 1 || time.Since(start) > patience {
			t.Errorf("%s: %+v, %v after %v", what, r, err, time.Since(start))
		}
	}
}

// TestLoops makes each reference of a document lead to each object in turn. Flattening has to
// come to an end whatever contains itself then.
func TestLoops(t *testing.T) {
	objects := []string{
		"<</Type/Catalog/Pages 2 0 R/OutputIntents[<</S/X/DestOutputProfile 9 0 R>>]/AcroForm<</DR 4 0 R/DA(/F 9 Tf)>>" +
			"/OCProperties<</OCGs[10 0 R]/D<</OFF[10 0 R]/AS[<</Event/Print/Category[/Print]/OCGs[10 0 R]>>]>>>>>>",
		"<</Type/Pages/Kids[3 0 R 3 0 R]/Count 2>>",
		"<</Type/Page/Parent 2 0 R/MediaBox[0 0 9 9]/Resources 4 0 R/Contents[5 0 R 5 0 R]/Annots[6 0 R]>>",
		"<</Font<</F 7 0 R>>/Properties<</P 11 0 R>>/XObject<</X 5 0 R/I 8 0 R>>>>",
		streamOf("/Subtype/Form/BBox[0 0 9 9]/Resources 4 0 R/OC 10 0 R", "/OC/P BDC /X Do EMC"),
		"<</Subtype/Widget/FT/Tx/F 4/V(v)/Rect[0 0 9 9]/Parent 6 0 R/AP<</N<</On 5 0 R>>>>/AS/On>>",
		"<</Type/Font/Subtype/Type0/Encoding/Identity-H/DescendantFonts[7 0 R]/ToUnicode 9 0 R>>",
		streamOf("/Subtype/Image/SMask 8 0 R/Filter/JBIG2Decode/DecodeParms<</JBIG2Globals 9 0 R>>", "x"),
		streamOf("", "x"),
		"<</Type/OCG/Name(n)/Usage<</Print<</PrintState/OFF>>>>>>",
		"<</Type/OCMD/VE 12 0 R>>",
		"[/And 13 0 R 13 0 R 13 0 R 13 0 R]",
		"[/Or 10 0 R]",
	}
	for i, o := range objects {
		for _, at := range regexp.MustCompile("[0-9]+ 0 R").FindAllStringIndex(o, -1) {
			for n := range len(objects) + 1 {
				all := slices.Clone(objects)
				all[i] = fmt.Sprintf("%s%d 0 R%s", o[:at[0]], n, o[at[1]:])
				if _, _, err := Append(nil, document(all...), Options{}); err != nil && err != ErrNoPages {
					t.Errorf("%s: %v", all[i], err)
				}
			}
		}
	}
}

// TestSyntax has values that are not well-formed. Those in the result must be.
func TestSyntax(t *testing.T) {
	src := document("<</Type/Catalog/Pages 2 0 R>>", "<</Type/Pages/Kids[3 0 R]/Count 1/MediaBox[0 0 12611.971653543307 +.5]>>",
		"<</Type/Page/Parent 2 0 R/Resources<</ExtGState<</G<</A<4 1zz4\n2>/B --5/C 1.2.3/D what/E(un\\(bal)/F<41\n4>/G[1 2)3 {} <4x>]/H 5./I<</Bad<</J}/K 7>>>>>>>>")
	check(t, flattened(t, src, Options{}), "<</Type/Page/Parent 2 0 R/MediaBox[0 0 12611.971653543307 0.5]/Resources<</ExtGState<</G<<"+
		"/A<4142>/B -5/C 1.2/E(un\\(bal)/F<41\n4>/G[1 2 3<40>]/H 5./I<</Bad<</K 7>>>>>>>>>>/Contents[]>>\n")
	// No member of an object stream has data, whatever stands behind it.
	src = []byte("%PDF-1.7\n1 0 obj<</Type/Catalog/Pages 2 0 R>>endobj 2 0 obj<</Type/Pages/Kids[<</Contents 4 0 R/Annots[<</Subtype/Square/F 4/Rect[0 0 9 9]>>]>>]>>endobj " +
		"3 0 obj" + streamOf("/Type/ObjStm/N 1/First 4", "4 0 <<>>stream\nn") + "endobj trailer<</Root 1 0 R>>")
	flattened(t, src, Options{})
}

// TestPageTrees looks for the pages of trees that are not sound. Each page has its own width.
func TestPageTrees(t *testing.T) {
	const catalog, noTable = "<</Type/Catalog/Pages 2 0 R>>", "\nstartxref\n0\n%%EOF\n"
	page := func(width int) string { return fmt.Sprintf("<</Type/Page/MediaBox[0 0 %d 9]>>", width) }
	one := []string{"<</Kids[4 0 R]/Count 1>>", "(info)", page(1)}
	short := document(append([]string{catalog}, one...)...)
	long := document("<</Pages 2 0 R>>", "<</Kids[4 0 R 5 0 R]/Count 2>>", "("+strings.Repeat(" ", len(short))+")", page(4), page(5))
	update := "4 0 obj" + page(6) + "endobj\n"
	update += fmt.Sprintf("xref\n4 1\n0000000001 00000 n \ntrailer<</Prev %d/Root 1 0 R>>startxref\n%d\n%%%%EOF\n", bytes.Index(short, []byte("xref")), len(short)+len(update))
	for _, c := range []struct {
		want, tail string // widths, and what follows the document
		objects    []string
	}{
		// A node counts as often as it is named, up to the number of pages and not inside itself.
		{" 4 5 4 5", "", []string{"<</Kids[3 0 R 3 0 R]/Count 4>>", "<</Kids[4 0 R 5 0 R 3 0 R 2 0 R]>>", page(4), page(5)}},
		{" 4 5", "", []string{"<</Kids[3 0 R 3 0 R]/Count 2>>", "<</Kids[4 0 R 5 0 R]>>", page(4), page(5)}},
		// The table does not list a page.
		{" 3 9", "9 0 obj" + page(9) + "endobj", []string{"<</Kids[3 0 R 9 0 R]/Count 2>>", page(3)}},
		// There is no table, and a string has no end.
		{" 3 4", noTable, []string{"<</Kids[3 0 R 4 0 R]/Count 2>>", strings.TrimSuffix(page(3), ">>") + "/T(>>", page(4)}},
		// The data before a page has lost its end.
		{" 3 5", noTable, []string{"<</Kids[3 0 R 5 0 R]/Count 2>>", page(3), "<</Filter/LZWDecode/Length 7 0 R>>stream\nx", page(5), streamOf("", "x")}},
		// The document was saved over a longer one, whose table is still there.
		{" 1", string(long[len(short):]), one},
		// The last table is wrong, but about a new version of the page.
		{" 6", update, one},
		// The next object cuts off what would be a new version of the page.
		{" 3", "3 0 obj<</MediaBox[0 0 7 9 0 obj<<>>endobj" + noTable, []string{"<</Kids[3 0 R]/Count 1>>", page(3)}},
		// The end of the file does, or what is cut off is newer than what an object stream has.
		{" 3", "3 0 obj" + page(7) + "stream\nx" + noTable, []string{"<</Kids[3 0 R]/Count 1>>", page(3)}},
		{" 8", "9 0 obj" + page(7) + "stream\nx" + noTable, []string{"<</Kids[9 0 R]/Count 1>>", streamOf("/Type/ObjStm/N 1/First 4", "9 0 "+page(8))}},
		// A page has the number of the tree.
		{" 2 3", "2 0 obj" + page(2) + "endobj" + noTable, []string{"<</Kids[3 0 R]/Count 1>>", page(3)}},
	} {
		out := flattened(t, append(document(append([]string{catalog}, c.objects...)...), c.tail...), Options{})
		if got := widths(contents(t, out)); got != c.want {
			t.Errorf("%q: got pages%s, want%s", c.objects, got, c.want)
		}
	}
	// An object has the number of another one, but the table knows better.
	src := document(catalog, "<</Kids[3 0 R 4 0 R]/Count 2>>", page(3), page(4))
	src = bytes.Replace(src, []byte("3 0 obj"), []byte("4 0 obj"), 1)
	if got := widths(contents(t, flattened(t, src, Options{}))); got != " 3 4" {
		t.Errorf("got pages%s with a wrong number", got)
	}
	bomb := []string{catalog}
	for i := range 40 {
		bomb = append(bomb, fmt.Sprintf("<</Kids[%d 0 R %[1]d 0 R]/Count 1099511627776>>", i+3))
	}
	flattened(t, document(append(bomb, page(1))...), Options{})
}

// TestDamagedContents has pages that some programs show nothing of, or something else.
func TestDamagedContents(t *testing.T) {
	for _, c := range []struct{ page, objects, tail, want string }{
		{"/Contents 9 0 R", "()", "9 0 obj" + streamOf("", "seen") + "endobj", "seen"}, // the table does not know it
		{"/Contents[4 0 R 3 0 R]", streamOf("", "seen"), "", "/Contents[4 0 R]"},
		{"/Contents 4 0 R", streamOf("/Filter/FlateDecode/DecodeParms[<</Predictor 12/Columns 3>>]", pack("seen")), "", "<</Filter/FlateDecode>>\nseen"},
		{"/Annots[<</Subtype/Square/F 4/Rect[0 0 9 9]/AP<</N 4 0 R>>>>]", "<</BBox[0 0 9 9]>>", "", "0.5 0.5 8 8 re\nS"},
		{"/Annots[<</Subtype/Square/F 4/Rect[0 0 9 9]>>]/Contents 4 0 R", streamOf("/Filter/FlateDecode", "x\x9c\x00\a\x00\xf8\xff1 w"), "", "<<>>\nq\n1 w\n"},
	} {
		src := document("<</Type/Catalog/Pages 2 0 R>>", "<</Type/Pages/Kids[3 0 R]/Count 1/MediaBox[0 0 9 9]>>", "<</Type/Page"+c.page+">>", c.objects)
		if got := contents(t, flattened(t, append(src, c.tail...), Options{})); !strings.Contains(got, c.want) {
			t.Errorf("%s: got\n%s", c.page, got)
		}
	}
}

// TestEncrypted opens a document that qpdf has encrypted in all the ways it knows.
func TestEncrypted(t *testing.T) {
	plain, err := os.ReadFile("testdata/encrypted/plain.pdf")
	if err != nil {
		t.Fatal(err)
	}
	want := contents(t, flattened(t, plain, Options{}))
	names, _ := filepath.Glob("testdata/encrypted/*-*.pdf")
	if len(names) != 7 {
		t.Fatal(names)
	}
	for _, name := range names {
		src, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		for _, password := range []string{"schlüssel", "owner"} {
			if got := contents(t, flattened(t, src, Options{Password: password})); got != want {
				t.Errorf("%s: got\n%q\nwant\n%q", name, got, want)
			}
		}
		for _, password := range []string{"", "Owner"} {
			if _, err := Bytes(src, Options{Password: password}); err != ErrPassword {
				t.Errorf("%s: opens with %q: %v", name, password, err)
			}
		}
	}
}

// TestFile replaces files. The old one has to stay if that fails, with nothing left beside it.
func TestFile(t *testing.T) {
	name := filepath.Join(t.TempDir(), "a.pdf")
	src := document("<</Type/Catalog/Pages 2 0 R>>", "<</Type/Pages/Kids[3 0 R]/Count 1>>",
		"<</Type/Page/Parent 2 0 R/MediaBox[0 0 9 9]/Contents 4 0 R>>", streamOf("", strings.Repeat("0 0 1 1 re f\n", 3000)))
	for _, c := range []struct {
		src []byte
		err error
	}{{src, nil}, {src[:9], ErrNotPDF}} {
		if err := os.WriteFile(name, c.src, 0o600); err != nil {
			t.Fatal(err)
		}
		want := c.src
		if c.err == nil {
			want = flattened(t, c.src, Options{})
		}
		if _, err := File(name, name, Options{}); err != c.err {
			t.Fatal(err)
		}
		if got, err := os.ReadFile(name); err != nil || !bytes.Equal(got, want) {
			t.Errorf("got %d bytes, want %d: %v", len(got), len(want), err)
		}
		if st, err := os.Stat(name); err != nil || st.Mode() != 0o600 && runtime.GOOS != "windows" {
			t.Errorf("mode %v: %v", st.Mode(), err)
		}
		if all, err := os.ReadDir(filepath.Dir(name)); err != nil || len(all) != 1 {
			t.Errorf("%v: %v", all, err)
		}
	}
}

// FuzzBytes looks for documents that do not pass verify.
func FuzzBytes(f *testing.F) {
	names, _ := filepath.Glob("testdata/encrypted/*.pdf")
	for _, name := range names {
		src, err := os.ReadFile(name)
		if err != nil {
			f.Fatal(err)
		}
		f.Add(src, "owner")
	}
	f.Add([]byte("%PDF-1.5\n1 0 obj<</Type/ObjStm/N 3/First 15/Length 116>>stream\n2 0 3 29 4 65 <</Type/Catalog/Pages 3 0 R>><</Type/Pages/Kids[4 0 R]/Count 1>><</Type/Page/MediaBox[0 0 9 9]>>\nendstream endobj trailer<</Root 2 0 R>>"), "")
	jpx, err := os.ReadFile("internal/jpx/testdata/p0_09.j2k")
	if err != nil {
		f.Fatal(err)
	}
	f.Add(document("<</Type/Catalog/Pages 2 0 R>>", "<</Type/Pages/Kids[3 0 R]/Count 1/MediaBox[0 0 9 9]>>",
		"<</Type/Page/Parent 2 0 R/Resources<</XObject<</I 4 0 R>>>>>>",
		streamOf("/Subtype/Image/ColorSpace[/ICCBased 5 0 R]/Filter/JPXDecode", string(jpx)), streamOf("/N -1", "")), "")
	f.Fuzz(func(t *testing.T, src []byte, password string) {
		verify(t, src, Options{Password: password, Workers: 3, MaxStream: 1 << 20})
	})
}
