package testutil

import (
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

// 搭一个临时仓库要跑十来条 git（每条十毫秒左右），几百个测试各搭一遍比测试本身还久：同样的仓库一个测试进程里只真的搭一次，
// 记在内存里，后面的照着写出来。

// templates 是搭过的仓库，按 key。
var templates struct {
	sync.Mutex
	m map[string][]treeFile
}

// treeFile 是记下的一个目录或文件。
type treeFile struct {
	rel  string
	mode fs.FileMode
	data []byte
}

// templated 建一个叫 name 的临时仓库，内容是 build 搭的那样。key 说是哪一种：一样的 key，build 搭出来的得一样，
// 里面不能有绝对路径（子模块、链接的工作树）。
func templated(t testing.TB, key, name string, build func(r *Repo)) *Repo {
	t.Helper()
	r := &Repo{t: t, Root: filepath.Join(t.TempDir(), name)}
	key += "\x00" + Author
	templates.Lock()
	tree, ok := templates.m[key]
	templates.Unlock()
	if ok {
		writeTree(t, r.Root, tree)
		if _, err := os.Stat(filepath.Join(r.Root, ".git", "index")); err == nil {
			r.Git("update-index", "-q", "--refresh") // 索引里记的是原来那些文件的 inode 和时间
		}
		return r
	}
	if err := os.MkdirAll(r.Root, 0o755); err != nil {
		t.Fatal(err)
	}
	build(r)
	tree = readTree(t, r.Root)
	templates.Lock()
	defer templates.Unlock()
	if templates.m == nil {
		templates.m = map[string][]treeFile{}
	}
	templates.m[key] = tree
	return r
}

// readTree 读 root 下的全部目录和文件，外面的在里面的前面。
func readTree(t testing.TB, root string) []treeFile {
	t.Helper()
	var tree []treeFile
	err := filepath.WalkDir(root, func(p string, e fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		fi, err := e.Info()
		if err != nil {
			return err
		}
		f := treeFile{mode: fi.Mode()}
		if f.rel, err = filepath.Rel(root, p); err != nil || e.IsDir() {
			tree = append(tree, f)
			return err
		}
		f.data, err = os.ReadFile(p)
		tree = append(tree, f)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return tree
}

// writeTree 把 tree 写到 root 下。
func writeTree(t testing.TB, root string, tree []treeFile) {
	t.Helper()
	for _, f := range tree {
		p := filepath.Join(root, f.rel)
		var err error
		if f.mode.IsDir() {
			err = os.MkdirAll(p, 0o755)
		} else {
			err = os.WriteFile(p, f.data, f.mode.Perm())
		}
		if err != nil {
			t.Fatal(err)
		}
	}
}
