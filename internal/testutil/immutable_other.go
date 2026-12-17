//go:build !darwin

package testutil

import "testing"

// Immutable 见 immutable_darwin.go。
func Immutable(t testing.TB, _ string) {
	t.Helper()
	t.Skip("只有 macOS 能不用 root 就让文件写不动")
}
