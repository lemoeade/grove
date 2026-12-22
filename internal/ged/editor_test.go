package ged

import (
	"fmt"
	"image/color"
	"maps"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/text"

	"github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

var goSrc = strings.Split(`package main

import (
	"fmt"
	"os"
)

func main() {
	if len(os.Args) > 1 {
		fmt.Println(os.Args[1])
	}
	fmt.Println("hi") // {
}

def:
    a
    b

tail`, "\n")

func plainEd(t *testing.T, lines []string) *Diff {
	t.Helper()
	d := NewEditor()
	d.SetText(1, func() []string { return lines }, editor.LanguageFor("main.go"))
	return d
}

// 单栏：每行一个 Same，Old == New，没有改动。
func TestEditorRows(t *testing.T) {
	d := plainEd(t, goSrc)
	if len(d.Rows()) != len(goSrc) || len(d.Hunks()) != 0 {
		t.Fatalf("行 %d（应 %d）、改动 %d", len(d.Rows()), len(goSrc), len(d.Hunks()))
	}
	for i, r := range d.Rows() {
		if r.Kind != Same || r.Old != i || r.New != i {
			t.Fatalf("第 %d 行：%+v", i, r)
		}
	}
}

// 折到哪：行尾开括号折到闭括号前一行；按缩进的折到缩进深的最后一行；不能折的不折。
func TestEditorFoldEnd(t *testing.T) {
	d := plainEd(t, goSrc)
	for _, c := range []struct {
		line, end int
		ok        bool
	}{
		{2, 4, true},   // import ( → ) 前
		{7, 11, true},  // func main() { → } 前
		{8, 9, true},   // if … { 只有一行在里面
		{11, 0, false}, // 行尾注释里的 { 不算
		{14, 16, true}, // def: 按缩进
		{0, 0, false},
		{1, 0, false}, // 空行
	} {
		end, ok := d.fold.end(c.line)
		if ok != c.ok || ok && end != c.end {
			t.Errorf("第 %d 行：折到 %d（%v），应为 %d（%v）", c.line, end, ok, c.end, c.ok)
		}
		if f := d.fold.can(c.line); f != c.ok {
			t.Errorf("第 %d 行 foldable = %v", c.line, f)
		}
	}
}

// 折起、展开、光标挪出藏起来的行、上下挪跳过折着的行、改了上面的行折叠跟着挪。
func TestEditorFolding(t *testing.T) {
	d := plainEd(t, goSrc)
	d.PlaceCaret(9, 3)
	if !d.fold.fold(7) || !d.fold.has(7) {
		t.Fatal("折不起 func main")
	}
	if len(d.Rows()) != len(goSrc)-4 {
		t.Fatalf("折了 4 行，还剩 %d 行", len(d.Rows()))
	}
	if d.sel.b != (pos{7, len(goSrc[7])}) {
		t.Errorf("光标该挪到折起来那行的行尾：%v", d.sel.b)
	}
	if got := d.stepLine(7, 1); got != 12 {
		t.Errorf("从折着的行往下一行该到 12（闭括号）：%d", got)
	}
	if got := d.stepLine(12, -1); got != 7 {
		t.Errorf("从 12 往上一行该到 7：%d", got)
	}
	if d.plainRow(9) != -1 || d.plainRow(12) != 8 {
		t.Errorf("plainRow：%d %d", d.plainRow(9), d.plainRow(12))
	}
	// 上面加两行：折叠跟着挪到 9
	more := append([]string{"// a", "// b"}, goSrc...)
	d.SetText(2, func() []string { return more }, d.lang)
	if !slices.Equal(d.Folded(), []int{9}) || d.fold.folded[9] != 13 {
		t.Fatalf("加了两行后折叠：%v %v", d.Folded(), d.fold.folded)
	}
	// 光标去藏着的行：展开
	if d.rowOfLine(1, 11) < 0 || d.fold.has(9) {
		t.Errorf("挪到藏着的行该展开")
	}
	d.fold.foldAll() // 里面的 if 也折（展开外层时它还折着）
	if !slices.Equal(d.Folded(), []int{4, 9, 10, 16}) {
		t.Errorf("全部折起：%v", d.Folded())
	}
	if len(d.Rows()) != len(more)-2-4-2 { // import 里两行、func main 里四行、def 下两行
		t.Errorf("全部折起后 %d 行", len(d.Rows()))
	}
	d.fold.level(2) // 第二层：只有 if
	if !slices.Equal(d.Folded(), []int{10}) {
		t.Errorf("折叠级别 2：%v", d.Folded())
	}
	d.fold.unfoldAll()
	d.PlaceCaret(10, 0)
	if !d.fold.foldRecursive() || !slices.Equal(d.Folded(), []int{10}) {
		t.Errorf("光标在 if 上递归折叠：%v", d.Folded())
	}
	d.PlaceCaret(12, 0)
	d.fold.unfoldAll()
	d.PlaceCaret(12, 0) // func main 里、if 外
	if !d.fold.foldRecursive() || !slices.Equal(d.Folded(), []int{9, 10}) {
		t.Errorf("递归折叠 func main：%v", d.Folded())
	}
	d.PlaceCaret(9, 0)
	if !d.fold.unfoldRecursive() || len(d.Folded()) != 0 {
		t.Errorf("递归展开：%v", d.Folded())
	}
	d.fold.unfoldAll()
	if len(d.Folded()) != 0 || len(d.Rows()) != len(more) {
		t.Errorf("全部展开：%v", d.Folded())
	}
	// 头一行变得不能折了（成了空行）：丢掉
	d.fold.fold(16)
	gone := slices.Clone(more)
	gone[16] = ""
	d.SetText(3, func() []string { return gone }, d.lang)
	if d.fold.has(16) {
		t.Errorf("不能折了的还折着")
	}
}

// 在折叠的头一行里打字（改函数名、加注释）不展开它；改了好几行、头一行不能折了才丢。
func TestEditorFoldHeadEdit(t *testing.T) {
	buf := text.NewBuffer(strings.Join(goSrc, "\n"))
	d := NewEditor()
	d.SetBuffer(buf, editor.LanguageFor("main.go"))
	d.fold.fold(7)
	s := &Style{Buf: buf}
	d.sel = selection{side: 1, a: pos{7, 13}, b: pos{7, 13}}
	d.typeText(s, " // x", editTyping)
	if d.Lines()[7] != "func main() { // x" {
		t.Fatalf("打字后第 7 行 %q", d.Lines()[7])
	}
	if !d.fold.has(7) {
		t.Errorf("在头一行打字展开了折叠：%v", d.Folded())
	}
	ren := slices.Clone(d.Lines())
	ren[7] = "func run() { // x"
	d.SetText(9, func() []string { return ren }, d.lang)
	if !d.fold.has(7) {
		t.Errorf("外面改了头一行展开了折叠：%v", d.Folded())
	}
	// 头一行往上插一行：折叠跟着挪
	moved := append([]string{"// top"}, ren...)
	d.SetText(10, func() []string { return moved }, d.lang)
	if !slices.Equal(d.Folded(), []int{8}) {
		t.Errorf("上面插一行后折叠在 %v", d.Folded())
	}
}

// 括号按层上色：跨行接着数，字符串、注释里的括号不算，多出来的右括号不让层数变负。
func TestBracketLevels(t *testing.T) {
	d := NewEditor()
	lines := []string{"func f() {", "\ts := \"(\" // )", "\tg(a[0])", "}", "}"}
	d.SetText(1, func() []string { return lines }, editor.LanguageFor("main.go"))
	type mark struct{ off, level int }
	depthAt := func(line int) int {
		d.stateAt(1, line)
		return d.depths[1][line]
	}
	got := func(line int) []mark {
		var out []mark
		src := lines[line]
		toks, _ := d.lang.Tokenizer.Tokenize(src, d.stateAt(1, line), nil)
		d.walkBrackets(src, toks, depthAt(line), func(off, level int) { out = append(out, mark{off, level}) })
		return out
	}
	if m := got(0); !slices.Equal(m, []mark{{6, 0}, {7, 0}, {9, 0}}) {
		t.Errorf("第 1 行 %v", m)
	}
	if m := got(1); len(m) != 0 {
		t.Errorf("字符串、注释里的括号也算了：%v", m)
	}
	if m := got(2); !slices.Equal(m, []mark{{2, 1}, {4, 2}, {6, 2}, {7, 1}}) {
		t.Errorf("第 3 行 %v", m)
	}
	if depthAt(3) != 1 || depthAt(4) != 0 || d.walkBrackets("}", nil, 0, nil) != 0 {
		t.Errorf("层数 %d %d", depthAt(3), depthAt(4))
	}
}

// 小地图：只有单栏 + Minimap + 够宽时有，在概览条左边、正文让出它；行按词的颜色成条（空白不画），
// 按在滑块外把滑块挪到指针下、拖着滚，滚到底时小地图也到底。
func TestMinimap(t *testing.T) {
	var lines []string
	for i := range 2000 {
		lines = append(lines, "\tfmt.Println(\"x\", "+strings.Repeat("a", i%50)+")")
	}
	d := plainEd(t, lines)
	s := &Style{Code: DefaultTheme(wui.LightTheme()), Font: wui.Font{Family: "monospace", Size: 13}}
	if g := d.geom(s, 800, 600, 1); g.mm.W != 0 || g.right != rulerW {
		t.Fatalf("没开 Minimap 也有小地图：%+v", g.mm)
	}
	s.Minimap = true
	if g := d.geom(s, 300, 600, 1); g.mm.W != 0 {
		t.Fatal("太窄也画了小地图")
	}
	g := d.geom(s, 800, 600, 1)
	if g.mm.W != minimapW || g.mm.X != 800-rulerW-minimapW || g.right != rulerW+minimapW {
		t.Fatalf("小地图的位置 %+v right %v", g.mm, g.right)
	}
	d.style = *s
	d.w, d.h, d.lh = 800, 600, g.lh

	runs := d.mm.runs(0, s)
	if len(runs) < 2 || runs[0].c0 != 4 { // Tab 展开成 4 格，后面有不同颜色的词
		t.Fatalf("第 1 行的条：%+v", runs)
	}
	for i := 1; i < len(runs); i++ {
		if runs[i].c0 < runs[i-1].c1 {
			t.Fatalf("条叠在一起：%+v", runs)
		}
	}

	// 按在小地图中间（滑块外）：滑块挪到指针下，接着拖
	y := float32(300)
	d.input(InputEvent{Kind: InputPointerDown, X: g.mm.X + 10, Y: y, Clicks: 1}, s)
	if !d.mm.drag || d.ScrollY <= 0 {
		t.Fatalf("按下后 drag=%v ScrollY=%v", d.mm.drag, d.ScrollY)
	}
	top, h := d.mm.slider(g)
	if y < top || y > top+h {
		t.Fatalf("按下的点 %v 不在滑块 [%v, %v] 里", y, top, top+h)
	}
	before := d.ScrollY
	d.input(InputEvent{Kind: InputPointerMove, X: g.mm.X + 10, Y: y + 50}, s)
	if d.ScrollY <= before {
		t.Fatalf("往下拖没往下滚：%v → %v", before, d.ScrollY)
	}
	d.input(InputEvent{Kind: InputPointerMove, X: g.mm.X + 10, Y: 10000}, s)
	d.input(InputEvent{Kind: InputPointerUp, X: g.mm.X + 10, Y: 10000}, s)
	if d.mm.drag {
		t.Fatal("松开后还在拖")
	}
	most := g.content - g.h + d.tail(g)
	if d.ScrollY < most-1 {
		t.Fatalf("拖到底没滚到底：%v（应 %v）", d.ScrollY, most)
	}

	// 查找条压在小地图上面（靠右，按钮在右端）：按在查找条上的归查找条，小地图不接、不滚
	keep := d.ScrollY
	d.ScrollY = 0
	d.search.box = wui.Rect{X: 800 - rulerW - 10 - 300, Y: findTop, W: 300, H: 32}
	bx, by := d.search.box.X+d.search.box.W-12, d.search.box.Y+16 // × 那一带
	if bx < g.mm.X || bx >= g.mm.X+g.mm.W {
		t.Fatalf("查找条的右端 %v 不在小地图 %+v 上，测不到", bx, g.mm)
	}
	if d.input(InputEvent{Kind: InputPointerDown, X: bx, Y: by, Clicks: 1}, s) || d.mm.drag || d.ScrollY != 0 {
		t.Fatalf("按在查找条上被小地图接走了：drag=%v ScrollY=%v", d.mm.drag, d.ScrollY)
	}
	d.input(InputEvent{Kind: InputPointerUp, X: bx, Y: by}, s)
	// 从小地图上按下、拖着路过查找条：还是归小地图
	d.input(InputEvent{Kind: InputPointerDown, X: g.mm.X + 10, Y: 300, Clicks: 1}, s)
	before = d.ScrollY
	d.input(InputEvent{Kind: InputPointerMove, X: bx, Y: by}, s)
	if !d.mm.drag || d.ScrollY >= before {
		t.Fatalf("拖着滑块路过查找条断了：drag=%v ScrollY %v → %v", d.mm.drag, before, d.ScrollY)
	}
	d.input(InputEvent{Kind: InputPointerUp, X: bx, Y: by}, s)
	d.search.box, d.ScrollY = wui.Rect{}, keep
	if sc, total := d.mm.scroll(g), g.content*mmLH/g.lh; sc < total-g.h-1 {
		t.Fatalf("编辑器到底了小地图没到底：%v（应 %v）", sc, total-g.h)
	}
	if !d.sel.empty() {
		t.Fatal("在小地图上按、拖动了选择")
	}
}

// RowOf / LineAtRow 在源码行和屏幕行之间换（并排的 Markdown 预览按屏幕行对齐）：折起来藏着的行不占屏幕行，
// 折成几行的行占几行，小数按它占的屏幕行摊；两个互为反函数，也不展开折叠。
func TestEditorRowOf(t *testing.T) {
	d := plainEd(t, goSrc)
	d.fold.fold(7) // 藏起 8–11
	for _, c := range []struct{ line, row float64 }{{0, 0}, {7, 7}, {9, 8}, {12, 8}, {12.5, 8.5}} {
		if got := d.vp.RowOf(c.line); got != c.row {
			t.Errorf("折起后 RowOf(%v) = %v，应为 %v", c.line, got, c.row)
		}
	}
	if got := d.vp.LineAtRow(8.5); got != 12.5 {
		t.Errorf("折起后 LineAtRow(8.5) = %v，应为 12.5", got)
	}
	if !d.fold.has(7) {
		t.Error("RowOf 不该展开折叠")
	}
	d.fold.unfoldAll()
	// 第 0 行估的折成三个屏幕行；排出来是两行（tops）也不改 RowOf：排出来的数是滚到眼前才有的，
	// 拿它算的话往下滚时一块里的屏幕行数一帧一帧地变，预览一跳一跳
	d.wrap.on, d.wrap.tops.dirty, d.wrap.etops.dirty = true, false, false
	d.wrap.tops.n, d.wrap.etops.n = make([]int32, d.nrows()), make([]int32, d.nrows())
	for i := range d.nrows() {
		d.wrap.tops.n[i], d.wrap.etops.n[i] = 1, 1
	}
	d.wrap.tops.n[0], d.wrap.etops.n[0] = 2, 3
	d.wrap.tops.build()
	d.wrap.etops.build()
	for _, c := range []struct{ line, row float64 }{{0, 0}, {0.5, 1.5}, {1, 3}, {2.25, 4.25}} {
		if got := d.vp.RowOf(c.line); got != c.row {
			t.Errorf("折行后 RowOf(%v) = %v，应为 %v", c.line, got, c.row)
		}
		if got := d.vp.LineAtRow(c.row); got != c.line {
			t.Errorf("折行后 LineAtRow(%v) = %v，应为 %v", c.row, got, c.line)
		}
	}
	// TopLine 还是按排出来的：ScrollY 是真的屏幕行
	d.lh, d.h, d.ScrollY = 10, 100, 10
	if got, _ := d.vp.TopLine(); got != 0.5 {
		t.Errorf("排出来两行时滚了一行 TopLine = %v，应为 0.5", got)
	}
}

// 文件短（不用上下滚，概览条不铺底）、有一行很长：正文的字不画到小地图和概览条底下，
// 概览条那一列整列还是底色（之前字一直画到窗口最右边，从概览条那列露出半截字）。
func TestMinimapClipsText(t *testing.T) {
	long := strings.Repeat("WWWW 应用平台工程规范 ", 40)
	d := plainEd(t, []string{"a: 1", "b: 2", long, "c: 3", ""})
	th := DefaultTheme(wui.LightTheme())
	const w, h = 600, 400
	tt := mounted(d, func() Style {
		return Style{Code: th, Font: wui.Font{Family: "monospace", Size: 13}, Minimap: true}
	}, w, h)
	tt.Frame()
	if d.lh <= 0 {
		t.Fatal("没画出来")
	}
	img := tt.Image()
	k := float32(img.Bounds().Dx()) / w
	px := func(x, y float32) [4]uint8 {
		c := img.RGBAAt(int(x*k), int(y*k))
		return [4]uint8{c.R, c.G, c.B, c.A}
	}
	empty := 4*d.lh + d.lh/2 // 第 5 行是空的：同一列的底色
	for x := float32(w - rulerW); x < w; x++ {
		for y := 2 * d.lh; y < 3*d.lh; y++ {
			if got, want := px(x, y), px(x, empty); got != want {
				t.Fatalf("概览条那列 (%v, %v) 画上了字：%v（底色 %v）", x, y, got, want)
			}
		}
	}
}

// LineTop：按露着的行数乘行高、减滚动；折起来藏着的行和它后面露着的那行一样高，末尾是最后一行的底。
func TestEditorLineTop(t *testing.T) {
	d := plainEd(t, goSrc)
	d.lh = 10
	d.fold.fold(7) // 藏起 8–11
	d.ScrollY = 5
	for _, c := range []struct {
		line int
		want float32
	}{{0, -5}, {7, 65}, {9, 75}, {12, 75}, {len(goSrc), float32(len(goSrc)-4)*10 - 5}} {
		if got := d.vp.LineTop(c.line); got != c.want {
			t.Errorf("LineTop(%d) = %v，应 %v", c.line, got, c.want)
		}
	}
}

// NoGutter（十六进制）：没有行号那一列，字从左边一点点起；不能折，折着的也放开。
func TestEditorNoGutter(t *testing.T) {
	d := plainEd(t, goSrc)
	if !d.fold.fold(7) {
		t.Fatal("折不起 func main")
	}
	d.bare = true
	d.fold.unfoldAll()
	if g := d.geom(&Style{}, 400, 300, 1); g.textX != 8 || g.numR != 0 {
		t.Errorf("没有行号列时字从 %v 起、行号右边在 %v", g.textX, g.numR)
	}
	if d.fold.fold(7) || d.fold.can(7) || len(d.Folded()) != 0 || d.fold.inGutter(10, d.geom(&Style{}, 400, 300, 1)) {
		t.Error("没有行号列时还能折")
	}
}

// NoNumbers（搜索编辑器）：没有行号，折叠箭头那一格还在，也能折。
func TestEditorNoNumbers(t *testing.T) {
	d := plainEd(t, goSrc)
	s := &Style{NoNumbers: true}
	g := d.geom(s, 400, 300, 1)
	if full := d.geom(&Style{}, 400, 300, 1); g.numR != 0 || g.textX != full.textX-full.numR {
		t.Errorf("没有行号时行号右边在 %v、字从 %v 起，应少掉行号那一格 %v", g.numR, g.textX, full.numR)
	}
	if !d.fold.inGutter(10, g) || !d.fold.fold(7) {
		t.Error("没有行号时折不了")
	}
}

// 键盘挪的光标滚进视图时上下各留 min(5 行, 视图高的 1/5)，点的、外面放的不留；上边让开吸着的行（不盖住光标那行）。
func TestEditorCaretMargin(t *testing.T) {
	lines := []string{"func f() {"}
	for i := range 200 {
		lines = append(lines, "\tx := "+strconv.Itoa(i))
	}
	lines = append(lines, "}")
	d := plainEd(t, lines)
	sticky := false
	s := Style{Code: DefaultTheme(wui.LightTheme()), Font: wui.Font{Family: "monospace", Size: 13},
		Buf: text.NewBuffer(strings.Join(lines, "\n")),
		Sticky: func(_ int, rowLine func(k int) int, _ int) []int {
			if sticky && rowLine(1) > 0 {
				return []int{0}
			}
			return nil
		}}
	const w, h = 600, 400
	tt := mounted(d, func() Style { return s }, w, h)
	tt.Frame()
	lh := d.RowHeight()
	if lh <= 0 {
		t.Fatal("没画出来")
	}
	margin := min(5*lh, d.h/5)
	near := func(a, b float32) bool { return a-b < 0.5 && b-a < 0.5 }

	d.keyed = true
	d.PlaceCaret(100, 0)
	tt.Frame()
	if got := d.h - (d.vp.LineTop(100) + lh); !near(got, margin) {
		t.Errorf("键盘往下挪：光标下面留了 %v，应是 %v", got, margin)
	}
	d.keyed = true
	d.PlaceCaret(40, 0)
	tt.Frame()
	if got := d.vp.LineTop(40); !near(got, margin) {
		t.Errorf("键盘往上挪：光标上面留了 %v，应是 %v", got, margin)
	}
	d.PlaceCaret(150, 0)
	tt.Frame()
	if got := d.h - (d.vp.LineTop(150) + lh); !near(got, 0) {
		t.Errorf("外面放的光标：下面留了 %v，应贴着底", got)
	}

	sticky = true
	d.PlaceCaret(60, 0)
	tt.Frame()
	if got := d.vp.LineTop(60); !near(got, lh) {
		t.Errorf("吸着一行时光标那行在 %v，应在吸着的那行下面（%v）", got, lh)
	}
	if st := d.Stuck(1); len(st) != 1 {
		t.Errorf("吸着 %v，应是 func f 那一行", st)
	}
}

// 多光标时折起来：别的光标在藏起来的行里也挪到头一行的行尾（挪到一处的并成一个），打字不会改到看不见的行。
func TestEditorFoldExtraCarets(t *testing.T) {
	d := plainEd(t, goSrc)
	d.PlaceCaret(9, 3) // 主光标在 func main 里
	d.extra = []selection{{side: 1, a: pos{3, 1}, b: pos{3, 1}}, {side: 1, a: pos{8, 2}, b: pos{8, 2}}, {side: 1, a: pos{10, 0}, b: pos{10, 0}}}
	if !d.fold.fold(7) {
		t.Fatal("折不起 func main")
	}
	end := pos{7, len(goSrc[7])}
	if d.sel.b != end {
		t.Errorf("主光标：%v", d.sel.b)
	}
	if len(d.extra) != 1 || d.extra[0].b != (pos{3, 1}) {
		t.Fatalf("别的光标：%+v（藏着的两个该并到 %v，import 里那个不动）", d.extra, end)
	}
	for _, r := range d.Selections() {
		if hid := func(l int) bool { return l > 7 && l <= 11 }; hid(r.AL) || hid(r.BL) {
			t.Errorf("还有光标在藏着的行里：%+v", r)
		}
	}
}

// blocks 是 n 个函数，每个 body 行：func fK() { / body 行 / }。
func blocks(n, body int) []string {
	var lines []string
	for k := range n {
		lines = append(lines, "func f"+strconv.Itoa(k)+"() {")
		for range body {
			lines = append(lines, "\tx := 1")
		}
		lines = append(lines, "}")
	}
	return lines
}

// 折起来的“⋯”在哪只算这一帧画出来的：滚走了以后，点它原来那块上的字是放光标，不展开（看不见的）那个折叠。
func TestEditorEllipsisScrolledAway(t *testing.T) {
	lines := blocks(40, 8) // 每块 10 行
	d := plainEd(t, lines)
	s := Style{Code: DefaultTheme(wui.LightTheme()), Font: wui.Font{Family: "monospace", Size: 13}}
	const w, h = 600, 400
	tt := mounted(d, func() Style { return s }, w, h)
	if !d.fold.fold(0) || !d.fold.fold(100) {
		t.Fatal("折不起")
	}
	tt.Frame()
	box, ok := d.fold.ellipses[0]
	if !ok {
		t.Fatal("第 0 行的“⋯”没画出来")
	}
	// 滚到第 100 行那块：第 0 行的“⋯”滚走了，原来那块上现在是别的行的字
	d.ScrollY = d.RowTop(d.plainRow(95))
	tt.Frame()
	if _, ok := d.fold.ellipses[0]; ok {
		t.Error("滚走了的“⋯”还记着")
	}
	x, y := box.X+box.W/2, box.Y+box.H/2
	i := d.vp.rowAt(y, d.geomNow(&s))
	if i < 0 || d.row(i).New == 0 {
		t.Fatalf("那一块上没有别的行：%d", i)
	}
	d.input(InputEvent{Kind: InputPointerDown, X: x, Y: y, Clicks: 1}, &s)
	d.input(InputEvent{Kind: InputPointerUp, X: x, Y: y}, &s)
	if !d.fold.has(0) || !d.fold.has(100) {
		t.Fatalf("点了字展开了折叠：%v", d.Folded())
	}
	if d.sel.b.line != d.row(i).New {
		t.Errorf("光标在第 %d 行，应放到点的第 %d 行", d.sel.b.line, d.row(i).New)
	}
	// 看得见的那个“⋯”照样点了展开
	tt.Frame()
	b, ok := d.fold.ellipses[100]
	if !ok {
		t.Fatal("第 100 行的“⋯”没画出来")
	}
	d.input(InputEvent{Kind: InputPointerDown, X: b.X + b.W/2, Y: b.Y + b.H/2, Clicks: 1}, &s)
	if d.fold.has(100) || !d.fold.has(0) {
		t.Errorf("点了第 100 行的“⋯”：%v", d.Folded())
	}
}

// 指针在行号那块上（画能折的箭头）时，画的时候不为了看哪行能折把分词同步算到那里：刚跳到大文件末尾时
// 和画字一样只花这一帧的预算，没算到的行先不画箭头，下一帧接着算。
func TestEditorFoldMarkBudget(t *testing.T) {
	lines := blocks(100000, 8) // 一百万行，行尾都是 {，要分词才知道 { 在不在注释里
	d := plainEd(t, lines)
	s := Style{Code: DefaultTheme(wui.LightTheme()), Font: wui.Font{Family: "monospace", Size: 13}}
	const w, h = 600, 400
	tt := mounted(d, func() Style { return s }, w, h)
	tt.Frame()
	d.ScrollY = d.RowTop(len(lines) - 20) // 跳到末尾
	d.fold.hover = true
	tt.Frame() // Tester 一直画到不再要帧，最多 20 帧：每帧 4 ms 的预算远分不到一百万行
	if n := len(d.states[1]); n >= len(lines)-20 {
		t.Errorf("画的时候同步分词分到了第 %d 行（末尾在 %d）", n, len(lines))
	}
}

// 拖着选字（或在行号上拖着选行）路过查找条、小地图：选择照样跟着指针，在它们上面松开也算松开；
// 按在它们上面的还是归它们（TestMinimap）。
func TestDragSelectOverBars(t *testing.T) {
	var lines []string
	for i := range 200 {
		lines = append(lines, "\tfmt.Println(\"x\", "+strings.Repeat("a", 60+i%20)+")")
	}
	d := plainEd(t, lines)
	s := Style{Code: DefaultTheme(wui.LightTheme()), Font: wui.Font{Family: "monospace", Size: 13}, Minimap: true}
	const w, h = 800, 600
	tt := mounted(d, func() Style { return s }, w, h)
	tt.Frame()
	g := d.geomNow(&s)
	if g.mm.W == 0 {
		t.Fatal("没有小地图")
	}
	d.search.box = wui.Rect{X: w - rulerW - 10 - 300, Y: findTop, W: 300, H: 32}
	defer func() { d.search.box = wui.Rect{} }()
	at := func(line int) float32 { return d.RowTop(line) - d.ScrollY + d.lh/2 }
	x0 := d.LineX(1) - d.box.X + 4
	d.input(InputEvent{Kind: InputPointerDown, X: x0, Y: at(0), Clicks: 1}, &s)
	if !d.selecting {
		t.Fatal("按下没开始选")
	}
	bx, by := d.search.box.X+20, d.search.box.Y+d.search.box.H/2 // 查找条上
	if !d.input(InputEvent{Kind: InputPointerMove, X: bx, Y: by}, &s) {
		t.Error("拖到查找条上：选择没接")
	}
	if want := d.vp.rowAt(by, g); d.sel.b.line != d.row(want).New || d.sel.b.line == 0 {
		t.Errorf("拖到查找条上选到第 %d 行，应跟到指针下的第 %d 行", d.sel.b.line, d.row(want).New)
	}
	mx, my := g.mm.X+10, at(20) // 小地图上
	d.input(InputEvent{Kind: InputPointerMove, X: mx, Y: my}, &s)
	if d.sel.b.line != 20 || d.mm.drag {
		t.Errorf("拖到小地图上：选到第 %d 行（应 20），小地图拖着 %v", d.sel.b.line, d.mm.drag)
	}
	d.input(InputEvent{Kind: InputPointerUp, X: bx, Y: by}, &s) // 在查找条上松开
	if d.selecting {
		t.Error("在查找条上松开了还在选")
	}
	keep := d.sel
	d.input(InputEvent{Kind: InputPointerMove, X: x0, Y: at(25)}, &s)
	if d.sel != keep {
		t.Errorf("松开以后指针一动选择还在变：%+v → %+v", keep, d.sel)
	}

	// 在行号上拖着选行，路过查找条
	var picked [2]int
	s.Lines = func() (int, int, int, bool) { return 1, picked[0], picked[1], true }
	s.SetLines = func(_, a, b int, _ bool) { picked = [2]int{a, b} }
	gx := d.LineX(1) - d.box.X - 8
	d.input(InputEvent{Kind: InputPointerDown, X: gx, Y: at(0), Clicks: 1}, &s)
	if !d.picking {
		t.Fatal("在行号上按下没开始选行")
	}
	d.input(InputEvent{Kind: InputPointerMove, X: bx, Y: by}, &s)
	if want := d.row(d.vp.rowAt(by, g)).New; picked != [2]int{0, want} || want == 0 {
		t.Errorf("选行拖到查找条上：%v，应到第 %d 行", picked, want)
	}
	d.input(InputEvent{Kind: InputPointerUp, X: bx, Y: by}, &s)
	if d.picking {
		t.Error("在查找条上松开了还在选行")
	}
}

// 按缩进算的折叠段和一行行找的一样，一万行也很快；往上找折叠头最多找 5000 行；手动折的段在别处改字以后还在，跟着挪行。
func TestFoldRangesAndManualFolds(t *testing.T) {
	// 1) 万行缩进文件：ranges() O(N) 快速算完并与逐行 end() 一致
	const n = 10000
	lines := make([]string, n)
	for i := range n {
		switch i % 10 {
		case 0:
			lines[i] = "def f():"
		case 1, 2, 3, 4:
			lines[i] = "    if x:"
		case 5, 6, 7, 8:
			lines[i] = "        pass"
		case 9:
			lines[i] = ""
		}
	}
	d := NewEditor()
	d.update(lines, lines)
	start := time.Now()
	rs := d.fold.ranges()
	elapsed := time.Since(start)
	if !testutil.Race && elapsed > testutil.Budget(250*time.Millisecond) {
		t.Errorf("10000 行缩进折叠 ranges() 耗时 %v", elapsed)
	}
	if len(rs) == 0 {
		t.Fatal("ranges() 为空")
	}
	// 抽样校验前 50 个区间与 end() 完全一致
	for _, r := range rs[:min(50, len(rs))] {
		end, ok := d.fold.end(r.start)
		if !ok || end != r.end {
			t.Fatalf("line %d：ranges 给 %d，end 给 %d %v", r.start, r.end, end, ok)
		}
	}

	// 2) foldAt 向上扫描超过 5000 行上限时停止返回 false
	deep := make([]string, 6000)
	deep[0] = "root"
	for i := 1; i < len(deep); i++ {
		deep[i] = "    child"
	}
	d2 := NewEditor()
	d2.update(deep, deep)
	d2.sel = selection{side: 1, a: pos{5900, 0}, b: pos{5900, 0}}
	if d2.fold.foldAt() {
		t.Error("超过 5000 行的 foldAt 应提前放弃")
	}

	// 3) FoldSelection 在折叠范围外编辑时保留并正确平移行号
	buf := text.NewBuffer("line0\nline1\nline2\nline3\nline4\nline5")
	d3 := NewEditor()
	s3 := &Style{Buf: buf}
	d3.SetBuffer(buf, editor.LanguageFor("a.txt"))
	d3.editable = true
	d3.sel = selection{side: 1, a: pos{3, 0}, b: pos{5, 0}}
	if done, _ := d3.fold.command(editor.FoldSelection); !done {
		t.Fatal("FoldSelection 失败")
	}
	if d3.fold.folded[3] != 5 || !d3.fold.manual[3] {
		t.Fatalf("手动折叠状态不对：%v %v", d3.fold.folded, d3.fold.manual)
	}
	// 在第 0 行插入一行，手动折叠应保留并移到 4..6
	d3.sel = selection{side: 1, a: pos{0, 0}, b: pos{0, 0}}
	d3.replace(s3, pos{0, 0}, pos{0, 0}, "inserted\n", editOther)
	if d3.fold.folded[4] != 6 || !d3.fold.manual[4] {
		t.Errorf("在范围外插入行后手动折叠丢失或未平移：folded=%v manual=%v", d3.fold.folded, d3.fold.manual)
	}
}

// 滚到文件末尾时小地图的滑块不超出底边。
func TestMinimapSliderAtEnd(t *testing.T) {
	for _, n := range []int{20, 500, 5000} {
		d := NewEditor()
		lines := make([]string, n)
		for i := range lines {
			lines[i] = "code"
		}
		d.update(lines, lines)
		g := geom{h: 400, lh: 20, content: float32(n) * 20}
		d.ScrollY = g.content - g.h + d.tail(g)
		top, h := d.mm.slider(g)
		if top < 0 || top+h > g.h+0.01 {
			t.Errorf("n=%d：滑块越界 top=%v h=%v g.h=%v", n, top, h, g.h)
		}
	}
}

// 把光标放进折起来的段里，那几段都展开（副光标的也算）。
func TestSelectionsOpenFolds(t *testing.T) {
	buf := text.NewBuffer("func a() {\n\tx := 1\n\ty := 2\n}\nfunc b() {\n\tz := 3\n\tw := 4\n}")
	d := NewEditor()
	d.SetBuffer(buf, editor.LanguageFor("a.go"))
	d.fold.foldAll()
	if len(d.fold.folded) < 2 {
		t.Fatalf("应折起两段：%v", d.fold.folded)
	}
	d.SetSelections([]Range{{AL: 1, AO: 1, BL: 1, BO: 1}, {AL: 5, AO: 1, BL: 5, BO: 1}}, false)
	if len(d.fold.folded) != 0 {
		t.Errorf("SetSelections 后副光标所在折叠应被展开：%v", d.fold.folded)
	}
}

// 两段折叠交叉（函数按缩进折到顶格的三引号字符串为止，它最后那行的括号折到字符串后面）：头一行藏起来了的那段不藏东西，
// 露着的行上的光标不挪走。
func TestCrossingFolds(t *testing.T) {
	d := plainEd(t, []string{"def f():", "    x = dedent(", `"""`, "text", `"""`, "    )", "y = 1"})
	d.PlaceCaret(3, 1)
	d.fold.foldAll()
	if want := map[int]int{0: 1, 1: 4, 4: 5}; !maps.Equal(d.fold.folded, want) {
		t.Fatalf("折的是 %v，要 %v", d.fold.folded, want)
	}
	if d.sel.b != (pos{3, 1}) || d.plainRow(3) < 0 {
		t.Errorf("第 3 行露着，光标却到了 %v", d.sel.b)
	}
	d.PlaceCaret(1, 0)
	if h, ok := d.fold.hiddenBy(1); !ok || h != 0 {
		t.Errorf("第 1 行藏在 %d %v", h, ok)
	}
	d.fold.reveal(1)
	if d.fold.has(0) || !d.fold.has(1) {
		t.Errorf("展开外面那段：%v", d.fold.folded)
	}
	if h, ok := d.fold.hiddenBy(3); !ok || h != 1 {
		t.Errorf("外面那段展开了，里面的照折：%d %v", h, ok)
	}
}

// 选中所有相同的、按行拆开选区：新加的光标落在折起来的段里时展开那段（留在藏着的行里，打字就改了看不见的字）；
// 没有光标的折叠不动。
func TestMultiCursorOpensFolds(t *testing.T) {
	src := "var os = 1\nfunc main() {\n\tos.Exit(1)\n\tos.Exit(2)\n}\nfunc other() {\n\treturn\n}\nvar x = os"
	g := geom{h: 400, lh: 20}
	for _, c := range []struct {
		name string
		cmd  editor.Command
		sel  selection
		n    int
	}{
		{"选中所有相同的", editor.SelectAllMatches, selection{side: 1, a: pos{0, 4}, b: pos{0, 6}}, 4},
		{"按行拆开选区", editor.SplitSelectionIntoLines, selection{side: 1, a: pos{0, 0}, b: pos{4, 1}}, 5},
	} {
		buf := text.NewBuffer(src)
		s := &Style{Buf: buf}
		d := NewEditor()
		d.SetBuffer(buf, editor.LanguageFor("a.go"))
		d.editable = true
		if !d.fold.fold(1) || !d.fold.fold(5) {
			t.Fatalf("%s：折不起两个函数：%v", c.name, d.Folded())
		}
		d.sel = c.sel
		d.exec(c.cmd, d.sel.b, g, s)
		if rs := d.Selections(); len(rs) != c.n {
			t.Fatalf("%s：光标 %+v，要 %d 个", c.name, rs, c.n)
		}
		for _, r := range d.Selections() {
			if _, hid := d.fold.hiddenBy(r.BL); hid {
				t.Errorf("%s：光标 %+v 在藏着的行里（折着 %v）", c.name, r, d.Folded())
			}
		}
		if !d.fold.has(5) {
			t.Errorf("%s：没有光标的折叠也展开了：%v", c.name, d.Folded())
		}
	}
}

// 几个光标一起往右挪，不是主光标的那个从折起来的行尾走进藏着的行：也展开。
func TestExtraCursorWalksIntoFold(t *testing.T) {
	buf := text.NewBuffer("func a() {\n\tx()\n\ty()\n}\nend")
	s := &Style{Buf: buf}
	d := NewEditor()
	d.SetBuffer(buf, editor.LanguageFor("a.go"))
	d.editable = true
	d.fold.fold(0)
	d.SetSelections([]Range{{AL: 0, AO: 10, BL: 0, BO: 10}, {AL: 4, AO: 0, BL: 4, BO: 0}}, false)
	d.exec(editor.MoveRight, d.sel.b, geom{h: 200, lh: 20}, s)
	if got := d.Selections(); got[0].BL != 1 || len(d.Folded()) != 0 {
		t.Errorf("光标 %v，折着 %v", got, d.Folded())
	}
}

// 行尾的开括号：后面的注释里有好几个 // 也认得出；块注释里的 { 不算；字符串里的 // 不当注释。
func TestTrailingOpener(t *testing.T) {
	d := NewEditor()
	lines := []string{
		"package p",
		"func foo() { // a // b",
		"\treturn",
		"}",
		"/*",
		"{",
		"*/",
		`if s == "http://x" { // first // second`,
		"\treturn",
		"}",
	}
	d.Set(1, func() ([]string, []string) { return lines, lines }, editor.LanguageFor("a.go"))

	if off, ok := d.trailingOpener(1, lines[1]); !ok || off != strings.IndexByte(lines[1], '{') {
		t.Errorf("func foo() { // a // b：得到 (%d, %v)，要 (%d, true)", off, ok, strings.IndexByte(lines[1], '{'))
	}
	if off, ok := d.trailingOpener(5, lines[5]); ok {
		t.Errorf("块注释内第 0 列 '{' 不应判为开括号：得到 (%d, %v)", off, ok)
	}
	if off, ok := d.trailingOpener(7, lines[7]); !ok || off != strings.IndexByte(lines[7], '{') {
		t.Errorf("字符串内含 // 的开括号：得到 (%d, %v)，要 (%d, true)", off, ok, strings.IndexByte(lines[7], '{'))
	}
}

// 问光标画在哪（KeySpot）不改任何东西：光标在折叠里时折叠不展开。
func TestKeySpotKeepsFolds(t *testing.T) {
	// 1) Diff 折叠模式
	var old, cur []string
	for i := range 60 {
		s := fmt.Sprintf("line %02d", i)
		old = append(old, s)
		cur = append(cur, s)
	}
	cur[2] = "changed 2"
	cur[57] = "changed 57"
	d := NewDiff()
	d.Set(1, func() ([]string, []string) { return old, cur }, nil)
	rowsBefore := d.nrows()
	openBefore := len(d.coll.open)
	// 把选区指向被折叠的中间行（第 30 行）
	d.Select(1, 30, 0, 30, 4)
	d.lh, d.h = 20, 200
	_, _, _ = d.ContextMenu().KeySpot()
	if d.nrows() != rowsBefore || len(d.coll.open) != openBefore {
		t.Errorf("Diff KeySpot 展开了折叠：nrows %d -> %d, open %d -> %d", rowsBefore, d.nrows(), openBefore, len(d.coll.open))
	}
	// 可见改动行（第 2 行）应准确命中
	d.Select(1, 2, 0, 2, 4)
	sp, _, _ := d.ContextMenu().KeySpot()
	if sp.Line != 2 {
		t.Errorf("Diff KeySpot 可见行 = %d，要 2", sp.Line)
	}

	// 2) 单栏编辑器折叠模式
	src := "func f() {\n\ta := 1\n\tb := 2\n\tc := 3\n}\n"
	buf := text.NewBuffer(src)
	ed := NewEditor()
	ed.SetBuffer(buf, editor.LanguageFor("a.go"))
	ed.buf = buf
	ed.lh, ed.h = 20, 200
	if !ed.fold.fold(0) {
		t.Fatal("折叠失败")
	}
	foldedBefore := len(ed.fold.folded)
	ed.sel = selection{side: 1, a: pos{2, 0}, b: pos{2, 0}} // 藏在折叠块里的行
	_, _, _ = ed.ContextMenu().KeySpot()
	if len(ed.fold.folded) != foldedBefore {
		t.Errorf("单栏 KeySpot 展开了折叠：folded %d -> %d", foldedBefore, len(ed.fold.folded))
	}
	ed.sel = selection{side: 1, a: pos{4, 0}, b: pos{4, 0}} // 可见的 '}' 行
	sp2, _, _ := ed.ContextMenu().KeySpot()
	if sp2.Line != 4 {
		t.Errorf("单栏 KeySpot 可见行 = %d，要 4", sp2.Line)
	}
}

// 手动折起来的一段，尾巴那几行和后面没折的几行一起被换掉（文件在外面改了、撤销）：折叠只剩还在的那几行，
// 不把后面没折过的行也藏起来。
func TestManualFoldTailReplaced(t *testing.T) {
	for _, c := range []struct {
		name, now string
		want      map[int]int
	}{
		{"删掉一半", "0\n1\n2\n3\n9\n10", map[int]int{2: 3}},
		{"换成一行", "0\n1\n2\n3\nx\n9\n10", map[int]int{2: 4}},
		{"里面全删了", "0\n1\n2\n9\n10", map[int]int{}},
		{"换成更多行", "0\n1\n2\n3\na\nb\nc\nd\ne\nf\n9\n10", map[int]int{2: 5}},
	} {
		buf := text.NewBuffer("0\n1\n2\n3\n4\n5\n6\n7\n8\n9\n10")
		d := NewEditor()
		d.SetBuffer(buf, editor.LanguageFor("a.txt"))
		d.sel = selection{side: 1, a: pos{2, 0}, b: pos{5, 0}}
		d.fold.command(editor.FoldSelection)
		buf.Set(c.now)
		d.SetBuffer(buf, editor.LanguageFor("a.txt"))
		if got := d.fold.folded; !maps.Equal(got, c.want) {
			t.Errorf("%s：折着 %v，要 %v", c.name, got, c.want)
		}
	}
}

// 光标那一行的底一直铺到右边：小地图、概览条上和正文里接着，不在小地图前面断开。
func TestCaretLineSpansMinimap(t *testing.T) {
	b, d := text.NewBuffer("\n\n\n"), NewEditor()
	th := DefaultTheme(wui.LightTheme())
	th.ActiveLine = style.Hex("#ddeeff")
	const w, h = 600, 400
	tt := mounted(d, func() Style {
		d.SetBuffer(b, nil)
		return Style{Code: th, Font: wui.Font{Family: "monospace", Size: 13}, Buf: b, Minimap: true}
	}, w, h)
	tt.Frame()
	d.PlaceCaret(1, 0)
	d.Refresh()
	tt.Frame()
	img := tt.Image()
	k := float32(img.Bounds().Dx()) / w
	px := func(x, y float32) color.RGBA { return img.RGBAAt(int(x*k), int(y*k)) }
	y := 1.5 * d.lh
	text := px(w-rulerW-minimapW-5, y)
	if text == px(w-rulerW-minimapW-5, 3.5*d.lh) {
		t.Fatal("正文里光标那一行没有底色")
	}
	if got := px(w-rulerW/2, y); got != text {
		t.Errorf("概览条上光标那一行是 %v，正文里是 %v", got, text)
	}
	if got, off := px(w-rulerW-5, y), px(w-rulerW-5, 2.5*d.lh); got == off {
		t.Error("小地图上光标那一行没有底色")
	}
}
