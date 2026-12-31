package flatten

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/md5"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/binary"
	"unicode/utf8"

	"github.com/jeiang/pdf-flattener-go/internal/cbc"
	"github.com/jeiang/pdf-flattener-go/internal/pool"
	"github.com/jeiang/pdf-flattener-go/internal/rc4"
)

type cipherMethod uint8

const (
	cryptIdentity cipherMethod = iota
	cryptRC4
	cryptAESV2 // AES-128 CBC, a key per object
	cryptAESV3 // AES-256 CBC
	cryptAESV4 // AES-256 GCM, ISO/TS 32003
)

// crypt decrypts the strings and streams of one document.
type crypt struct {
	key      []byte
	streams  cipherMethod
	strings  cipherMethod
	named    map[string]cipherMethod
	metadata bool // metadata streams are encrypted too
}

var passwordPad = []byte("\x28\xBF\x4E\x5E\x4E\x75\x8A\x41\x64\x00\x4E\x56\xFF\xFA\x01\x08" +
	"\x2E\x2E\x00\xB6\xD0\x68\x3E\x80\x2F\x0C\xA9\xFE\x64\x53\x69\x7A")

// openCrypt authenticates password, first as user and then as owner password. It
// returns nil for a document that is not encrypted.
func (d *doc) openCrypt(trailer val, password string) (*crypt, error) {
	enc := d.get(trailer, "Encrypt")
	if !enc.isDict() {
		return nil, nil
	}
	if f := d.get(enc, "Filter").name(); string(f) != "Standard" {
		return nil, ErrEncryption
	}
	v, _ := d.get(enc, "V").integer()
	r, _ := d.get(enc, "R").integer()
	length, _ := d.get(enc, "Length").integer()
	if length < 40 {
		length *= 8 // some writers count bytes
	}
	if v == 0 && r < 4 {
		v = r - 1 // some writers leave out V
	}
	c := &crypt{metadata: true, streams: cryptRC4, strings: cryptRC4}
	if m := d.get(enc, "EncryptMetadata"); hasAt(m.buf(), m.i, "false") {
		c.metadata = false
	}
	switch v {
	case 1:
		length = 40
	case 2, 3:
		if length == 0 {
			length = 40
		}
	case 4, 5, 6:
		if length == 0 || v > 4 {
			length = 128
		}
		c.named = make(map[string]cipherMethod)
		for name, cf := range d.get(enc, "CF").entries() {
			cf = d.deref(cf)
			m := cryptIdentity
			switch string(d.get(cf, "CFM").name()) {
			case "V2":
				m = cryptRC4
				if n, ok := d.get(cf, "Length").integer(); ok && n >= 5 {
					if n < 40 {
						n *= 8
					}
					length = n
				}
			case "AESV2", "AESV3":
				m = cryptAESV2
				length = 128
			case "AESV4":
				m = cryptAESV4
			}
			if v >= 5 && (m == cryptRC4 || m == cryptAESV2) {
				m = cryptAESV3 // the length of the key decides, whatever the filter is called
			}
			c.named[string(decodeName(name))] = m
		}
		c.streams = c.named[string(d.get(enc, "StmF").name())]
		c.strings = c.named[string(d.get(enc, "StrF").name())]
	default:
		return nil, ErrEncryption
	}

	o, u := d.get(enc, "O").text(), d.get(enc, "U").text()
	if v >= 5 {
		oe, ue := d.get(enc, "OE").text(), d.get(enc, "UE").text()
		for _, p := range [...][]byte{[]byte(password), prepared(password)} {
			if c.key = keyAES256(p, o, u, oe, ue, r); c.key != nil {
				break
			}
		}
	} else {
		perm, _ := d.get(enc, "P").integer()
		var id []byte
		for e := range d.get(trailer, "ID").elems() {
			id = d.deref(e).text()
			break
		}
		k := legacyKey{o: o, u: u, perm: uint32(perm), id: id, r: r, n: min(length/8, 16), metadata: c.metadata}
		for _, p := range [...][]byte{docEncoded(password), []byte(password)} {
			if c.key = k.open(p); c.key != nil {
				break
			}
		}
	}
	if c.key == nil && (c.streams != cryptIdentity || c.strings != cryptIdentity) {
		return nil, ErrPassword // otherwise only attached files are encrypted
	}
	return c, nil
}

// docEncoded returns s in PDFDocEncoding, which old revisions want passwords in,
// as far as that is the same as Latin-1.
func docEncoded(s string) (b []byte) {
	for _, r := range s {
		if r > 0xff {
			return []byte(s)
		}
		b = append(b, byte(r))
	}
	return b
}

