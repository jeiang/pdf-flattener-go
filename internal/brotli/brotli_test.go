package brotli

import (
	"hash/crc32"
	"os"
	"path/filepath"
	"testing"

	"github.com/jeiang/pdf-flattener-go/internal/guard"
)

// The tables of the specification come with check values.
func TestTables(t *testing.T) {
	var forms []byte
	for _, f := range transforms {
		forms = append(append(append(append(forms, f.prefix...), 0, f.kind), f.suffix...), 0)
	}
	for name, c := range map[string]struct {
		data []byte
		sum  uint32
	}{
		"dictionary": {[]byte(dictionary), 0x5136cb04},
		"transforms": {forms, 0x3d965f81},
		"Lut0":       {utf8Last[:], 0x8e91efb7},
		"Lut1":       {utf8Before[:], 0xd01a32f4},
		"Lut2":       {signed[:], 0x0dd7a0d6},
	} {
		if sum := crc32.ChecksumIEEE(c.data); sum != c.sum {
			t.Errorf("%s: check value %#x, want %#x", name, sum, c.sum)
		}
	}
	if end := wordStart[24] + 24<<wordBits[24]; end != len(dictionary) {
		t.Errorf("the words take %d bytes of %d", end, len(dictionary))
	}
}

// The files are what version 1.2.1 of the reference encoder made of two inputs.
var inputs = map[string]struct {
	size int
	sum  uint32
}{
	"words": {1390, 0xcc69a8ac},
	"mixed": {69873, 0x3acbed52},
}

func TestDecode(t *testing.T) {
	names, _ := filepath.Glob("testdata/*.br")
	if len(names) == 0 {
		t.Fatal("no test files")
	}
	var d Decoder
	region := guard.New(1 << 17)
	for _, name := range names {
		src, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		want := inputs[filepath.Base(name)[:5]]
		got, err := d.Decode([]byte("before"), src, want.size)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if string(got[:6]) != "before" || len(got)-6 != want.size || crc32.ChecksumIEEE(got[6:]) != want.sum {
			t.Errorf("%s: wrong output of %d bytes", name, len(got)-6)
		}
		if _, err := d.Decode(nil, src, want.size-1); err != ErrTooLarge {
			t.Errorf("%s: %v for a limit that is too low", name, err)
		}
		for n := 0; n < len(src); n += 1 + n/9 {
			short, err := d.Decode(nil, region.Put(src[:n]), want.size)
			if err != ErrCorrupt {
				t.Errorf("%s: %v for the first %d bytes", name, err, n)
			}
			if len(short) > want.size || string(short) != string(got[6:6+len(short)]) {
				t.Errorf("%s: wrong output for the first %d bytes", name, n)
			}
		}
	}
}

func FuzzDecode(f *testing.F) {
	names, _ := filepath.Glob("testdata/*.br")
	for _, name := range names {
		if src, err := os.ReadFile(name); err == nil {
			f.Add(src)
		}
	}
	var d Decoder
	f.Fuzz(func(t *testing.T, src []byte) {
		const limit = 1 << 22
		if out, _ := d.Decode(nil, src, limit); len(out) > limit {
			t.Fatalf("%d bytes", len(out))
		}
	})
}
