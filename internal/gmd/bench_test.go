package gmd

import (
	"fmt"
	"image"
	"strings"
	"testing"

	wui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"
)

// benchRichDoc 构造包含标题、50 个链接、50 个行内代码、5 个有序列表、3 张 Markdown 表格、
// 3 个代码块、行内公式、带 <style> 的 200 节点 HTML 网格/表格、<details> 与 <picture> 的富 Markdown 文档。
func benchRichDoc() string {
	var b strings.Builder
	b.WriteString("# GMD 性能基准文档\n\n")
	b.WriteString("这里包含行内公式 $E = mc^2$ 和 $\\sum_{i=1}^{n} x_i^2$ 以及普通段落。\n\n")

	b.WriteString("## 链接与行内代码\n\n")
	for i := range 50 {
		fmt.Fprintf(&b, "查看 [文档链接 %d](https://example.com/doc/%d \"标题 %d\") 与路径 `internal/pkg/file_%d.go`。", i+1, i+1, i+1, i+1)
		if (i+1)%5 == 0 {
			b.WriteString("\n\n")
		} else {
			b.WriteByte(' ')
		}
	}

	b.WriteString("## 有序列表\n\n")
	for listIdx := range 5 {
		fmt.Fprintf(&b, "### 列表 %d\n\n", listIdx+1)
		for item := range 12 {
			fmt.Fprintf(&b, "%d. 第 %d 组第 %d 项，带 **强调** 与 `code_%d_%d`。\n", item+1, listIdx+1, item+1, listIdx+1, item+1)
		}
		b.WriteByte('\n')
	}

	b.WriteString("## Markdown 表格\n\n")
	for tbl := range 3 {
		fmt.Fprintf(&b, "| 列A-%d | 列B-%d | 说明-%d | 状态 |\n|---|---:|---|---|\n", tbl+1, tbl+1, tbl+1)
		for row := range 8 {
			fmt.Fprintf(&b, "| 模块-%d-%d | %d | 这是表格单元格的描述文本，用于测量列宽与折行 | OK |\n", tbl+1, row+1, (row+1)*128)
		}
		b.WriteByte('\n')
	}

	b.WriteString("## 代码块\n\n")
	for cb := range 3 {
		fmt.Fprintf(&b, "```go\npackage demo%d\n\nimport \"fmt\"\n\nfunc Run%d(n int) int {\n\tsum := 0\n\tfor i := 0; i < n; i++ {\n\t\tsum += i * 2\n\t\tfmt.Println(i, sum)\n\t}\n\treturn sum\n}\n```\n\n", cb+1, cb+1)
	}

	b.WriteString("## 带样式的 HTML 网格与表格\n\n")
	b.WriteString("<style>\n")
	b.WriteString(".bench-grid { display: grid; grid-template-columns: repeat(4, 1fr); gap: 8px; margin: 8px 0; }\n")
	b.WriteString(".bench-card { background: #eef5ff; border: 1px solid #9ab8e8; border-radius: 6px; padding: 6px 8px; box-shadow: 0 1px 2px rgba(0,0,0,0.08); }\n")
	b.WriteString(".bench-title { font-weight: 600; color: #1d4ed8; font-size: 13px; }\n")
	b.WriteString(".bench-badge { display: inline-block; background: #2563eb; color: #ffffff; border-radius: 999px; padding: 1px 6px; font-size: 11px; }\n")
	b.WriteString(".bench-tbl { border-collapse: collapse; margin-top: 8px; }\n")
	b.WriteString(".bench-tbl th { background: #334155; color: #fff; padding: 4px 8px; border: 1px solid #475569; }\n")
	b.WriteString(".bench-tbl td { padding: 4px 8px; border: 1px solid #cbd5e1; }\n")
	b.WriteString("</style>\n\n")

	// 约 200 个 HTML 节点：36 张卡片（每张 4 节点 = 144）+ 1 张表（12 行 × 4 格 ≈ 60）
	b.WriteString("<div class=\"bench-grid\">\n")
	for i := range 36 {
		fmt.Fprintf(&b, "  <div class=\"bench-card\"><div class=\"bench-title\">服务 #%d</div><span class=\"bench-badge\">v%d</span><span>就绪</span></div>\n", i+1, i%5+1)
	}
	b.WriteString("</div>\n")
	b.WriteString("<table class=\"bench-tbl\"><thead><tr><th>服务</th><th>区域</th><th>延迟</th><th>状态</th></tr></thead><tbody>\n")
	for i := range 11 {
		fmt.Fprintf(&b, "<tr><td>svc-%d</td><td>us-east-%d</td><td>%dms</td><td>healthy</td></tr>\n", i+1, i%3+1, 10+i)
	}
	b.WriteString("</tbody></table>\n\n")

	b.WriteString("<details open>\n<summary>展开的详情面板</summary>\n<p>详情内部的段落与 <code>inline</code> 文本。</p>\n</details>\n\n")
	b.WriteString("<picture>\n  <source media=\"(prefers-color-scheme: dark)\" srcset=\"dark.png 1x, dark@2x.png 2x\">\n  <source media=\"(prefers-color-scheme: light)\" srcset=\"light.png 1x\">\n  <img src=\"fallback.png\" alt=\"主题示意图\" width=\"120\" height=\"40\">\n</picture>\n")
	return b.String()
}

