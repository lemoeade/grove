package ui

import (
	"slices"
	"strings"
	"testing"
	"time"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app/langclient"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/langserver"
	"github.com/lemoeade/grove/internal/lsp"
	"github.com/lemoeade/grove/internal/lsp/lsptest"
	"github.com/lemoeade/grove/internal/text"
	"github.com/lemoeade/grove/internal/uitest"
)

// lspViewCompls 是这几个测试和截图用的补全表：函数（带文档）、字段、方法、接口、常量、弃用的。
var lspViewCompls = []lsptest.Completion{
	{Label: "fooServer", Detail: "func(ctx context.Context) error", Doc: "fooServer starts the server and blocks until ctx is done.\n\nIt returns the first error from any listener."},
	{Label: "fooField", Kind: int(lsp.CompletionField), Detail: "int"},
	{Label: "fooMethod", Kind: int(lsp.CompletionMethod), Detail: "func(n int) (string, error)"},
	{Label: "fooReader", Kind: int(lsp.CompletionInterface), Detail: "interface{...}"},
	{Label: "fooMax", Kind: int(lsp.CompletionConstant), Detail: "untyped int = 64"},
}

// rectsMeet 是两块有没有重叠（贴着不算）。
func rectsMeet(x, y wui.Rect) bool {
	return x.X < y.X+y.W && y.X < x.X+x.W && x.Y < y.Y+y.H && y.Y < x.Y+x.H
}

// caretRect 是 d 的光标那个字在窗口里的框。
func caretRect(t *testing.T, d *docs.Doc) wui.Rect {
	t.Helper()
	p := uitest.Buf(d).Pos(uitest.Cursor(d))
	box, ok := edViewOf(d).ed.CharBox(p.Line, p.Col)
	if !ok {
		t.Fatal("光标不在视图里")
	}
	b := edViewOf(d).ed.Bounds()
	return wui.Rect{X: b.X + box.X, Y: b.Y + box.Y, W: max(box.W, 1), H: box.H}
}

// selectCompl 选中补全列表里名为 label 的那项。
func selectCompl(t *testing.T, d *docs.Doc, label string) {
	t.Helper()
	i := slices.Index(edLabels(d), label)
	if i < 0 {
		t.Fatalf("列表里没有 %s：%q", label, edLabels(d))
	}
	uitest.SetComplSel(d, i)
}

