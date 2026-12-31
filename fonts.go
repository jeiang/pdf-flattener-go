package flatten

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode"
	"unicode/utf16"
)

// Where the encodings of fonts and text strings differ from Latin-1. A space stands
// for a code without a character.
const (
	winAnsiHigh  = "€•‚ƒ„…†‡ˆ‰Š‹Œ•Ž••‘’“”•–—˜™š›œ•žŸ"
	macRomanHigh = "ÄÅÇÉÑÖÜáàâäãåçéèêëíìîïñóòôöõúùûü†°¢£§•¶ß®©™´¨≠ÆØ∞±≤≥¥µ∂∑∏π∫ªºΩæø¿¡¬√ƒ≈∆«»… ÀÃÕŒœ–—“”‘’÷◊" +
		"ÿŸ⁄€‹›ﬁﬂ‡·‚„‰ÂÊÁËÈÍÎÏÌÓÔ ÒÚÛÙıˆ˜¯˘˙˚¸˝˛ˇ"
	standardHigh = "                                  ¡¢£⁄¥ƒ§¤'“«‹›ﬁﬂ –†‡· ¶•‚„”»…‰ ¿ `´ˆ˜¯˘˙¨ ˚¸ ˝˛ˇ—" +
		"                Æ ª    ŁØŒº     æ   ı  łøœß    "
	pdfDocLow  = "˘ˇˆ˙˝˛˚˜"
	pdfDocHigh = "•†‡…—–ƒ⁄‹›−‰„“”‘’‚™ﬁﬂŁŒŠŸŽıłœšž €"
)

