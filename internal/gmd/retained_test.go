package gmd

import (
	"image"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"
)

// 视图建一次、之后跟着信号走。这个文件查“变了的跟着变、没变的留着”。

// liveView 画一个跟着信号走的视图，返回它的状态。
func liveView(t *testing.T, src string, o *Options) (*wui.Tester, *wui.Signal[string], *viewState) {
	t.Helper()
	sig := wui.NewSignal(src)
	var st *viewState
	tt := showState(t, newStateFunc(sig, o, &st), testW, 700, false)
	return tt, sig, st
}

// 前面插了一段：后面各块的行还是原来那些（元素、解析好的字、选区都留着），只是往下挪了。
func TestEditKeepsRows(t *testing.T) {
	src := "# 标题\n\n第一段\n\n- 甲\n- 乙\n\n```go\nvar a = 1\n```\n\n| x | y |\n|---|---|\n| 1 | 2 |\n\n最后一段\n"
	tt, sig, st := liveView(t, src, nil)
	before := slices.Clone(st.root.kids.Peek())
	y := find(t, tt, "最后一段").Y

	sig.Set(strings.Replace(src, "第一段\n", "第一段\n\n插进来的\n", 1))
	tt.Frame()
	after := st.root.kids.Peek()
	if len(after) != len(before)+1 {
		t.Fatalf("有 %d 块，要 %d", len(after), len(before)+1)
	}
	for k, r := range before {
		at := k
		if k >= 2 {
			at++
		}
		if after[at] != r {
			t.Errorf("第 %d 块重做了（%v）", k, r.key.kind)
		}
	}
	if find(t, tt, "插进来的").Y <= find(t, tt, "第一段").Y || find(t, tt, "最后一段").Y <= y {
		t.Error("插进来的一段没把后面的往下推")
	}
	// 挪过的块复制时还对着新的源码
	selectAll(t, tt, "最后一段")
	tt.Key(wui.Cmd|wui.Shift, wui.KeyC)
	if got, want := tt.Clipboard(), strings.TrimSuffix(sig.Peek(), "\n"); got != want {
		t.Errorf("复制成 Markdown：\n得到 %q\n应为 %q", got, want)
	}
}

// 比表头短的行，缺的格子解析器补成空的，都从行尾开始：别处改了，或者这一行里添了字，补出来的格子也还是原来那些，
// 不是每同步一次重建一遍（原来它们的 blockKey 一样，一行里只认得出一格；五十列、四千行短行的表，打一个字要重建二十万格）。
func TestEditKeepsShortRowCells(t *testing.T) {
	src := "| a | b | c | d |\n|---|---|---|---|\n| 1 |\n| 2 || 3 |\n\n最后一段\n"
	tt, sig, st := liveView(t, src, nil)
	cells := func() (out []*blockRow) {
		for _, row := range st.root.kids.Peek()[0].kids.Peek() {
			out = append(out, row.kids.Peek()...)
		}
		return out
	}
	before := slices.Clone(cells())
	if len(before) != 12 {
		t.Fatalf("三行四列的表有 %d 格", len(before))
	}
	src += "\n再加一段\n"
	for _, next := range []string{src, strings.Replace(src, "| 1 |", "| 12 |", 1)} {
		sig.Set(next)
		tt.Frame()
		for k, c := range cells() {
			if c != before[k] {
				t.Errorf("%q：第 %d 行第 %d 格重建了", next, k/4, k%4)
			}
		}
	}
	// 短行添上一格：还是四格，别的行不动
	sig.Set(strings.Replace(src, "| 1 |", "| 12 | x |", 1))
	tt.Frame()
	find(t, tt, "x")
	after := cells()
	if len(after) != 12 || !slices.Equal(after[:4], before[:4]) || !slices.Equal(after[8:], before[8:]) {
		t.Errorf("短行添了一格以后有 %d 格，别的行该留着", len(after))
	}
}

// 选着字的时候别处改了：选区留着。
func TestEditKeepsSelection(t *testing.T) {
	tt, sig, _ := liveView(t, "alpha beta\n\ngamma\n", nil)
	r := find(t, tt, "alpha beta")
	drag(tt, r, 0, 1.02)
	sig.Set("alpha beta\n\ngamma delta\n")
	tt.Frame()
	tt.Command("copy")
	if got := tt.Clipboard(); got != "alpha beta" {
		t.Errorf("改了下一段以后复制到 %q", got)
	}
}