// 补全列表（ged）：选中的服务器项旁边是文档（resolve 回来才有的也补上），文档到了列表不挪；
// 窄得两边都放不下时不画文档，列表也不出编辑器。
func TestLSPGedCompletionDoc(t *testing.T) {
	_, tt, d, wait, sp := gedLSPFile(t, lsptest.Config{Completions: lspViewCompls})
	srv := sp.Live()[0]
	srv.SetSlow(lsp.MethodCompletionResolve, 200*time.Millisecond)
	tt.Type("f")
	tt.Type("o")
	wait("服务器的项", func() bool { tt.Frame(); return slices.Contains(edLabels(d), "fooServer") })
	selectCompl(t, d, "fooServer")
	tt.Frame()
	tt.Frame()
	before, ok := tt.Find("fooServer")
	if !ok {
		t.Fatal("列表里没画 fooServer")
	}
	docLabel := i18n.Tf("%s 的文档", langserver.Gopls)
	if shows(tt, docLabel) || !tt.HasText("func(ctx context.Context) error") {
		t.Fatal("那一行写全了名字和类型，说明还没到：不该有说明卡")
	}
	wait("文档", func() bool { tt.Frame(); return tt.HasText("fooServer starts the server") })
	tt.Frame()
	if !shows(tt, "func fooServer(ctx context.Context) error") {
		t.Errorf("说明卡里应写全名字和类型：%q", tt.Texts())
	}
	if after, _ := tt.Find("fooServer"); after != before {
		t.Errorf("文档到了列表挪了：%v → %v", before, after)
	}
	panel, _ := tt.Find(docLabel)
	if rectsMeet(panel, before) {
		t.Errorf("文档盖住了列表：%v / %v", panel, before)
	}
	if ed := edViewOf(d).ed.Bounds(); panel.X < ed.X || panel.X+panel.W > ed.X+ed.W+1 {
		t.Errorf("文档出了编辑器：%v / %v", panel, ed)
	}
	// 换到说明还没来的一项：卡先留着，高不变（一项一项往下走时不忽大忽小）；换到没有新内容的一项就收掉
	selectCompl(t, d, "foobar")
	tt.Frame()
	tt.Frame()
	if p, ok := tt.Find(docLabel); !ok || p.H != panel.H {
		t.Errorf("还在问说明时卡片该留着、一样高：%v → %v %v", panel, p, ok)
	}
	wait("第二项的说明", func() bool { tt.Frame(); return tt.HasText("doc for foobar") })
	selectCompl(t, d, "fori")
	tt.Frame()
	tt.Frame()
	if shows(tt, docLabel) || shows(tt, i18n.T("补全项的说明")) {
		t.Errorf("那一行已经写全了，不该有说明卡：%q", tt.Texts())
	}

	// 窄：文档两边都放不下，贴在列表外侧（和列表一样宽、不重叠、不出编辑器）；列表也变窄，不出编辑器
	selectCompl(t, d, "fooServer")
	tt.SetSize(900, 600) // 编辑器不到 300 宽
	tt.Frame()
	tt.Frame()
	tt.Frame()
	if uitest.Completions(d) == nil {
		t.Fatal("窄了以后列表没了")
	}
	ed := edViewOf(d).ed.Bounds()
	row, _ := tt.Find("fooServer")
	if row.W < 100 || row.X+row.W > ed.X+ed.W-3 { // 行比列表窄 3（列表的内边距），没被裁掉
		t.Errorf("列表出了编辑器：%v / %v", row, ed)
	}
	if p, ok := tt.Find(docLabel); ok && (rectsMeet(p, row) || p.X < ed.X || p.X+p.W > ed.X+ed.W+1 || p.Y < ed.Y || p.Y+p.H > ed.Y+ed.H+1) {
		t.Errorf("窄的时候文档压住列表或出了编辑器：%v / 列表 %v / 编辑器 %v", p, row, ed)
	}
	// 又窄又矮：上下也放不下，不画
	tt.SetSize(900, 330)
	tt.Frame()
	tt.Frame()
	tt.Frame()
	if uitest.Completions(d) != nil && shows(tt, docLabel) {
		p, _ := tt.Find(docLabel)
		if ed := edViewOf(d).ed.Bounds(); p.Y < ed.Y || p.Y+p.H > ed.Y+ed.H+1 {
			t.Errorf("矮的时候文档出了编辑器：%v / %v", p, ed)
		}
	}
	tt.Key(0, wui.KeyEscape)
	tt.Frame()
}

// 语言服务器关着时补全列表和以前一样：没有文档那块，记号是 ab / {}。
func TestGedCompletionPlainWithoutLSP(t *testing.T) {
	_, tt, d, _, _ := openGedFile(t)
	at := strings.Index(uitest.Text(d), "\tfoobar()\n") + len("\tfoobar()")
	uitest.Buf(d).Edit(text.Edit{Start: at, End: at, Text: "\n\t"})
	uitest.Select(d, at+2, at+2)
	tt.Frame()
	tt.Type("f")
	tt.Type("o")
	tt.Frame()
	if uitest.Completions(d) == nil || !slices.Contains(edLabels(d), "foobar") {
		t.Fatalf("按名字的列表：%q", edLabels(d))
	}
	uitest.SetComplSel(d, slices.Index(edLabels(d), "foobar"))
	tt.Frame()
	tt.Frame()
	if shows(tt, i18n.Tf("%s 的文档", langserver.Gopls)) || !shows(tt, "ab") {
		t.Errorf("关着语言服务器时列表变了：%q", tt.Texts())
	}
}

// sigSrcGed 是签名卡片测试里加在 demo.go 后面的函数（假服务器按它给签名）。
const sigSrcGed = "\nfunc add(a, b int) int {\n\treturn a + b\n}\n"