// glyphNames are the names that glyphNamed knows, in the order of glyphRunes. Δ, Ω, μ, and ς are
// not among them, since some programs find these only as uni0394 and so on.
const (
	glyphNames = "space exclam quotedbl numbersign dollar percent ampersand quotesingle parenleft parenright asterisk plus " +
		"comma hyphen period slash zero one two three four five six seven eight nine colon semicolon less equal greater " +
		"question at bracketleft backslash bracketright asciicircum underscore grave braceleft bar braceright asciitilde " +
		"exclamdown cent sterling currency yen brokenbar section dieresis copyright ordfeminine guillemotleft logicalnot " +
		"registered macron degree plusminus twosuperior threesuperior acute mu paragraph periodcentered cedilla " +
		"onesuperior ordmasculine guillemotright onequarter onehalf threequarters questiondown Agrave Aacute Acircumflex " +
		"Atilde Adieresis Aring AE Ccedilla Egrave Eacute Ecircumflex Edieresis Igrave Iacute Icircumflex Idieresis Eth " +
		"Ntilde Ograve Oacute Ocircumflex Otilde Odieresis multiply Oslash Ugrave Uacute Ucircumflex Udieresis Yacute " +
		"Thorn germandbls agrave aacute acircumflex atilde adieresis aring ae ccedilla egrave eacute ecircumflex " +
		"edieresis igrave iacute icircumflex idieresis eth ntilde ograve oacute ocircumflex otilde odieresis divide " +
		"oslash ugrave uacute ucircumflex udieresis yacute thorn ydieresis Euro quotesinglbase florin quotedblbase " +
		"ellipsis dagger daggerdbl circumflex perthousand Scaron guilsinglleft OE Zcaron quoteleft quoteright " +
		"quotedblleft quotedblright bullet endash emdash tilde trademark scaron guilsinglright oe zcaron Ydieresis breve " +
		"caron dotaccent hungarumlaut ogonek ring fraction fi fl Lslash lslash minus dotlessi Abreve abreve Amacron " +
		"amacron Aogonek aogonek Cacute cacute Ccaron ccaron Dcaron dcaron Dcroat dcroat Ecaron ecaron Edotaccent " +
		"edotaccent Emacron emacron Eogonek eogonek Gbreve gbreve Idotaccent Imacron imacron Iogonek iogonek Lacute " +
		"lacute Lcaron lcaron Nacute nacute Ncaron ncaron Ohungarumlaut ohungarumlaut Racute racute Rcaron rcaron Sacute " +
		"sacute Scedilla scedilla Tcaron tcaron Uhungarumlaut uhungarumlaut Umacron umacron Uogonek uogonek Uring uring " +
		"Zacute zacute Zdotaccent zdotaccent Ccircumflex ccircumflex Ebreve ebreve Gcircumflex gcircumflex Hcircumflex " +
		"hcircumflex Hbar hbar Ibreve ibreve Itilde itilde IJ ij Jcircumflex jcircumflex Obreve obreve Omacron omacron " +
		"Scircumflex scircumflex Tbar tbar Ubreve ubreve Utilde utilde Wcircumflex wcircumflex Ycircumflex ycircumflex " +
		"Alphatonos Epsilontonos Etatonos Iotatonos Omicrontonos Upsilontonos Omegatonos iotadieresistonos Alpha Beta " +
		"Gamma Epsilon Zeta Eta Theta Iota Kappa Lambda Mu Nu Xi Omicron Pi Rho Sigma Tau Upsilon Phi Chi Psi " +
		"Iotadieresis Upsilondieresis alphatonos epsilontonos etatonos iotatonos upsilondieresistonos alpha beta gamma " +
		"delta epsilon zeta eta theta iota kappa lambda nu xi omicron pi rho sigma tau upsilon phi chi psi omega " +
		"iotadieresis upsilondieresis omicrontonos upsilontonos omegatonos"
	glyphRunes = " !\"#$%&'()*+,-./0123456789:;<=>?@[\\]^_`{|}~¡¢£¤¥¦§¨©ª«¬®¯°±²³´µ¶·¸¹º»¼½¾¿ÀÁÂÃÄÅÆÇÈÉÊËÌÍÎÏÐÑÒÓÔÕÖ×ØÙÚÛÜÝ" +
		"Þßàáâãäåæçèéêëìíîïðñòóôõö÷øùúûüýþÿ€‚ƒ„…†‡ˆ‰Š‹ŒŽ‘’“”•–—˜™š›œžŸ˘ˇ˙˝˛˚⁄ﬁﬂŁł−ıĂăĀāĄąĆćČčĎďĐđĚěĖėĒēĘęĞğİĪīĮįĹĺ" +
		"ĽľŃńŇňŐőŔŕŘřŚśŞşŤťŰűŪūŲųŮůŹźŻżĈĉĔĕĜĝĤĥĦħĬĭĨĩĲĳĴĵŎŏŌōŜŝŦŧŬŭŨũŴŵŶŷΆΈΉΊΌΎΏΐΑΒΓΕΖΗΘΙΚΛΜΝΞΟΠΡΣΤΥΦΧΨΪΫάέήίΰαβγδεζηθ" +
		"ικλνξοπρστυφχψωϊϋόύώ"
)

// glyphs returns both by the other.
var glyphs = sync.OnceValues(func() (map[string]rune, map[rune]string) {
	runes, names := make(map[string]rune), make(map[rune]string)
	all := []rune(glyphRunes)
	for i, name := range strings.Fields(glyphNames) {
		runes[name], names[all[i]] = all[i], name
	}
	return runes, names
})

// glyphName returns the name of the glyph that shows r.
func glyphName(r rune) string {
	if _, names := glyphs(); names[r] != "" {
		return names[r]
	}
	return fmt.Sprintf("uni%04X", r)
}

// glyphNamed returns the character that the glyph called name shows, 0 if unknown.
func glyphNamed(name string) rune {
	if len(name) == 1 {
		return rune(name[0])
	}
	if runes, _ := glyphs(); runes[name] != 0 {
		return runes[name]
	}
	if hex, ok := strings.CutPrefix(name, "uni"); ok && len(hex) == 4 {
		r, _ := strconv.ParseUint(hex, 16, 16)
		return rune(r)
	}
	return 0
}

