package app

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/snippets"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/text"
)

// selTexts 是 d 现在的几处选区的文字，主选区在前（mygo 的主选区是最后一个）。
func selTexts(d *docs.Doc) []string {
	sels := d.Selections()
	out := make([]string, len(sels))
	for i, s := range sels {
		out[len(sels)-1-i] = d.Buf.Slice(s.Start(), s.End())
	}
	return out
}

// 补全里的片段：敲 "fo" 给 fori、forr，展开时第二行起补当前行的缩进、行首 Tab 跟文档的缩进；
// 接了补全（缓冲区里出现那段展开）事后认出来，$1 的三处一起选中；三处一起打字跟着挪；Tab 到 $2、⇧Tab 回来，
// 到 $0 光标放过去、会话结束；会话里不给补全；改在片段外、光标跑出片段、别处插入都结束；光标去别的行，那批作废。
func TestSnippetCompletion(t *testing.T) {
	root, ws := testutil.TempRepo(t)
	os.WriteFile(filepath.Join(root, "x.go"), []byte("package main\n\nfunc main() {\n\tfo\n}\n"), 0o644)
	a, wait := newTestAppIn(t, ws, t.TempDir())
	r := a.Ws.Repos[0]
	d := a.Ed().OpenFile(r, "x.go", true)
	wait("读好", func() bool { return d.Buf != nil && !d.Loading })
	if !a.CanRun(Find("edit.insertSnippet")) {
		t.Fatal("Go 文件应能插片段")
	}
	off := d.Buf.Offset(text.Pos{Line: 3, Col: 3})
	d.Select(off, off)
	a.LSP().SnippetCompletions(d, text.CompletionRequest{Offset: off, Prefix: "fo", Version: d.Buf.Version()})
	o := SnippetsOf(d).Offer
	if o == nil || o.Start != off-2 || len(o.Items) != 2 {
		t.Fatalf("给的补全：%+v", o)
	}
	fori := o.Items[0]
	if want := "for i := 0; i < n; i++ {\n\t\t\n\t}"; fori.Text != want {
		t.Fatalf("fori 展开成 %q", fori.Text)
	}

	// 照 mygo 接补全的做法：换掉 "fo"，光标放在末尾
	d.Buf.Edit(text.Edit{Start: o.Start, End: off, Text: fori.Text})
	end := o.Start + len(fori.Text)
	d.Select(end, end)
	a.LSP().SnipTick(d)
	if SnippetsOf(d).Active == nil || SnippetsOf(d).Offer != nil {
		t.Fatal("接了补全没开跳位")
	}
	if got := selTexts(d); !slices.Equal(got, []string{"i", "i", "i"}) || SnippetStatus(d) != i18n.Tf("片段 %d/%d", 1, 2) {
		t.Fatalf("$1：%q，%s", got, SnippetStatus(d))
	}
	a.LSP().SnippetCompletions(d, text.CompletionRequest{Offset: d.Caret(), Prefix: "f", Version: d.Buf.Version()})
	if SnippetsOf(d).Offer != nil {
		t.Error("跳位会话里不该给补全")
	}

	// 三处一起打 idx（多光标打字）
	var edits []text.Edit
	for _, s := range d.Selections() {
		edits = append(edits, text.Edit{Start: s.Start(), End: s.End(), Text: "idx"})
	}
	slices.SortFunc(edits, func(x, y text.Edit) int { return x.Start - y.Start })
	d.Buf.Edit(edits...)
	a.LSP().SnipTick(d)
	if SnippetsOf(d).Active == nil {
		t.Fatal("在 $1 里打字不该结束")
	}
	if !a.LSP().SnipJump(d, 1) || !slices.Equal(selTexts(d), []string{"n"}) || SnippetStatus(d) != i18n.Tf("片段 %d/%d", 2, 2) {
		t.Fatalf("Tab 到 $2：%q %s", selTexts(d), SnippetStatus(d))
	}
	if !a.LSP().SnipJump(d, -1) || !slices.Equal(selTexts(d), []string{"idx", "idx", "idx"}) {
		t.Fatalf("⇧Tab 回 $1：%q", selTexts(d))
	}
	a.LSP().SnipJump(d, 1)
	if !a.LSP().SnipJump(d, 1) || SnippetsOf(d).Active != nil {
		t.Fatal("到 $0 会话该结束")
	}
	if p := d.CaretPos(); p != (text.Pos{Line: 4, Col: 2}) || !strings.Contains(d.Buf.String(), "\tfor idx := 0; idx < n; idx++ {\n\t\t\n\t}\n}") {
		t.Fatalf("$0 在 %+v：%q", p, d.Buf.String())
	}
	if a.LSP().SnipJump(d, 1) {
		t.Error("没有会话时 Tab 该照编辑器的")
	}

	// 结束会话的几种：改在片段外、光标跑出片段
	fn := func() { // 在第一行末尾插 func，会话停在 $1
		a.LSP().InsertSnippet(d, snipNamed(t, a, "go", "func"))
		if SnippetsOf(d).Active == nil {
			t.Fatal("插入片段没开跳位")
		}
	}
	d.Select(0, 0)
	fn()
	d.Buf.Edit(text.Edit{Start: d.Buf.Len(), End: d.Buf.Len(), Text: "// x\n"})
	if a.LSP().SnipTick(d); SnippetsOf(d).Active != nil {
		t.Error("片段外改了会话还在")
	}
	d.Select(0, 0)
	fn()
	d.Select(d.Buf.Len(), d.Buf.Len())
	if a.LSP().SnipTick(d); SnippetsOf(d).Active != nil {
		t.Error("光标跑出片段会话还在")
	}
	d.Select(0, 0)
	fn()
	a.LSP().EndSnippet(d)
	if SnippetsOf(d).Active != nil || SnippetStatus(d) != "" {
		t.Error("Esc 没结束")
	}

	// 补全给了没接：光标去了别的行，那批作废；敲字不到一个、不是 ⌃Space 不给；⌃Space 空着给全部
	at := d.Buf.Len()
	d.Buf.Edit(text.Edit{Start: at, End: at, Text: "ma"})
	d.Select(at+2, at+2)
	a.LSP().SnippetCompletions(d, text.CompletionRequest{Offset: at + 2, Prefix: "ma", Version: d.Buf.Version()})
	if SnippetsOf(d).Offer == nil || len(SnippetsOf(d).Offer.Items) != 1 {
		t.Fatalf("ma：%+v", SnippetsOf(d).Offer)
	}
	d.Buf.Edit(text.Edit{Start: at + 2, End: at + 2, Text: "i"}) // 接着敲：还在那个词里，留着
	d.Select(at+3, at+3)
	if a.LSP().SnipTick(d); SnippetsOf(d).Offer == nil || SnippetsOf(d).Active != nil {
		t.Fatal("接着敲词不该作废")
	}
	d.Select(0, 0)
	if a.LSP().SnipTick(d); SnippetsOf(d).Offer != nil {
		t.Error("光标去了别的行还留着")
	}
	a.LSP().SnippetCompletions(d, text.CompletionRequest{Offset: 0, Version: d.Buf.Version()})
	if SnippetsOf(d).Offer != nil {
		t.Error("敲字时词是空的不该给")
	}
	a.LSP().SnippetCompletions(d, text.CompletionRequest{Offset: 0, Version: d.Buf.Version(), Explicit: true})
	if SnippetsOf(d).Offer == nil || len(SnippetsOf(d).Offer.Items) != len(a.LSP().Snippets().For("go")) {
		t.Errorf("⌃Space 该给全部：%+v", SnippetsOf(d).Offer)
	}
}

