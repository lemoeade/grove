package app

import (
	"slices"
	"strings"
	"testing"

	"github.com/lemoeade/grove/internal/testutil"
)

// 未跟踪的嵌套仓库（ls-files 列成 "vendor/dep/"）：文件树里是一行有名字的灰目录，展开时从磁盘读一层；
// 不进文件列表（快速打开、筛选不会给出打不开的 "vendor/dep/"），也没有名字空着的行。
func TestTreeUntrackedNestedRepo(t *testing.T) {
	o := testutil.NewRepo(t, "outer")
	o.Write("a.txt", "a\n")
	o.Commit("init")
	o.Git("init", "-q", "vendor/dep")
	o.Write("vendor/dep/x.go", "package dep\n")
	a, wait := newTestApp(t, testutil.Workspace(t, o.Root))
	r := a.Ws.Current()
	a.Tree().EnsureFiles(r)
	wait("读文件列表", func() bool { return FilesOf(r).Loaded })
	if slices.ContainsFunc(FilesOf(r).Paths, func(p string) bool { return p == "vendor/dep/" || p == "vendor/dep" }) {
		t.Fatalf("嵌套仓库进了文件列表：%q", FilesOf(r).Paths)
	}
	a.Tree().Reveal(r, "vendor/dep")
	FilesOf(r).ReadLazy(r.Root)
	var dep *TreeRow
	for _, row := range a.Tree().TreeRows() {
		if !row.Root && row.Name == "" && row.More == 0 {
			t.Errorf("名字空着的行：%+v", row)
		}
		if row.Path == "vendor/dep" {
			dep = &row
		}
	}
	if dep == nil || !dep.Dir || !dep.Ignored || dep.Name != "dep" {
		t.Fatalf("嵌套仓库那一行：%+v", dep)
	}
	FilesOf(r).Open["vendor/dep"] = true
	FilesOf(r).ReadLazy(r.Root)
	var names []string
	for _, row := range a.Tree().TreeRows() {
		if strings.HasPrefix(row.Path, "vendor/dep/") {
			names = append(names, row.Name)
		}
	}
	if !slices.Contains(names, "x.go") {
		t.Errorf("展开嵌套仓库：%q", names)
	}
}
