//go:build unix

package testutil

import (
	"syscall"
	"testing"
)

// Fifo 在 path 建一个命名管道：读它会一直等，拿来测“只读普通文件”的地方。Windows 上没有，跳过测试。
func Fifo(t testing.TB, path string) {
	t.Helper()
	if err := syscall.Mkfifo(path, 0o600); err != nil {
		t.Fatalf("mkfifo %s: %v", path, err)
	}
}
