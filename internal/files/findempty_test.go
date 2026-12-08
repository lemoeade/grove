package files

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// Windows 用的 walkEmpty 和 find 找到的一样：不进 .git 和跳过的目录、不跟符号链接、只有被跳过的目录的不算空。
func TestWalkEmpty(t *testing.T) {
	root := t.TempDir()
	for _, d := range []string{"a/b/c", "e", ".git/objects/x", "sub/.git/refs", "full", "nm/pkg/empty", "[id]/x", "i/y", "-dash", "中文/空 的"} {
		if err := os.MkdirAll(filepath.Join(root, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "full/f.txt"), []byte("f\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	links := os.Symlink(filepath.Join(root, "a"), filepath.Join(root, "full/link")) == nil // Windows 上没权限时建不了
	ctx := context.Background()
	for _, c := range []struct {
		in, skip, want []string
	}{
		{nil, nil, []string{"-dash", "[id]/x", "a/b/c", "e", "i/y", "nm/pkg/empty", "中文/空 的"}},
		{nil, []string{"nm/", "[id]", "a/b/c/"}, []string{"-dash", "e", "i/y", "中文/空 的"}},
		{[]string{"a", "a/b", "e", "-dash", "full", "没有"}, nil, []string{"-dash", "a/b/c", "e"}},
		{[]string{".git"}, nil, nil},
	} {
		if got := walkEmpty(ctx, root, c.in, c.skip); !reflect.DeepEqual(got, c.want) {
			t.Errorf("walkEmpty(%q, 跳过 %q) = %q，要 %q", c.in, c.skip, got, c.want)
		}
		if got := findEmpty(ctx, root, c.in, c.skip); !reflect.DeepEqual(got, c.want) {
			t.Errorf("findEmpty(%q, 跳过 %q) = %q，要 %q", c.in, c.skip, got, c.want)
		}
	}
	if links {
		if got := walkEmpty(ctx, root, []string{"full/link"}, nil); got != nil {
			t.Errorf("跟着符号链接进去了：%q", got)
		}
	}
	if got := walkEmpty(ctx, t.TempDir(), nil, nil); got != nil {
		t.Errorf("根自己是空的也列了：%q", got)
	}
	done, cancel := context.WithCancel(ctx)
	cancel()
	if got := walkEmpty(done, root, nil, nil); got != nil {
		t.Errorf("取消了还返回 %q", got)
	}
}
