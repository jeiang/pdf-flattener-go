package flatten

import (
	"math/rand/v2"
	"path/filepath"
	"strconv"
)

// File flattens the PDF file named src into the one named dst. Both may be the same.
//
// The result is written to a new file in the directory of dst, which gets that name once it is
// complete. So whatever fails, an existing dst stays as it was. Its permission bits are kept. If it
// is a symbolic link, the link is replaced and not what it leads to.
//
// File does not wait until the disk has the data. If the process is killed, a file named
// .flatten-* can be left. src must not change meanwhile. If it gets shorter, File can fail with
// [ErrChanged].
func File(dst, src string, o Options) (Report, error) {
	data, release, err := load(src)
	if err != nil {
		return Report{}, err
	}
	defer release()
	return run(data, o, func(e *engine) error { return replace(dst, e.writeTo) })
}

// besides returns a name for a new file in the directory of the one with the given name.
func besides(name string) string {
	return filepath.Join(filepath.Dir(name), ".flatten-"+strconv.FormatUint(rand.Uint64(), 36))
}
