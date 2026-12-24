package gmd

import (
	"testing"

	wui "github.com/egoist/mygo/ui"
)

// 段落里的换行：两行中文之间不留空格，别的语言照旧是一个空格。画出来的和算出来的（plainText）都要对。
func TestSoftBreakHan(t *testing.T) {
	for _, c := range []struct{ src, want string }{
		{"第一行\n第二行", "第一行第二行"},
		{"到这里，\n接着写", "到这里，接着写"},
		{"到这里\n“接着写”", "到这里“接着写”"},
		{"**粗的**\n[链接](x.md)后面", "粗的链接后面"},
		{"> 引用的\n> 两行", "引用的两行"},
		{"- 列表里\n  折一行", "列表里折一行"},
		{"かなと\nカナ", "かなとカナ"},
		{"中文\nEnglish", "中文 English"},
		{"English\n中文", "English 中文"},
		{"two\nlines", "two lines"},
		{"it’s “so”\nthen", "it’s “so” then"},
		{"한국어\n띄어쓰기", "한국어 띄어쓰기"},
		{"中文\n`code`\n中文", "中文 code 中文"},
	} {
		if got := plainText(c.src); got != c.want {
			t.Errorf("%q 算成 %q，应为 %q", c.src, got, c.want)
		}
		tt := show(t, c.src, nil, testW, 400, false)
		tt.ClickAt(pt(60, 28))
		tt.Key(wui.Cmd, wui.KeyA)
		tt.SetClipboard("")
		tt.Command("copy")
		if got := tt.Clipboard(); got != c.want {
			t.Errorf("%q 画成 %q，应为 %q", c.src, got, c.want)
		}
		tt.Close()
	}
}
