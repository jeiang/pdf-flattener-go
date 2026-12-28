//go:build !linux

package flatten

import (
	"errors"
	"os"
)

// load returns the contents of the file and a function to call when they are not needed
// anymore.
func load(name string) (data []byte, release func(), err error) {
	data, err = os.ReadFile(name)
	return data, func() {}, err
}

// replace has fill write a new file and then gives it the name of dst.
func replace(dst string, fill func(sink) error) error {
	name := besides(dst)
	f, err := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o666)
	if err != nil {
		return err
	}
	if st, e := os.Stat(dst); e == nil {
		err = f.Chmod(st.Mode().Perm())
	}
	if err == nil {
		err = fill(stream{f})
	}
	err = errors.Join(err, f.Close())
	if err == nil {
		err = os.Rename(name, dst)
	}
	if err != nil {
		os.Remove(name)
	}
	return err
}