// encoding returns the characters of the 256 codes of a predefined encoding, 0 for
// codes that have none.
func encoding(name string) (t [256]rune) {
	for i := ' '; i < 256; i++ {
		t[i] = i
	}
	put := func(at int, s string) {
		for _, r := range s {
			if t[at] = r; r == ' ' {
				t[at] = 0
			}
			at++
		}
	}
	switch name {
	case "MacRomanEncoding":
		put(0x80, macRomanHigh)
	case "StandardEncoding":
		put(0x7f, standardHigh)
		t['\''], t['`'] = '’', '‘'
	case "PDFDocEncoding":
		put(0x18, pdfDocLow)
		put(0x80, pdfDocHigh)
	default:
		put(0x80, winAnsiHigh)
	}
	return t
}

var pdfDoc = sync.OnceValue(func() [256]rune { return encoding("PDFDocEncoding") })

// decodeText returns the characters of a text string. Lines end in \n; other
// control characters are gone.
func decodeText(b []byte) string {
	var s strings.Builder
	words := func(order binary.ByteOrder) {
		var u []uint16
		for b = b[2:]; len(b) >= 2; b = b[2:] {
			u = append(u, order.Uint16(b))
		}
		s.WriteString(string(utf16.Decode(u)))
	}
	switch {
	case bytes.HasPrefix(b, []byte("\xfe\xff")):
		words(binary.BigEndian)
	case bytes.HasPrefix(b, []byte("\xff\xfe")):
		words(binary.LittleEndian)
	case bytes.HasPrefix(b, []byte("\xef\xbb\xbf")):
		s.Write(b[3:])
	default:
		t := pdfDoc()
		for _, c := range b {
			if t[c] == 0 && c < ' ' {
				s.WriteByte(c)
			} else {
				s.WriteRune(t[c])
			}
		}
	}
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\t' || r == '\u00a0':
			return ' '
		case r < ' ' && r != '\n':
			return -1
		}
		return r
	}, lineEnds.Replace(s.String()))
}

var lineEnds = strings.NewReplacer("\r\n", "\n", "\r", "\n", "\u2028", "\n", "\u2029", "\n")

// face is what has to be known of a font to lay out text in it.
type face struct {
	font    val          // its dictionary in the input, null for a standard font
	base    string       // name of that standard font
	metrics *[224]uint16 // widths of that font from code 32 on, nil if all are the same
	extra   []rune       // characters it is made to have, at the codes from 1 on
	codes   map[rune]uint16
	chars   map[uint16]rune
	widths  map[uint16]float64 // in thousandths of the font size
	other   float64            // width of codes that are not in widths
	double  bool               // codes take two bytes
	unicode bool               // and are characters themselves
	own     bool               // what codes mean is known only to the embedded font
}

// standardFace returns the standard font closest to one called name, which can be
// what Acrobat calls it in forms, such as HeBo.
func standardFace(name string) *face {
	short := ""
	if len(name) == 4 {
		short = name[2:]
	}
	has := func(long string, shorts ...string) bool {
		return strings.Contains(name, long) || slices.Contains(shorts, short)
	}
	bold := has("Bold", "Bo", "BO", "BI")
	italic := has("Italic", "It", "BI") || has("Oblique", "Ob", "BO")
	f := *winAnsi()
	f.base, f.metrics = "Helvetica", &helvetica
	style := ""
	switch {
	case bold && italic:
		style, f.metrics = "-BoldOblique", &helveticaBold
	case bold:
		style, f.metrics = "-Bold", &helveticaBold
	case italic:
		style = "-Oblique"
	}
	switch {
	case strings.Contains(name, "Cour") || strings.HasPrefix(name, "Co") && short != "":
		f.base, f.metrics = "Courier", nil
	case strings.Contains(name, "Times") || strings.HasPrefix(name, "Ti") && short != "":
		f.base = "Times"
		switch {
		case bold && italic:
			style, f.metrics = "-BoldItalic", &timesBoldItalic
		case bold:
			f.metrics = &timesBold
		case italic:
			style, f.metrics = "-Italic", &timesItalic
		default:
			style, f.metrics = "-Roman", &timesRoman
		}
	}
	f.base += style
	return &f
}

