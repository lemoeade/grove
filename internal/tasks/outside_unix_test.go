//go:build unix

package tasks

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/lemoeade/grove/internal/files"
)

// readSmall / Scan 拒绝指向仓库外的符号链接，并对 FIFO 命名管道非阻塞跳过、不卡死。
func TestReadSmallRejectsOutsideSymlinkAndFIFO(t *testing.T) {
	outer := t.TempDir()
	outsideFile := filepath.Join(outer, "secret.json")
	if err := os.WriteFile(outsideFile, []byte(`{"scripts":{"leaked":"echo secret"}}`), 0o644); err != nil {
		t.Fatal(err)
	}

	root := t.TempDir()
	// 1. 指向仓库外的符号链接 package.json 必须被拒绝
	if err := os.Symlink(outsideFile, filepath.Join(root, "package.json")); err != nil {
		t.Fatal(err)
	}
	// 2. FIFO 伪装成 Makefile 必须立刻跳过，绝不阻塞
	if err := syscall.Mkfifo(filepath.Join(root, "Makefile"), 0o644); err != nil {
		t.Fatal(err)
	}
	// 3. 正常的 go.mod 仍照常认出
	write(t, root, map[string]string{"go.mod": "module ok\n"})

	// 仓库内的合法符号链接（指向仓库内普通文件）应正常读取
	sub := filepath.Join(root, "sub")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, sub, map[string]string{"real.just": "check:\n\t@true\n"})
	if err := os.Symlink(filepath.Join("sub", "real.just"), filepath.Join(root, "justfile")); err != nil {
		t.Fatal(err)
	}

	type res struct {
		ts  []Task
		err error
	}
	done := make(chan res, 1)
	go func() {
		ts, err := Scan(root)
		done <- res{ts, err}
	}()
	var r res
	select {
	case r = <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("Scan 在 FIFO 上卡住了")
	}
	if !errors.Is(r.err, files.ErrOutsideRoot) {
		t.Errorf("指向仓库外的符号链接应报 ErrOutsideRoot，得：%v", r.err)
	}
	if got := cmds(r.ts); !slices.Equal(got, []string{"just check", "go build ./...", "go test ./...", "go vet ./..."}) {
		t.Errorf("Scan 结果 = %q（不应包含外链或 FIFO）", got)
	}
	// Stamp 也不应受指向仓库外的符号链接或 FIFO 影响
	if st := Stamp(root); strings.Contains(st, "package.json") || strings.Contains(st, "Makefile") {
		t.Errorf("Stamp 不应记录外链或 FIFO：%q", st)
	}
}
