//go:build unix

package files

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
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

// ReadRegularInto：管道、目录（连同指向它们的链接）拒绝，管道不卡住；普通文件和指向它的链接读得到，缓冲重复用。
func TestReadRegularInto(t *testing.T) {
	dir := t.TempDir()
	at := func(name string) string { return filepath.Join(dir, name) }
	const text = "hello grove world\n"
	if err := errors.Join(
		syscall.Mkfifo(at("pipe"), 0o644), os.Symlink(at("pipe"), at("link_pipe")),
		os.Mkdir(at("sub"), 0o755), os.Symlink(at("sub"), at("link_sub")),
		os.WriteFile(at("empty"), nil, 0o644),
		os.WriteFile(at("hello"), []byte(text), 0o644), os.Symlink(at("hello"), at("link_hello")),
	); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 0, 4096)
	for _, c := range []struct {
		name  string
		limit int64
		want  string
		err   error
	}{
		{"pipe", 1024, "", ErrNotRegular},
		{"link_pipe", 1024, "", ErrNotRegular},
		{"sub", 1024, "", ErrNotRegular},
		{"link_sub", 1024, "", ErrNotRegular},
		{"missing", 1024, "", os.ErrNotExist},
		{"empty", 1024, "", nil},
		{"hello", int64(len(text)), text, nil},
		{"link_hello", 1024, text, nil},
		{"hello", int64(len(text)) - 1, "", ErrTooLarge},
	} {
		type result struct {
			data []byte
			fi   os.FileInfo
			err  error
		}
		done := make(chan result, 1)
		go func() {
			data, fi, err := ReadRegularInto(at(c.name), &buf, c.limit)
			done <- result{data, fi, err}
		}()
		var r result
		select {
		case r = <-done:
		case <-time.After(2 * time.Second):
			t.Fatalf("%s：卡住了", c.name)
		}
		if !errors.Is(r.err, c.err) || string(r.data) != c.want {
			t.Errorf("%s（最多 %d）：%q, %v，要 %q, %v", c.name, c.limit, r.data, r.err, c.want, c.err)
		}
		if c.err != nil {
			continue
		}
		if fi, err := os.Stat(at(c.name)); err != nil || r.fi.Size() != fi.Size() || !r.fi.ModTime().Equal(fi.ModTime()) {
			t.Errorf("%s：大小、时间和 Stat 的不一样", c.name)
		}
		if len(r.data) > 0 && &r.data[0] != &buf[:1][0] {
			t.Errorf("%s：没用给的缓冲", c.name)
		}
	}
}

// 打开以后才变长、超过上限的文件也不读进来。
func TestReadLimitedGrowing(t *testing.T) {
	var buf []byte
	if _, err := readLimited(strings.NewReader("0123456789"), 4, &buf, 8); !errors.Is(err, ErrTooLarge) {
		t.Errorf("err=%v，要 ErrTooLarge", err)
	}
	if got, err := readLimited(strings.NewReader("01234567"), 4, &buf, 8); err != nil || string(got) != "01234567" {
		t.Errorf("正好到上限：%q, %v", got, err)
	}
}