// winAnsi returns what all standard fonts have in common.
var winAnsi = sync.OnceValue(func() *face {
	f := &face{other: 600}
	f.index(encoding("WinAnsiEncoding"))
	return f
})

// index notes the code of each character in t.
func (f *face) index(t [256]rune) {
	f.codes, f.chars = make(map[rune]uint16, 256), make(map[uint16]rune, 256)
	for c := len(t) - 1; c >= 0; c-- {
		if t[c] != 0 {
			f.codes[t[c]], f.chars[uint16(c)] = uint16(c), t[c]
		}
	}
}

// add gives a standard font the letters of text that it lacks. The fonts that viewers
// use for the standard ones have more than those need to, so most of them will show.
func (f *face) add(text string) {
	for _, r := range text {
		if _, ok := f.code(r); !ok && len(f.extra) < ' '-1 && unicode.In(r, unicode.Latin, unicode.Greek, unicode.Cyrillic) {
			f.extra = append(f.extra, r)
		}
	}
}

// face returns the font that font is or refers to, which is read once for all that use it.
func (d *doc) face(font val) *face {
	var key any = &font.src.data[font.i]
	if num := font.ref(); num != 0 {
		key = num
	}
	read, _ := d.faces.LoadOrStore(key, sync.OnceValue(func() *face {
		read := d.simpleFace
		if string(d.get(d.deref(font), "Subtype").name()) == "Type0" {
			read = d.wideFace
		}
		f := read(font)
		d.hold(20 * (len(f.codes) + len(f.chars) + len(f.widths)))
		return f
	}))
	return read.(func() *face)()
}

// simpleFace reads a font whose codes are bytes.
func (d *doc) simpleFace(font val) *face {
	v := d.deref(font)
	f := &face{font: font}
	name := string(d.get(v, "BaseFont").name())
	enc := d.get(v, "Encoding")
	if about := d.get(v, "FontDescriptor"); enc.isNull() {
		f.own = !about.raw("FontFile").isNull() || !about.raw("FontFile2").isNull() || !about.raw("FontFile3").isNull()
	}
	base := string(enc.name())
	if enc.isDict() {
		base = string(d.get(enc, "BaseEncoding").name())
	}
	if base == "" && string(d.get(v, "Subtype").name()) != "TrueType" {
		base = "StandardEncoding"
	}
	t := encoding(base)
	code := 0
	for e := range d.get(enc, "Differences").elems() {
		if e = d.deref(e); e.first() != '/' {
			code, _ = e.integer()
			continue
		}
		if r := glyphNamed(string(e.name())); r != 0 && code >= 0 && code < 256 {
			t[code] = r
		}
		code++
	}
	f.index(t)
	if widths := d.get(v, "Widths"); widths.isArray() {
		f.widths = make(map[uint16]float64)
		code := d.intOr(v, "FirstChar", 0)
		for e := range widths.elems() {
			w, _ := d.deref(e).number()
			if f.widths[uint16(code)] = w; w == 0 && code >= 0 && code < 256 {
				delete(f.codes, t[code]) // a font cut down to what the document uses
			}
			code++
		}
		f.other, _ = d.get(d.get(v, "FontDescriptor"), "MissingWidth").number()
		return f
	}
	std := standardFace(name)
	f.widths, f.other = make(map[uint16]float64), std.other
	for r, c := range f.codes {
		if s, ok := std.codes[r]; ok {
			f.widths[c] = std.width(s)
		}
	}
	return f
}

