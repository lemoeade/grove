package files

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"

	"golang.org/x/text/unicode/norm"
)

// OpenRegular 只读打开普通文件，别的（目录、管道、设备）返回 ErrNotRegular。打开前后各看一次类型：
// 两次之间可能被换成管道，所以带 O_NONBLOCK 打开，不会卡在等写的那头上（Windows 不理这个标志）。
func OpenRegular(path string) (*os.File, os.FileInfo, error) {
	notRegular := &os.PathError{Op: "open", Path: path, Err: ErrNotRegular}
	fi, err := os.Stat(path)
	if err != nil {
		return nil, nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, nil, notRegular
	}
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, nil, err
	}
	if fi, err = f.Stat(); err == nil && !fi.Mode().IsRegular() {
		err = notRegular
	}
	if err != nil {
		f.Close()
		return nil, nil, err
	}
	return f, fi, nil
}

// ReadRegular 用 OpenRegular 打开、读完整个文件；超过 limit 字节返回 ErrTooLarge。
func ReadRegular(path string, limit int64) ([]byte, os.FileInfo, error) {
	return ReadRegularInto(path, new([]byte), limit)
}

// ReadRegularInto 是 ReadRegular，读进 *buf（不够大就换一块），返回的内容引用它：一个接一个读很多文件时用。
func ReadRegularInto(path string, buf *[]byte, limit int64) ([]byte, os.FileInfo, error) {
	f, fi, err := OpenRegular(path)
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()
	data, err := readLimited(f, fi.Size(), buf, limit)
	if err != nil {
		return nil, nil, &os.PathError{Op: "read", Path: path, Err: err}
	}
	return data, fi, nil
}

// readLimited 读完 r；size 是打开时的大小，读的时候还可能变长，所以最多读到 limit+1 字节。
func readLimited(r io.Reader, size int64, buf *[]byte, limit int64) ([]byte, error) {
	if size > limit {
		return nil, ErrTooLarge
	}
	b := bytes.NewBuffer((*buf)[:0])
	b.Grow(int(size) + bytes.MinRead)
	_, err := b.ReadFrom(io.LimitReader(r, limit+1))
	*buf = b.Bytes()
	if err == nil && int64(b.Len()) > limit {
		err = ErrTooLarge
	}
	return b.Bytes(), err
}

// RealPath 是磁盘路径 p 真正的写法：解开符号链接，各段照磁盘上的大小写（OnDisk）；文件不在、解不开为 ""。
// 两条路径是不是同一个文件比它：只比字面的话，不分大小写的卷上、/var 和 /private/var 这样的会当成两个。
func RealPath(p string) string {
	real, err := filepath.EvalSymlinks(p)
	if err != nil || !filepath.IsAbs(real) {
		return ""
	}
	root := filepath.VolumeName(real) + string(filepath.Separator)
	return filepath.Join(root, filepath.FromSlash(OnDisk(root, filepath.ToSlash(real[len(root):]))))
}

// OnDisk 是 root 下的 rel（/ 分隔）在磁盘上的写法：不分大小写的卷上 readme.MD 也打得开 README.md，标签、git、
// 文件树认的是磁盘上的那个名字。逐段看目录列表，没有一字不差的就换成只差大小写、是同一个文件的那项；
// 找不到（文件不在、目录读不了）的照原样。
func OnDisk(root, rel string) string {
	dir, segs := root, strings.Split(rel, "/")
	for i, seg := range segs {
		ents, _ := os.ReadDir(dir)
		if !slices.ContainsFunc(ents, func(e os.DirEntry) bool { return e.Name() == seg }) {
			want, err := os.Lstat(filepath.Join(dir, seg))
			j := slices.IndexFunc(ents, func(e os.DirEntry) bool {
				if err != nil || !strings.EqualFold(e.Name(), seg) {
					return false
				}
				fi, err := e.Info()
				return err == nil && os.SameFile(fi, want)
			})
			if j >= 0 {
				segs[i] = ents[j].Name()
			}
		}
		dir = filepath.Join(dir, segs[i])
	}
	return strings.Join(segs, "/")
}

// GitName 是仓库内路径 p 照 git 报的写法：磁盘上拆开写的 é（e + U+0301，老 Mac 上建的、解压出来的常见）git 在 macOS 上
// 报成合起来的（core.precomposeunicode）。文件树、标签、状态认的是这个；普通文件夹没有 git，照磁盘上的，别用它。
func GitName(p string) string {
	if runtime.GOOS != "darwin" {
		return p
	}
	return norm.NFC.String(p)
}
