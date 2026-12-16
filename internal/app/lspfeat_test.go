package app

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/files"
	"github.com/lemoeade/grove/internal/ged"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/langserver"
	"github.com/lemoeade/grove/internal/lsp"
	"github.com/lemoeade/grove/internal/lsp/lsptest"
	"github.com/lemoeade/grove/internal/outline"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/text"
	"github.com/lemoeade/grove/internal/watch"
)

// 第 2 期接进 App 的语言服务器功能（补全、签名帮助、大纲、⌘T、查找引用、文件监视、进度），对着进程内的假服务器
// （lsptest）、三个临时仓库从头到尾走一遍；服务器没开、不支持、出错、太慢时照旧按名字的那套。

// setFor 把 *p 改成 v，测试结束换回来。
func setFor[T any](t *testing.T, p *T, v T) {
	old := *p
	*p = v
	t.Cleanup(func() { *p = old })
}

// featApp 建三个仓库，alpha/main.go 写 src，开着假 gopls（cfg），打开 main.go 等到就绪。
func featApp(t *testing.T, cfg lsptest.Config, src string) (*App, func(string, func() bool), *docs.Doc, *lsptest.Server) {
	t.Helper()
	alpha, _, _, ws := testutil.ThreeRepos(t)
	alpha.Write("main.go", src)
	sp, _ := useFakeLSP(t, cfg, false)
	a, wait := lspApp(t, ws)
	d := openSynced(t, a, wait, a.Ws.Repos[0], "main.go")
	readyIn(t, a, wait, sp, d, d.Abs)
	return a, wait, d, sp.Live()[0]
}

// typeIn 在光标处一个字一个字地打 s，每个字之后跑一帧的 LSPTick（界面画编辑器前做的那一步）。
func typeIn(a *App, d *docs.Doc, s string) {
	for _, r := range s {
		cur := d.Caret()
		d.Buf.Edit(text.Edit{Start: cur, End: cur, Text: string(r)})
		d.Select(cur+len(string(r)), cur+len(string(r)))
		a.LSP().LSPTick(d)
	}
}

// complReq 是光标处、前缀为 prefix 的补全请求（编辑器打字时发的那种）。
func complReq(d *docs.Doc, prefix string) text.CompletionRequest {
	return text.CompletionRequest{Offset: d.Caret(), Prefix: prefix, Version: d.Buf.Version()}
}

// pause 等 dur（期间照常处理回到主线程的回调）。
func pause(wait func(string, func() bool), dur time.Duration) {
	deadline := time.Now().Add(dur)
	wait("等一会儿", func() bool { return time.Now().After(deadline) })
}

// itemNamed 是 items 里名字为 label 的那项。
func itemNamed(t *testing.T, items []text.Completion, label string) text.Completion {
	t.Helper()
	for _, it := range items {
		if it.Label == label {
			return it
		}
	}
	t.Fatalf("列表里没有 %q：%q", label, labels(items))
	return text.Completion{}
}

// useGed 让 d 像界面用 ged 画过一样（补全列表、提示走 d.EdCompl / d.EdTip）。
func useGed(d *docs.Doc) { d.SetEditorView(gedView{ged.NewEditor()}) }

// gedView 把 ged 的编辑器当 docs.EditorView（界面那边的 gedEdView 一样）。
type gedView struct{ *ged.Diff }

func (v gedView) FindShown() bool { return v.Find.Open && v.Find.Text != "" }

func (v gedView) OpenFind()             { v.Search().Open() }
func (v gedView) OpenReplace()          { v.Search().OpenReplace() }
func (v gedView) FindStep(dir int) bool { return v.Search().Step(dir) }

func (v gedView) VisibleLines() (first, last int)  { return v.Viewport().VisibleLines() }
func (v gedView) TopLine() (line float64, ok bool) { return v.Viewport().TopLine() }
func (v gedView) RowOf(line float64) float64       { return v.Viewport().RowOf(line) }
func (v gedView) LineAtRow(r float64) float64      { return v.Viewport().LineAtRow(r) }
func (v gedView) ScrollToLineFrac(line float64)    { v.Viewport().ScrollToLineFrac(line) }
func (v gedView) ScrollToLine(line int)            { v.Viewport().ScrollToLine(line) }

const complSrc = "package main\n\nfunc main() {\n\tvar formatValue int\n\t_ = formatValue\n\tfo\n}\n"

var complTable = []lsptest.Completion{{Label: "format", Detail: "func(s string)"}, {Label: "fooBar", Kind: int(lsp.CompletionVariable)}}

// 合并：服务器的按 sortText 在前，片段其次，词里和服务器的名字重复的拿掉；没说不全时接着打字不重新问；一共不超过 200 个。
func TestLSPCompletionMerge(t *testing.T) {
	a, wait, d, srv := featApp(t, lsptest.Config{Completions: complTable}, complSrc)
	cursorAt(t, d, "\tfo\n", 3)
	a.LSP().LSPTick(d)
	a.LSP().Complete(d, complReq(d, "fo"))
	if a.Ws.lsps.words.offer == nil || !slices.Contains(labels(a.Ws.lsps.words.offer.items), "formatValue") {
		t.Fatal("片段和词应马上给（不等服务器）")
	}
	wait("服务器的补全", func() bool { got, _ := a.LSP().LSPCompletions(d); return got != nil })
	got, incomplete := a.LSP().LSPCompletions(d)
	ls := labels(got)
	// 假服务器："0fooBar" < "0format" < "1formatValue"（文本里的标识符）
	if len(ls) < 3 || !slices.Equal(ls[:3], []string{"fooBar", "format", "formatValue"}) || incomplete {
		t.Fatalf("合并的顺序：%q（不全 %v）", ls, incomplete)
	}
	nsnip := 0
	for _, it := range got[3:] {
		if it.Kind != text.CompletionSnippet {
			break
		}
		nsnip++
	}
	for _, it := range got[3+nsnip:] {
		if it.Kind == text.CompletionSnippet {
			t.Errorf("片段应紧跟服务器的：%q", ls)
		}
	}
	for _, l := range []string{"fooBar", "format", "formatValue"} {
		if n := strings.Count("\x00"+strings.Join(ls, "\x00")+"\x00", "\x00"+l+"\x00"); n != 1 {
			t.Errorf("%s 出现 %d 次：%q", l, n, ls)
		}
	}
	if in, ok := a.LSP().CompletionInfo(d, itemNamed(t, got, "format")); !ok || in.Detail != "func(s string)" || in.Server != langserver.Gopls {
		t.Errorf("CompletionInfo：%+v %v", in, ok)
	}
	if _, ok := a.LSP().CompletionInfo(d, text.Completion{Label: "nope"}); ok {
		t.Error("不是服务器的项不该有说明")
	}
	// 没说不全：接着打字不重新问
	n := srv.Count(lsp.MethodCompletion)
	typeIn(a, d, "r")
	pause(wait, 50*time.Millisecond)
	if srv.Count(lsp.MethodCompletion) != n {
		t.Error("列表是全的，打字不该重新问")
	}

	// 一共不超过 200 个，片段都在
	var ents []*lspComplEntry
	for i := range 250 {
		l := fmt.Sprintf("s%03d", i)
		ents = append(ents, &lspComplEntry{it: lsp.CompletionItem{Label: l}, text: l})
	}
	snips := []text.Completion{{Label: "for", Kind: text.CompletionSnippet}, {Label: "if", Kind: text.CompletionSnippet}}
	words := []text.Completion{{Label: "s001"}, {Label: "zeta"}}
	out, byKey := mergeCompletions(ents, snips, words)
	if len(out) != lspComplMax || out[len(out)-1].Label != "if" || out[len(out)-2].Label != "for" || len(byKey) != lspComplMax-2 {
		t.Errorf("封顶：%d 项，末尾 %q", len(out), labels(out[len(out)-3:]))
	}
	out, _ = mergeCompletions(ents[:3], snips, words)
	if got := labels(out); !slices.Equal(got, []string{"s000", "s001", "s002", "for", "if", "zeta"}) {
		t.Errorf("去重：%q", got)
	}
}

