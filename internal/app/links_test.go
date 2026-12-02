package app

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/workspace"
)

// 终端里 ⌘点击：仓库里的 path:行 固定打开并跳行、相对终端目录、~/、file://、目录在文件树里显示；
// 仓库外的文件也能开；网址和找不到的路径交回给终端。
func TestOpenLink(t *testing.T) {
	root, ws := testutil.TempRepo(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	outside := filepath.Join(home, "notes.txt")
	if err := os.WriteFile(outside, []byte("一\n二\n三\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "docs"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "docs", "guide.md"), []byte("# 指南\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	a, wait := newTestApp(t, ws)
	r := a.Ws.Repos[0]
	loaded := func(d *docs.Doc) func() bool { return func() bool { return !d.Loading && d.Buf != nil } }
	line := func(d *docs.Doc) int { p, _ := d.Cursor(); return p.Line }

	for _, link := range []string{"https://example.org", "mailto:a@b.c", "nope.txt:3", "/no/such/file"} {
		if a.MD().OpenLink(root, link) {
			t.Errorf("%q 不该由应用打开", link)
		}
	}
	if len(a.Ws.Editor.Docs) != 0 {
		t.Fatalf("没打开东西却多了标签：%d", len(a.Ws.Editor.Docs))
	}

	if !a.MD().OpenLink(root, "a.txt:20") || !a.Win().WantsFocus(FocusEditor) {
		t.Fatal("a.txt:20 没打开")
	}
	d := a.Ed().CurrentDoc()
	if d.Rel != "a.txt" || !d.Pinned || d.Kind != docs.File {
		t.Fatalf("a.txt:20 打开的是 %+v", d)
	}
	wait("读 a.txt", loaded(d))
	if line(d) != 19 {
		t.Fatalf("a.txt:20 光标在第 %d 行", line(d)+1)
	}

	// 相对终端现在的目录：在 docs 里 ⌘点 ../a.txt:5:3
	if !a.MD().OpenLink(filepath.Join(root, "docs"), "../a.txt:5:3") {
		t.Fatal("../a.txt:5:3 没打开")
	}
	if c := a.Ed().CurrentDoc(); c != d || line(d) != 4 {
		t.Fatalf("../a.txt:5:3 应在同一个标签里跳到第 5 行：%v 第 %d 行", c == d, line(d)+1)
	}
	if !a.MD().OpenLink(filepath.Join(root, "docs"), "guide.md") || a.Ed().CurrentDoc().Rel != "docs/guide.md" {
		t.Fatalf("docs 里的 guide.md 没打开：%+v", a.Ed().CurrentDoc())
	}

	// file:// 和 ~/ 都能开仓库外的文件
	if !a.MD().OpenLink(root, "file://"+root+"/README.md") || a.Ed().CurrentDoc().Rel != "README.md" {
		t.Fatalf("file:// 没打开 README.md：%+v", a.Ed().CurrentDoc())
	}
	if !a.MD().OpenLink(root, "~/notes.txt:2") {
		t.Fatal("~/notes.txt:2 没打开")
	}
	o := a.Ed().CurrentDoc()
	if o.Abs != outside || o.Kind != docs.File {
		t.Fatalf("~/notes.txt 打开的是 %+v", o)
	}
	wait("读 notes.txt", loaded(o))
	if line(o) != 1 {
		t.Fatalf("~/notes.txt:2 光标在第 %d 行", line(o)+1)
	}

	// 仓库里的目录：在文件树里显示；仓库外的目录交回给终端
	n := len(a.Ws.Editor.Docs)
	a.W.Lay.Sidebar = false
	if !a.MD().OpenLink(root, "./docs") || !a.W.Lay.Sidebar || a.W.Lay.SidebarMode != workspace.ModeFiles {
		t.Fatal("./docs 没在文件树里显示")
	}
	wait("文件列表", func() bool { return FilesOf(r).Loaded && a.Ws.Tree.Sel >= 0 })
	if row := a.Tree().TreeRows()[a.Ws.Tree.Sel]; !row.Dir || row.Path != "docs" {
		t.Fatalf("选中的是 %+v", row)
	}
	if a.MD().OpenLink(root, home) || len(a.Ws.Editor.Docs) != n {
		t.Fatal("仓库外的目录不该由应用打开")
	}
}

// 预览认过的行内代码记着有上限（两代各一半）：一直在问的（画着的）总留着，不问的挤掉；记的总数不过 mdCodeLinkMax。
func TestCodeLinkCacheBounded(t *testing.T) {
	st := &codeLinkState{cur: map[string]codeLink{}}
	hot := codeLink{dest: "/r/hot.go"}
	st.put("hot.go", hot)
	for i := range 3 * mdCodeLinkMax {
		st.put(fmt.Sprintf("f%d.go", i), codeLink{})
		if i%100 == 0 { // 画着的那条每帧都问：从旧的一代挪回新的
			if _, ok := st.cur["hot.go"]; !ok {
				if l, ok := st.old["hot.go"]; ok {
					st.put("hot.go", l)
				}
			}
		}
		if n := len(st.cur) + len(st.old); n > mdCodeLinkMax {
			t.Fatalf("记了 %d 条，超过 %d", n, mdCodeLinkMax)
		}
	}
	l, ok := st.cur["hot.go"]
	if !ok {
		l, ok = st.old["hot.go"]
	}
	if !ok || l.dest != hot.dest {
		t.Error("一直在问的那条被挤掉了")
	}
}