// wideFace reads a composite font.
func (d *doc) wideFace(font val) *face {
	v := d.deref(font)
	f := &face{font: font, double: true, other: 1000}
	f.codes, f.chars, f.widths = make(map[rune]uint16), make(map[uint16]rune), make(map[uint16]float64)
	name := string(d.get(v, "Encoding").name())
	if f.unicode = strings.Contains(name, "UCS2") || strings.Contains(name, "UTF16"); f.unicode {
		for c := uint16(' '); c < 0x7f; c++ {
			f.widths[c] = 500
		}
		return f
	}
	if name != "Identity-H" {
		return f
	}
	left := mostCodes
	d.whileDecoded(d.get(v, "ToUnicode"), func(b []byte, _ error) { left = f.readToUnicode(b, left) })
	below := d.deref(d.get(v, "DescendantFonts").elem(0))
	if w, ok := d.get(below, "DW").number(); ok {
		f.other = w
	}
	var from []int
	for e := range d.get(below, "W").elems() {
		e = d.deref(e)
		if e.isArray() && len(from) == 1 {
			for x := range e.elems() {
				if left--; left < 0 {
					break
				}
				f.widths[uint16(from[0])], _ = d.deref(x).number()
				from[0]++
			}
			from = nil
		} else if len(from) == 2 {
			w, _ := e.number()
			for c := from[0]; c <= min(from[1], 0xffff) && left > 0; c++ {
				f.widths[uint16(c)] = w
				left--
			}
			from = nil
		} else {
			n, _ := e.integer()
			from = append(from, max(n, 0))
		}
	}
	d.spend(12 * (mostCodes - left))
	return f
}

// mostCodes bounds how many codes the lists of a font may name. There are 65,536 of them.
const mostCodes = 1 << 20

// readToUnicode notes the two-byte codes that the CMap b gives a character. It looks at no
// more than so many that are left and returns how many are then.
func (f *face) readToUnicode(b []byte, left int) int {
	all := valueAt(b, 0)
	for o := (operators{b: b}); o.next(); {
		ranges := string(b[o.at:o.stop]) == "endbfrange"
		if !ranges && string(b[o.at:o.stop]) != "endbfchar" {
			continue
		}
		var args []val
		for at := o.start; at < o.at; at = skipSpace(b, skipNested(b, at, 0)) {
			if args = append(args, all.at(at)); len(args) == 2 && !ranges {
				args = append(args[:1], args...)
			}
			if len(args) < 3 {
				continue
			}
			lo, hi := args[0].text(), args[1].text()
			if len(lo) == 2 && len(hi) == 2 {
				first, last := binary.BigEndian.Uint16(lo), binary.BigEndian.Uint16(hi)
				add := func(c uint16, to val, more int) {
					r := []rune(decodeText(append([]byte("\xfe\xff"), to.text()...)))
					for i := 0; i <= more && left > 0 && len(r) == 1; i++ {
						f.codes[r[0]], f.chars[c] = c, r[0]
						c++
						r[0]++
						left--
					}
				}
				if to := args[2]; to.isArray() {
					for e := range to.elems() {
						add(first, e, 0)
						first++
					}
				} else {
					add(first, to, int(last)-int(first))
				}
			}
			args = args[:0]
		}
	}
	return left
}

func (f *face) code(r rune) (uint16, bool) {
	if f.unicode {
		return uint16(r), r < 0xd800 || r >= 0xe000 && r < 0x10000
	}
	if c, ok := f.codes[r]; ok {
		return c, true
	}
	i := slices.Index(f.extra, r)
	return uint16(i + 1), i >= 0
}

// decode returns the characters that codes show. ok is false if some are unknown.
func (f *face) decode(codes []byte) (text []rune, ok bool) {
	for len(codes) > 0 {
		c := uint16(codes[0])
		if f.double && len(codes) > 1 {
			c = c<<8 | uint16(codes[1])
			codes = codes[1:]
		}
		codes = codes[1:]
		r := f.chars[c]
		if f.unicode {
			r = rune(c)
		}
		if r == 0 {
			return text, false
		}
		text = append(text, r)
	}
	return text, true
}

func (f *face) width(c uint16) float64 {
	if i := int(c) - 1; i >= 0 && i < len(f.extra) {
		r := f.extra[i]
		if c = 'u'; unicode.Is(unicode.Latin, r) {
			c = uint16(glyphName(r)[0]) // the letter without its accent
		}
		if unicode.IsUpper(r) {
			c = uint16(unicode.ToUpper(rune(c)))
		}
	}
	if w, ok := f.widths[c]; ok {
		return w
	}
	if i := int(c) - ' '; f.metrics != nil && i >= 0 && i < len(f.metrics) {
		return float64(f.metrics[i])
	}
	return f.other
}