// 签名卡片（ged）：正在填的参数换了样子、有重载写第几个；在光标那行上面，不盖住那一行，
// 补全列表也开着时两个不重叠。
func TestLSPGedSignatureCard(t *testing.T) {
	a, tt, d, wait, _ := gedLSPFile(t, lsptest.Config{Completions: lspViewCompls, Overloads: true})
	cur := uitest.Cursor(d)
	uitest.Buf(d).Edit(text.Edit{Start: uitest.Buf(d).Len(), End: uitest.Buf(d).Len(), Text: sigSrcGed})
	uitest.Select(d, cur, cur)
	tt.Frame()
	for _, s := range []string{"add", "(", "1", ","} {
		tt.Type(s)
		tt.Frame()
	}
	langclient.PopupsOf(d).CloseCompl()
	tt.Type(" ")
	sigLabel := i18n.T("签名帮助")
	wait("签名卡片", func() bool {
		tt.Frame()
		in, ok := a.LSP().SignatureInfo(d)
		return ok && uitest.SigParam(in) == "b int" && shows(tt, sigLabel)
	})
	if !shows(tt, "↑ ↓  1/2") {
		t.Errorf("有重载应写第几个：%q", tt.Texts())
	}
	tt.Frame()
	card, _ := tt.Find(sigLabel)
	caret := caretRect(t, d)
	if rectsMeet(card, caret) || card.Y+card.H > caret.Y {
		t.Errorf("签名卡片应在光标那行上面：%v / 光标 %v", card, caret)
	}

	// 再打出补全列表：签名卡片还在，和列表不重叠、不盖住光标那行
	tt.Type("f")
	tt.Type("o")
	wait("补全列表", func() bool { tt.Frame(); return slices.Contains(edLabels(d), "fooServer") })
	selectCompl(t, d, "fooServer")
	tt.Frame()
	tt.Frame()
	if !shows(tt, sigLabel) {
		t.Fatal("补全列表开了签名卡片不该关")
	}
	card, _ = tt.Find(sigLabel)
	caret = caretRect(t, d)
	if rectsMeet(card, caret) {
		t.Errorf("签名卡片盖住了光标那行：%v / %v", card, caret)
	}
	for _, l := range []string{"fooServer", i18n.Tf("%s 的文档", langserver.Gopls)} {
		if r, ok := tt.Find(l); ok && rectsMeet(card, r) {
			t.Errorf("签名卡片盖住了 %s：%v / %v", l, card, r)
		}
	}

	// 编辑器矮得卡片在列表和光标那行的上下都放不下：卡片先藏起来，不盖住列表、不出编辑器
	win := tt.Image().Bounds()
	tt.SetSize(win.Dx(), win.Dy()-300)
	for range 3 {
		tt.Frame()
	}
	ed := edViewOf(d).ed.Bounds()
	if uitest.Completions(d) == nil {
		t.Fatal("矮了以后补全列表没了")
	}
	if card, ok := tt.Find(sigLabel); ok && shows(tt, sigLabel) {
		row, _ := tt.Find("fooServer")
		if rectsMeet(card, row) || rectsMeet(card, caretRect(t, d)) || card.Y < ed.Y || card.Y+card.H > ed.Y+ed.H+1 {
			t.Errorf("矮的时候签名卡片压住列表或出了编辑器：%v / 列表 %v / 编辑器 %v", card, row, ed)
		}
	}
	tt.SetSize(win.Dx(), win.Dy())
	for range 3 {
		tt.Frame()
	}
	if !shows(tt, sigLabel) {
		t.Error("编辑器高回来以后签名卡片应再出来")
	}
	tt.Key(0, wui.KeyEscape)
	tt.Key(0, wui.KeyEscape)
	tt.Frame()
}

// 状态栏的进度：报进度时转圈、无障碍标签带着进度；进度来去名字不挪。
func TestLSPStatusProgress(t *testing.T) {
	a, tt, _, wait, sp := gedLSPFile(t, lsptest.Config{})
	srv := sp.Live()[0]
	name0, ok := tt.Find(langserver.Gopls)
	if !ok {
		t.Fatal("状态栏没有 gopls")
	}
	if err := srv.CreateProgress("load"); err != nil {
		t.Fatal(err)
	}
	srv.Progress("load", lsp.WorkDoneProgress{Kind: "begin", Title: "Loading", Message: "packages"})
	label := lspStatusLabel(langclient.LSPServerInfo{Name: langserver.Gopls, State: lsp.Ready, Progress: "Loading: packages"})
	wait("进度", func() bool { tt.Frame(); return shows(tt, label) })
	if tip := lspStatusTip(a.LSP().LSPStatuses()); !strings.Contains(tip, "Loading: packages") {
		t.Errorf("悬停提示应有进度：%q", tip)
	}
	if n, _ := tt.Find(langserver.Gopls); n != name0 {
		t.Errorf("进度来了名字挪了：%v → %v", name0, n)
	}
	srv.Progress("load", lsp.WorkDoneProgress{Kind: "end"})
	ready := lspStatusLabel(langclient.LSPServerInfo{Name: langserver.Gopls, State: lsp.Ready})
	wait("进度完了", func() bool { tt.Frame(); return shows(tt, ready) })
	if n, _ := tt.Find(langserver.Gopls); n != name0 {
		t.Errorf("进度完了名字挪了：%v → %v", name0, n)
	}
}
