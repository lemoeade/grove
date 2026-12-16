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

// 命名管道马上说不是普通文件，不等另一头写：打开成标签（文字、十六进制）、和别的比较。
func TestReadPipe(t *testing.T) {
	fifo := filepath.Join(t.TempDir(), "pipe.txt")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	for name, read := range map[string]func() error{
		"文字":   func() error { return readFile(fifo, "", "", true).Err },
		"十六进制": func() error { return ReadHexFile(fifo).Err },
		"比较": func() error {
			_, err := ReadCompare(fifo, "", []byte("clip"))
			return err
		},
	} {
		done := make(chan error, 1)
		go func() { done <- read() }()
		select {
		case err := <-done:
			if !errors.Is(err, files.ErrNotRegular) {
				t.Errorf("%s：%v，要 ErrNotRegular", name, err)
			}
		case <-time.After(2 * time.Second):
			t.Errorf("%s：卡在管道上", name)
		}
	}
}
