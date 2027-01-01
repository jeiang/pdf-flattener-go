package flatten_test

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"

	flatten "github.com/jeiang/pdf-flattener-go"
)

// Files from strangers get low limits, and an answer if they cannot be used.
func Example_untrusted() {
	in, err := os.ReadFile("testdata/encrypted/aes-256.pdf")
	if err != nil {
		log.Fatal(err)
	}
	out, err := flatten.Bytes(in, flatten.Options{Workers: 1, MaxStream: 64 << 20})
	switch {
	case errors.Is(err, flatten.ErrPassword):
		fmt.Println("the document needs a password")
	case err != nil:
		fmt.Println("the document cannot be used:", err)
	default:
		fmt.Println("bytes:", len(out))
	}
	// Output: the document needs a password
}

func ExampleBytes() {
	in, err := os.ReadFile("testdata/encrypted/plain.pdf")
	if err != nil {
		log.Fatal(err)
	}
	out, err := flatten.Bytes(in, flatten.Options{})
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("%s\n", out[:8])
	// Output: %PDF-1.7
}

// One buffer serves all documents.
func ExampleAppend() {
	var out []byte
	for _, name := range []string{"plain.pdf", "aes-128.pdf", "aes-256.pdf"} {
		in, err := os.ReadFile(filepath.Join("testdata/encrypted", name))
		if err != nil {
			log.Fatal(err)
		}
		var r flatten.Report
		out, r, err = flatten.Append(out[:0], in, flatten.Options{Password: "owner"})
		if err != nil {
			log.Fatal(err)
		}
		fmt.Printf("%s: pages %d, decrypted %t\n", name, r.Pages, r.Decrypted)
	}
	// Output:
	// plain.pdf: pages 1, decrypted false
	// aes-128.pdf: pages 1, decrypted true
	// aes-256.pdf: pages 1, decrypted true
}

// A filter between two other programs.
func ExampleWrite() {
	in, err := io.ReadAll(os.Stdin)
	if err != nil {
		log.Fatal(err)
	}
	out := bufio.NewWriter(os.Stdout)
	if _, err := flatten.Write(out, in, flatten.Options{}); err != nil {
		log.Fatal(err)
	}
	if err := out.Flush(); err != nil {
		log.Fatal(err)
	}
}

func ExampleFile() {
	dst := filepath.Join(os.TempDir(), "flat.pdf")
	r, err := flatten.File(dst, "testdata/encrypted/plain.pdf", flatten.Options{})
	if err != nil {
		log.Fatal(err)
	}
	defer os.Remove(dst)
	if r.Unconverted > 0 {
		log.Printf("%d streams are as they were", r.Unconverted)
	}
	fmt.Println("pages:", r.Pages)
	// Output: pages: 1
}