// 接一项（ged）：主改动和 additionalTextEdits（加 import）一次改完、一步撤销；之间多打的字照样换掉；片段语法开跳位会话；
// mygo 的编辑器接了以后 LSPTick 事后补上 import（第二步撤销）。
func TestLSPCompletionAccept(t *testing.T) {
	src := "package main\n\nfunc main() {\n\tPri\n\tErr\n}\n"
	cfg := lsptest.Config{Completions: []lsptest.Completion{
		{Label: "Println", Import: "fmt"},
		{Label: "Errorf", Insert: "Errorf(${1:format}, ${2:args})", Snippet: true},
	}}
	t.Run("ged", func(t *testing.T) {
		a, wait, d, _ := featApp(t, cfg, src)
		useGed(d)
		cursorAt(t, d, "\tPri\n", 4)
		a.LSP().LSPTick(d)
		a.LSP().Complete(d, complReq(d, "Pri"))
		wait("服务器的补全", func() bool { got, _ := a.LSP().LSPCompletions(d); return got != nil && PopupsOf(d).Compl != nil })
		typeIn(a, d, "n") // 结果回来以后又打了一个字
		it := itemNamed(t, PopupsOf(d).Compl.Items, "Println")
		before := d.Buf.String()
		if !a.LSP().AcceptCompletion(d, PopupsOf(d).Compl.Start, it) {
			t.Fatal("服务器的项应由 AcceptCompletion 接")
		}
		want := "package main\nimport \"fmt\"\n\nfunc main() {\n\tPrintln\n\tErr\n}\n"
		if d.Buf.String() != want {
			t.Fatalf("接了以后：%q", d.Buf.String())
		}
		if c := d.Caret(); c != strings.Index(want, "Println")+len("Println") {
			t.Errorf("光标 %d", c)
		}
		if got, _ := a.LSP().LSPCompletions(d); got != nil {
			t.Error("接了以后合并的那批该作废")
		}
		if !d.Buf.Undo() || d.Buf.String() != before {
			t.Fatalf("一步撤销应回到接之前：%q", d.Buf.String())
		}
		// 不是服务器的项：交回调用方
		if a.LSP().AcceptCompletion(d, d.Caret(), text.Completion{Label: "Pri", Insert: "Pri"}) {
			t.Error("片段、词不该由 AcceptCompletion 接")
		}

		// 片段语法：展开、开跳位会话、选中第一个位置
		PopupsOf(d).Compl = nil // 接了以后界面关列表
		cursorAt(t, d, "\tErr\n", 4)
		a.LSP().LSPTick(d)
		a.LSP().Complete(d, complReq(d, "Err"))
		wait("Errorf", func() bool { got, _ := a.LSP().LSPCompletions(d); return got != nil && PopupsOf(d).Compl != nil })
		if !a.LSP().AcceptCompletion(d, PopupsOf(d).Compl.Start, itemNamed(t, PopupsOf(d).Compl.Items, "Errorf")) {
			t.Fatal("片段项没接")
		}
		if !strings.Contains(d.Buf.String(), "\tErrorf(format, args)\n") || SnippetsOf(d).Active == nil {
			t.Fatalf("片段：%q snip=%v", d.Buf.String(), SnippetsOf(d).Active != nil)
		}
		sel := d.Selections()[0]
		if d.Buf.Slice(sel.Start(), sel.End()) != "format" {
			t.Errorf("应选中第一个位置：%q", d.Buf.Slice(sel.Start(), sel.End()))
		}
	})
	// InsertReplaceEdit：在词中间接受，按替换范围连光标后面的旧后缀一起换掉
	t.Run("replace", func(t *testing.T) {
		a, wait, d, _ := featApp(t, lsptest.Config{Completions: []lsptest.Completion{{Label: "Println", Replace: true}}},
			"package main\n\nfunc main() {\n\tPrXln()\n}\n")
		useGed(d)
		cursorAt(t, d, "\tPrXln", 3)
		a.LSP().LSPTick(d)
		a.LSP().Complete(d, complReq(d, "Pr"))
		wait("服务器的补全", func() bool { got, _ := a.LSP().LSPCompletions(d); return got != nil && PopupsOf(d).Compl != nil })
		if !a.LSP().AcceptCompletion(d, PopupsOf(d).Compl.Start, itemNamed(t, PopupsOf(d).Compl.Items, "Println")) {
			t.Fatal("服务器的项应由 AcceptCompletion 接")
		}
		if want := "package main\n\nfunc main() {\n\tPrintln()\n}\n"; d.Buf.String() != want {
			t.Errorf("接了以后：%q", d.Buf.String())
		}
	})
	t.Run("mygo", func(t *testing.T) {
		a, wait, d, _ := featApp(t, cfg, src)
		cur := cursorAt(t, d, "\tPri\n", 4)
		a.LSP().LSPTick(d)
		a.LSP().Complete(d, complReq(d, "Pri"))
		wait("服务器的补全", func() bool { got, _ := a.LSP().LSPCompletions(d); return got != nil })
		// mygo 自己接：把 Pri 换成 Println
		d.Buf.Edit(text.Edit{Start: cur - 3, End: cur, Text: "Println"})
		d.Select(cur+4, cur+4)
		a.LSP().LSPTick(d)
		want := "package main\nimport \"fmt\"\n\nfunc main() {\n\tPrintln\n\tErr\n}\n"
		if d.Buf.String() != want {
			t.Fatalf("mygo 接了以后应补上 import：%q", d.Buf.String())
		}
		if c := d.Caret(); c != strings.Index(want, "Println")+len("Println") {
			t.Errorf("光标 %d", c)
		}
		d.Buf.Undo()
		if d.Buf.String() != strings.Replace(want, "import \"fmt\"\n", "", 1) {
			t.Errorf("第一步撤销去掉 import：%q", d.Buf.String())
		}
	})
}

