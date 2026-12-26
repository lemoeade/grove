package app

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/text"
)

// .editorconfig 管缩进、行尾空白、末尾换行和换行；没写的跟设置，状态栏里选过的优先；打开、改配置都不动文件。
func TestEditorConfig(t *testing.T) {
	r := testutil.NewRepo(t, "ec")
	r.Write(".editorconfig", "root = true\n[*]\nindent_style = space\nindent_size = 3\nend_of_line = lf\ntrim_trailing_whitespace = true\n"+
		"[*.md]\ntrim_trailing_whitespace = false\ninsert_final_newline = true\n[*.mk]\nindent_style = tab\ntab_width = 8\n[half.txt]\nindent_size = unset\n")
	r.Write("a.txt", "x\r\ny  \nz")
	r.Write("b.md", "b  \t\nc")
	r.Write("c.mk", "c:\n\tx\n")
	r.Write("half.txt", "a\n  b\n    c\n")
	r.Commit("init")
	a, wait := newTestApp(t, testutil.Workspace(t, r.Root))
	t.Cleanup(a.Close)
	s := a.W.Settings()
	s.Indent, s.FinalNewline = "8", true
	rp := a.Ws.Repos[0]
	a.Repos().RefreshRepo(rp, WhyManual)
	wait("读状态", idle(rp))
	open := func(rel string) *docs.Doc {
		d := a.Ed().OpenFile(rp, rel, true)
		wait("读 "+rel, func() bool { return d.Buf != nil && !d.Loading })
		return d
	}
	d := open("a.txt")
	if n, tabs := a.MD().IndentOf(d); n != 3 || tabs || d.Modified() {
		t.Fatalf("缩进 %d %v，改过 %v", n, tabs, d.Modified())
	}
	if n, tabs := a.MD().IndentOf(open("c.mk")); n != 8 || !tabs {
		t.Fatalf("mk 的缩进 %d %v", n, tabs)
	}
	if n, tabs := a.MD().IndentOf(open("half.txt")); n != 2 || tabs {
		t.Fatalf("只写了用空格，几格看文件里的：%d %v", n, tabs)
	}

	// 状态栏里另选；选回配置里的就不另记
	a.Repos().SetDocIndent(d, "8")
	if rule, picked := a.Repos().RuleIndent(d); d.Indent != "8" || a.Repos().DocIndent(d) != "8" || rule != "3" || !picked {
		t.Fatalf("另选的没优先：%q", d.Indent)
	}
	a.Repos().SetDocIndent(d, "3")
	if d.Indent != "" {
		t.Fatalf("和配置一样的另记了：%q", d.Indent)
	}

	// 保存：去行尾空白、换行换成 LF，末尾换行配置里没写，按设置补；.md 的行尾空白留着
	d.Buf.Edit(text.Edit{Start: d.Buf.Len(), End: d.Buf.Len(), Text: "!"})
	if err := a.Ed().WriteDoc(d, true); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, r.Root, "a.txt"); got != "x\ny\nz!\n" {
		t.Fatalf("a.txt 存成 %q", got)
	}
	s.TrimTrailing = true
	b := open("b.md")
	b.Buf.Edit(text.Edit{Text: "#"})
	if err := a.Ed().WriteDoc(b, true); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, r.Root, "b.md"); got != "#b  \t\nc\n" {
		t.Fatalf("b.md 存成 %q", got)
	}

	// 改了配置：仓库重读时开着的跟上，文件不动
	if err := os.WriteFile(filepath.Join(r.Root, ".editorconfig"), []byte("root=true\n[*]\nindent_size=2\nend_of_line=crlf\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	a.Repos().RefreshRepo(rp, WhyManual)
	wait("跟上新的配置", func() bool { n, _ := a.MD().IndentOf(d); return n == 2 })
	if d.Modified() || readFile(t, r.Root, "a.txt") != "x\ny\nz!\n" {
		t.Fatal("改配置动了文件")
	}
	d.Buf.Edit(text.Edit{Text: "1"})
	if err := a.Ed().WriteDoc(d, true); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, r.Root, "a.txt"); got != "1x\r\ny\r\nz!\r\n" {
		t.Fatalf("该换成 CRLF：%q", got)
	}
}

func TestEOLScan(t *testing.T) {
	for _, c := range []struct {
		parts []string
		want  string
		other bool
	}{
		{[]string{"a\nb\n"}, "\n", false},
		{[]string{"a\r\nb"}, "\n", true},
		{[]string{"a\r", "\nb"}, "\r\n", false},
		{[]string{"a\r", "", "\nb"}, "\n", true},
		{[]string{"a", "\nb"}, "\r\n", true},
		{[]string{"a\r\nb\n"}, "\r\n", true},
		{[]string{"\r", "a\n"}, "\n", false},
		{[]string{""}, "\r\n", false},
	} {
		w := eolScan{want: c.want}
		for _, p := range c.parts {
			_, _ = w.Write([]byte(p))
		}
		if w.other != c.other {
			t.Errorf("%q 要 %q：%v", c.parts, c.want, w.other)
		}
	}
}
