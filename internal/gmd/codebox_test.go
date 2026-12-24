package gmd

import (
	"strings"
	"testing"

	wui "github.com/egoist/mygo/ui"
)

// codeBoxes 是各代码块的框。
func codeBoxes(tt *wui.Tester) (out []wui.Rect) {
	for _, a := range tt.AccessAll() {
		if a.Role == wui.RoleGroup && strings.HasPrefix(a.Name, "Code") {
			out = append(out, a.Bounds)
		}
	}
	return out
}

// 代码块至少和字一样宽，最长的一行放不下才跟着变宽，最多占满一栏；没有标题行，一行代码的块也就一行多高。
func TestCodeBoxSize(t *testing.T) {
	const limit, full = 400, 852 // full 是 testW 减去左右的 24
	fence := func(line string) string { return "```go\n" + line + "\n```\n" }
	box := func(src string, limit float32) (wui.Rect, *wui.Tester) {
		tt := show(t, src, &Options{TextWidth: limit}, testW, 600, false)
		all := codeBoxes(tt)
		if len(all) != 1 {
			t.Fatalf("%q 里有 %d 个代码块", src, len(all))
		}
		return all[0], tt
	}
	short, _ := box(fence("x := 1"), limit)
	if short.W != limit || short.H > 44 {
		t.Errorf("一行短代码的块是 %v，应宽 %v、不高于 44", short, limit)
	}
	line := strings.Repeat("a", 60)
	mid, tt := box(fence(line), limit)
	if text := find(t, tt, line); mid.W <= limit || mid.W >= full || text.X < mid.X || text.X+text.W > mid.X+mid.W {
		t.Errorf("放不下的一行宽 %v，块是 %v，应跟着变宽、不占满", text, mid)
	}
	if long, _ := box(fence(strings.Repeat("a", 400)), limit); long.W != full {
		t.Errorf("很长的一行：块宽 %v，应占满 %v", long.W, full)
	}
	if free, _ := box(fence("x := 1"), 0); free.W != full {
		t.Errorf("不限宽时块宽 %v，应占满 %v", free.W, full)
	}
	listed, _ := box("- item\n\n  "+strings.ReplaceAll(fence("x := 1"), "\n", "\n  "), limit)
	if right := listed.X + listed.W; listed.X <= short.X || right != short.X+limit {
		t.Errorf("列表里的块是 %v，右边应和字对齐在 %v", listed, short.X+limit)
	}
}

// 语言平时在右上角，和第一行一样高；指针移上来换成复制按钮，读屏的一直找得到它。
func TestCodeCorner(t *testing.T) {
	tt := show(t, "```go\nx := 1\n```\n", nil, testW, 200, false)
	code, lang, block := find(t, tt, "x := 1"), find(t, tt, "go"), codeBoxes(tt)[0]
	if mid := func(r wui.Rect) float32 { return r.Y + r.H/2 }; mid(lang)-mid(code) > 1.5 || mid(code)-mid(lang) > 1.5 || lang.X < block.X+block.W-60 {
		t.Errorf("语言在 %v，应在右上角、和第一行 %v 一样高", lang, code)
	}
	btns := boxes(tt, wui.RoleButton)
	if len(btns) != 1 {
		t.Fatalf("有 %d 个按钮", len(btns))
	}
	ink := func() (n int) { // 右上角一共画了多少
		img, s := tt.Image(), scaleOf(tt)
		b := btns[0]
		br, bg, bb := at(tt, block.X+block.W/2, block.Y+block.H/2)
		for y := int(b.Y * s); y < int((b.Y+b.H)*s); y++ {
			for x := int(b.X * s); x < int((b.X+b.W)*s); x++ {
				if c := img.RGBAAt(x, y); c.R != br || c.G != bg || c.B != bb {
					n++
				}
			}
		}
		return n
	}
	idle := ink()
	tt.MoveTo(pt(block.X+20, block.Y+10))
	tt.Frame()
	if hover := ink(); hover == idle {
		t.Error("指针在代码块上，右上角没变")
	}
	tt.ClickAt(pt(btns[0].X+btns[0].W/2, btns[0].Y+btns[0].H/2))
	if got := tt.Clipboard(); strings.TrimRight(got, "\n") != "x := 1" {
		t.Errorf("复制到的是 %q", got)
	}
}