// 服务器的触发字符（"."）后面起点是空的也问；别的字后面空的不问。
func TestLSPCompletionTrigger(t *testing.T) {
	src := "package main\n\ntype T struct{ Name string }\n\nfunc main() {\n\tvar t T\n\tt\n}\n"
	a, wait, d, srv := featApp(t, lsptest.Config{Completions: []lsptest.Completion{{Label: "Name", Kind: int(lsp.CompletionField)}}}, src)
	if !a.LSP().CompletionTrigger(d, ".") || a.LSP().CompletionTrigger(d, "(") || a.LSP().CompletionTrigger(d, "") {
		t.Fatal("触发字符应是服务器说的 \".\"")
	}
	cursorAt(t, d, "\tt\n", 2)
	a.LSP().LSPTick(d)
	typeIn(a, d, ".")
	a.LSP().Complete(d, complReq(d, "")) // 编辑器打了 "." 之后发的（不是 ⌃Space）
	wait("触发字符后的补全", func() bool { got, _ := a.LSP().LSPCompletions(d); return got != nil })
	got, _ := a.LSP().LSPCompletions(d)
	if !slices.Contains(labels(got), "Name") || a.Ws.lsps.compl.start != d.Caret() {
		t.Fatalf("\".\" 之后：%q 起点 %d", labels(got), a.Ws.lsps.compl.start)
	}
	n := srv.Count(lsp.MethodCompletion)
	typeIn(a, d, " ")
	a.LSP().Complete(d, complReq(d, ""))
	if a.Ws.lsps.compl.cancel != nil {
		t.Error("空格后面不该问")
	}
	pause(wait, 30*time.Millisecond)
	if srv.Count(lsp.MethodCompletion) != n {
		t.Error("空格后面问了服务器")
	}
	// 设置关了敲字补全：触发字符也不算
	a.W.Shared.Settings.NoWordComplete = true
	if a.LSP().CompletionTrigger(d, ".") {
		t.Error("关了敲字补全，\".\" 不该开列表")
	}
}

// 服务器说不全（isIncomplete）：接着打字每一键重新问，列表换成新的。
func TestLSPCompletionIncomplete(t *testing.T) {
	a, wait, d, srv := featApp(t, lsptest.Config{Completions: complTable, Incomplete: true}, complSrc)
	cursorAt(t, d, "\tfo\n", 3)
	a.LSP().LSPTick(d)
	a.LSP().Complete(d, complReq(d, "fo"))
	wait("第一批", func() bool { got, _ := a.LSP().LSPCompletions(d); return got != nil })
	if got, inc := a.LSP().LSPCompletions(d); !inc || !slices.Contains(labels(got), "fooBar") {
		t.Fatalf("第一批：%q 不全 %v", labels(got), inc)
	}
	n := srv.Count(lsp.MethodCompletion)
	typeIn(a, d, "r")
	wait("重新问", func() bool {
		got, _ := a.LSP().LSPCompletions(d)
		return srv.Count(lsp.MethodCompletion) > n && got != nil && !slices.Contains(labels(got), "fooBar")
	})
	if got, _ := a.LSP().LSPCompletions(d); !slices.Contains(labels(got), "format") {
		t.Errorf("for 之后：%q", labels(got))
	}
}

// 作废：光标离开起点、打字以外的改动、同样长短换掉了正在打的词、ged 上列表关了（Esc）的回复都不进列表；
// 之间只打了字的照样进。
func TestLSPCompletionStale(t *testing.T) {
	a, wait, d, srv := featApp(t, lsptest.Config{Completions: complTable}, complSrc)
	setFor(t, &LSPCompleteTimeout, 5*time.Second)
	srv.SetSlow(lsp.MethodCompletion, 150*time.Millisecond)
	home := cursorAt(t, d, "\tfo\n", 3)
	ask := func() int {
		d.Select(home, home)
		a.LSP().LSPTick(d)
		n := srv.Count(lsp.MethodCompletion)
		a.LSP().Complete(d, complReq(d, "fo"))
		return n
	}
	dropped := func(what string, n int) {
		t.Helper()
		wait(what+"：服务器收到", func() bool { return srv.Count(lsp.MethodCompletion) > n })
		pause(wait, testutil.Budget(400*time.Millisecond))
		if got, _ := a.LSP().LSPCompletions(d); got != nil {
			t.Errorf("%s：回复不该进列表 %q", what, labels(got))
		}
	}

	// 光标离开起点
	n := ask()
	d.Select(home-3, home-3)
	a.LSP().LSPTick(d)
	dropped("光标离开起点", n)

	// 打字以外的改动（LSPTick 看到的）：等服务器先收到在途请求，再改别处，验证迟到回复被丢弃
	n = ask()
	wait("别处改动前服务器收到", func() bool { return srv.Count(lsp.MethodCompletion) > n })
	d.Buf.Edit(text.Edit{Start: 0, End: 0, Text: "// x\n"})
	d.Select(home+5, home+5)
	a.LSP().LSPTick(d)
	dropped("别处改了", n)
	d.Buf.Undo()

	// 同样长短换掉了正在打的词（还没跑 LSPTick）
	n = ask()
	wait("换前缀前服务器收到", func() bool { return srv.Count(lsp.MethodCompletion) > n })
	d.Buf.Edit(text.Edit{Start: home - 2, End: home, Text: "go"})
	dropped("换掉了前缀", n)
	d.Buf.Undo()

	// ged：Esc 关了列表（CancelCompletion），或者列表没了
	useGed(d)
	n = ask()
	if PopupsOf(d).Compl == nil {
		t.Fatal("片段和词应先开列表")
	}
	wait("Esc 前服务器收到", func() bool { return srv.Count(lsp.MethodCompletion) > n })
	a.LSP().CancelCompletion(d)
	PopupsOf(d).Compl = nil
	dropped("Esc", n)
	wait("请求取消了", func() bool { return len(srv.Cancelled()) > 0 })
	n = ask()
	PopupsOf(d).Compl = nil // 打了别的字、点了别处，列表关了
	dropped("列表关了", n)

	// 之间只打了字：照样进（列表换成合并的）
	n = ask()
	typeIn(a, d, "r")
	wait("打了字的照样进", func() bool { got, _ := a.LSP().LSPCompletions(d); return got != nil && PopupsOf(d).Compl != nil })
	if PopupsOf(d).Compl.Start != home-2 || !slices.Contains(labels(PopupsOf(d).Compl.Items), "format") {
		t.Errorf("合并进 ged 的列表：%+v", PopupsOf(d).Compl)
	}
	_ = n
}

// 退回：没开、太慢（800 ms）、出错时只有片段和词，和原来一样；太慢的请求取消掉。
func TestLSPCompletionFallback(t *testing.T) {
	t.Run("off", func(t *testing.T) {
		alpha, _, _, ws := testutil.ThreeRepos(t)
		alpha.Write("main.go", complSrc)
		sp, _ := useFakeLSP(t, lsptest.Config{Completions: complTable}, false)
		a, wait := newTestApp(t, ws)
		t.Cleanup(a.Close)
		d := openSynced(t, a, wait, a.Ws.Repos[0], "main.go")
		cursorAt(t, d, "\tfo\n", 3)
		a.LSP().LSPTick(d)
		a.LSP().Complete(d, complReq(d, "fo"))
		if a.Ws.lsps.words.offer == nil || !slices.Contains(labels(a.Ws.lsps.words.offer.items), "formatValue") || a.Ws.lsps.compl.cancel != nil {
			t.Fatal("没开语言服务器：照旧给片段和词，不问")
		}
		if a.LSP().CompletionTrigger(d, ".") || len(sp.Servers()) != 0 {
			t.Error("没开不该有触发字符、不该起进程")
		}
	})
	t.Run("slow", func(t *testing.T) {
		a, wait, d, srv := featApp(t, lsptest.Config{Completions: complTable}, complSrc)
		setFor(t, &LSPCompleteTimeout, 100*time.Millisecond)
		srv.SetSlow(lsp.MethodCompletion, 3*time.Second)
		cursorAt(t, d, "\tfo\n", 3)
		a.LSP().LSPTick(d)
		start := time.Now()
		a.LSP().Complete(d, complReq(d, "fo"))
		words := a.Ws.lsps.words.offer
		wait("超时", func() bool { return a.Ws.lsps.compl.cancel == nil })
		if el := time.Since(start); el > testutil.Budget(time.Second) {
			t.Errorf("超时用了 %v", el)
		}
		if got, _ := a.LSP().LSPCompletions(d); got != nil || a.Ws.lsps.words.offer != words || words == nil {
			t.Error("超时后只有片段和词")
		}
		wait("取消请求", func() bool { return len(srv.Cancelled()) > 0 })
	})
	t.Run("error", func(t *testing.T) {
		a, wait, d, srv := featApp(t, lsptest.Config{Completions: complTable}, complSrc)
		srv.SetFail(lsp.MethodCompletion, true)
		cursorAt(t, d, "\tfo\n", 3)
		a.LSP().LSPTick(d)
		a.LSP().Complete(d, complReq(d, "fo"))
		wait("出错回来", func() bool { return a.Ws.lsps.compl.cancel == nil && srv.Count(lsp.MethodCompletion) > 0 })
		if got, _ := a.LSP().LSPCompletions(d); got != nil || a.Ws.lsps.words.offer == nil {
			t.Error("出错时只有片段和词")
		}
	})
}