// 块的种类、级别、列表的紧松、编号、勾选框、代码的语言跟着源码变。
func TestEditUpdates(t *testing.T) {
	tt, sig, _ := liveView(t, "word\n", nil)
	for _, c := range []struct {
		src        string
		want, gone []string
	}{
		{"word\n===\n", []string{"word"}, nil},
		{"3. one\n4. two\n", []string{"3.", "4.", "one"}, []string{"word"}},
		{"7. one\n8. two\n9. three\n", []string{"7.", "9.", "three"}, []string{"3."}},
		{"- one\n- two\n", []string{"•", "two"}, []string{"7.", "three"}},
		{"- [ ] one\n- [x] two\n", []string{"one"}, []string{"•"}},
		{"```go\na := 1\n```\n", []string{"go", "a := 1"}, []string{"one"}},
		{"```rust\na := 2\n```\n", []string{"rust", "a := 2"}, []string{"go", "a := 1"}},
		{"| h |\n|---|\n| c |\n", []string{"h", "c"}, []string{"rust"}},
		{"| h | i |\n|---|---|\n| c | d |\n| e | f |\n", []string{"i", "d", "f"}, nil},
		{"> quoted\n", []string{"quoted"}, []string{"h"}},
		{"> [!NOTE]\n> noted\n", []string{"Note", "noted"}, []string{"quoted"}},
		{"see[^a]\n\n[^a]: the note\n", []string{"1.", "the note"}, []string{"noted"}},
		{"<div style=\"padding:4px\">html</div>\n", []string{"html"}, []string{"the note"}},
		{"<style>.x{}</style>\n", nil, []string{"html"}},
		{"", nil, nil},
		{"back\n", []string{"back"}, nil},
	} {
		sig.Set(c.src)
		tt.Frame()
		for _, s := range c.want {
			if !tt.HasText(s) {
				t.Errorf("%q：没有 %q；%q", c.src, s, tt.Texts())
			}
		}
		for _, s := range c.gone {
			if tt.HasExactText(s) {
				t.Errorf("%q：%q 还在；%q", c.src, s, tt.Texts())
			}
		}
	}
}

// 一个字一个字写出来的，和一次写好的排得一样高、字也一样。
func TestStreamMatchesWhole(t *testing.T) {
	src := "# 标题\n\n段落 **粗** 和 `code`[^n]。\n\n1. 甲\n2. 乙\n   - 里层\n\n```go\nfunc main() {\n}\n```\n\n| a | b |\n|:--|--:|\n| 1 | 长一点的字 |\n\n> [!TIP]\n> 提示\n\n<p align=\"center\">居中</p>\n\n结尾\n\n[^n]: 脚注\n"
	whole := show(t, src, nil, testW, 900, false)
	sig := wui.NewSignal("")
	tt := showState(t, newStateFunc(sig, nil, nil), testW, 900, false)
	for i := range src {
		sig.Set(src[:i])
		if i%7 == 0 {
			tt.Frame()
		}
	}
	sig.Set(src)
	tt.Frame()
	tt.Frame()
	if got, want := tt.Texts(), whole.Texts(); !slices.Equal(got, want) {
		t.Fatalf("字不一样：\n得到 %q\n应为 %q", got, want)
	}
	for _, s := range []string{"标题", "里层", "长一点的字", "提示", "居中", "结尾", "脚注"} {
		if a, b := find(t, tt, s), find(t, whole, s); abs(a.Y-b.Y) > 0.5 || abs(a.X-b.X) > 0.5 {
			t.Errorf("%q 在 %v，一次写好的在 %v", s, a, b)
		}
	}
}

// 文件最后的表格改窄了，列跟着变窄，和一打开就是这样的一样宽。
func TestLastTableShrinks(t *testing.T) {
	src := "| a | b |\n|---|---|\n| %s | 2 |\n"
	tt, sig, _ := liveView(t, strings.Replace(src, "%s", strings.Repeat("long ", 8), 1), nil)
	short := strings.Replace(src, "%s", "x", 1)
	sig.Set(short)
	tt.Frame()
	tt.Frame()
	if got, want := find(t, tt, "2"), find(t, show(t, short, nil, testW, 700, false), "2"); abs(got.X-want.X) > 0.5 {
		t.Errorf("第二列在 %v，一打开就是这样的在 %v", got.X, want.X)
	}
}

// 文件最后的代码块没有收尾的围栏（缩进的本来就没有）：复制按钮照样能用。
func TestCopyLastCodeBlock(t *testing.T) {
	for _, src := range []string{"段落\n\n    code\n", "```go\ncode\n", "```go\ncode\n```\n"} {
		tt := show(t, src, nil, testW, 300, false)
		tt.ClickAt(find(t, tt, "Copy code").Center())
		tt.Frame()
		if got := tt.Clipboard(); got != "code\n" {
			t.Errorf("%q：复制成 %q", src, got)
		}
	}
}

