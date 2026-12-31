package flatten

import (
	"io"
	"os"
	"path"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"unsafe"

	"github.com/jeiang/pdf-flattener-go/internal/pool"
)

// The calls here do without what package os adds to be ready for other kinds of files,
// which takes longer than flattening a small document.

// mapFrom is the size from which mapping a file is faster than reading it.
const mapFrom = 1 << 20

// load returns the contents of the file and a function to call when they are not needed
// anymore. They may change or go away while others write to the file.
func load(name string) (data []byte, release func(), err error) {
	fd, err := open(name, syscall.O_RDONLY, 0)
	if err != nil {
		return nil, nil, err
	}
	var st syscall.Stat_t
	if err := syscall.Fstat(fd, &st); err != nil {
		syscall.Close(fd)
		return nil, nil, &os.PathError{Op: "stat", Path: name, Err: err}
	}
	size := int(st.Size)
	if st.Mode&syscall.S_IFMT != syscall.S_IFREG || size <= 0 {
		f := os.NewFile(uintptr(fd), name)
		defer f.Close()
		data, err := io.ReadAll(f)
		return data, func() {}, err
	}
	defer syscall.Close(fd)
	if size >= mapFrom {
		if data, err := syscall.Mmap(fd, 0, size, syscall.PROT_READ, syscall.MAP_PRIVATE); err == nil {
			return data, func() { syscall.Munmap(data) }, nil
		}
	}
	buf := pool.Get(size)[:size]
	n := 0
	for n < size {
		k, err := syscall.Read(fd, buf[n:])
		if err == syscall.EINTR {
			continue
		}
		if err != nil {
			pool.Put(buf)
			return nil, nil, &os.PathError{Op: "read", Path: name, Err: err}
		}
		if k == 0 {
			break
		}
		n += k
	}
	return buf[:n], func() { pool.Put(buf) }, nil
}

func open(name string, flags int, mode uint32) (fd int, err error) {
	for {
		fd, err = syscall.Open(name, flags|syscall.O_CLOEXEC, mode)
		if err == nil {
			return fd, nil
		}
		if err != syscall.EINTR {
			return -1, &os.PathError{Op: "open", Path: name, Err: err}
		}
	}
}

// replace has fill write a new file and then gives it the name of dst.
func replace(dst string, fill func(sink) error) error {
	name := besides(dst)
	fd, err := open(name, syscall.O_WRONLY|syscall.O_CREAT|syscall.O_EXCL, 0o666)
	if err != nil {
		return err
	}
	var st syscall.Stat_t
	if syscall.Stat(dst, &st) == nil {
		err = syscall.Fchmod(fd, st.Mode&0o777)
	}
	if err == nil {
		err = fill(file(fd))
		toDisk(fd, 0)
	}
	if e := syscall.Close(fd); err == nil && e != syscall.EINTR {
		err = e
	}
	if err == nil {
		err = syscall.Rename(name, dst)
	}
	if err != nil {
		syscall.Unlink(name)
		if _, ok := err.(syscall.Errno); ok {
			err = &os.PathError{Op: "write", Path: dst, Err: err}
		}
	}
	return err
}

type file int

func (fd file) write(pieces [][]byte) error {
	const most = 1024 // pieces in a call
	list := make([]syscall.Iovec, 0, min(len(pieces), most))
	for len(pieces) > 0 {
		list = list[:0]
		for len(pieces) > 0 && len(list) < most {
			if p := pieces[0]; len(p) > 0 {
				v := syscall.Iovec{Base: &p[0]}
				v.SetLen(len(p))
				list = append(list, v)
			}
			pieces = pieces[1:]
		}
		for len(list) > 0 {
			n, _, errno := syscall.Syscall(syscall.SYS_WRITEV, uintptr(fd), uintptr(unsafe.Pointer(&list[0])), uintptr(len(list)))
			if errno == syscall.EINTR {
				continue
			}
			if errno == syscall.EFAULT {
				return ErrChanged // the pieces are from a mapped file
			}
			if errno != 0 {
				return errno
			}
			for left := uint64(n); len(list) > 0; list = list[1:] {
				size := uint64(list[0].Len)
				if left < size {
					list[0].Base = (*byte)(unsafe.Add(unsafe.Pointer(list[0].Base), left))
					list[0].SetLen(int(size - left))
					break
				}
				left -= size
			}
		}
	}
	const whole = 1 << 20 // the next call would have to wait for a page that is on its way to the disk
	if at, err := syscall.Seek(int(fd), 0, io.SeekCurrent); err == nil && at >= whole {
		toDisk(int(fd), at&^(whole-1))
	}
	return nil
}

// toDisk has the system start to write the first n bytes of the file to the disk, or all if n is
// 0, if there is little memory. What the disk does not have yet counts as memory of the control
// group. If that is too much, the kernel stops the process for seconds, or for good.
func toDisk(fd int, n int64) {
	const start = 2 // SYNC_FILE_RANGE_WRITE
	if little() {
		syscall.SyncFileRange(fd, 0, n, start)
	}
}

// little reports whether the process is in a control group that may have less than 4 GiB.
var little = sync.OnceValue(func() bool {
	groups, _ := os.ReadFile("/proc/self/cgroup")
	_, name, ok := strings.Cut("\n"+string(groups), "\n0::")
	name, _, _ = strings.Cut(name, "\n")
	for name = path.Clean("/" + name); ok; name = path.Dir(name) {
		most, _ := os.ReadFile("/sys/fs/cgroup" + name + "/memory.max")
		if n, err := strconv.ParseInt(strings.TrimSpace(string(most)), 10, 64); err == nil && n < 4<<30 {
			return true
		}
		ok = name != "/"
	}
	return false
})