// 选中的项要文档时 Resolve 一次，回来写进 ged 列表的那一项；不支持 resolve 的不问。
func TestLSPCompletionResolve(t *testing.T) {
	a, wait, d, srv := featApp(t, lsptest.Config{Completions: complTable}, complSrc)
	useGed(d)
	cursorAt(t, d, "\tfo\n", 3)
	a.LSP().LSPTick(d)
	a.LSP().Complete(d, complReq(d, "fo"))
	wait("服务器的补全", func() bool { got, _ := a.LSP().LSPCompletions(d); return got != nil && PopupsOf(d).Compl != nil })
	it := itemNamed(t, PopupsOf(d).Compl.Items, "format")
	if in, _ := a.LSP().CompletionInfo(d, it); in.Doc != "" {
		t.Fatalf("还没 resolve 就有文档：%+v", in)
	}
	a.LSP().ResolveCompletion(d, it)
	if in, _ := a.LSP().CompletionInfo(d, it); !in.Resolving {
		t.Error("应在 resolve")
	}
	wait("文档回来", func() bool { return itemNamed(t, PopupsOf(d).Compl.Items, "format").Documentation != "" })
	if doc := itemNamed(t, PopupsOf(d).Compl.Items, "format").Documentation; doc != "doc for format" {
		t.Errorf("文档：%q", doc)
	}
	if in, _ := a.LSP().CompletionInfo(d, it); in.Doc != "doc for format" || in.Resolving {
		t.Errorf("CompletionInfo：%+v", in)
	}
	a.LSP().ResolveCompletion(d, it)
	pause(wait, 30*time.Millisecond)
	if n := srv.Count(lsp.MethodCompletionResolve); n != 1 {
		t.Errorf("resolve 应只问一次，问了 %d 次", n)
	}
}

// 每一键的开销：打字时 LSPTick 和 Complete（问服务器在后台）加起来要很小。
func TestLSPCompletionKeystrokeCost(t *testing.T) {
	var b strings.Builder
	b.WriteString("package main\n\n")
	for i := range 1500 {
		fmt.Fprintf(&b, "func helper%04d(a int, b int) int { return a + b }\n", i)
	}
	b.WriteString("\nfunc main() {\n\t\n}\n")
	a, wait, d, _ := featApp(t, lsptest.Config{Completions: complTable}, b.String())
	cursorAt(t, d, "{\n\t\n}", 3)
	a.LSP().LSPTick(d)
	const keys = 60
	var spent, ticks time.Duration
	word := ""
	for i := range keys {
		ch := string(rune('a' + i%26))
		if i%12 == 0 {
			typeIn(a, d, "\n\t")
			word = ""
		}
		cur := d.Caret()
		d.Buf.Edit(text.Edit{Start: cur, End: cur, Text: ch})
		d.Select(cur+1, cur+1)
		word += ch
		t0 := time.Now()
		a.LSP().LSPTick(d) // 只有语言服务器这边的：同步文本、作废、签名、大纲
		t1 := time.Now()
		a.LSP().Complete(d, complReq(d, word)) // 片段、词加上发请求（问在后台）
		ticks += t1.Sub(t0)
		spent += time.Since(t0)
	}
	per, tick := spent/keys, ticks/keys
	if tick > testutil.Budget(time.Millisecond) {
		t.Errorf("每一键 LSPTick 用了 %v", tick)
	}
	if per > testutil.Budget(8*time.Millisecond) {
		t.Errorf("每一键 LSPTick + Complete 用了 %v", per)
	}
	t.Logf("每一键 LSPTick %v，加上 Complete %v（%d 行）", tick, per, d.Buf.LineCount())
	pause(wait, 50*time.Millisecond)
}

const sigSrc = "package main\n\nfunc add(a int, b int) int { return a + b }\n\nfunc main() {\n\t\n}\n"

// 签名帮助：打 "(" 自动开、"," 跟到下一个参数、打 ")" 出了调用关；⇧⌘Space 手动开；Esc、打字以外的改动、光标出了调用关；
// 等的时候光标挪了的回复丢掉；ged 上是 Keyboard 的提示，被悬停换掉就是关了。
func TestLSPSignatureLifecycle(t *testing.T) {
	a, wait, d, srv := featApp(t, lsptest.Config{}, sigSrc)
	sigOn := func() bool { _, ok := a.LSP().SignatureInfo(d); return ok }
	cursorAt(t, d, "{\n\t\n}", 3)
	a.LSP().LSPTick(d)
	typeIn(a, d, "add(")
	wait("打 ( 自动开", sigOn)
	in, _ := a.LSP().SignatureInfo(d)
	if in.Label != "func add(a int, b int)" || in.Param != "a int" || in.ParamDoc != "param a int" || in.Doc != "doc for add" ||
		in.Label[in.ParamStart:in.ParamEnd] != "a int" || in.Count != 1 || in.Server != langserver.Gopls {
		t.Fatalf("签名：%+v", in)
	}
	typeIn(a, d, "1,")
	wait("跟到第二个参数", func() bool { in, ok := a.LSP().SignatureInfo(d); return ok && in.Param == "b int" })
	typeIn(a, d, " 2)")
	if sigOn() || a.Ws.lsps.sig.active {
		t.Fatal("打了 ) 出了调用应关")
	}

	// ⇧⌘Space：光标回到括号里
	inside := d.Caret() - 1
	d.Select(inside, inside)
	a.LSP().LSPTick(d)
	if sigOn() {
		t.Fatal("光标挪回去不该自己开")
	}
	if why := a.LSP().SignatureWhy(d); why != "" {
		t.Fatalf("就绪了命令该能用：%q", why)
	}
	a.LSP().SignatureHelp(d)
	wait("手动开", sigOn)
	if in, _ := a.LSP().SignatureInfo(d); in.Param != "b int" {
		t.Errorf("手动开：%+v", in)
	}
	// Esc
	if !a.LSP().CloseSignature(d) || sigOn() || a.LSP().CloseSignature(d) {
		t.Error("Esc 应关一次")
	}
	// 打字以外的改动
	a.LSP().SignatureHelp(d)
	wait("又开", sigOn)
	d.Buf.Edit(text.Edit{Start: 0, End: 0, Text: "// c\n"})
	d.Select(inside+5, inside+5)
	a.LSP().LSPTick(d)
	if sigOn() {
		t.Error("打字以外的改动应关")
	}
	d.Buf.Undo()
	d.Select(inside, inside)
	a.LSP().LSPTick(d)
	// 光标出了调用
	a.LSP().SignatureHelp(d)
	wait("又开", sigOn)
	d.Select(0, 0)
	a.LSP().LSPTick(d)
	if sigOn() {
		t.Error("光标出了调用应关")
	}

	// 等的时候光标挪了：回复丢掉，下一帧按新光标重新问
	srv.SetSlow(lsp.MethodSignatureHelp, 150*time.Millisecond)
	d.Select(inside, inside)
	a.LSP().LSPTick(d)
	n := srv.Count(lsp.MethodSignatureHelp)
	a.LSP().SignatureHelp(d)
	first := strings.Index(d.Buf.String(), "add(1,") + len("add(")
	d.Select(first, first)
	wait("服务器收到", func() bool { return srv.Count(lsp.MethodSignatureHelp) > n })
	pause(wait, testutil.Budget(300*time.Millisecond))
	if sigOn() {
		t.Error("光标挪了的回复不该显示")
	}
	a.LSP().LSPTick(d)
	wait("按新光标", func() bool { in, ok := a.LSP().SignatureInfo(d); return ok && in.Param == "a int" })
	srv.SetSlow(lsp.MethodSignatureHelp, 0)
	a.LSP().CloseSignature(d)

	// ged：提示是 Keyboard 的；被悬停换掉就是关了
	useGed(d)
	a.LSP().SignatureHelp(d)
	wait("ged 上开", func() bool { return PopupsOf(d).Tip != nil })
	if !PopupsOf(d).Tip.Keyboard || PopupsOf(d).Tip.Code != "func add(a int, b int)" || PopupsOf(d).Tip.Start != first-1 {
		t.Fatalf("ged 的提示：%+v", PopupsOf(d).Tip)
	}
	if !a.LSP().CloseSignature(d) || PopupsOf(d).Tip != nil {
		t.Error("Esc 应去掉 ged 的提示")
	}
	a.LSP().SignatureHelp(d)
	wait("ged 上又开", func() bool { return PopupsOf(d).Tip != nil })
	PopupsOf(d).Tip = &docs.Tip{Code: "悬停"}
	a.LSP().LSPTick(d)
	if a.Ws.lsps.sig.active || PopupsOf(d).Tip.Code != "悬停" {
		t.Error("被悬停换掉应关、不动悬停")
	}
}