// snipNamed 是 lang 里名字是 name 的片段。
func snipNamed(t *testing.T, a *App, lang, name string) (sn snippets.Snippet) {
	t.Helper()
	for _, x := range a.LSP().Snippets().For(lang) {
		if x.Name == name {
			return x
		}
	}
	t.Fatalf("没有 %s/%s", lang, name)
	return sn
}

// 片段目录、命令面板：没有文件时只有内置的、"插入片段…"在没有能改的文件时不能用；打开片段目录建目录、
// 复制内置的当样板、在访达里打开（测试里换掉）；加一个文件用到时自己重读（不用重启），坏文件记下来；
// ">snip 前缀" 列出来，回车插到光标处、选中 $1；命令打开带 ">snip " 的面板。
func TestSnippetPalette(t *testing.T) {
	root, ws := testutil.TempRepo(t)
	os.WriteFile(filepath.Join(root, "y.go"), []byte("package main\n\n"), 0o644)
	stateDir := t.TempDir()
	a, wait := newTestAppIn(t, ws, stateDir)
	dir := filepath.Join(stateDir, "snippets")
	if a.LSP().SnippetDir() != dir || a.LSP().SnippetDirExists() || a.CanRun(Find("edit.insertSnippet")) {
		t.Fatalf("片段目录 %s，建了 %v", a.LSP().SnippetDir(), a.LSP().SnippetDirExists())
	}
	if _, note := a.Palette().paletteItems(">snip "); note != i18n.T("当前标签不是能改的文件，插不了片段") {
		t.Errorf("没有标签时的提示：%q", note)
	}
	var shown string
	a.W.Host.ShowPath = func(p string) error { shown = p; return nil }
	a.LSP().OpenSnippetDir()
	if names, _ := filepath.Glob(filepath.Join(dir, "*.json")); len(names) != 5 || shown != dir {
		t.Fatalf("打开片段目录：%d 个文件，打开了 %q", len(names), shown)
	}

	os.WriteFile(filepath.Join(dir, "go.json"), []byte(`{"hello": {"prefix": "hel", "body": "fmt.Println(\"${1:hi}\")$0", "description": "打招呼"}}`), 0o644)
	os.WriteFile(filepath.Join(dir, "rust.json"), []byte(`{`), 0o644)
	a.Ws.lsps.snipCheck = time.Time{} // 不等那一秒
	wait("改了文件在后台重读", func() bool {
		set := a.LSP().Snippets()
		return slices.ContainsFunc(set.For("go"), func(sn snippets.Snippet) bool { return sn.Prefix == "hel" && sn.File }) && len(set.Errs) == 1
	})

	r := a.Ws.Repos[0]
	d := a.Ed().OpenFile(r, "y.go", true)
	wait("读好", func() bool { return d.Buf != nil && !d.Loading })
	d.Select(d.Buf.Len(), d.Buf.Len())
	a.Exec("edit.insertSnippet")
	if !a.Ws.Palette.Open || a.Ws.Palette.Text != ">snip " {
		t.Fatalf("命令该打开 >snip 面板：%q", a.Ws.Palette.Text)
	}
	a.Ws.Palette.Text = ">snip hel"
	a.Palette().UpdatePalette()
	if len(a.Ws.Palette.Items) == 0 || a.Ws.Palette.Items[0].Kind != ItemSnippet || a.Ws.Palette.Items[0].Text != "hel" || a.Ws.Palette.Items[0].Detail != "打招呼" {
		t.Fatalf("面板：%+v", a.Ws.Palette.Items)
	}
	a.Win().DropFocus(FocusEditor)
	a.Palette().AcceptPalette(0)
	if a.Ws.Palette.Open || !a.Win().WantsFocus(FocusEditor) || d.Buf.String() != "package main\n\nfmt.Println(\"hi\")" || SnippetsOf(d).Active == nil || !slices.Equal(selTexts(d), []string{"hi"}) {
		t.Fatalf("插入：%q，会话 %v，选中 %q", d.Buf.String(), SnippetsOf(d).Active != nil, selTexts(d))
	}
	a.LSP().ReloadSnippets()
	if a.Ws.lsps.snips == nil || len(a.Ws.lsps.snips.Errs) != 1 {
		t.Error("重新加载")
	}
}