// prepared applies what SASLprep (RFC 4013) does to Latin-1 characters.
func prepared(s string) (b []byte) {
	for _, r := range s {
		switch r {
		case 0xad:
		case 0xa0:
			b = append(b, ' ')
		case 0xaa:
			b = append(b, 'a')
		case 0xba:
			b = append(b, 'o')
		case 0xb9:
			b = append(b, '1')
		case 0xb2, 0xb3:
			b = append(b, byte('2'+r-0xb2))
		default:
			b = utf8.AppendRune(b, r)
		}
	}
	return b
}

// legacyKey derives keys for security handler revisions 2 to 4.
type legacyKey struct {
	o, u, id []byte
	perm     uint32
	r, n     int
	metadata bool
}

func padPassword(p []byte) []byte {
	return append(append(make([]byte, 0, 64), p[:min(len(p), 32)]...), passwordPad...)[:32]
}

func (k *legacyKey) open(password []byte) []byte {
	if len(k.o) < 32 || len(k.u) < 16 || k.n < 5 {
		return nil
	}
	if key := k.user(password); key != nil {
		return key
	}
	sum := md5.Sum(padPassword(password))
	if k.r >= 3 {
		for range 50 {
			sum = md5.Sum(sum[:k.n])
		}
	}
	plain := bytes.Clone(k.o[:32])
	if k.r == 2 {
		rc4Apply(sum[:k.n], 0, plain)
	} else {
		for i := 19; i >= 0; i-- {
			rc4Apply(sum[:k.n], byte(i), plain)
		}
	}
	return k.user(plain)
}

func (k *legacyKey) user(password []byte) []byte {
	h := md5.New()
	h.Write(padPassword(password))
	h.Write(k.o[:32])
	h.Write(binary.LittleEndian.AppendUint32(nil, k.perm))
	h.Write(k.id)
	if k.r >= 4 && !k.metadata {
		h.Write([]byte{0xff, 0xff, 0xff, 0xff})
	}
	sum := md5.Sum(nil)
	h.Sum(sum[:0])
	if k.r >= 3 {
		for range 50 {
			sum = md5.Sum(sum[:k.n])
		}
	}
	key := bytes.Clone(sum[:k.n])
	if k.r == 2 {
		check := bytes.Clone(passwordPad)
		rc4Apply(key, 0, check)
		if !bytes.Equal(check[:16], k.u[:16]) {
			return nil
		}
		return key
	}
	check := md5.Sum(append(bytes.Clone(passwordPad), k.id...))
	for i := range 20 {
		rc4Apply(key, byte(i), check[:])
	}
	if !bytes.Equal(check[:], k.u[:16]) {
		return nil
	}
	return key
}

func rc4Apply(key []byte, xor byte, b []byte) {
	k := bytes.Clone(key)
	for i := range k {
		k[i] ^= xor
	}
	rc4.XOR(b, b, k)
}

// keyAES256 opens security handler revisions 5 and later.
func keyAES256(password, o, u, oe, ue []byte, r int) []byte {
	if len(o) < 48 || len(u) < 48 || len(oe) < 32 || len(ue) < 32 {
		return nil
	}
	password = password[:min(len(password), 127)]
	u = u[:48]
	hash := func(salt, extra []byte) []byte {
		in := append(append(append([]byte{}, password...), salt...), extra...)
		sum := sha256.Sum256(in)
		if r == 5 {
			return sum[:]
		}
		return hardenedHash(password, sum[:], extra)
	}
	unwrap := func(kek, wrapped []byte) []byte {
		b, err := aes.NewCipher(kek)
		if err != nil {
			return nil
		}
		key := make([]byte, 32)
		cipher.NewCBCDecrypter(b, make([]byte, 16)).CryptBlocks(key, wrapped[:32])
		return key
	}
	if bytes.Equal(hash(u[32:40], nil), u[:32]) {
		return unwrap(hash(u[40:48], nil), ue)
	}
	if bytes.Equal(hash(o[32:40], u), o[:32]) {
		return unwrap(hash(o[40:48], u), oe)
	}
	return nil
}

