//go:build unix

package files

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"testing"
	"time"
)

// OpenRegular 面对命名管道（FIFO）及指向 FIFO 的符号链接必须立刻拒绝，不能阻塞在 open(2)。
func TestOpenRegularRejectsFIFOWithoutBlocking(t *testing.T) {
	dir := t.TempDir()
	fifo := filepath.Join(dir, "pipe")
	if err := syscall.Mkfifo(fifo, 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link_to_pipe")
	if err := os.Symlink(fifo, link); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{fifo, link} {
		done := make(chan error, 1)
		go func(target string) {
			f, _, err := OpenRegular(target)
			if f != nil {
				f.Close()
			}
			done <- err
		}(p)
		select {
		case err := <-done:
			if !errors.Is(err, ErrNotRegular) {
				t.Errorf("OpenRegular(%q) err=%v，要 ErrNotRegular", p, err)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("OpenRegular(%q) 阻塞在 FIFO 上", p)
		}
	}
}

// Walk 跳过命名管道等非常规特殊文件，避免非 Git 全文搜索把 FIFO 列成候选文件。
func TestWalkSkipsFIFO(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "ok.txt"), []byte("hi"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(filepath.Join(dir, "named_pipe"), 0o644); err != nil {
		t.Fatal(err)
	}
	paths, _, _, _, err := Walk(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(paths, []string{"ok.txt"}) {
		t.Errorf("Walk 返回 %v，要 [ok.txt]", paths)
	}
}

// ReadRegularInto 覆盖：FIFO 不阻塞、目录/指向目录的符号链接拒绝、指向普通文件的符号链接读取、
// 空文件、缺失文件、大小上限（含并发增长）、缓冲复用与 mtime 精度。
func TestReadRegularInto(t *testing.T) {
	dir := t.TempDir()

	// 1) FIFO 及指向 FIFO 的符号链接必须立刻返回 ErrNotRegular，不得阻塞
	fifo := filepath.Join(dir, "pipe")
	if err := syscall.Mkfifo(fifo, 0o644); err != nil {
		t.Fatal(err)
	}
	fifoLink := filepath.Join(dir, "link_pipe")
	if err := os.Symlink(fifo, fifoLink); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{fifo, fifoLink} {
		done := make(chan error, 1)
		go func(target string) {
			var buf []byte
			_, _, _, err := ReadRegularInto(target, &buf, 1024)
			done <- err
		}(p)
		select {
		case err := <-done:
			if !errors.Is(err, ErrNotRegular) {
				t.Errorf("ReadRegularInto(%q) err=%v，要 ErrNotRegular", p, err)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("ReadRegularInto(%q) 阻塞在 FIFO 上", p)
		}
	}

	// 2) 目录与指向目录的符号链接返回 ErrNotRegular
	subDir := filepath.Join(dir, "sub")
	if err := os.Mkdir(subDir, 0o755); err != nil {
		t.Fatal(err)
	}
	dirLink := filepath.Join(dir, "link_dir")
	if err := os.Symlink(subDir, dirLink); err != nil {
		t.Fatal(err)
	}
	var buf []byte
	for _, p := range []string{subDir, dirLink} {
		if _, _, _, err := ReadRegularInto(p, &buf, 1024); !errors.Is(err, ErrNotRegular) {
			t.Errorf("ReadRegularInto(%q) err=%v，要 ErrNotRegular", p, err)
		}
	}

	// 3) 缺失文件返回 os.ErrNotExist
	if _, _, _, err := ReadRegularInto(filepath.Join(dir, "missing"), &buf, 1024); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("缺失文件 err=%v，要 os.ErrNotExist", err)
	}

	// 4) 空文件返回 nil 数据、size=0 与准确的 mtime
	emptyPath := filepath.Join(dir, "empty.txt")
	if err := os.WriteFile(emptyPath, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	efi, err := os.Stat(emptyPath)
	if err != nil {
		t.Fatal(err)
	}
	data, sz, mtime, err := ReadRegularInto(emptyPath, &buf, 1024)
	if err != nil || data != nil || sz != 0 || mtime != efi.ModTime().UnixNano() {
		t.Errorf("空文件：data=%v sz=%d mtime=%d (want %d) err=%v", data, sz, mtime, efi.ModTime().UnixNano(), err)
	}

	// 5) 普通文件、指向普通文件的符号链接、mtime 与缓冲复用
	regPath := filepath.Join(dir, "hello.txt")
	want := []byte("hello grove world\n")
	if err := os.WriteFile(regPath, want, 0o644); err != nil {
		t.Fatal(err)
	}
	regLink := filepath.Join(dir, "link_hello.txt")
	if err := os.Symlink(regPath, regLink); err != nil {
		t.Fatal(err)
	}
	rfi, err := os.Stat(regPath)
	if err != nil {
		t.Fatal(err)
	}
	d1, sz1, mt1, err := ReadRegularInto(regPath, &buf, int64(len(want)))
	if err != nil || string(d1) != string(want) || sz1 != int64(len(want)) || mt1 != rfi.ModTime().UnixNano() {
		t.Fatalf("普通文件：data=%q sz=%d mt=%d (want %d) err=%v", d1, sz1, mt1, rfi.ModTime().UnixNano(), err)
	}
	ptr1 := &d1[0]
	d2, sz2, mt2, err := ReadRegularInto(regLink, &buf, 1024)
	if err != nil || string(d2) != string(want) || sz2 != int64(len(want)) || mt2 != rfi.ModTime().UnixNano() {
		t.Fatalf("符号链接到普通文件：data=%q sz=%d mt=%d err=%v", d2, sz2, mt2, err)
	}
	if &d2[0] != ptr1 {
		t.Errorf("未复用缓冲：首次 %p，二次 %p", ptr1, &d2[0])
	}

	// 6) 超出 limit 拒绝（fstat 阶段）
	if _, _, _, err := ReadRegularInto(regPath, &buf, int64(len(want)-1)); !errors.Is(err, ErrTooLarge) {
		t.Errorf("超出 limit err=%v，要 ErrTooLarge", err)
	}

	// 7) 模拟打开后文件并发增长超过 limit：readRegularFD 必须在 limit+1 处截断并返回 ErrTooLarge
	fd, err := syscall.Open(regPath, syscall.O_RDONLY|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer syscall.Close(fd)
	var growBuf []byte
	if _, err := readRegularFD(fd, regPath, &growBuf, 8, 4); !errors.Is(err, ErrTooLarge) {
		t.Errorf("并发增长超 limit err=%v，要 ErrTooLarge", err)
	}

	// 8) buf == nil 安全工作
	if d3, sz3, _, err := ReadRegularInto(regPath, nil, 0); err != nil || string(d3) != string(want) || sz3 != int64(len(want)) {
		t.Errorf("buf=nil：data=%q sz=%d err=%v", d3, sz3, err)
	}
}