// 签名帮助没有就绪的服务器时命令灰着、写原因；自动的也不触发；服务器不支持时写"不支持"。
func TestLSPSignatureDisabled(t *testing.T) {
	t.Run("off", func(t *testing.T) {
		alpha, _, _, ws := testutil.ThreeRepos(t)
		alpha.Write("main.go", sigSrc)
		alpha.Write("notes.md", "# 笔记\n")
		useFakeLSP(t, lsptest.Config{}, false)
		a, wait := newTestApp(t, ws)
		t.Cleanup(a.Close)
		md := openSynced(t, a, wait, a.Ws.Repos[0], "notes.md")
		if why := a.LSP().SignatureWhy(md); why != i18n.T("这种文件没有开着的语言服务器") {
			t.Errorf("Markdown：%q", why)
		}
		if why := a.LSP().SignatureWhy(nil); why != i18n.T("不是代码文件") {
			t.Errorf("没有文件：%q", why)
		}
		d := openSynced(t, a, wait, a.Ws.Repos[0], "main.go")
		c := Find("editor.signatureHelp")
		if c == nil || c.Enabled(a) || c.Why(a) != i18n.T("这种文件没有开着的语言服务器") {
			t.Fatalf("没开时命令应灰着：%v", c != nil && c.Enabled(a))
		}
		cursorAt(t, d, "{\n\t\n}", 3)
		a.LSP().LSPTick(d)
		typeIn(a, d, "add(")
		a.Exec("editor.signatureHelp")
		if a.Ws.lsps.sig.active {
			t.Error("没开不该触发")
		}
	})
	t.Run("unsupported", func(t *testing.T) {
		a, _, d, srv := featApp(t, lsptest.Config{Without: []string{"signatureHelpProvider"}}, sigSrc)
		if why := a.LSP().SignatureWhy(d); why != i18n.Tf("%s 不支持签名帮助", langserver.Gopls) {
			t.Errorf("不支持：%q", why)
		}
		cursorAt(t, d, "{\n\t\n}", 3)
		a.LSP().LSPTick(d)
		typeIn(a, d, "add(")
		if a.Ws.lsps.sig.active || srv.Count(lsp.MethodSignatureHelp) != 0 {
			t.Error("不支持不该触发")
		}
	})
}

const olSrc = "package main\n\ntype T struct {\n\tx int\n}\n\nfunc (t *T) M() {\n}\n\nfunc F() {}\n"

// 大纲：服务器就绪后换成它的文档符号（方法挂在类型下）；改着的时候一直用旧的那棵（不闪回解析的、不整篇解析），
// 新的回来再换；出错、崩了、不支持时用解析的。
func TestLSPOutline(t *testing.T) {
	a, wait, d, srv := featApp(t, lsptest.Config{}, olSrc)
	if d.Outline() == nil {
		t.Fatal("先有解析的大纲")
	}
	a.LSP().LSPTick(d)
	wait("服务器的大纲", func() bool { tr, _ := d.ServerOutline(); return tr != nil })
	tr, ver := d.ServerOutline()
	if d.Outline() != tr || ver != d.Buf.Version() {
		t.Fatal("大纲应是服务器的")
	}
	if len(tr.Syms) != 2 || tr.Syms[0].Name != "T" || tr.Syms[0].Kind != outline.Type || tr.Syms[0].Line != 2 || tr.Syms[0].End != 5 ||
		len(tr.Syms[0].Children) != 1 || tr.Syms[0].Children[0].Name != "M" || tr.Syms[0].Children[0].Kind != outline.Method ||
		tr.Syms[1].Name != "F" || tr.Syms[1].Kind != outline.Func || tr.Syms[1].Line != 9 {
		t.Fatalf("服务器的大纲：%+v", tr.Syms)
	}
	for range 3 {
		a.LSP().LSPTick(d)
	}
	if n := srv.Count(lsp.MethodDocumentSymbol); n != 1 {
		t.Errorf("同一版只该要一次，要了 %d 次", n)
	}

	// 改着：一直是服务器的（旧的那棵），不整篇解析
	d.Select(d.Buf.Len(), d.Buf.Len())
	parses := docs.OutlineParses()
	for _, ch := range "\nfunc G() {}" {
		typeIn(a, d, string(ch))
		if cur := d.Outline(); cur == nil || cur != func() *outline.Tree { t, _ := d.ServerOutline(); return t }() {
			t.Fatal("改着的时候大纲闪回了解析的")
		}
		a.W.Update(func() {}) // 不处理回调也行：下一帧照样是旧的
	}
	if docs.OutlineParses() != parses {
		t.Errorf("有服务器的大纲时打字不该整篇解析（%d 次）", docs.OutlineParses()-parses)
	}
	wait("新的一版", func() bool {
		a.LSP().LSPTick(d)
		tr, ver := d.ServerOutline()
		return tr != nil && ver == d.Buf.Version() && len(tr.Syms) == 3
	})

	// 出错：换回解析的，这一版不再要
	srv.SetFail(lsp.MethodDocumentSymbol, true)
	typeIn(a, d, "\n")
	wait("出错回来", func() bool { tr, _ := d.ServerOutline(); return tr == nil })
	if tr := d.Outline(); tr == nil || len(tr.Syms) == 0 {
		t.Fatal("出错时用解析的")
	}
	n := srv.Count(lsp.MethodDocumentSymbol)
	for range 3 {
		a.LSP().LSPTick(d)
	}
	pause(wait, 30*time.Millisecond)
	if srv.Count(lsp.MethodDocumentSymbol) != n {
		t.Error("出错的这一版不该再要")
	}
	srv.SetFail(lsp.MethodDocumentSymbol, false)
	typeIn(a, d, "\n")
	wait("好了再换回来", func() bool { a.LSP().LSPTick(d); tr, _ := d.ServerOutline(); return tr != nil })

	// 崩了：用解析的
	srv.Crash()
	wait("崩了换回解析的", func() bool { a.LSP().LSPTick(d); tr, _ := d.ServerOutline(); return tr == nil })
	if d.Outline() == nil {
		t.Error("崩了以后没有大纲")
	}
}