// hardenedHash is algorithm 2.B of ISO 32000-2.
func hardenedHash(password, k, extra []byte) []byte {
	for round := 0; ; round++ {
		unit := append(append(append([]byte{}, password...), k...), extra...)
		in := bytes.Repeat(unit, 64)
		b, _ := aes.NewCipher(k[:16])
		cipher.NewCBCEncrypter(b, k[16:32]).CryptBlocks(in, in)
		mod := 0
		for _, c := range in[:16] {
			mod += int(c)
		}
		switch mod % 3 {
		case 0:
			s := sha256.Sum256(in)
			k = s[:]
		case 1:
			s := sha512.Sum384(in)
			k = s[:]
		default:
			s := sha512.Sum512(in)
			k = s[:]
		}
		if round >= 63 && int(in[len(in)-1]) <= round-31 {
			return k[:32]
		}
	}
}

// open decrypts data of the object obj into a pooled buffer. Damaged data yields
// whatever can be recovered.
func (c *crypt) open(m cipherMethod, obj objKey, data []byte) []byte {
	out := pool.Get(len(data) + 16)
	if m == cryptIdentity {
		return append(out, data...)
	}
	key := c.key
	if m == cryptRC4 || m == cryptAESV2 {
		var in [32]byte
		n := copy(in[:], c.key)
		in[n], in[n+1], in[n+2], in[n+3], in[n+4] = byte(obj.num), byte(obj.num>>8), byte(obj.num>>16), byte(obj.gen), byte(obj.gen>>8)
		n += 5
		size := min(n, 16)
		if m == cryptAESV2 {
			n += copy(in[n:], "sAlT")
		}
		sum := md5.Sum(in[:n])
		key = sum[:size]
	}
	if m == cryptRC4 {
		out = out[:len(data)]
		rc4.XOR(out, data, key)
		return out
	}
	if m == cryptAESV4 {
		if len(data) < 12+16 {
			return out
		}
		block, err := aes.NewCipher(key)
		if err != nil {
			return out
		}
		g, err := cipher.NewGCM(block)
		if err != nil {
			return out
		}
		plain, _ := g.Open(out, data[:12], data[12:], nil)
		return plain
	}
	if len(data) < 32 {
		return out
	}
	out = out[:(len(data)-16)&^15]
	if cbc.Decrypt(out, data, key) != nil {
		return out[:0]
	}
	if pad := int(out[len(out)-1]); pad >= 1 && pad <= 16 {
		out = out[:len(out)-pad]
	}
	return out
}

// text returns the bytes of a string value, still encrypted if the document is.
func (v val) text() []byte {
	b := v.buf()
	switch {
	case v.first() == '(':
		end, closed := textEnd(b, v.i)
		v.passed(end)
		if closed {
			end--
		}
		return unescape(b[v.i+1 : end])
	case v.first() == '<' && !v.isDict():
		end, _ := textEnd(b, v.i)
		v.passed(end)
		var out []byte
		half, have := byte(0), false
		for _, c := range b[v.i+1 : end] {
			h := hexVal(c)
			if h > 15 {
				continue
			}
			if have {
				out = append(out, half<<4|h)
			}
			half, have = h, !have
		}
		if have {
			out = append(out, half<<4)
		}
		return out
	}
	return nil
}

// textIn is text after decryption.
func (d *doc) textIn(v val) []byte {
	t := v.text()
	if d.crypt == nil || v.key.num == 0 || len(t) == 0 {
		return t
	}
	return d.crypt.open(d.crypt.strings, v.key, t)
}

func unescape(s []byte) []byte {
	if bytes.IndexByte(s, '\\') < 0 && bytes.IndexByte(s, '\r') < 0 {
		return s
	}
	out := make([]byte, 0, len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '\r' {
			if i+1 < len(s) && s[i+1] == '\n' {
				i++
			}
			out = append(out, '\n')
			continue
		}
		if c != '\\' {
			out = append(out, c)
			continue
		}
		if i++; i >= len(s) {
			break
		}
		switch c = s[i]; c {
		case 'n':
			out = append(out, '\n')
		case 'r':
			out = append(out, '\r')
		case 't':
			out = append(out, '\t')
		case 'b':
			out = append(out, '\b')
		case 'f':
			out = append(out, '\f')
		case '\n':
		case '\r':
			if i+1 < len(s) && s[i+1] == '\n' {
				i++
			}
		default:
			if c < '0' || c > '7' {
				out = append(out, c)
				continue
			}
			v := 0
			for k := 0; k < 3 && i < len(s) && s[i] >= '0' && s[i] <= '7'; k++ {
				v = v<<3 | int(s[i]-'0')
				i++
			}
			i--
			out = append(out, byte(v))
		}
	}
	return out
}
