//go:build unix

package safefile

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/lemoeade/grove/internal/testutil"
)

// OpenNoFollow：路径在 Lstat 之后被换成符号链接也不跟过去；FIFO 不会卡住。
func TestOpenNoFollow(t *testing.T) {
	dir := t.TempDir()
	real := filepath.Join(dir, "real.txt")
	link := filepath.Join(dir, "link.txt")
	os.WriteFile(real, []byte("x"), 0o600)
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	if f, err := OpenNoFollow(link); err == nil {
		f.Close()
		t.Error("符号链接不该打开")
	}
	fifo := filepath.Join(dir, "fifo")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Skip(err)
	}
	done := make(chan struct{})
	go func() {
		if f, err := OpenNoFollow(fifo); err == nil {
			f.Close()
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(testutil.Budget(2 * time.Second)):
		t.Fatal("打开 FIFO 卡住了")
	}
}