// benchStyledHTML 构造约 nCards*5 个节点的带样式 HTML。
func benchStyledHTML(withStyle bool, nCards int) string {
	var b strings.Builder
	if withStyle {
		b.WriteString("<style>\n")
		b.WriteString(".wrap { display: grid; grid-template-columns: repeat(3, 1fr); gap: 10px; }\n")
		b.WriteString(".item { background: #f8fafc; border: 1px solid #cbd5e1; border-radius: 6px; padding: 8px 10px; box-shadow: 0 1px 3px rgba(0,0,0,0.06); }\n")
		b.WriteString(".head { display: flex; justify-content: space-between; align-items: center; margin-bottom: 4px; }\n")
		b.WriteString(".name { font-weight: 700; color: #0f172a; font-size: 14px; }\n")
		b.WriteString(".tag { background: #dbeafe; color: #1e40af; border-radius: 4px; padding: 1px 6px; font-size: 11px; }\n")
		b.WriteString(".desc { color: #475569; font-size: 12px; line-height: 1.4; }\n")
		b.WriteString("</style>\n")
	}
	b.WriteString(`<div class="wrap" style="display:grid;grid-template-columns:repeat(3,1fr);gap:10px">`)
	for i := range nCards {
		fmt.Fprintf(&b, `<div class="item" style="background:#f8fafc;border:1px solid #cbd5e1;border-radius:6px;padding:8px 10px;box-shadow:0 1px 3px rgba(0,0,0,0.06)">`+
			`<div class="head" style="display:flex;justify-content:space-between;align-items:center;margin-bottom:4px">`+
			`<span class="name" style="font-weight:700;color:#0f172a;font-size:14px">节点 %d</span>`+
			`<span class="tag" style="background:#dbeafe;color:#1e40af;border-radius:4px;padding:1px 6px;font-size:11px">T%d</span>`+
			`</div><p class="desc" style="color:#475569;font-size:12px;line-height:1.4">组件描述文本 #%d</p></div>`, i+1, i%4+1, i+1)
	}
	b.WriteString("</div>")
	return b.String()
}

func benchBitmap() *wui.Bitmap {
	pic := image.NewRGBA(image.Rect(0, 0, 120, 40))
	for i := range pic.Pix {
		pic.Pix[i] = 0x80
	}
	return wui.NewBitmap(pic)
}

// BenchmarkMarkdownRichFrame 测富 Markdown 文档在稳态下的单帧 View 渲染耗时与分配。
func BenchmarkMarkdownRichFrame(b *testing.B) {
	src := benchRichDoc()
	bmp := benchBitmap()
	o := &Options{
		Extensions: parser.Default | parser.ExtDollarMath,
		Image:      func(string) (wui.ImageSource, error, bool) { return bmp, nil, true },
		InlineMath: func(tex string, size float32) (InlineObject, bool) {
			return InlineObject{Width: float32(len(tex)) * size * 0.5, Height: size, Depth: size * 0.2}, true
		},
		CodeLink: func(code string) (string, bool) {
			if strings.HasPrefix(code, "internal/") {
				return "/repo/" + code, true
			}
			return "", false
		},
	}
	tt := wui.NewTester(func(c *wui.Context) {
		wui.Scroll(c).Width(960).Height(800).Children(func() {
			wui.Column(c).FillWidth().Padding(16, 24).Children(func() {
				View(c, src, o)
			})
		})
	}, 960, 800)
	tt.Frame()
	tt.Frame()

	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		tt.Frame()
	}
}

// BenchmarkHTMLRenderSteadyFrame 测 300 节点带样式 HTML 块稳态下的 renderHTML 单帧耗时与分配。
func BenchmarkHTMLRenderSteadyFrame(b *testing.B) {
	// 60 张卡片 × 5 元素 = 300 个元素节点（不含文本节点）
	src := benchStyledHTML(false, 60)
	o := &Options{}
	var st *viewState
	var hs *htmlState
	tt := wui.NewTester(func(c *wui.Context) {
		if st == nil {
			st = newState()
			st.o = o
			st.theme(c)
			hs = st.layoutHTML(src, nil)
		}
		wui.Scroll(c).Width(960).Height(800).Children(func() {
			st.renderHTML(c, hs, -1)
		})
	}, 960, 800)
	tt.Frame()
	tt.Frame()

	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		tt.Frame()
	}
}

// BenchmarkHTMLViewWithStyleFrame 测包含 <style> 与 100 个节点的 HTML 块在稳态下调用 HTMLView 的单帧耗时与分配。
func BenchmarkHTMLViewWithStyleFrame(b *testing.B) {
	// 20 张卡片 × 5 元素 = 100 个元素节点 + <style>
	src := benchStyledHTML(true, 20)
	o := &Options{CSS: ".extra { color: #334155; }"}
	tt := wui.NewTester(func(c *wui.Context) {
		wui.Scroll(c).Width(960).Height(800).Children(func() {
			o.HTMLView(c, src)
		})
	}, 960, 800)
	tt.Frame()
	tt.Frame()

	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		tt.Frame()
	}
}
