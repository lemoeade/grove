//go:build windows

package testutil

import "testing"

// Fifo 见 fifo_unix.go。
func Fifo(t testing.TB, _ string) {
	t.Helper()
	t.Skip("Windows 上没有命名管道文件")
}