// 换主题：字、代码、HTML 的颜色都换；<details> 开着的还开着。
func TestThemeChange(t *testing.T) {
	src := "正文\n\n```go\nvar a = 1\n```\n\n<details><summary>more</summary><p>inside</p></details>\n"
	tt, _, st := liveView(t, src, nil)
	tr, ok := tt.AccessByRole(wui.RoleDisclosure, "more")
	if !ok {
		t.Fatal("没有 <details>")
	}
	tt.ClickAt(tr.Bounds.Center())
	tt.Frame()
	rows := slices.Clone(st.root.kids.Peek())
	tt.SetDark(true)
	tt.Frame()
	if !tt.HasText("inside") {
		t.Error("换了主题 <details> 收起来了")
	}
	if !slices.Equal(rows, st.root.kids.Peek()) {
		t.Error("换主题把行也扔了")
	}
	fresh := show(t, src, nil, testW, 700, true)
	rc := find(t, tt, "正文")
	x0, x1 := ink(tt, rc)
	if fx0, fx1 := ink(fresh, find(t, fresh, "正文")); x0 != fx0 || x1 != fx1 {
		t.Errorf("换成深色的字和一开始就是深色的不一样：%v–%v，%v–%v", x0, x1, fx0, fx1)
	}
}

// Refresh 把钩子重新问一遍：行内代码成了链接、公式读好了、Block 换了主意；没给 Refresh 的时候不问。
func TestRefreshAsksAgain(t *testing.T) {
	ready := false
	var asked int
	var opened []string
	o := &Options{
		CodeLink: func(code string) (string, bool) { asked++; return "/repo/" + code, ready },
		Block: func(d *parser.Document, i int) bool {
			if !ready || !strings.Contains(d.Lines(i), "claimed") {
				return false
			}
			wui.Text("taken over")
			return true
		},
		OnLink: func(u string) { opened = append(opened, u) },
	}
	tt, sig, _ := liveView(t, "看 `a.go`。\n\nclaimed\n", o)
	n := asked
	sig.Set("看 `a.go`。\n\nclaimed!\n")
	tt.Frame()
	if asked != n {
		t.Errorf("别的段落变了，又问了 %d 次 CodeLink", asked-n)
	}
	ready = true
	o.Refresh()
	tt.Frame()
	if err := tt.Click("a.go"); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(opened, []string{"/repo/a.go"}) {
		t.Errorf("点了 %q", opened)
	}
	if !tt.HasText("taken over") || tt.HasText("claimed!") {
		t.Errorf("Block 接手以后：%q", tt.Texts())
	}
	ready = false
	o.Refresh()
	tt.Frame()
	if tt.HasText("taken over") || !tt.HasText("claimed!") {
		t.Errorf("Block 又不接手了：%q", tt.Texts())
	}
}

// 图片读好了（Image 读的信号变了）：占位换成图，给过的大小照样在。
func TestImageArrives(t *testing.T) {
	bmp := grayBitmap()
	ready := wui.NewSignal(false)
	o := &Options{Image: func(string) (wui.ImageSource, float32, float32, error, bool) {
		if !ready.Get() {
			return nil, 0, 0, nil, false
		}
		return picture(bmp)
	}}
	tt := show(t, "![md](a.png)\n\n<div style=\"padding:0\"><img src=\"b.png\" alt=\"html\" width=\"60\" style=\"margin-left:30px\"></div>\n", o, testW, 400, false)
	if !tt.HasText("md") || !tt.HasText("html") {
		t.Fatalf("没读好时该显示 alt：%q", tt.Texts())
	}
	ready.Set(true)
	tt.Frame()
	a, ok := tt.AccessByRole(wui.RoleImage, "html")
	if !ok {
		t.Fatalf("没有图：%q", tt.Texts())
	}
	if a.Bounds.W != 60 || a.Bounds.H != 20 || a.Bounds.X != 24+30 {
		t.Errorf("图在 %v，要 60×20、左边空 30", a.Bounds)
	}
	if b, ok := tt.AccessByRole(wui.RoleImage, "md"); !ok || b.Bounds.W != 120 {
		t.Errorf("Markdown 的图：%v %v", b.Bounds, ok)
	}
}