// 服务器不支持文档符号：一直是解析的，不发请求。
func TestLSPOutlineUnsupported(t *testing.T) {
	a, wait, d, srv := featApp(t, lsptest.Config{Without: []string{"documentSymbolProvider"}}, olSrc)
	for range 3 {
		a.LSP().LSPTick(d)
	}
	pause(wait, 30*time.Millisecond)
	if tr, _ := d.ServerOutline(); tr != nil || srv.Count(lsp.MethodDocumentSymbol) != 0 || d.Outline() == nil {
		t.Error("不支持时应一直用解析的")
	}
}

// ⌘T（"#"）：按名字的索引先出；停手以后问服务器，按（文件, 行）去重接在后面，写上仓库（仓库外的写路径、只读打开）；
// 输入变了作废上一次（定时器停掉、在等的请求取消）；关面板也作废。
func TestLSPWorkspaceSymbols(t *testing.T) {
	alpha, beta, _, ws := testutil.ThreeRepos(t)
	alpha.Write("main.go", "package main\n\nfunc main() {\n\tHelper()\n}\n")
	alpha.Commit("go")
	beta.Write("helper.go", "package beta\n\nfunc Helper() {}\n")
	beta.Commit("go")
	ext := filepath.Join(t.TempDir(), "ext", "ext.go")
	extSrc := "package ext\n\nfunc HelperExt() {}\n"
	os.MkdirAll(filepath.Dir(ext), 0o755)
	os.WriteFile(ext, []byte(extSrc), 0o644)
	setFor(t, &LSPSymbolDelay, 80*time.Millisecond)
	sp, _ := useFakeLSP(t, lsptest.Config{}, false)
	a, wait := lspApp(t, ws)
	d := openSynced(t, a, wait, a.Ws.Repos[0], "main.go")
	readyIn(t, a, wait, sp, d, d.Abs)
	srv := sp.Live()[0]
	gen := filepath.Join(beta.Root, "gen.go") // 服务器知道、磁盘上没有（生成的）
	srv.Index(lsp.FileURI(gen), "package beta\n\nfunc HelperGen() {}\n")
	srv.Index(lsp.FileURI(ext), extSrc)

	a.Palette().OpenPalette("#")
	wait("建索引", func() bool {
		a.Palette().UpdatePalette()
		return FilesOf(a.Ws.Repos[1]).Loaded && a.Ws.lsps.syms.files != nil && !a.Ws.lsps.syms.building && len(a.Ws.lsps.syms.files) >= 2
	})
	query := func(q string) []string {
		a.Ws.Palette.Text = "#" + q
		a.Palette().UpdatePalette()
		return symLocs(a.Ws.Palette.Items)
	}
	if got := query("Helper"); !slices.Equal(got, []string{"Helper beta/helper.go:3"}) || srv.Count(lsp.MethodWorkspaceSymbol) != 0 {
		t.Fatalf("按名字的先出、还没问服务器：%q", got)
	}
	wait("服务器的接在后面", func() bool { return len(query("Helper")) == 3 })
	got := query("Helper")
	if got[0] != "Helper beta/helper.go:3" || !slices.Contains(got, "HelperGen beta/gen.go:3") || !slices.Contains(got, "HelperExt "+files.Tilde(ext)+":3") {
		t.Fatalf("合并：%q", got)
	}
	for _, it := range a.Ws.Palette.Items[1:] {
		if it.Text == "HelperGen" && (it.repo == nil || it.repo.Root != beta.Root || it.Detail != "beta") {
			t.Errorf("仓库里的应写上仓库：%+v", it)
		}
	}
	if n := srv.Count(lsp.MethodWorkspaceSymbol); n != 1 {
		t.Errorf("一次输入只问一次，问了 %d 次", n)
	}

	// 连着打：只问最后一次
	n := srv.Count(lsp.MethodWorkspaceSymbol)
	query("HelperE")
	query("HelperEx")
	query("HelperExt")
	wait("最后一次的结果", func() bool { return slices.Equal(query("HelperExt"), []string{"HelperExt " + files.Tilde(ext) + ":3"}) })
	pause(wait, testutil.Budget(200*time.Millisecond))
	if got := srv.Count(lsp.MethodWorkspaceSymbol) - n; got != 1 {
		t.Errorf("停手前的输入不该问，问了 %d 次", got)
	}
	// 仓库外的只读打开
	a.Palette().AcceptPalette(0)
	wait("开仓库外的", func() bool { c := a.Ed().CurrentDoc(); return c != nil && c.Abs == ext && c.Buf != nil && !c.Loading })
	if o := a.Ed().CurrentDoc(); !o.Locked || o.CaretPos().Line != 2 {
		t.Errorf("仓库外的应只读打开到第 3 行：locked=%v line=%d", o.Locked, o.CaretPos().Line)
	}

	// 在等的请求被新的输入顶掉：取消
	a.Palette().OpenPalette("#")
	srv.SetSlow(lsp.MethodWorkspaceSymbol, 400*time.Millisecond)
	n = srv.Count(lsp.MethodWorkspaceSymbol)
	query("Help")
	wait("在等", func() bool { return srv.Count(lsp.MethodWorkspaceSymbol) > n })
	query("HelperG")
	wait("取消上一次", func() bool { return len(srv.Cancelled()) > 0 })
	wait("新的结果", func() bool { return slices.Equal(query("HelperG"), []string{"HelperGen beta/gen.go:3"}) })

	// 关面板：作废
	srv.SetSlow(lsp.MethodWorkspaceSymbol, 0)
	n = srv.Count(lsp.MethodWorkspaceSymbol)
	query("Helpe")
	a.Palette().ClosePalette()
	pause(wait, testutil.Budget(250*time.Millisecond))
	if srv.Count(lsp.MethodWorkspaceSymbol) != n {
		t.Error("关了面板不该再问")
	}
}

