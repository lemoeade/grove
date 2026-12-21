package app

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lemoeade/grove/internal/repo"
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

// TestRepoOfPath 验证 .. 前缀文件名（..env / ...md）以及嵌套仓库的最长前缀匹配。
func TestRepoOfPath(t *testing.T) {
	base := t.TempDir()
	outer := repo.New(filepath.Join(base, "outer"))
	nested := repo.New(filepath.Join(base, "outer", "sub"))
	ws := &Workspace{Repos: []*Repo{outer, nested}}

	// .. 开头的文件名仍在 outer 内
	for _, name := range []string{"..env", "...md", "dir/..hidden"} {
		r, rel := ws.repoOfPath(filepath.Join(outer.Root, filepath.FromSlash(name)))
		if r != outer || rel != name {
			t.Errorf("repoOfPath(%q) = (%v, %q)，期望 (outer, %q)", name, r, rel, name)
		}
	}

	// 嵌套仓库里的文件应匹配最深（最长前缀）的 nested，而非排在前面的 outer
	r, rel := ws.repoOfPath(filepath.Join(nested.Root, "pkg", "a.go"))
	if r != nested || rel != "pkg/a.go" {
		t.Errorf("嵌套仓库 repoOfPath = (%v, %q)，期望 (nested, pkg/a.go)", r, rel)
	}

	// 仓库外的文件不能误匹配
	if r, rel := ws.repoOfPath(filepath.Join(base, "other", "x.go")); r != nil || rel != "" {
		t.Errorf("仓库外路径误匹配：(%v, %q)", r, rel)
	}
	if r, rel := ws.repoOfPath(filepath.Join(base, "outer2", "x.go")); r != nil || rel != "" {
		t.Errorf("同前缀兄弟目录误匹配：(%v, %q)", r, rel)
	}
}

// 列表里有仓库套着仓库（外层排在前面）：终端、Markdown 里的链接点开里层的文件，和从文件树打开的是同一个标签。
// 按外层仓库开会是另一个标签、另一份缓冲区，两边各存各的就互相盖掉。
func TestLinkIntoNestedRepo(t *testing.T) {
	o := testutil.NewRepo(t, "outer")
	o.Write("a.txt", "a\n")
	o.Commit("init")
	o.Git("init", "-q", "dep")
	o.Write("dep/x.go", "package dep\n")
	dep := filepath.Join(o.Root, "dep")
	a, wait := newTestApp(t, testutil.Workspace(t, o.Root, dep))
	t.Cleanup(a.Close)
	d := a.Ed().OpenFile(a.Ws.Repos[1], "x.go", true)
	wait("读文件", func() bool { return d.Buf != nil && !d.Loading })
	if !a.MD().OpenLink(o.Root, "dep/x.go") {
		t.Fatal("链接没打开")
	}
	if got := a.Ed().CurrentDoc(); got != d || len(a.Ed().AllDocs()) != 1 {
		t.Fatalf("同一个文件开了两个标签：%+v 和 %+v", d.Key(), got.Key())
	}

	// 路径是经符号链接写的，也按解开以后最里层的仓库认
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(o.Root, alias); err != nil {
		t.Fatal(err)
	}
	if r, rel := a.MD().linkRepo(filepath.Join(alias, "dep", "x.go")); r != a.Ws.Repos[1] || rel != "x.go" {
		t.Errorf("经符号链接：(%v, %q)", r, rel)
	}
	if r, rel := a.MD().linkRepo(dep); r != a.Ws.Repos[1] || rel != "" {
		t.Errorf("里层仓库的根：(%v, %q)", r, rel)
	}
}

// 把套着工作区里别的仓库的文件夹移到废纸篓：外层的树不列里面那个仓库，问话里要说它会一起走、它开着的标签有几个没保存；
// 移走以后没改过的标签跟着关，改过的留着。
func TestTrashFolderWithNestedRepo(t *testing.T) {
	outer := testutil.NewRepo(t, "outer")
	outer.Write("pkg/own.txt", "own\n")
	outer.Write("top.txt", "top\n")
	outer.Commit("1")
	inner := filepath.Join(outer.Root, "pkg", "inner")
	outer.Git("init", "-q", inner)
	outer.Write("pkg/inner/a.txt", "a\n")
	outer.Write("pkg/inner/b.txt", "b\n")
	a, wait := newTestApp(t, testutil.Workspace(t, outer.Root, inner))
	trash, moved := fakeTrash(t)
	a.W.Host.Trash = trash
	o, i := a.Ws.Repos[0], a.Ws.Repos[1]
	dirty, clean := a.Ed().OpenFile(i, "a.txt", true), a.Ed().OpenFile(i, "b.txt", true)
	wait("读文件", func() bool { return dirty.Buf != nil && clean.Buf != nil })
	dirty.Buf.Set("mine\n")

	a.Tree().TrashPath(o, "top.txt", false)
	if msg := a.Win().Confirming().Message; strings.Contains(msg, "inner") || strings.Contains(msg, "没保存") {
		t.Errorf("和里面的仓库不相干：%q", msg)
	}
	a.Win().Cancel()
	a.Tree().TrashPath(o, "pkg", true)
	msg := a.Win().Confirming().Message
	if !strings.Contains(msg, "仓库，会一起移过去：inner") || !strings.Contains(msg, "有 1 个打开的标签改了没保存") {
		t.Errorf("该说里面的仓库和没保存的标签：%q", msg)
	}
	a.Win().Cancel()
	a.Tree().TrashRows([]TreeRow{{Repo: o, Path: "pkg", Dir: true}, {Repo: o, Path: "top.txt"}})
	if msg := a.Win().Confirming().Message; !strings.Contains(msg, "inner") || !strings.Contains(msg, "有 1 个打开的标签改了没保存") {
		t.Errorf("几项一起移的也要说：%q", msg)
	}
	a.Win().Accept()
	wait("移走", func() bool { return len(moved()) == 2 })
	wait("没改过的标签跟着关", func() bool { return a.Ed().GroupOf(clean) == nil })
	if a.Ed().GroupOf(dirty) == nil {
		t.Error("没保存的标签该留着")
	}
}
