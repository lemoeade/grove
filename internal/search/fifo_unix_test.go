//go:build unix

package search

import (
	"context"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// 搜索目录里存在命名管道（FIFO）或指向 FIFO 的符号链接时，readRaw 与 files.Walk 都不得阻塞。
func TestSearchSkipsFIFOWithoutHanging(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "ok.txt"), []byte("hello needle\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	fifo := filepath.Join(dir, "named_pipe")
	if err := syscall.Mkfifo(fifo, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(fifo, filepath.Join(dir, "link_pipe")); err != nil {
		t.Fatal(err)
	}

	// 1) 普通目录（Walk）模式
	// 2) 显式 Files 列表模式（模拟 git 跟踪的指向 FIFO 的符号链接直接进 readRaw）
	for _, tc := range []struct {
		name string
		root Root
	}{
		{"Walk", Root{Name: "r", Dir: dir, Plain: true}},
		{"Files", Root{Name: "r", Dir: dir, Files: []string{"named_pipe", "link_pipe", "ok.txt"}}},
	} {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		done := make(chan Result, 1)
		go func(r Root) {
			done <- Search(ctx, []Root{r}, Query{Text: "needle"})
		}(tc.root)
		select {
		case res := <-done:
			cancel()
			if res.Err != nil {
				t.Fatalf("%s：Search 报错 %v", tc.name, res.Err)
			}
			if len(res.Matches) != 1 || res.Matches[0].Path != "ok.txt" {
				t.Fatalf("%s：Matches = %+v，要仅命中 ok.txt", tc.name, res.Matches)
			}
		case <-time.After(2 * time.Second):
			cancel()
			t.Fatalf("%s：Search 阻塞在 FIFO 上", tc.name)
		}
	}
}
