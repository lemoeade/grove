//go:build windows

package files

import (
	"io"
	"os"
)

// OpenRegular 安全地只读打开普通文件：先后用 os.Stat 与 f.Stat 确认目标是普通文件。
func OpenRegular(path string) (*os.File, os.FileInfo, error) {
	fi, err := os.Stat(path)
	if err != nil {
		return nil, nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, nil, &os.PathError{Op: "open", Path: path, Err: ErrNotRegular}
	}
	f, err := os.Open(path)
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

// ReadRegularInto 安全地只读普通文件并写入复用缓冲 *buf（Windows 回退到 OpenRegular）。
func ReadRegularInto(path string, buf *[]byte, limit int64) (data []byte, size, mtimeNano int64, err error) {
	f, fi, err := OpenRegular(path)
	if err != nil {
		return nil, 0, 0, err
	}
	defer f.Close()
	size = fi.Size()
	if size < 0 {
		size = 0
	}
	mtimeNano = fi.ModTime().UnixNano()
	if limit > 0 && size > limit {
		return nil, size, mtimeNano, &os.PathError{Op: "read", Path: path, Err: ErrTooLarge}
	}
	if size == 0 {
		return nil, 0, mtimeNano, nil
	}
	var local []byte
	if buf == nil {
		buf = &local
	}
	need := int(size) + 1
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
				return nil, size, mtimeNano, &os.PathError{Op: "read", Path: path, Err: ErrTooLarge}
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
		n, rerr := f.Read(b[len(b):maxEnd])
		if n > 0 {
			b = b[:len(b)+n]
			if limit > 0 && int64(len(b)) > limit {
				return nil, size, mtimeNano, &os.PathError{Op: "read", Path: path, Err: ErrTooLarge}
			}
		}
		if rerr == io.EOF {
			*buf = b
			return b, size, mtimeNano, nil
		}
		if rerr != nil {
			return nil, size, mtimeNano, rerr
		}
	}
}
