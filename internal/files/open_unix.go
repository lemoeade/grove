//go:build unix

package files

import (
	"os"
	"syscall"
)

// OpenRegular 安全地只读打开普通文件：先用 os.Stat 过滤非普通文件，再用 O_NONBLOCK 打开避免竞态下
// 阻塞在 FIFO 或设备节点上，打开后再用 f.Stat 复核确实是普通文件。
func OpenRegular(path string) (*os.File, os.FileInfo, error) {
	fi, err := os.Stat(path)
	if err != nil {
		return nil, nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, nil, &os.PathError{Op: "open", Path: path, Err: ErrNotRegular}
	}
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, nil, err
	}
	fi, err = f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, nil, err
	}
	if !fi.Mode().IsRegular() {
		_ = f.Close()
		return nil, nil, &os.PathError{Op: "open", Path: path, Err: ErrNotRegular}
	}
	return f, fi, nil
}

// ReadRegularInto 安全地只读普通文件并写入复用缓冲 *buf：直接用 O_NONBLOCK|O_CLOEXEC 打开（不阻塞在
// FIFO 或设备节点上），再用 fstat 确认目标是普通文件且大小不超过 limit（limit > 0 时生效，超出返回
// ErrTooLarge），读取过程同样在 limit+1 处截断以防并发增长爆内存。
// 返回的数据切片直接引用 *buf（空文件返回 nil）；size 和 mtimeNano 来自 fstat（对应 FileInfo 的
// Size 和 ModTime().UnixNano()）。
func ReadRegularInto(path string, buf *[]byte, limit int64) (data []byte, size, mtimeNano int64, err error) {
	var fd int
	for {
		fd, err = syscall.Open(path, syscall.O_RDONLY|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
		if err != syscall.EINTR {
			break
		}
	}
	if err != nil {
		if err == syscall.EOPNOTSUPP || err == syscall.ENXIO {
			return nil, 0, 0, &os.PathError{Op: "open", Path: path, Err: ErrNotRegular}
		}
		return nil, 0, 0, &os.PathError{Op: "open", Path: path, Err: err}
	}
	defer syscall.Close(fd)

	var st syscall.Stat_t
	for {
		err = syscall.Fstat(fd, &st)
		if err != syscall.EINTR {
			break
		}
	}
	if err != nil {
		return nil, 0, 0, &os.PathError{Op: "stat", Path: path, Err: err}
	}
	if st.Mode&syscall.S_IFMT != syscall.S_IFREG {
		return nil, 0, 0, &os.PathError{Op: "open", Path: path, Err: ErrNotRegular}
	}
	size = st.Size
	if size < 0 {
		size = 0
	}
	mtimeNano = statMtimeNano(&st)
	if limit > 0 && size > limit {
		return nil, size, mtimeNano, &os.PathError{Op: "read", Path: path, Err: ErrTooLarge}
	}
	if size == 0 {
		return nil, 0, mtimeNano, nil
	}
	data, err = readRegularFD(fd, path, buf, limit, size)
	return data, size, mtimeNano, err
}

// readRegularFD 从已验证为普通文件的 fd 读入复用缓冲 *buf，读取上限为 limit（limit > 0 时生效）。
func readRegularFD(fd int, path string, buf *[]byte, limit, sizeHint int64) ([]byte, error) {
	var local []byte
	if buf == nil {
		buf = &local
	}
	need := int(sizeHint) + 1
	if limit > 0 && int64(need) > limit+1 {
		need = int(limit) + 1
	}
	if cap(*buf) < need {
		allocCap := max(need, 16<<10)
		if limit > 0 && int64(allocCap) > limit+1 {
			allocCap = int(limit) + 1
		}
		*buf = make([]byte, 0, allocCap)
	}
	b := (*buf)[:0]
	for {
		maxEnd := cap(b)
		if limit > 0 && int64(maxEnd) > limit+1 {
			maxEnd = int(limit) + 1
		}
		if len(b) == maxEnd {
			if limit > 0 && int64(len(b)) > limit {
				return nil, &os.PathError{Op: "read", Path: path, Err: ErrTooLarge}
			}
			nextCap := max(cap(b)*2, 16<<10)
			if limit > 0 && int64(nextCap) > limit+1 {
				nextCap = int(limit) + 1
			}
			next := make([]byte, len(b), nextCap)
			copy(next, b)
			*buf = next
			b = next
			maxEnd = nextCap
		}
		n, rerr := syscall.Read(fd, b[len(b):maxEnd])
		if rerr == syscall.EINTR {
			continue
		}
		if n > 0 {
			b = b[:len(b)+n]
			if limit > 0 && int64(len(b)) > limit {
				return nil, &os.PathError{Op: "read", Path: path, Err: ErrTooLarge}
			}
		}
		if rerr != nil {
			return nil, &os.PathError{Op: "read", Path: path, Err: rerr}
		}
		if n == 0 {
			*buf = b
			return b, nil
		}
	}
}
