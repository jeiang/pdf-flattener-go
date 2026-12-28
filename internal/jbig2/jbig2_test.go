package jbig2

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// The files in testdata exercise every feature of the format, and all of them hold
// the same image. See testdata/README for where they come from.
func TestSuiteDecodesToOneImage(t *testing.T) {
	files, err := filepath.Glob("testdata/*.jbig2")
	if err != nil || len(files) == 0 {
		t.Fatal("no test files", err)
	}
	decode := func(name string) []byte {
		data, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		b, err := Decode(data, nil, 399, 400, 1<<24)
		if err != nil {
			t.Errorf("%s: %v", name, err)
		}
		if b == nil {
			return nil
		}
		if b.W != 399 || b.H != 400 {
			t.Errorf("%s: %d by %d", name, b.W, b.H)
		}
		return b.Append(nil, b.W, b.H)
	}
	want := decode("testdata/bitmap.jbig2")
	for _, name := range files {
		if got := decode(name); !bytes.Equal(got, want) {
			t.Errorf("%s: differs in %d of %d bytes", name, differences(got, want), len(want))
		}
	}
}

func differences(a, b []byte) int {
	n := max(len(a), len(b)) - min(len(a), len(b))
	for i := range min(len(a), len(b)) {
		if a[i] != b[i] {
			n++
		}
	}
	return n
}

func FuzzDecode(f *testing.F) {
	files, _ := filepath.Glob("testdata/*.jbig2")
	for _, name := range files {
		data, err := os.ReadFile(name)
		if err != nil {
			f.Fatal(err)
		}
		f.Add(data, []byte(nil))
	}
	f.Fuzz(func(t *testing.T, data, globals []byte) {
		const limit = 1 << 20
		slow := time.AfterFunc(3*time.Second, func() { panic("takes too long") })
		defer slow.Stop()
		b, err := Decode(data, ParseGlobals(globals, limit), 64, 64, limit)
		if b == nil && err == nil {
			t.Fatal("neither image nor error")
		}
		if b != nil {
			if n := len(b.Append(nil, 100, 100)); n != 1300 {
				t.Fatalf("%d bytes", n)
			}
		}
	})
}
