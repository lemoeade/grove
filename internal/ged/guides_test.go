package ged

import (
	"github.com/lemoeade/grove/internal/text"
	"strings"
	"testing"

	wui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

// 缩进参考线：每行画到第几格；空行接着上下的（块里的空行不断，块后面的不多画）；光标那一块的线。
func TestGuides(t *testing.T) {
	if indentCols("\t\tx", 4) != 8 || indentCols("  \tx", 4) != 4 || indentCols("   ", 4) != -1 || indentCols("", 4) != -1 {
		t.Fatal("indentCols 算错了")
	}
	d := NewDiff()
	lines := []string{
		"func f() {", // 0
		"    if x {", // 1
		"        a()",
		"",            // 3：块里的空行
		"        b()", // 4
		"    }",
		"",  // 6：两层之间
		"}", // 7
	}
	d.lines = [2][]string{lines, lines}
	d.guide = guides{d: d, on: true, unit: 4, tab: 4}
	want := []int{0, 4, 8, 8, 8, 4, 4, 0}
	for i, w := range want {
		if got := d.guide.cols(1, i); got != w {
			t.Errorf("第 %d 行画到第 %d 格，应是 %d", i, got, w)
		}
	}
	// 就地编辑时光标在 a() 那一行：那一块是第 2–4 行、第 4 格那道线
	d.editable, d.focused, d.buf = true, true, text.NewBuffer(strings.Join(lines, "\n"))
	d.sel = selection{side: 1, a: pos{2, 0}, b: pos{2, 0}}
	s := &Style{Guides: true, Indent: "4", Code: DefaultTheme(wui.LightTheme())}
	d.guide.prep(s)
	if !d.guide.act || d.guide.actCol != 4 || d.guide.actLines != [2]int{2, 4} {
		t.Errorf("光标那一块：%+v", d.guide)
	}
	s.Guides = false
	if d.guide.prep(s); d.guide.on {
		t.Error("Guides 关着也画了")
	}
}

// 光标那一块不每帧从头走：光标在眼前时只走到看得见的两头；不在眼前时走一遍记下来，滚动、重画不再走；
// 一级几格（自动时看头 2001 行）也只在内容变了时再看。按看了几行算（不按时间）。
func TestGuidesCost(t *testing.T) {
	const n = 200000
	lines := blocks(1, n) // func f0() { + 二十万行一样缩进的 + }
	buf := text.NewBuffer(strings.Join(lines, "\n"))
	d := NewEditor()
	d.SetBuffer(buf, editor.LanguageFor("main.go"))
	s := Style{Code: DefaultTheme(wui.LightTheme()), Font: wui.Font{Family: "monospace", Size: 13}, Buf: buf, Guides: true}
	const w, h = 600, 400
	tt := wui.NewTester(func(c *wui.Context) {
		wui.Column(c).Width(w).Height(h).Children(func() { View(c, "ed", d, s) })
	}, w, h)
	d.focus = true
	tt.Frame()
	tt.Frame()
	if !d.Focused() {
		t.Fatal("编辑器没拿到焦点")
	}
	view := int(h/d.lh) + 2
	mid := n / 2
	d.PlaceCaret(mid, 1)
	tt.Frame()
	if !d.guide.act || d.guide.actLines[0] > mid || d.guide.actLines[1] < mid {
		t.Fatalf("光标那一块：%+v", d.guide)
	}
	first, last := d.vp.VisibleLines()
	if d.guide.actLines[0] > first || d.guide.actLines[1] < last {
		t.Errorf("光标那一块 %v 没盖住看得见的 %d–%d", d.guide.actLines, first, last)
	}
	if d.guide.walked > 3*view {
		t.Errorf("光标在眼前：一帧看了 %d 行，应只看一屏左右（%d）", d.guide.walked, view)
	}
	tt.Frame()
	if d.guide.walked != 0 {
		t.Errorf("什么都没变又看了 %d 行", d.guide.walked)
	}
	// 光标不在眼前（滚到顶上）：走一遍到这一块的两头，之后滚动不再走
	d.ScrollY = 0
	tt.Frame()
	if d.guide.actLines != [2]int{1, n} {
		t.Errorf("光标不在眼前时那一块：%v，应是 [1 %d]", d.guide.actLines, n)
	}
	for k := range 3 {
		d.ScrollY = float32(k+1) * d.lh
		tt.Frame()
		if d.guide.walked != 0 {
			t.Errorf("光标不在眼前、往下滚：又看了 %d 行", d.guide.walked)
		}
	}
	// 光标在块里挪（还在同一块里，不在眼前）：不再走
	c := pos{mid + 1000, 1}
	d.sel = selection{side: 1, a: c, b: c}
	tt.Frame()
	if d.guide.walked != 0 {
		t.Errorf("光标在同一块里挪了又看了 %d 行", d.guide.walked)
	}
	// 内容变了（块中间一行顶格）：重新走，那一块从它下面一行起
	cut := mid - 500
	buf.Edit(text.Edit{Start: buf.Offset(text.Pos{Line: cut}), End: buf.Offset(text.Pos{Line: cut, Col: 1}), Text: ""})
	d.SetBuffer(buf, d.lang)
	tt.Frame()
	if d.guide.actLines != [2]int{cut + 1, n} {
		t.Errorf("改了以后那一块：%v，应是 [%d %d]", d.guide.actLines, cut+1, n)
	}
}