// 片段目录在主线程上不碰磁盘（设置页每帧都问 Snippets、SnippetDirExists，慢的卷上会卡住画面）：第一次用先只有内置的、
// 目录在后台读；之后过了一秒看目录变没变、变了重读、目录在不在，都在后台，读好了换上。问的那一下拿到的是手上那份。
func TestSnippetsReadInBackground(t *testing.T) {
	_, ws := testutil.TempRepo(t)
	stateDir := t.TempDir()
	dir := filepath.Join(stateDir, "snippets")
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(dir, "go.json"), []byte(`{"hello": {"prefix": "hel", "body": "hi"}}`), 0o644)
	a, wait := newTestAppIn(t, ws, stateDir)
	has := func(set *snippets.Set, prefix string) bool {
		return slices.ContainsFunc(set.For("go"), func(sn snippets.Snippet) bool { return sn.Prefix == prefix && sn.File })
	}
	first := a.LSP().Snippets()
	if has(first, "hel") || a.LSP().SnippetDirExists() {
		t.Error("第一次用不该在主线程上读片段目录")
	}
	if len(first.For("go")) == 0 {
		t.Error("第一次用也该先有内置的")
	}
	wait("后台读好片段目录", func() bool { return has(a.LSP().Snippets(), "hel") && a.LSP().SnippetDirExists() })

	// 改了文件：问的那一下还是手上那份，后台重读好了才换
	cur := a.LSP().Snippets()
	os.WriteFile(filepath.Join(dir, "go.json"), []byte(`{"bye": {"prefix": "bye", "body": "bye"}}`), 0o644)
	a.Ws.lsps.snipCheck = time.Time{} // 不等那一秒
	if got := a.LSP().Snippets(); got != cur {
		t.Error("改了文件不该在主线程上重读")
	}
	wait("后台重读", func() bool { return has(a.LSP().Snippets(), "bye") })

	// 目录删了：在不在也是后台看的
	os.RemoveAll(dir)
	a.Ws.lsps.snipCheck = time.Time{}
	a.LSP().Snippets()
	if !a.LSP().SnippetDirExists() {
		t.Error("目录在不在不该在主线程上看")
	}
	wait("后台看到目录没了", func() bool { a.LSP().Snippets(); return !a.LSP().SnippetDirExists() })
}

