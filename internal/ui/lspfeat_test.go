package ui

import (
	"slices"
	"strings"
	"testing"
	"time"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/langserver"
	"github.com/lemoeade/grove/internal/lsp"
	"github.com/lemoeade/grove/internal/lsp/lsptest"
	"github.com/lemoeade/grove/internal/text"
	"github.com/lemoeade/grove/internal/uitest"
)

// gedLSPFile 开 ged 的 demo.go、打开假 gopls 等到就绪，光标放到 g 里新的一行（"\tfoobar()" 下面）。
func gedLSPFile(t *testing.T, cfg lsptest.Config) (*app.App, *wui.Tester, *docs.Doc, func(string, func() bool), *lsptest.Spawner) {
	t.Helper()
	sp := uiFakeLSP(t, cfg, langserver.Gopls)
	a, tt, d, _, wait := openGedFile(t)
	lspOn(t, a, langserver.Gopls)
	ready := lspStatusLabel(app.LSPServerInfo{Name: langserver.Gopls, State: lsp.Ready})
	wait("就绪", func() bool { tt.Frame(); return shown(tt, ready) })
	at := strings.Index(uitest.Text(d), "\tfoobar()\n") + len("\tfoobar()")
	uitest.Buf(d).Edit(text.Edit{Start: at, End: at, Text: "\n\t"})
	uitest.Select(d, at+2, at+2)
	tt.Frame()
	return a, tt, d, wait, sp
}

func edLabels(d *docs.Doc) []string {
	if uitest.Completions(d) == nil {
		return nil
	}
	var out []string
	for _, it := range uitest.Completions(d).Items {
		out = append(out, it.Label)
	}
	return out
}

// ged 上的补全：打字开列表，服务器的项合并进来（在前）；回车接服务器的项（按它的改动、加 import 一起、一步撤销）；
// Esc 关了以后迟到的结果不再打开；打 "." 开服务器的列表。
func TestLSPGedCompletionKeys(t *testing.T) {
	_, tt, d, wait, sp := gedLSPFile(t, lsptest.Config{Completions: []lsptest.Completion{{Label: "fooServer", Import: "fmt"}, {Label: "Field"}}})
	base := uitest.Text(d)
	tt.Type("f")
	tt.Type("o")
	tt.Frame()
	wait("服务器的项", func() bool { tt.Frame(); return slices.Contains(edLabels(d), "fooServer") })
	if ls := edLabels(d); ls[0] != "fooServer" || !slices.Contains(ls, "foobar") {
		t.Fatalf("合并的列表：%q", ls)
	}
	uitest.Completions(d).Sel = 0
	tt.Key(0, wui.KeyEnter)
	tt.Frame()
	got := uitest.Text(d)
	if uitest.Completions(d) != nil || !strings.Contains(got, "\n\tfooServer\n") || !strings.HasPrefix(got, "package demo\nimport \"fmt\"\n") {
		t.Fatalf("回车接服务器的项：%q", got)
	}
	if !uitest.Buf(d).Undo() || uitest.Text(d) != strings.Replace(base, "\n\t\n}", "\n\tfo\n}", 1) {
		t.Fatalf("一步撤销：%q", uitest.Text(d))
	}
	tt.Frame()

	// Esc 关了列表：迟到的服务器结果不再打开
	srv := sp.Live()[0]
	srv.SetSlow(lsp.MethodCompletion, 300*time.Millisecond)
	app.PopupsOf(d).CloseCompl()
	n := srv.Count(lsp.MethodCompletion)
	tt.Type("o")
	tt.Frame()
	if uitest.Completions(d) == nil {
		t.Fatal("词应先开列表")
	}
	wait("服务器收到", func() bool { tt.Frame(); return srv.Count(lsp.MethodCompletion) > n })
	tt.Key(0, wui.KeyEscape)
	tt.Frame()
	deadline := time.Now().Add(600 * time.Millisecond)
	wait("迟到的结果", func() bool { tt.Frame(); return uitest.Completions(d) != nil || time.Now().After(deadline) })
	if uitest.Completions(d) != nil {
		t.Fatalf("Esc 以后迟到的结果又开了列表：%q", edLabels(d))
	}
	srv.SetSlow(lsp.MethodCompletion, 0)

	// "." 开服务器的列表（起点是空的）
	tt.Type(".")
	tt.Frame()
	wait("\".\" 后的列表", func() bool { tt.Frame(); return slices.Contains(edLabels(d), "Field") })
	if uitest.Completions(d).Start != uitest.Cursor(d) {
		t.Errorf("起点应在 \".\" 后面：%d / %d", uitest.Completions(d).Start, uitest.Cursor(d))
	}
	tt.Key(0, wui.KeyEscape)
	tt.Frame()
}

// ged 上的签名帮助：打 "foobar(" 弹出（Keyboard 的提示，不被鼠标悬停顶掉），")" 关；⇧⌘Space 再开，Esc 关。
func TestLSPGedSignatureKeys(t *testing.T) {
	a, tt, d, wait, _ := gedLSPFile(t, lsptest.Config{})
	tt.Type("foobar")
	tt.Frame()
	app.PopupsOf(d).CloseCompl()
	tt.Type("(")
	wait("签名帮助", func() bool { tt.Frame(); return uitest.Tip(d) != nil && uitest.Tip(d).Keyboard })
	if uitest.Tip(d).Code != "func foobar()" {
		t.Fatalf("签名：%+v", uitest.Tip(d))
	}
	if in, ok := a.LSP().SignatureInfo(d); !ok || in.Doc != "doc for foobar" {
		t.Errorf("SignatureInfo：%+v %v", in, ok)
	}
	tt.Type(")")
	wait("出了调用关", func() bool { tt.Frame(); return uitest.Tip(d) == nil })

	uitest.Select(d, uitest.Cursor(d)-1, uitest.Cursor(d)-1)
	tt.Frame()
	tt.Key(wui.Super|wui.Shift, wui.KeySpace)
	wait("⇧⌘Space 开", func() bool { tt.Frame(); return uitest.Tip(d) != nil && uitest.Tip(d).Keyboard })
	tt.Key(0, wui.KeyEscape)
	tt.Frame()
	if uitest.Tip(d) != nil {
		t.Fatal("Esc 应关")
	}
	if _, ok := a.LSP().SignatureInfo(d); ok {
		t.Error("Esc 以后签名状态还在")
	}
	tt.Frame()
	if uitest.Tip(d) != nil {
		t.Error("关了以后又弹出来")
	}
}
