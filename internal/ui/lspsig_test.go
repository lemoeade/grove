package ui

import (
	"strings"
	"testing"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/highlight"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/lsp/lsptest"
	"github.com/lemoeade/grove/internal/text"
	"github.com/lemoeade/grove/internal/uitest"
)

// 有几个重载时 ↑ ↓ 换着看（光标不动），到头绕回来；只有一个、或者 Esc 关了，↑ ↓ 就是挪光标。
func TestSignatureStep(t *testing.T) {
	a, tt, d, wait, _ := gedLSPFile(t, lsptest.Config{Completions: lspViewCompls, Overloads: true})
	cur := uitest.Cursor(d)
	uitest.Buf(d).Edit(text.Edit{Start: uitest.Buf(d).Len(), End: uitest.Buf(d).Len(), Text: sigSrcGed})
	uitest.Select(d, cur, cur)
	tt.Frame()
	for _, s := range []string{"add", "("} {
		tt.Type(s)
		tt.Frame()
	}
	wait("签名卡片", func() bool { tt.Frame(); return shows(tt, i18n.T("签名帮助")) && shows(tt, "↑ ↓  1/2") })
	at := uitest.Cursor(d)
	for _, c := range []struct {
		key  wui.Key
		want string
	}{{wui.KeyDown, "↑ ↓  2/2"}, {wui.KeyDown, "↑ ↓  1/2"}, {wui.KeyUp, "↑ ↓  2/2"}} {
		tt.Key(0, c.key)
		tt.Frame()
		tt.Frame()
		if !shows(tt, c.want) {
			t.Fatalf("应写 %q：%q", c.want, tt.Texts())
		}
		if uitest.Cursor(d) != at {
			t.Fatalf("换重载时光标不该动")
		}
	}
	if in, _ := a.LSP().SignatureInfo(d); !strings.HasPrefix(uitest.SigDoc(in), "overload of") {
		t.Errorf("说明应跟着换成第二个的：%q", uitest.SigDoc(in))
	}
	// 接着打字：还是选着的那个
	tt.Type("1")
	tt.Type(",")
	wait("第二个参数", func() bool {
		tt.Frame()
		in, _ := a.LSP().SignatureInfo(d)
		return uitest.SigParam(in) == "b int" && shows(tt, "↑ ↓  2/2")
	})
	tt.Key(0, wui.KeyEscape)
	tt.Frame()
	at = uitest.Cursor(d)
	tt.Key(0, wui.KeyUp)
	tt.Frame()
	if uitest.Cursor(d) == at {
		t.Error("关了签名帮助，↑ 应挪光标")
	}
}

// declSpans：标出来的一段加粗、画线，字一个不少，颜色和没标时一样。
func TestDeclSpans(t *testing.T) {
	th := wui.LightTheme()
	code := "func add(a int, b int) int {\n\treturn a\n}"
	join := func(from, to int) string {
		var b strings.Builder
		for _, sp := range declSpans(th, highlight.LanguageNamed("Go"), code, from, to) {
			b.WriteString(sp.Text)
		}
		return b.String()
	}
	at := strings.Index(code, "b int")
	for _, r := range [][2]int{{0, 0}, {-1, -1}, {at, at + 5}, {0, len(code)}} {
		if got := join(r[0], r[1]); got != code {
			t.Errorf("%v：字变了 %q", r, got)
		}
	}
	plain, marked := declSpans(th, highlight.LanguageNamed("Go"), code, 0, 0), declSpans(th, highlight.LanguageNamed("Go"), code, at, at+5)
	if len(plain) < 5 {
		t.Errorf("没拆成词：%v 段", len(plain))
	}
	if len(marked) < len(plain) {
		t.Errorf("标了一段反而少了：%d < %d", len(marked), len(plain))
	}
}