// 命令面板是第一个要片段的（">snip "）：先只有内置的，片段目录在后台读好换了一份，面板自己重算，目录里的片段出来。
func TestSnippetPaletteAfterBackgroundLoad(t *testing.T) {
	root, ws := testutil.TempRepo(t)
	os.WriteFile(filepath.Join(root, "y.go"), []byte("package main\n\n"), 0o644)
	stateDir := t.TempDir()
	dir := filepath.Join(stateDir, "snippets")
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(dir, "go.json"), []byte(`{"hello": {"prefix": "helsnip", "body": "hi"}}`), 0o644)
	a, wait := newTestAppIn(t, ws, stateDir)
	d := a.Ed().OpenFile(a.Ws.Repos[0], "y.go", true)
	a.Tree().EnsureFiles(a.Ws.Repos[0])
	wait("读好", func() bool {
		return d.Buf != nil && !d.Loading && FilesOf(a.Ws.Repos[0]).Loaded && !FilesOf(a.Ws.Repos[0]).Loading
	})
	a.Palette().OpenPalette(">snip helsnip")
	a.Palette().UpdatePalette() // 此刻只有内置片段，列表是空的；之后别的输入都不变
	wait("面板里有目录里的片段", func() bool {
		a.Palette().UpdatePalette()
		return len(a.Ws.Palette.Items) == 1 && a.Ws.Palette.Items[0].Text == "helsnip"
	})
}

// 没有片段以光标前的词开头时，既没有补全项也没有 Offer。
func TestSnippetCompletionsMiss(t *testing.T) {
	a, _ := newTestApp(t, "")
	t.Cleanup(a.Close)
	d := docs.NewFile("/tmp/r", "main.go")
	d.Buf = text.NewBuffer("package main\n\nfunc main() {\n\tzzz\n}\n")
	d.SetLang("Go")
	req := text.CompletionRequest{Offset: d.Buf.Len() - 3, Prefix: "zzz", Version: d.Buf.Version()}
	items, offer := a.LSP().snippetCompletions(d, req)
	if len(items) != 0 || offer != nil {
		t.Fatalf("不应匹配片段：%v %v", items, offer)
	}
}
