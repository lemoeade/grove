//go:build unix

package editorconfig

import (
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// 名字是 .editorconfig 的管道不能把读文件的卡住。
func TestPipe(t *testing.T) {
	dir := t.TempDir()
	if err := syscall.Mkfifo(filepath.Join(dir, Name), 0o644); err != nil {
		t.Skip(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		(&Reader{}).For(filepath.Join(dir, "a"))
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("卡住了")
	}
}
