//go:build unix

package docs

import (
	"errors"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/lemoeade/grove/internal/files"
)

// 回归测试：ReadCompare 面对命名管道（FIFO）必须立即拒绝返回 files.ErrNotRegular，绝不阻塞挂起。
func TestReadCompareRejectsFIFOWithoutBlocking(t *testing.T) {
	dir := t.TempDir()
	fifo := filepath.Join(dir, "pipe.fifo")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := ReadCompare(fifo, "", []byte("clip"))
		done <- err
	}()
	select {
	case err := <-done:
		if !errors.Is(err, files.ErrNotRegular) {
			t.Fatalf("ReadCompare(FIFO) err=%v，要 files.ErrNotRegular", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("ReadCompare 阻塞在命名管道 FIFO 上")
	}
}