// has reports whether the font can show all of text.
func (f *face) has(text string) bool {
	for _, r := range text {
		if _, ok := f.code(r); !ok && r != '\n' {
			return false
		}
	}
	return true
}

// encode returns the codes of text without the characters that the font lacks, and
// their width at size 1.
func (f *face) encode(text string) (codes []byte, width float64) {
	for _, r := range text {
		c, ok := f.code(r)
		if !ok {
			continue
		}
		if f.double {
			codes = append(codes, byte(c>>8))
		}
		codes = append(codes, byte(c))
		width += f.width(c) / 1000
	}
	return codes, width
}

// wrap breaks text into lines no wider than width at size 1, where there are spaces
// if possible.
func (f *face) wrap(text string, width float64) (lines []string) {
	for part := range strings.SplitSeq(text, "\n") {
		start, space, wide := 0, -1, 0.0
		for i, r := range part {
			if r == ' ' {
				space = i
			}
			c, ok := f.code(r)
			if !ok {
				continue
			}
			w := f.width(c) / 1000
			if wide+w > width && i > start && r != ' ' {
				end := i
				if space >= start {
					end = space
				}
				lines = append(lines, part[start:end])
				if start = end; end == space {
					start++
				}
				_, wide = f.encode(part[start:i])
			}
			wide += w
		}
		lines = append(lines, part[start:])
	}
	return lines
}

