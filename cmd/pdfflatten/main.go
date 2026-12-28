// Command pdfflatten rewrites PDF files as static pages.
package main

import (
	"flag"
	"fmt"
	"os"

	flatten "github.com/jeiang/pdf-flattener-go"
)

func main() {
	var o flatten.Options
	flag.StringVar(&o.Password, "password", "", "user or owner password of the input")
	flag.IntVar(&o.Workers, "workers", 0, "goroutines per document, 0 for automatic")
	flag.BoolVar(&o.Screen, "screen", false, "keep what shows on a screen instead of what prints")
	flag.Parse()
	if flag.NArg() != 2 {
		fmt.Fprintln(os.Stderr, "usage: pdfflatten [flags] input.pdf output.pdf")
		os.Exit(2)
	}
	src, err := os.ReadFile(flag.Arg(0))
	if err == nil {
		var out []byte
		if out, err = flatten.Bytes(src, o); err == nil {
			err = os.WriteFile(flag.Arg(1), out, 0o644)
		}
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "pdfflatten:", err)
		os.Exit(1)
	}
}
