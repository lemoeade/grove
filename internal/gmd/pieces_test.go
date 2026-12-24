package gmd

import (
	"math/rand/v2"
	"strings"
	"testing"

	wui "github.com/egoist/mygo/ui"
)

// 没排着的段照源码算出来的字（plainText），和画出来、全选、复制的一样：随机拼几块，两边比。
func TestPlainTextMatchesCopy(t *testing.T) {
	blocks := []string{
		"# 标题 *斜的* `码`",
		"一段 **粗的** 字，[链接](x.md)、<b>标签</b> &amp; 转义 \\* 。",
		"第一行\n第二行  \n硬换行后面",
		"- 甲\n- 乙\n  - 里面的\n  - 又一个\n- 丙",
		"1. one\n\n   second paragraph\n2. two",
		"- [ ] 没做\n- [x] 做了",
		"> 引用\n>\n> 两段",
		"> [!NOTE]\n> 提示的字",
		"```go\nfunc f() {\n\treturn\n}\n```",
		"    缩进的代码\n    第二行",
		"| a | b |\n| --- | --- |\n| 1 | **2** |\n| 3 | 4 |",
		"---",
		"~~划掉~~ https://example.com",
	}
	r := rand.New(rand.NewPCG(7, 7))
	for range 60 {
		var parts []string
		for range 1 + r.IntN(5) {
			parts = append(parts, blocks[r.IntN(len(blocks))])
		}
		src := strings.Join(parts, "\n\n<!-- 隔开 -->\n\n") + "\n"
		tt := show(t, src, nil, testW, 2400, false)
		tt.ClickAt(pt(30, 25))
		tt.Key(wui.Cmd, wui.KeyA)
		tt.SetClipboard("")
		tt.Command("copy")
		if got, want := plainText(src), tt.Clipboard(); got != want || want == "" && strings.ContainsAny(src, "a甲字行") {
			t.Fatalf("源码 %q\n算的 %q\n画的 %q", src, got, want)
		}
		tt.Close()
	}
}