// 查找引用：先问服务器，三个仓库和仓库外的都列在面板里（这个文件的在前），预览取开着的缓冲区（没存的改动也算）、
// 没开的读磁盘；仓库外的只读打开；出错、太慢时按名字搜。
func TestLSPReferences(t *testing.T) {
	alpha, beta, gamma, ws := testutil.ThreeRepos(t)
	alpha.Write("main.go", "package main\n\nfunc main() {\n\tHelper()\n}\n")
	beta.Write("helper.go", "package beta\n\nfunc Helper() {}\n")
	gamma.Write("use.go", "package gamma\n\nvar _ = Helper\n")
	ext := filepath.Join(t.TempDir(), "ext", "ext.go")
	extSrc := "package ext\n\nvar x = Helper\n"
	os.MkdirAll(filepath.Dir(ext), 0o755)
	os.WriteFile(ext, []byte(extSrc), 0o644)
	sp, _ := useFakeLSP(t, lsptest.Config{}, false)
	a, wait := lspApp(t, ws)
	d := openSynced(t, a, wait, a.Ws.Repos[0], "main.go")
	g := openSynced(t, a, wait, a.Ws.Repos[2], "use.go")
	readyIn(t, a, wait, sp, d, d.Abs, g.Abs)
	srv := sp.Live()[0]
	srv.Index(lsp.FileURI(filepath.Join(beta.Root, "helper.go")), "package beta\n\nfunc Helper() {}\n")
	srv.Index(lsp.FileURI(ext), extSrc)
	// gamma 的改动没存：预览按缓冲区
	i := strings.Index(g.Buf.String(), "Helper")
	g.Buf.Edit(text.Edit{Start: i + len("Helper"), End: i + len("Helper"), Text: " // 改了"})
	a.LSP().SyncLSP(g)

	a.Ed().OpenFile(a.Ws.Repos[0], "main.go", true)
	a.LSP().FindReferences(d, cursorAt(t, d, "Helper()", 2))
	wait("面板", func() bool { return a.Ws.Palette.Open && len(a.Ws.Palette.lspDefs) > 0 })
	a.Palette().UpdatePalette()
	want := []string{"Helper alpha/main.go:4", "Helper beta/helper.go:3", "Helper gamma/use.go:3", "Helper " + files.Tilde(ext) + ":3"}
	if got := symLocs(a.Ws.Palette.Items); !slices.Equal(got, want) {
		t.Fatalf("引用：%q", got)
	}
	if it := a.Ws.Palette.Items[2]; it.Detail != "var _ = Helper // 改了" {
		t.Errorf("开着的文件预览按缓冲区：%q", it.Detail)
	}
	if it := a.Ws.Palette.Items[1]; it.Detail != "func Helper() {}" {
		t.Errorf("没开的读磁盘：%q", it.Detail)
	}
	if a.Ws.Palette.Note != i18n.Tn("%d 处引用", 4)+" · "+langserver.Gopls {
		t.Errorf("提示：%q", a.Ws.Palette.Note)
	}
	if a.Ws.Search.Query.Text != "" {
		t.Error("服务器给了就不该按名字搜")
	}
	a.Palette().AcceptPalette(3)
	wait("开仓库外的", func() bool { c := a.Ed().CurrentDoc(); return c != nil && c.Abs == ext && c.Buf != nil && !c.Loading })
	if o := a.Ed().CurrentDoc(); !o.Locked || o.Editable() || o.CaretPos().Line != 2 {
		t.Errorf("仓库外的应只读打开：locked=%v line=%d", o.Locked, o.CaretPos().Line)
	}

	// 等的时候光标挪了：照样列（查的是按下时那个名字）；内容改了：不列，但说一声（以前两样都悄悄没了下文）
	srv.SetSlow(lsp.MethodReferences, 200*time.Millisecond)
	a.Ed().OpenFile(a.Ws.Repos[0], "main.go", true)
	a.LSP().FindReferences(d, cursorAt(t, d, "Helper()", 2))
	d.Select(0, 0)
	wait("挪了光标照样列", func() bool { return a.Ws.Palette.Open && len(a.Ws.Palette.lspDefs) == 4 })
	a.Palette().ClosePalette()
	a.Ws.Toast = ""
	a.LSP().FindReferences(d, cursorAt(t, d, "Helper()", 2))
	d.Buf.Edit(text.Edit{Start: 0, End: 0, Text: "// x\n"})
	wait("改了内容说一声", func() bool { return strings.Contains(a.Ws.Toast, "main.go") })
	if a.Ws.Palette.Open || a.Ws.Search.Query.Text != "" {
		t.Error("内容改了还列了引用")
	}
	d.Buf.Edit(text.Edit{Start: 0, End: len("// x\n")})
	a.LSP().SyncLSP(d)
	srv.SetSlow(lsp.MethodReferences, 0)

	// 出错：按名字搜
	srv.SetFail(lsp.MethodReferences, true)
	a.Ed().OpenFile(a.Ws.Repos[0], "main.go", true)
	a.LSP().FindReferences(d, cursorAt(t, d, "Helper()", 2))
	wait("按名字搜", func() bool { return a.Ws.Search.Query.Text == "Helper" && a.W.Lay.SidebarMode == "search" })
	if !strings.Contains(a.Ws.Toast, langserver.Gopls) {
		t.Errorf("退回按名字搜应提示：%q", a.Ws.Toast)
	}
	srv.SetFail(lsp.MethodReferences, false)

	// 太慢：按名字搜
	a.Ws.Search.Query.Text = ""
	setFor(t, &LSPRefTimeout, 100*time.Millisecond)
	srv.SetSlow(lsp.MethodReferences, 3*time.Second)
	start := time.Now()
	a.LSP().FindReferences(d, cursorAt(t, d, "Helper()", 2))
	wait("超时后按名字搜", func() bool { return a.Ws.Search.Query.Text == "Helper" })
	if el := time.Since(start); el > testutil.Budget(time.Second) {
		t.Errorf("超时用了 %v", el)
	}
}

