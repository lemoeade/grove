package langclient

import (
	"strings"
	"testing"

	"github.com/lemoeade/grove/internal/lsp"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/textenc"
)

// 服务器给的新文本里单独的 \r 也是换行（LSP 规定 \n、\r\n、\r 三种都是）：和别的换行一样换成目标的，不删掉
// （以前删掉，两行并成一行）。
func TestNormalizeEditTextBareCR(t *testing.T) {
	for _, c := range []struct {
		s, eol, want string
	}{
		{"a\rb", "\n", "a\nb"},
		{"a\rb", "\r\n", "a\r\nb"},
		{"a\r\nb\rc\n", "\n", "a\nb\nc\n"},
		{"a\r\nb\rc\n", "\r\n", "a\r\nb\r\nc\r\n"},
		{"a\r\nb\rc\n", "\r", "a\rb\rc\r"},
		{"\r\r\n", "\n", "\n\n"},
		{"plain", "\r\n", "plain"},
	} {
		if got := normalizeEditText(c.s, c.eol); got != c.want {
			t.Errorf("normalizeEditText(%q, %q) = %q，要 %q", c.s, c.eol, got, c.want)
		}
	}
	// 没开着的文件：套上去之后还是三行
	if got := applyEdits("x\ny\n", []lsp.Edit{{Start: 0, End: 1, NewText: "a\rb"}}); got != "a\nb\ny\n" {
		t.Errorf("applyEdits = %q", got)
	}
}

// 没开着的文件新换行用文件自己的那种（textenc.LineEnding）：换行都是一种的文件（\n、\r\n、单独的 \r）改完还是只有那一种，
// 先改再换换行和先换换行再改一样（生成的文字上比，新文本里 \n、\r\n、单独的 \r 混着）；混着的照多数行的，一样多按第一行的。
func TestApplyEditsLineEnding(t *testing.T) {
	texts := testutil.BreakTexts(2000)
	n := 0
	for i, s := range texts {
		lf := textenc.LF(s)
		mid := len(lf) / 2
		news := [...]string{texts[(i+1)%len(texts)], texts[(i+7)%len(texts)], texts[(i+13)%len(texts)]}
		wantLF := textenc.LF(news[0]) + lf[:mid] + textenc.LF(news[1]) + textenc.LF(news[2])
		for _, eol := range []string{"\n", "\r\n", "\r"} {
			text := strings.ReplaceAll(lf, "\n", eol)
			at := len(strings.ReplaceAll(lf[:mid], "\n", eol)) // mid 在 text 里的位置
			if !strings.Contains(lf, "\n") {
				eol = "\n" // 只有一行的文件没有换行可照
			}
			es := []lsp.Edit{{NewText: news[0]}, {Start: at, End: at, NewText: news[1]}, {Start: at, End: len(text), NewText: news[2]}}
			if got, want := applyEdits(text, es), strings.ReplaceAll(wantLF, "\n", eol); got != want {
				t.Fatalf("%q %+v：%q，要 %q", text, es, got, want)
			}
			n++
		}
	}
	t.Logf("比了 %d 个文件", n)
	for _, c := range []struct{ text, want string }{
		{"x\ry\r", "a\rb\ry\r"},                 // 只用 \r 的：以前插的是 \n
		{"x\r\ny\nz\n", "a\nb\r\ny\nz\n"},       // 多数是 \n、也有 \r\n 的：以前有一处 \r\n 就都插 \r\n
		{"x\ny\r\nz\r\n", "a\r\nb\ny\r\nz\r\n"}, // 多数是 \r\n
		{"x\ny\r\n", "a\nb\ny\r\n"},             // 一样多，按第一行的
	} {
		if got := applyEdits(c.text, []lsp.Edit{{Start: 0, End: 1, NewText: "a\nb"}}); got != c.want {
			t.Errorf("%q：%q，要 %q", c.text, got, c.want)
		}
	}
}