// Widths of the standard fonts from code 32 on, in WinAnsiEncoding.
var (
	helvetica = [224]uint16{
		278, 278, 355, 556, 556, 889, 667, 191, 333, 333, 389, 584, 278, 333, 278, 278, 556, 556, 556, 556,
		556, 556, 556, 556, 556, 556, 278, 278, 584, 584, 584, 556, 1015, 667, 667, 722, 722, 667, 611,
		778, 722, 278, 500, 667, 556, 833, 722, 778, 667, 778, 722, 667, 611, 722, 667, 944, 667, 667, 611,
		278, 278, 278, 469, 556, 333, 556, 556, 500, 556, 556, 278, 556, 556, 222, 222, 500, 222, 833, 556,
		556, 556, 556, 333, 500, 278, 556, 500, 722, 500, 500, 500, 334, 260, 334, 584, 350, 556, 350, 222,
		556, 333, 1000, 556, 556, 333, 1000, 667, 333, 1000, 350, 611, 350, 350, 222, 222, 333, 333, 350,
		556, 1000, 333, 1000, 500, 333, 944, 350, 500, 667, 278, 333, 556, 556, 556, 556, 260, 556, 333,
		737, 370, 556, 584, 333, 737, 333, 400, 584, 333, 333, 333, 556, 537, 278, 333, 333, 365, 556, 834,
		834, 834, 611, 667, 667, 667, 667, 667, 667, 1000, 722, 667, 667, 667, 667, 278, 278, 278, 278,
		722, 722, 778, 778, 778, 778, 778, 584, 778, 722, 722, 722, 722, 667, 667, 611, 556, 556, 556, 556,
		556, 556, 889, 500, 556, 556, 556, 556, 278, 278, 278, 278, 556, 556, 556, 556, 556, 556, 556, 584,
		611, 556, 556, 556, 556, 500, 556, 500,
	}
	helveticaBold = [224]uint16{
		278, 333, 474, 556, 556, 889, 722, 238, 333, 333, 389, 584, 278, 333, 278, 278, 556, 556, 556, 556,
		556, 556, 556, 556, 556, 556, 333, 333, 584, 584, 584, 611, 975, 722, 722, 722, 722, 667, 611, 778,
		722, 278, 556, 722, 611, 833, 722, 778, 667, 778, 722, 667, 611, 722, 667, 944, 667, 667, 611, 333,
		278, 333, 584, 556, 333, 556, 611, 556, 611, 556, 333, 611, 611, 278, 278, 556, 278, 889, 611, 611,
		611, 611, 389, 556, 333, 611, 556, 778, 556, 556, 500, 389, 280, 389, 584, 350, 556, 350, 278, 556,
		500, 1000, 556, 556, 333, 1000, 667, 333, 1000, 350, 611, 350, 350, 278, 278, 500, 500, 350, 556,
		1000, 333, 1000, 556, 333, 944, 350, 500, 667, 278, 333, 556, 556, 556, 556, 280, 556, 333, 737,
		370, 556, 584, 333, 737, 333, 400, 584, 333, 333, 333, 611, 556, 278, 333, 333, 365, 556, 834, 834,
		834, 611, 722, 722, 722, 722, 722, 722, 1000, 722, 667, 667, 667, 667, 278, 278, 278, 278, 722,
		722, 778, 778, 778, 778, 778, 584, 778, 722, 722, 722, 722, 667, 667, 611, 556, 556, 556, 556, 556,
		556, 889, 556, 556, 556, 556, 556, 278, 278, 278, 278, 611, 611, 611, 611, 611, 611, 611, 584, 611,
		611, 611, 611, 611, 556, 611, 556,
	}
	timesRoman = [224]uint16{
		250, 333, 408, 500, 500, 833, 778, 180, 333, 333, 500, 564, 250, 333, 250, 278, 500, 500, 500, 500,
		500, 500, 500, 500, 500, 500, 278, 278, 564, 564, 564, 444, 921, 722, 667, 667, 722, 611, 556, 722,
		722, 333, 389, 722, 611, 889, 722, 722, 556, 722, 667, 556, 611, 722, 722, 944, 722, 722, 611, 333,
		278, 333, 469, 500, 333, 444, 500, 444, 500, 444, 333, 500, 500, 278, 278, 500, 278, 778, 500, 500,
		500, 500, 333, 389, 278, 500, 500, 722, 500, 500, 444, 480, 200, 480, 541, 350, 500, 350, 333, 500,
		444, 1000, 500, 500, 333, 1000, 556, 333, 889, 350, 611, 350, 350, 333, 333, 444, 444, 350, 500,
		1000, 333, 980, 389, 333, 722, 350, 444, 722, 250, 333, 500, 500, 500, 500, 200, 500, 333, 760,
		276, 500, 564, 333, 760, 333, 400, 564, 300, 300, 333, 500, 453, 250, 333, 300, 310, 500, 750, 750,
		750, 444, 722, 722, 722, 722, 722, 722, 889, 667, 611, 611, 611, 611, 333, 333, 333, 333, 722, 722,
		722, 722, 722, 722, 722, 564, 722, 722, 722, 722, 722, 722, 556, 500, 444, 444, 444, 444, 444, 444,
		667, 444, 444, 444, 444, 444, 278, 278, 278, 278, 500, 500, 500, 500, 500, 500, 500, 564, 500, 500,
		500, 500, 500, 500, 500, 500,
	}
	timesBold = [224]uint16{
		250, 333, 555, 500, 500, 1000, 833, 278, 333, 333, 500, 570, 250, 333, 250, 278, 500, 500, 500,
		500, 500, 500, 500, 500, 500, 500, 333, 333, 570, 570, 570, 500, 930, 722, 667, 722, 722, 667, 611,
		778, 778, 389, 500, 778, 667, 944, 722, 778, 611, 778, 722, 556, 667, 722, 722, 1000, 722, 722,
		667, 333, 278, 333, 581, 500, 333, 500, 556, 444, 556, 444, 333, 500, 556, 278, 333, 556, 278, 833,
		556, 500, 556, 556, 444, 389, 333, 556, 500, 722, 500, 500, 444, 394, 220, 394, 520, 350, 500, 350,
		333, 500, 500, 1000, 500, 500, 333, 1000, 556, 333, 1000, 350, 667, 350, 350, 333, 333, 500, 500,
		350, 500, 1000, 333, 1000, 389, 333, 722, 350, 444, 722, 250, 333, 500, 500, 500, 500, 220, 500,
		333, 747, 300, 500, 570, 333, 747, 333, 400, 570, 300, 300, 333, 556, 540, 250, 333, 300, 330, 500,
		750, 750, 750, 500, 722, 722, 722, 722, 722, 722, 1000, 722, 667, 667, 667, 667, 389, 389, 389,
		389, 722, 722, 778, 778, 778, 778, 778, 570, 778, 722, 722, 722, 722, 722, 611, 556, 500, 500, 500,
		500, 500, 500, 722, 444, 444, 444, 444, 444, 278, 278, 278, 278, 500, 556, 500, 500, 500, 500, 500,
		570, 500, 556, 556, 556, 556, 500, 556, 500,
	}
	timesItalic = [224]uint16{
		250, 333, 420, 500, 500, 833, 778, 214, 333, 333, 500, 675, 250, 333, 250, 278, 500, 500, 500, 500,
		500, 500, 500, 500, 500, 500, 333, 333, 675, 675, 675, 500, 920, 611, 611, 667, 722, 611, 611, 722,
		722, 333, 444, 667, 556, 833, 667, 722, 611, 722, 611, 500, 556, 722, 611, 833, 611, 556, 556, 389,
		278, 389, 422, 500, 333, 500, 500, 444, 500, 444, 278, 500, 500, 278, 278, 444, 278, 722, 500, 500,
		500, 500, 389, 389, 278, 500, 444, 667, 444, 444, 389, 400, 275, 400, 541, 350, 500, 350, 333, 500,
		556, 889, 500, 500, 333, 1000, 500, 333, 944, 350, 556, 350, 350, 333, 333, 556, 556, 350, 500,
		889, 333, 980, 389, 333, 667, 350, 389, 556, 250, 389, 500, 500, 500, 500, 275, 500, 333, 760, 276,
		500, 675, 333, 760, 333, 400, 675, 300, 300, 333, 500, 523, 250, 333, 300, 310, 500, 750, 750, 750,
		500, 611, 611, 611, 611, 611, 611, 889, 667, 611, 611, 611, 611, 333, 333, 333, 333, 722, 667, 722,
		722, 722, 722, 722, 675, 722, 722, 722, 722, 722, 556, 611, 500, 500, 500, 500, 500, 500, 500, 667,
		444, 444, 444, 444, 444, 278, 278, 278, 278, 500, 500, 500, 500, 500, 500, 500, 675, 500, 500, 500,
		500, 500, 444, 500, 444,
	}
	timesBoldItalic = [224]uint16{
		250, 389, 555, 500, 500, 833, 778, 278, 333, 333, 500, 570, 250, 333, 250, 278, 500, 500, 500, 500,
		500, 500, 500, 500, 500, 500, 333, 333, 570, 570, 570, 500, 832, 667, 667, 667, 722, 667, 667, 722,
		778, 389, 500, 667, 611, 889, 722, 722, 611, 722, 667, 556, 611, 722, 667, 889, 667, 611, 611, 333,
		278, 333, 570, 500, 333, 500, 500, 444, 500, 444, 333, 500, 556, 278, 278, 500, 278, 778, 556, 500,
		500, 500, 389, 389, 278, 556, 444, 667, 500, 444, 389, 348, 220, 348, 570, 350, 500, 350, 333, 500,
		500, 1000, 500, 500, 333, 1000, 556, 333, 944, 350, 611, 350, 350, 333, 333, 500, 500, 350, 500,
		1000, 333, 1000, 389, 333, 722, 350, 389, 611, 250, 389, 500, 500, 500, 500, 220, 500, 333, 747,
		266, 500, 606, 333, 747, 333, 400, 570, 300, 300, 333, 576, 500, 250, 333, 300, 300, 500, 750, 750,
		750, 500, 667, 667, 667, 667, 667, 667, 944, 667, 667, 667, 667, 667, 389, 389, 389, 389, 722, 722,
		722, 722, 722, 722, 722, 570, 722, 722, 722, 722, 722, 611, 611, 500, 500, 500, 500, 500, 500, 500,
		722, 444, 444, 444, 444, 444, 278, 278, 278, 278, 500, 556, 500, 500, 500, 500, 500, 570, 500, 556,
		556, 556, 556, 444, 500, 444,
	}
)
