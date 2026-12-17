package app

import (
	"strings"
	"testing"

	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/snippets"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/text"
)

// 状态栏选的语言、缩进记进会话（Tab.Lang / Tab.Indent），重开窗口和 ⇧⌘T 都放回；和设置一样的缩进不另记，
// 设置定了几格时选"跟文件里用的"记成 auto。
func TestDocLookSession(t *testing.T) {
	_, ws := testutil.TempRepo(t)
	stateDir := t.TempDir()
	a, wait := newTestAppIn(t, ws, stateDir)
	a.W.Shared.Settings.Indent = "4"
	d := a.Ed().OpenFile(a.Ws.Repos[0], "a.txt", true)
	wait("读好", func() bool { return d.Buf != nil && !d.Loading })
	a.Repos().SetDocLang(d, "Python")
	a.Repos().SetDocIndent(d, "4")
	if d.Lang != "Python" || d.Indent != "" || d.Buf.Language() == nil || d.Buf.Language().Name != "Python" {
		t.Fatalf("选 Python、4 个空格：%q %q", d.Lang, d.Indent)
	}
	a.Repos().SetDocIndent(d, "")
	if d.Indent != docs.IndentAuto || a.Repos().DocIndent(d) != "" {
		t.Fatalf("跟文件里用的：%q", d.Indent)
	}
	a.Repos().SetDocIndent(d, "2")
	if tab, _ := sessionTab(d); tab.Lang != "Python" || tab.Indent != "2" {
		t.Fatalf("会话里记成 %+v", tab)
	}
	a.Flush()
	a.Close()
	st, err := loadState(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	if s := st.Sessions[ws]; s == nil || len(s.Tabs) != 1 || s.Tabs[0].Lang != "Python" || s.Tabs[0].Indent != "2" {
		t.Fatalf("存的是 %+v", s)
	}

	b, wait := newTestAppIn(t, ws, stateDir)
	b.Space().restoreTabs()
	t.Cleanup(b.Close)
	bd := b.Ws.Editor.Docs[0]
	wait("重开读完", func() bool { return bd.Buf != nil && !bd.Loading })
	if l := bd.Buf.Language(); l == nil || l.Name != "Python" || bd.Indent != "2" || b.MD().IndentLabel(bd) != "空格 2" {
		t.Fatalf("重开：%v %q %q", l, bd.Indent, b.MD().IndentLabel(bd))
	}
	b.Ed().CloseDoc(bd)
	b.Ed().ReopenClosed()
	again := b.Ed().CurrentDoc()
	wait("⇧⌘T 读完", func() bool { return again.Buf != nil && !again.Loading })
	if l := again.Buf.Language(); l == nil || l.Name != "Python" || again.Indent != "2" {
		t.Fatalf("⇧⌘T：%v %q", l, again.Indent)
	}
	b.Repos().SetDocLang(again, "")
	if l := again.Buf.Language(); l != nil || again.Lang != "" { // a.txt 按文件名是纯文本
		t.Fatalf("回到按文件名：%v %q", l, again.Lang)
	}
	if tab, _ := sessionTab(again); tab.Lang != "" {
		t.Errorf("回到按文件名还记着 %q", tab.Lang)
	}
}

// 自动时状态栏写的、交给格式化的缩进是文件里用的，不是语言的习惯；选过的、设置里定的压过它；改了内容、换了语言跟着变。
func TestIndentOfFile(t *testing.T) {
	a, _ := newTestApp(t, testutil.Workspace(t, testutil.NewRepo(t, "r").Root))
	open := func(name, src string) *docs.Doc {
		d := docs.NewFile(a.Ws.Repos[0].Root, name)
		d.Buf = text.NewBuffer(src)
		d.Buf.SetLanguage(text.LanguageFor(name))
		return d
	}
	js := open("four.js", "function f() {\n    if (a) {\n        b\n    }\n}\n")
	for _, c := range []struct {
		d    *docs.Doc
		want string
	}{
		{js, "空格 4"},
		{open("two.py", "def f():\n  if a:\n    b\n"), "空格 2"},
		{open("tab.ts", "function f() {\n\tb\n}\n"), "Tab 2"},
		{open("new.js", ""), "空格 2"},
		{open("new.go", ""), "Tab 4"},
	} {
		if got := a.MD().IndentLabel(c.d); got != c.want {
			t.Errorf("%s：%q，要 %q", c.d.Rel, got, c.want)
		}
	}
	a.LSP().InsertSnippet(js, snippets.Snippet{Body: "x {\n\ty\n}\n"}) // 片段的一级缩进也是它
	if !strings.HasPrefix(js.Buf.String(), "x {\n    y\n}\n") {
		t.Errorf("插片段的缩进：%q", js.Buf.String())
	}
	js.Buf.Set("function f() {\n\tb\n}\n")
	if got := a.MD().IndentLabel(js); got != "Tab 2" {
		t.Errorf("内容换成 Tab 之后 %q", got)
	}
	js.Buf.Set("")
	js.Buf.SetLanguage(text.LanguageFor("a.py"))
	if got := a.MD().IndentLabel(js); got != "空格 4" {
		t.Errorf("换了语言之后 %q", got)
	}
	js.Buf.Set("a {\n    b\n}\n")
	a.W.Shared.Settings.Indent = "8"
	if got := a.MD().IndentLabel(js); got != "空格 8" {
		t.Errorf("设置里定了 8：%q", got)
	}
	js.Indent = docs.IndentAuto
	if got := a.MD().IndentLabel(js); got != "空格 4" {
		t.Errorf("这个文件选了跟文件里用的：%q", got)
	}
}
