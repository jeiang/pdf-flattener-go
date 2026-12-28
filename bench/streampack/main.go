// Command streampack collects the raw zlib streams of PDF files into one pack file,
// a sequence of little-endian uint32 lengths each followed by that many bytes,
// so that Go and C decoders can be measured on the same real data.
package main

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"fmt"
	"io"
	"os"
)

func main() {
	out, err := os.Create(os.Args[1])
	if err != nil {
		panic(err)
	}
	defer out.Close()
	var streams, in, decoded int
	for _, name := range os.Args[2:] {
		b, err := os.ReadFile(name)
		if err != nil {
			continue
		}
		for {
			i := bytes.Index(b, []byte("stream"))
			if i < 0 {
				break
			}
			b = b[i+6:]
			b = bytes.TrimPrefix(b, []byte("\r"))
			b = bytes.TrimPrefix(b, []byte("\n"))
			e := bytes.Index(b, []byte("endstream"))
			if e < 0 {
				break
			}
			s := b[:e]
			b = b[e+9:]
			if len(s) < 8 || s[0]&15 != 8 || (int(s[0])<<8|int(s[1]))%31 != 0 {
				continue
			}
			r, err := zlib.NewReader(bytes.NewReader(s))
			if err != nil {
				continue
			}
			n, err := io.Copy(io.Discard, r)
			if err != nil {
				continue
			}
			binary.Write(out, binary.LittleEndian, uint32(len(s)))
			out.Write(s)
			streams++
			in += len(s)
			decoded += int(n)
		}
	}
	fmt.Printf("%d streams, %d compressed, %d decoded\n", streams, in, decoded)
}
