package bench

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"io"
	"os"
	"testing"

	"github.com/jeiang/pdf-flattener-go/internal/brotli"
	"github.com/jeiang/pdf-flattener-go/internal/flate"
)

// readPack loads the streams of a streampack file named by PACK.
func readPack(b *testing.B) [][]byte {
	name := os.Getenv("PACK")
	if name == "" {
		b.Skip("PACK names no streampack file")
	}
	data, err := os.ReadFile(name)
	if err != nil {
		b.Fatal(err)
	}
	var streams [][]byte
	for len(data) >= 4 {
		n := int(binary.LittleEndian.Uint32(data))
		streams = append(streams, data[4:4+n])
		data = data[4+n:]
	}
	return streams
}

func BenchmarkInflate(b *testing.B) {
	streams := readPack(b)
	var d flate.Decoder
	var buf []byte
	total := 0
	for _, s := range streams {
		buf, _ = d.Zlib(buf[:0], s, 0)
		total += len(buf)
	}
	b.SetBytes(int64(total))
	b.ReportAllocs()
	for b.Loop() {
		for _, s := range streams {
			buf, _ = d.Zlib(buf[:0], s, 0)
		}
	}
}

func BenchmarkBrotli(b *testing.B) {
	streams := readPack(b)
	var d brotli.Decoder
	var buf []byte
	total := 0
	for _, s := range streams {
		buf, _ = d.Decode(buf[:0], s, 1<<30)
		total += len(buf)
	}
	b.SetBytes(int64(total))
	b.ReportAllocs()
	for b.Loop() {
		for _, s := range streams {
			buf, _ = d.Decode(buf[:0], s, 1<<30)
		}
	}
}

func BenchmarkInflateStdlib(b *testing.B) {
	streams := readPack(b)
	var buf bytes.Buffer
	total := 0
	r, err := zlib.NewReader(bytes.NewReader(streams[0]))
	if err != nil {
		b.Fatal(err)
	}
	run := func() {
		for _, s := range streams {
			buf.Reset()
			r.(zlib.Resetter).Reset(bytes.NewReader(s), nil)
			n, _ := io.Copy(&buf, r)
			total += int(n)
		}
	}
	run()
	b.SetBytes(int64(total))
	for b.Loop() {
		run()
	}
}
