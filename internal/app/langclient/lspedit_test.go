package langclient

import (
	"testing"

	"github.com/lemoeade/grove/internal/lsp"
)

// 服务器给的新文本里单独的 \r 也是换行（LSP 规定 \n、\r\n、\r 三种都是）：和别的换行一样换成目标的，不删掉
// （以前删掉，两行并成一行）。
func TestNormalizeEditTextBareCR(t *testing.T) {
	for _, c := range []struct {
		s    string
		crlf bool
		want string
	}{
		{"a\rb", false, "a\nb"},
		{"a\rb", true, "a\r\nb"},
		{"a\r\nb\rc\n", false, "a\nb\nc\n"},
		{"a\r\nb\rc\n", true, "a\r\nb\r\nc\r\n"},
		{"\r\r\n", false, "\n\n"},
		{"plain", true, "plain"},
	} {
		if got := normalizeEditText(c.s, c.crlf); got != c.want {
			t.Errorf("normalizeEditText(%q, %v) = %q，要 %q", c.s, c.crlf, got, c.want)
		}
	}
	// 没开着的文件：套上去之后还是三行
	if got := applyEdits("x\ny\n", []lsp.Edit{{Start: 0, End: 1, NewText: "a\rb"}}); got != "a\nb\ny\n" {
		t.Errorf("applyEdits = %q", got)
	}
}
