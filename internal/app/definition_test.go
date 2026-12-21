package app

import (
	"slices"
	"strings"
	"testing"

	"github.com/lemoeade/grove/internal/app/langclient"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/text"
)

// symLocs 是列表里每项的 "名字 在哪"。
func symLocs(items []PaletteItem) []string {
	var out []string
	for _, it := range items {
		out = append(out, it.Text+" "+it.Loc)
	}
	return out
}

// 跳到定义（三个仓库）：同文件的直接跳；`util.Parse` 按限定词挑 util 目录那个（别的仓库也有 Parse）；
// Shared 在 beta、gamma 都有、离得一样远，开面板只列两处同名的；本身就是定义、哪里都没有的提示一下；
// 索引建着时先等，建完接着跳；‹ 回到点的地方。
func TestGoToDefinition(t *testing.T) {
	alpha, beta, gamma, ws := testutil.ThreeRepos(t)
	alpha.Write("main.go", "package main\n\nfunc main() {\n\thelper()\n\tutil.Parse()\n\tShared()\n\tnowhere()\n}\n\nfunc helper() {}\n")
	alpha.Write("util/parse.go", "package util\n\nfunc Parse() {}\n")
	alpha.Commit("go")
	beta.Write("other/parse.go", "package other\n\nfunc Parse() {}\n")
	beta.Write("shared.go", "package beta\n\nfunc Shared() {}\n")
	beta.Commit("go")
	gamma.Write("shared.go", "package gamma\n\nfunc Shared() {}\n")
	gamma.Commit("go")
	a, wait := newTestApp(t, ws)
	t.Cleanup(a.Close)
	d := a.Ed().OpenFile(a.Ws.Repos[0], "main.go", true)
	wait("读好", func() bool { return d.Buf != nil && !d.Loading })
	if !langclient.CanGoToDefinition(d) {
		t.Fatal("Go 文件应能跳到定义")
	}
	at := func(line, col int) int {
		off := d.Buf.Offset(text.Pos{Line: line, Col: col})
		d.Select(off, off)
		return off
	}
	back := func() {
		if a.Ed().OpenFile(a.Ws.Repos[0], "main.go", true) != d {
			t.Fatal("回 main.go 开了新标签")
		}
	}
	idle := func() {
		wait("索引", func() bool { act := a.LSP().Activity(); return !act.Indexing && !act.Defining })
	}

	// 第一次：文件列表都还没读、索引还没建，等好了接着跳（helper 在这个文件里）
	a.LSP().GoToDefinition(d, at(3, 3))
	idle()
	if a.Ed().CurrentDoc() != d || d.CaretPos().Line != 9 {
		t.Fatalf("helper 应跳到第 10 行，在 %s:%d（%s）", a.Ed().CurrentDoc().Rel, d.CaretPos().Line, a.Ws.saying.Text)
	}
	a.Ed().Back()
	if d.CaretPos().Line != 3 {
		t.Errorf("‹ 应回到第 4 行，在 %d", d.CaretPos().Line)
	}

	// util.Parse：别的仓库也有 Parse，按限定词挑 alpha/util
	a.LSP().GoToDefinition(d, at(4, 8))
	idle()
	if c := a.Ed().CurrentDoc(); c.Root != alpha.Root || c.Rel != "util/parse.go" {
		t.Fatalf("util.Parse 跳到 %s/%s", c.Root, c.Rel)
	}
	wait("跳到行", func() bool { c := a.Ed().CurrentDoc(); return c.Buf != nil && c.CaretPos().Line == 2 })
	back()

	// Shared：beta、gamma 各一处，开面板列同名的两处
	a.LSP().GoToDefinition(d, at(5, 2))
	idle()
	if !a.Ws.Palette.Open || a.Ws.Palette.Text != "#Shared" {
		t.Fatalf("Shared 有两处应开面板：%v %q", a.Ws.Palette.Open, a.Ws.Palette.Text)
	}
	a.Palette().UpdatePalette()
	if got := symLocs(a.Ws.Palette.Items); !slices.Equal(got, []string{"Shared beta/shared.go:3", "Shared gamma/shared.go:3"}) {
		t.Fatalf("面板：%q（%s）", got, a.Ws.Palette.Note)
	}
	a.Palette().AcceptPalette(1)
	if c := a.Ed().CurrentDoc(); c.Root != gamma.Root || c.Rel != "shared.go" {
		t.Fatalf("选第二个打开了 %s/%s", c.Root, c.Rel)
	}
	back()
	// 改了输入就是普通的按名字找
	a.Palette().OpenPalette("#Shared")
	a.Palette().UpdatePalette()
	if a.Ws.Palette.defs != "" {
		t.Error("自己开的面板不该带着跳到定义的列表")
	}
	a.Palette().ClosePalette()

	// 本身就是定义、哪里都没有
	a.LSP().GoToDefinition(d, at(9, 7))
	if a.Ws.saying.Text != i18n.Tf("这里就是 %s 的定义", "helper") {
		t.Errorf("在定义上：%q", a.Ws.saying.Text)
	}
	a.LSP().GoToDefinition(d, at(6, 3))
	if a.Ws.saying.Text != i18n.Tf("没找到 %s 的定义", "nowhere") || a.Ed().CurrentDoc() != d {
		t.Errorf("没有定义：%q", a.Ws.saying.Text)
	}

	// 没保存的改动也算：在这个文件里新加的函数
	d.Buf.Edit(text.Edit{Start: d.Buf.Len(), End: d.Buf.Len(), Text: "\nfunc nowhere() {}\n"})
	a.LSP().GoToDefinition(d, at(6, 3))
	if d.CaretPos().Line != 11 {
		t.Errorf("新加的 nowhere 应跳到第 12 行，在 %d（%s）", d.CaretPos().Line, a.Ws.saying.Text)
	}

	// 不是文件的标签没有跳到定义
	if langclient.CanGoToDefinition(&docs.Doc{Kind: docs.SearchDoc, Document: &docs.Document{}}) {
		t.Error("搜索结果不该能跳到定义")
	}
	if !strings.HasPrefix(Find("editor.goToDefinition").Hint, "F12") {
		t.Errorf("跳到定义的快捷键提示：%q", Find("editor.goToDefinition").Hint)
	}
}

