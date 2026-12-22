package testutil

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"golang.org/x/text/encoding"
)

// ReadFile 是文件 p 现在的内容，读不了就 Fatal。
func ReadFile(t testing.TB, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// Exists 是 p 在不在（符号链接看它自己，不看指向的）。
func Exists(p string) bool {
	_, err := os.Lstat(p)
	return err == nil
}

// RealPath 是 p 解开符号链接的样子（macOS 的临时目录在 /var 底下，/var 是个链接）。
func RealPath(t testing.TB, p string) string {
	t.Helper()
	r, err := filepath.EvalSymlinks(p)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// Script 在临时目录里写一个可执行的 sh 脚本，返回它的路径。
func Script(t testing.TB, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "script.sh")
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

// Encode 把 s 转成编码 e 的字节。
func Encode(t testing.TB, e encoding.Encoding, s string) []byte {
	t.Helper()
	b, err := e.NewEncoder().Bytes([]byte(s))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// HeapMB 是垃圾回收以后堆上还活着多少 MB。
func HeapMB() float64 {
	runtime.GC()
	runtime.GC()
	var s runtime.MemStats
	runtime.ReadMemStats(&s)
	return float64(s.HeapAlloc) / (1 << 20)
}
