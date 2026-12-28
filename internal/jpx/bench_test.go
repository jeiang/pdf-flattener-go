package jpx

import (
	"os"
	"testing"
)

// BenchmarkDecode decodes the image named by the environment variable JPX.
func BenchmarkDecode(b *testing.B) {
	data, err := os.ReadFile(os.Getenv("JPX"))
	if err != nil {
		b.Skip("JPX names no image")
	}
	for b.Loop() {
		im, err := Parse(data, 1<<30)
		if err != nil {
			b.Fatal(err)
		}
		im.Decode(Samples, 16, func(*Strip) {})
		b.SetBytes(int64(im.Width * im.Height * len(im.Components)))
	}
}