// 工作区符号（⌘T / "#"）的面板：回车打开文件跳到那一行，记进最近跳过的（空查询时列出来）。索引本身的测试在 langclient。
func TestSymbolPalette(t *testing.T) {
	one := testutil.NewRepo(t, "one")
	one.Write("pkg/lib.go", "package pkg\n\nfunc Lib2() {}\n")
	one.Commit("初始")
	two := testutil.NewRepo(t, "two")
	two.Write("tool.py", "def main():\n    pass\n")
	two.Commit("初始")
	a, wait := newTestApp(t, testutil.Workspace(t, one.Root, two.Root))
	t.Cleanup(a.Close)
	p := &a.Ws.Palette
	find := func(q string) []string {
		t.Helper()
		p.Text = "#" + q
		wait("建索引", func() bool {
			a.Palette().UpdatePalette()
			return FilesOf(a.Ws.Repos[0]).Loaded && FilesOf(a.Ws.Repos[1]).Loaded && !a.LSP().Activity().Indexing
		})
		a.Palette().UpdatePalette()
		return symLocs(p.Items)
	}
	a.Palette().OpenPalette("#")
	if got := find("lib2"); !slices.Equal(got, []string{"Lib2 one/pkg/lib.go:3"}) {
		t.Fatalf("#lib2：%q（%q）", got, p.Note)
	}
	a.Palette().AcceptPalette(0)
	if cur := a.Ed().CurrentDoc(); cur == nil || cur.Rel != "pkg/lib.go" || p.Open {
		t.Fatalf("回车没打开 pkg/lib.go：%+v", cur)
	}
	cur := a.Ed().CurrentDoc()
	wait("读 lib.go", func() bool { return cur.Buf != nil })
	if pos, _ := cur.Cursor(); pos.Line != 2 {
		t.Errorf("光标在 %+v，应在 Lib2 那行", pos)
	}
	a.Palette().OpenPalette("#")
	if got := find(""); !slices.Equal(got, []string{"Lib2 one/pkg/lib.go:3"}) || !strings.Contains(p.Note, "名字@符号") {
		t.Errorf("空查询应列最近跳过的符号：%q %q", got, p.Note)
	}
}
