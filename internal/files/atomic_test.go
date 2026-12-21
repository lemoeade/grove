//go:build unix

package files

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"golang.org/x/sys/unix"
)

func inode(t *testing.T, path string) uint64 {
	t.Helper()
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return fi.Sys().(*syscall.Stat_t).Ino
}

// 已有的文件：换上去的是新写好的一份（inode 变了），权限位和扩展属性照旧，目录里不留临时文件。
func TestWriteAtomicReplaces(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "a.sh")
	if err := os.WriteFile(p, []byte("old\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := unix.Setxattr(p, "com.example.tag", []byte("red"), 0); err != nil {
		t.Skipf("这个文件系统不支持扩展属性：%v", err)
	}
	before := inode(t, p)
	if err := WriteAtomic(p, []byte("new\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(p); string(b) != "new\n" {
		t.Fatalf("内容 = %q", b)
	}
	if inode(t, p) == before {
		t.Error("还是原来的 inode：是原地截断再写的，中途出事会丢文件")
	}
	if fi, _ := os.Stat(p); fi.Mode().Perm() != 0o755 {
		t.Errorf("权限位 = %v，要保持 0755", fi.Mode().Perm())
	}
	val := make([]byte, 16)
	if n, err := unix.Getxattr(p, "com.example.tag", val); err != nil || string(val[:n]) != "red" {
		t.Errorf("扩展属性 = %q, %v，要原样带过来", val[:max(n, 0)], err)
	}
	es, _ := os.ReadDir(dir)
	if len(es) != 1 {
		t.Errorf("目录里多了东西：%v", es)
	}
}

// 写临时文件那一步失败（这里：目录不让建文件之后文件本身也只读）时原文件一个字不少。
func TestWriteAtomicKeepsOldOnFailure(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root 不受权限位限制")
	}
	dir := t.TempDir()
	p := filepath.Join(dir, "a.txt")
	if err := os.WriteFile(p, []byte("old\n"), 0o444); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(dir, 0o755) })
	if err := WriteAtomic(p, []byte("new\n"), 0o644); err == nil {
		t.Fatal("只读文件 + 只读目录，要报错")
	}
	if b, _ := os.ReadFile(p); string(b) != "old\n" {
		t.Fatalf("失败后内容 = %q，要还是旧的", b)
	}
}

// 盘满时建不了临时文件（或抄不了扩展属性）：不能退回原地写，那样先截断、再写不进去，原来的就没了。
// 只是目录不让建（只有文件本身可写）的照旧原地写。
func TestWriteAtomicFullDisk(t *testing.T) {
	old := createTemp
	t.Cleanup(func() { createTemp = old })
	p := filepath.Join(t.TempDir(), "a.txt")
	for _, c := range []struct {
		why  error
		want string
	}{{syscall.ENOSPC, "old"}, {syscall.EDQUOT, "old"}, {syscall.EIO, "old"}, {syscall.EACCES, "new"}} {
		if err := os.WriteFile(p, []byte("old"), 0o644); err != nil {
			t.Fatal(err)
		}
		createTemp = func(dir, _ string) (*os.File, error) {
			return nil, &os.PathError{Op: "open", Path: dir, Err: c.why}
		}
		err := WriteAtomic(p, []byte("new"), 0o644)
		if got, _ := os.ReadFile(p); string(got) != c.want {
			t.Errorf("%v：文件里是 %q，应为 %q", c.why, got, c.want)
		}
		if failed := errors.Is(err, c.why); failed != (c.want == "old") {
			t.Errorf("%v：返回 %v", c.why, err)
		}
	}
}

// 文件本身只读（0444）即使所在目录可写（0755），WriteAtomic 也不能借 rename 偷偷覆盖，要报错且保留旧内容。
func TestWriteAtomicReadOnlyFileInWritableDir(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root 不受权限位限制")
	}
	dir := t.TempDir()
	p := filepath.Join(dir, "ro.txt")
	if err := os.WriteFile(p, []byte("keep\n"), 0o444); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(p, 0o644) })
	if err := WriteAtomic(p, []byte("overwrite\n"), 0o644); err == nil {
		t.Fatal("只读文件在可写目录里也不该被 rename 覆盖")
	}
	if b, _ := os.ReadFile(p); string(b) != "keep\n" {
		t.Fatalf("内容被改成了 %q", b)
	}
	if es, _ := os.ReadDir(dir); len(es) != 1 {
		t.Errorf("留下了临时文件：%v", es)
	}
}

// 换 inode 会改掉别的东西的几种：仍旧原地写。
func TestWriteAtomicInPlace(t *testing.T) {
	dir := t.TempDir()

	// 符号链接：写到它指的文件，链接还是链接
	target := filepath.Join(dir, "target.txt")
	link := filepath.Join(dir, "link.txt")
	os.WriteFile(target, []byte("old\n"), 0o600)
	if err := os.Symlink("target.txt", link); err != nil {
		t.Fatal(err)
	}
	if err := WriteAtomic(link, []byte("via link\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Lstat(link); fi.Mode()&os.ModeSymlink == 0 {
		t.Error("符号链接被换成了普通文件")
	}
	if b, _ := os.ReadFile(target); string(b) != "via link\n" {
		t.Errorf("链接指的文件 = %q", b)
	}
	if fi, _ := os.Stat(target); fi.Mode().Perm() != 0o600 {
		t.Errorf("链接指的文件权限位 = %v，要保持 0600", fi.Mode().Perm())
	}

	// 硬链接：两个名字都要看到新内容
	a, b := filepath.Join(dir, "a.txt"), filepath.Join(dir, "b.txt")
	os.WriteFile(a, []byte("old\n"), 0o644)
	if err := os.Link(a, b); err != nil {
		t.Fatal(err)
	}
	ino := inode(t, a)
	if err := WriteAtomic(a, []byte("both\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(b); string(got) != "both\n" || inode(t, a) != ino {
		t.Errorf("硬链接的另一个名字 = %q（inode 变了=%v），要跟着变", got, inode(t, a) != ino)
	}

	// 还没有的文件：按 mode 新建
	n := filepath.Join(dir, "new.txt")
	if err := WriteAtomic(n, []byte("x"), 0o640); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(n); err != nil || fi.Mode().Perm() != 0o640 {
		t.Errorf("新建 = %v, %v", fi, err)
	}

	// 目录里建不了临时文件、文件本身可写：原地写
	ro := filepath.Join(dir, "ro")
	os.Mkdir(ro, 0o755)
	f := filepath.Join(ro, "f.txt")
	os.WriteFile(f, []byte("old\n"), 0o644)
	os.Chmod(ro, 0o555)
	t.Cleanup(func() { os.Chmod(ro, 0o755) })
	if os.Geteuid() != 0 {
		if err := WriteAtomic(f, []byte("in place\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if got, _ := os.ReadFile(f); string(got) != "in place\n" {
			t.Errorf("只读目录里的文件 = %q", got)
		}
	}
	for _, e := range must(os.ReadDir(dir)) {
		if strings.HasPrefix(e.Name(), ".") {
			t.Errorf("留下了临时文件 %s", e.Name())
		}
	}
}

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

// 一次保存要落盘（F_FULLFSYNC），量一下：Replace All / 重命名符号一次写几百个文件时这个数乘上去。
func BenchmarkWriteAtomic(b *testing.B) {
	p := filepath.Join(b.TempDir(), "a.txt")
	data := []byte(strings.Repeat("line\n", 2000))
	os.WriteFile(p, data, 0o644)
	for b.Loop() {
		if err := WriteAtomic(p, data, 0o644); err != nil {
			b.Fatal(err)
		}
	}
}
