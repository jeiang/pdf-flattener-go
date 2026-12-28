package flatten

import (
	"math/rand/v2"
	"path/filepath"
	"strconv"
)

// File flattens the PDF file named src and puts the result in place of the file named
// dst, which stays as it is if that fails. Both may be the same file. The data is left to
// the system to bring to the disk.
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
