package safefile

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// Replace：没有的新建、有的换掉，权限位照给的；换不成时原来的不动、不留临时文件。
func TestReplace(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "a.json")
	for _, w := range []struct {
		fn   func(string, []byte, os.FileMode) error
		text string
		mode os.FileMode
	}{{Replace, "one", 0o600}, {Replace, "two", 0o644}, {ReplaceNoSync, "", 0o600}} {
		if err := w.fn(p, []byte(w.text), w.mode); err != nil {
			t.Fatal(err)
		}
		if b, err := os.ReadFile(p); err != nil || string(b) != w.text {
			t.Errorf("内容 %q, %v，要 %q", b, err, w.text)
		}
		if fi, err := os.Stat(p); err != nil || runtime.GOOS != "windows" && fi.Mode().Perm() != w.mode {
			t.Errorf("权限位 %v, %v，要 %v", fi.Mode(), err, w.mode)
		}
	}

	sub := filepath.Join(dir, "sub")
	if err := os.MkdirAll(filepath.Join(sub, "x"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := Replace(sub, []byte("x"), 0o600); err == nil {
		t.Error("目录换成了文件")
	}
	if err := Replace(filepath.Join(dir, "none", "a"), nil, 0o600); err == nil {
		t.Error("目录不在也写成了")
	}
	if es, _ := os.ReadDir(dir); len(es) != 2 {
		t.Errorf("留下了别的文件：%v", es)
	}
}
