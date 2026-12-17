package testutil

import (
	"syscall"
	"testing"
)

// Immutable 让 path 写不动、权限位不变（macOS 的 chflags uchg：写的时候 EPERM），测试完还原，不然 TempDir 删不掉。
// 设不了就跳过测试；别的系统上没有不用 root 就能做到的，也跳过。
func Immutable(t testing.TB, path string) {
	t.Helper()
	const ufImmutable = 0x2 // syscall 里没有这个常量
	if err := syscall.Chflags(path, ufImmutable); err != nil {
		t.Skipf("设不了 uchg：%v", err)
	}
	t.Cleanup(func() { syscall.Chflags(path, 0) })
}