// 比一栏宽的图缩到一栏宽，高照比例。
func TestWideImageShrinks(t *testing.T) {
	bmp := wui.NewBitmap(image.NewRGBA(image.Rect(0, 0, 1704, 400)))
	o := &Options{Image: func(string) (wui.ImageSource, float32, float32, error, bool) { return picture(bmp) }}
	tt := show(t, "![wide](a.png)\n", o, testW, 400, false)
	if a, ok := tt.AccessByRole(wui.RoleImage, "wide"); !ok || abs(a.Bounds.W-852) > 1 || abs(a.Bounds.H-200) > 1 {
		t.Errorf("图是 %v×%v，要 852×200", a.Bounds.W, a.Bounds.H)
	}
}

// 有序列表的号不折行：号用等宽数字画，比平常的宽，量的时候也照等宽的量。
func TestWideNumbers(t *testing.T) {
	tt := show(t, "9. nine\n10. ten\n11. eleven\n", nil, testW, 300, false)
	a, b, c := find(t, tt, "nine"), find(t, tt, "ten"), find(t, tt, "eleven")
	if abs((c.Y-b.Y)-(b.Y-a.Y)) > 0.5 {
		t.Errorf("“10.”、“11.” 那两行高矮不一：%v %v %v", a.Y, b.Y, c.Y)
	}
	if n := find(t, tt, "10."); n.H > b.H+0.5 {
		t.Errorf("“10.” 折成了两行：%v", n)
	}
}

// 窗口窄到放不下最窄的排法，表格才横着滚；又宽了就不滚。
func TestTableScrollsWhenNarrow(t *testing.T) {
	tt := show(t, "| "+strings.Repeat("a", 40)+" | "+strings.Repeat("b", 40)+" |\n|---|---|\n| 1 | 2 |\n", nil, testW, 200, false)
	table := func() wui.Rect { return boxes(tt, wui.RoleTable)[0] }
	w := table().W
	if w > 840 {
		t.Fatalf("放得下的表 %v 宽", w)
	}
	var st *viewState
	narrow := wui.NewSignal(float32(300))
	tt = showState(t, func() {
		wui.Column().Style(style.Width(narrow)).Children(newStateFunc("| "+strings.Repeat("a", 40)+" | "+strings.Repeat("b", 40)+" |\n|---|---|\n| 1 | 2 |\n", nil, &st))
	}, testW, 200, false)
	at := find(t, tt, strings.Repeat("a", 40)).X
	tt.Wheel(pt(100, 30), 200, 0, true, 0)
	tt.Frame()
	if x := find(t, tt, strings.Repeat("a", 40)).X; x >= at {
		t.Errorf("放不下的表没横着滚：%v → %v", at, x)
	}
	narrow.Set(850)
	tt.Frame()
	tt.Frame()
	if got := table().W; abs(got-w) > 1 {
		t.Errorf("又放得下了，表 %v 宽，要 %v", got, w)
	}
}

// 钩子里过后才建的嵌套视图（展开的正文）用 Later 建：复制成 Markdown 时它选中的字排在它那一块的位置。
func TestLaterNestedCopy(t *testing.T) {
	open := wui.NewSignal(false)
	o := &Options{Block: func(d *parser.Document, i int) bool {
		if d.Block(i).Kind != parser.HTMLBlock {
			return false
		}
		later := Later()
		wui.Show(open, func() { later(func() { View("inner **bold**\n", &Options{ShareSelection: true}) }) })
		return true
	}}
	tt := show(t, "before\n\n<div>x</div>\n\nafter\n", o, testW, 400, false)
	open.Set(true)
	tt.Frame()
	selectAll(t, tt, "before")
	tt.Key(wui.Cmd|wui.Shift, wui.KeyC)
	if got, want := tt.Clipboard(), "before\n\ninner **bold**\n\nafter"; got != want {
		t.Errorf("复制成 Markdown 得到 %q，要 %q", got, want)
	}
}

// 视图没了不再跟着源码走，也不留着元素。
func TestViewGone(t *testing.T) {
	src := wui.NewSignal("one\n")
	on := wui.NewSignal(true)
	var st *viewState
	tt := showState(t, func() { wui.Show(on, newStateFunc(src, nil, &st)) }, testW, 200, false)
	on.Set(false)
	tt.Frame()
	pass := st.pass
	src.Set("two\n")
	tt.Frame()
	if st.pass != pass || len(st.elems) != 0 {
		t.Errorf("视图没了还在同步（%d → %d），记着 %d 个元素", pass, st.pass, len(st.elems))
	}
}

// picture 是 Options.Image 读好了的 src，照它本来的大小。
func picture(src wui.ImageSource) (wui.ImageSource, float32, float32, error, bool) {
	w, h := wui.ImageSize(src)
	return src, w, h, nil, true
}