// 文件监视：服务器注册了 glob 后，监听报来的变化（新建、改、删）筛过交给它；切了分支整个重读；
// 没有注册的、没开语言服务器时什么都不做。
func TestLSPWatchedFiles(t *testing.T) {
	alpha, _, _, ws := testutil.ThreeRepos(t)
	alpha.Write("a.go", "package a\n")
	alpha.Commit("go")
	sp, _ := useFakeLSP(t, lsptest.Config{Watch: []any{"**/*.go"}}, false)
	a, wait := lspApp(t, ws)
	r := a.Ws.Repos[0]
	d := openSynced(t, a, wait, r, "a.go")
	readyIn(t, a, wait, sp, d, d.Abs)
	srv := sp.Live()[0]
	wait("注册了要看的文件", func() bool { in, _ := a.LSP().LSPStatus(); return in.Watching == 1 && a.LSP().lspWatching(r.Root) })
	a.Repos().RefreshRepo(r, WhyManual)
	a.Tree().LoadFiles(r)
	wait("文件树", func() bool { return FilesOf(r).Loaded && idle(r)() })
	events := func(name string) []lsp.FileChangeType {
		var out []lsp.FileChangeType
		for _, e := range srv.Watched() {
			if p, _ := e.URI.Path(); filepath.Base(p) == name {
				out = append(out, e.Type)
			}
		}
		return out
	}

	// 新建：Created；不匹配 glob 的不发
	alpha.Write("new.go", "package a\n")
	alpha.Write("notes.txt", "x\n")
	a.Repos().watchChanged(r, watch.Change{Files: true, Dirs: []string{""}})
	wait("新建", func() bool { return slices.Contains(events("new.go"), lsp.FileCreated) })
	if len(events("notes.txt")) != 0 {
		t.Error("不匹配 glob 的不该发")
	}
	wait("文件树跟上", func() bool { return idle(r)() && slices.Contains(FilesOf(r).Paths, "new.go") })

	// 改：Changed；子目录里新建：Created
	os.WriteFile(filepath.Join(alpha.Root, "new.go"), []byte("package a\n\nfunc N() {}\n"), 0o644)
	alpha.Write("pkg/x.go", "package pkg\n")
	a.Repos().watchChanged(r, watch.Change{Files: true, Dirs: []string{"", "pkg"}})
	wait("改、子目录新建", func() bool {
		return slices.Contains(events("new.go"), lsp.FileChanged) && slices.Contains(events("x.go"), lsp.FileCreated)
	})
	wait("文件树跟上", func() bool { return idle(r)() && slices.Contains(FilesOf(r).Paths, "pkg/x.go") })

	// 删：Deleted
	os.Remove(filepath.Join(alpha.Root, "new.go"))
	a.Repos().watchChanged(r, watch.Change{Files: true, Dirs: []string{""}})
	wait("删", func() bool { return slices.Contains(events("new.go"), lsp.FileDeleted) })

	// 切分支（临时仓库）：整个重读（folder 去掉再加上）
	wait("读好", idle(r))
	n := srv.Count(lsp.MethodDidChangeFolders)
	alpha.Git("checkout", "-q", "-b", "other")
	a.Repos().RefreshRepo(r, WhyWatchGit)
	wait("切了分支", func() bool { return idle(r)() && r.Status.Branch == "other" })
	wait("重读", func() bool { return srv.Count(lsp.MethodDidChangeFolders) >= n+2 })
	if !slices.Contains(srv.Folders(), alpha.Root) {
		t.Errorf("重读以后 folder 还该在：%v", srv.Folders())
	}
	// 只刷新、分支没变：不重读
	n = srv.Count(lsp.MethodDidChangeFolders)
	a.Repos().RefreshRepo(r, WhyManual)
	wait("读好", idle(r))
	pause(wait, 30*time.Millisecond)
	if srv.Count(lsp.MethodDidChangeFolders) != n {
		t.Error("分支没变不该重读")
	}

	// 别的仓库：服务器没在那里注册（没有 folder），不看
	if a.LSP().lspWatching(a.Ws.Repos[1].Root) {
		t.Error("没有服务器的仓库不该看")
	}
}

// 没开语言服务器、服务器没注册要看文件：监听报来变化时什么都不做。
func TestLSPWatchedFilesOff(t *testing.T) {
	alpha, _, _, ws := testutil.ThreeRepos(t)
	alpha.Write("a.go", "package a\n")
	sp, _ := useFakeLSP(t, lsptest.Config{}, false)
	a, wait := lspApp(t, ws)
	r := a.Ws.Repos[0]
	if a.LSP().lspWatching(r.Root) {
		t.Fatal("还没登记就看")
	}
	d := openSynced(t, a, wait, r, "a.go")
	readyIn(t, a, wait, sp, d, d.Abs)
	if a.LSP().lspWatching(r.Root) {
		t.Fatal("服务器没注册不该看")
	}
	alpha.Write("b.go", "package a\n")
	a.Repos().watchChanged(r, watch.Change{Files: true, Dirs: []string{""}})
	pause(wait, 50*time.Millisecond)
	if sp.Live()[0].Count(lsp.MethodDidChangeWatchedFiles) != 0 {
		t.Error("没注册不该发")
	}

	b, _ := newTestApp(t, ws)
	t.Cleanup(b.Close)
	if b.LSP().lspWatching(b.Ws.Repos[0].Root) || b.Ws.lsps.subbed {
		t.Error("没开语言服务器什么都不做")
	}
}

// 进度：服务器报的进度经 LSPServerInfo 给状态栏。
func TestLSPProgressInfo(t *testing.T) {
	a, wait, _, srv := featApp(t, lsptest.Config{}, "package main\n")
	if err := srv.CreateProgress("load"); err != nil {
		t.Fatal(err)
	}
	srv.Progress("load", lsp.WorkDoneProgress{Kind: "begin", Title: "Loading", Message: "packages"})
	wait("进度", func() bool { in, _ := a.LSP().LSPStatus(); return in.Progress == "Loading: packages" })
	srv.Progress("load", lsp.WorkDoneProgress{Kind: "end"})
	wait("进度完了", func() bool { in, _ := a.LSP().LSPStatus(); return in.Progress == "" })
}

// 编辑器自动配对：打 "(" 一次插进 "()"、光标在中间，也算打字（签名帮助照样开），打字以外的改动不算。
func TestLSPSignatureAutoPair(t *testing.T) {
	a, wait, d, _ := featApp(t, lsptest.Config{}, sigSrc)
	cur := cursorAt(t, d, "{\n\t\n}", 3)
	a.LSP().LSPTick(d)
	typeIn(a, d, "add")
	d.Buf.Edit(text.Edit{Start: cur + 3, End: cur + 3, Text: "()"})
	d.Select(cur+4, cur+4)
	a.LSP().LSPTick(d)
	wait("自动配对后开", func() bool { _, ok := a.LSP().SignatureInfo(d); return ok })
	if !isClosers(")]") || isClosers("x)") || isClosers("") {
		t.Error("isClosers")
	}
}

// lspcomplete.go：lspExtraEdits 排序、拒绝重叠/越界编辑，并要求光标后的附加编辑满足 x.Start >= en0。
func TestLSPExtraEdits(t *testing.T) {
	// 正常：乱序传入一条 st 之前和一条 en0 之后的编辑，返回排序结果与正确 shift
	es, shift := lspExtraEdits([]lsp.Edit{
		{Start: 20, End: 22, NewText: "Z"},
		{Start: 0, End: 2, NewText: "IMPORT"},
	}, 10, 12, 15, 14, 30)
	if len(es) != 2 || shift != 4 || es[0].Start != 0 || es[1].Start != 22 || es[1].End != 24 {
		t.Fatalf("正常附加编辑结果不对：es=%+v shift=%d", es, shift)
	}

	// 两条彼此重叠的附加编辑：拒绝
	if es, shift := lspExtraEdits([]lsp.Edit{
		{Start: 0, End: 5, NewText: "a"},
		{Start: 3, End: 7, NewText: "b"},
	}, 10, 12, 12, 12, 30); len(es) != 0 || shift != 0 {
		t.Fatalf("重叠附加编辑应被拒绝：es=%+v shift=%d", es, shift)
	}

	// 落在 [cur0, en0) 区间（与主替换尾端 ReplaceEnd 重叠）的编辑：拒绝
	if es, shift := lspExtraEdits([]lsp.Edit{
		{Start: 13, End: 14, NewText: "x"},
	}, 10, 12, 15, 12, 30); len(es) != 0 || shift != 0 {
		t.Fatalf("落在 ReplaceEnd 之前的附加编辑应被拒绝：es=%+v shift=%d", es, shift)
	}

	// 越界 / 负偏移编辑：拒绝
	if es, _ := lspExtraEdits([]lsp.Edit{{Start: 25, End: 35, NewText: "x"}}, 10, 12, 12, 12, 30); len(es) != 0 {
		t.Fatalf("越界编辑应被拒绝：%+v", es)
	}
	if es, _ := lspExtraEdits([]lsp.Edit{{Start: -1, End: 1, NewText: "x"}}, 10, 12, 12, 12, 30); len(es) != 0 {
		t.Fatalf("负偏移编辑应被拒绝：%+v", es)
	}
}
