// Package scan finds streams in PDF files without reading their structure.
package scan

import "bytes"

// Streams calls f with the dictionary and the data of every stream that names only filter,
// until f returns false.
func Streams(b []byte, filter string, f func(dict, data []byte) bool) {
	name := []byte("/" + filter)
	at := 0
	for {
		i := bytes.Index(b[at:], name)
		if i < 0 {
			return
		}
		at += i + len(name)
		start := bytes.Index(b[at:], []byte("stream"))
		if start < 0 {
			return
		}
		start += at
		open := bytes.LastIndex(b[:at], []byte("obj"))
		if open < 0 || start-open > 1<<14 || bytes.Contains(b[open:start], []byte("endobj")) {
			continue
		}
		dict := b[open+3 : start]
		if bytes.Count(dict, []byte("Decode"))-bytes.Count(dict, []byte("/Decode "))-bytes.Count(dict, []byte("/Decode["))-bytes.Count(dict, []byte("DecodeParms")) != 1 {
			continue
		}
		body := bytes.TrimPrefix(bytes.TrimPrefix(b[start+6:], []byte("\r")), []byte("\n"))
		end := bytes.Index(body, []byte("endstream"))
		if end < 0 {
			return
		}
		at = start + 6 + end
		if !f(dict, bytes.TrimSuffix(bytes.TrimSuffix(body[:end], []byte("\n")), []byte("\r"))) {
			return
		}
	}
}
