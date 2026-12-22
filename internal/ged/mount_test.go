package ged

import (
	"math"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"github.com/lemoeade/grove/internal/text"
)

// tester 是挂着一个 Diff 的无头窗口。测试里直接改 d、改 Style 用的变量，Frame 先 Refresh 再画一帧，
// 和界面那边“改了就叫 Refresh”一样。
type tester struct {
	*wui.Tester
	d *Diff
}

func (t *tester) Frame() {
	t.d.Refresh()
	t.Tester.Frame()
}

// Advance 先按 d 现在的样子走一帧（停稳的计时从这里起），再把时钟拨过去。
func (t *tester) Advance(dt time.Duration) {
	t.Frame()
	t.Tester.Advance(dt)
}

// mounted 把 d 挂在一个 w×h 的窗口里，st 每次刷新时给出现在的样子。
func mounted(d *Diff, st func() Style, w, h float32) *tester {
	return &tester{wui.NewTester(func() {
		wui.Column().Style(style.Width(w), style.Height(h)).Children(func() { View(d, st) })
	}, w, h), d}
}

// layoutOf 是统一（on）还是并排。
func layoutOf(unified bool) Layout {
	if unified {
		return LayoutUnified
	}
	return LayoutSplit
}

// center 是 r 的中心。
func center(r wui.Rect) wui.Point { return wui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2} }

// editable 是一个挂着、能改字的单栏编辑器，字是 src。
func editable(t *testing.T, src string) (*tester, *Diff, *text.Buffer) {
	t.Helper()
	b := text.NewBuffer(src)
	d := NewEditor()
	th := DefaultTheme(wui.LightTheme())
	tt := mounted(d, func() Style {
		d.SetBuffer(b, nil)
		return Style{Code: th, Font: wui.Font{Family: "monospace", Size: 13}, Buf: b}
	}, 600, 400)
	tt.Frame()
	return tt, d, b
}

// charAt 是第 line 行第 off 个字节那个字在窗口里的左边中间（点它光标落在它前面）。
func charAt(t *testing.T, d *Diff, line, off int) wui.Point {
	t.Helper()
	b, ok := d.CharBox(line, off)
	if !ok {
		t.Fatalf("第 %d 行第 %d 个字节没画出来", line, off)
	}
	return wui.Point{X: d.Bounds().X + b.X + 1, Y: d.Bounds().Y + b.Y + b.H/2}
}

// 从窗口来的输入：点一下拿到焦点、放光标，拖选，打字换掉选中的，退格，编辑菜单的撤销；都不用另叫 Refresh。
func TestMountInput(t *testing.T) {
	tt, d, b := editable(t, "hello world\nsecond\n")
	tt.ClickAt(charAt(t, d, 0, 5))
	if !d.Focused() {
		t.Fatal("点了一下没拿到焦点")
	}
	if line, off, ok := d.Caret(); !ok || line != 0 || off != 5 {
		t.Fatalf("光标在 %d:%d（%v），该在 0:5", line, off, ok)
	}
	tt.Press(charAt(t, d, 0, 6), 0)
	tt.MoveTo(charAt(t, d, 0, 11))
	tt.Release(charAt(t, d, 0, 11))
	tt.Type("go")
	if got := b.String(); got != "hello go\nsecond\n" {
		t.Fatalf("拖选以后打字：%q", got)
	}
	tt.Key(0, wui.KeyBackspace)
	if got := b.String(); got != "hello g\nsecond\n" {
		t.Fatalf("退格：%q", got)
	}
	tt.Key(0, wui.KeyEnter)
	if got := b.String(); got != "hello g\n\nsecond\n" {
		t.Fatalf("回车：%q", got)
	}
	for range 5 {
		if !tt.Command("undo") {
			break
		}
	}
	if got := b.String(); got != "hello world\nsecond\n" {
		t.Fatalf("撤销到头：%q", got)
	}
	tt.Release(charAt(t, d, 1, 0)) // 没按着就松开：不该留下拖选
	if d.selecting {
		t.Fatal("松开以后还在拖选")
	}
}

// Keys 接了的键打出来的字要丢掉（mygo 把接了的键照样交给输入法）；没接的键照样打字。
func TestMountTakenKeyTypesNothing(t *testing.T) {
	b := text.NewBuffer("x\n")
	d := NewEditor()
	th := DefaultTheme(wui.LightTheme())
	took := 0
	tt := mounted(d, func() Style {
		d.SetBuffer(b, nil)
		return Style{Code: th, Font: wui.Font{Size: 13}, Buf: b, Keys: func(ev InputEvent) bool {
			if ev.Kind == InputKeyDown && ev.Key == wui.KeyJ {
				took++
				return true
			}
			return false
		}}
	}, 600, 400)
	tt.Frame()
	tt.ClickAt(charAt(t, d, 0, 0))
	typeKey := func(key wui.Key, s string) { // 和 macOS 上一样：按下，字，松开
		tt.KeyPress(0, key)
		if s != "" {
			tt.Type(s)
		}
		tt.KeyRelease(0, key)
	}
	typeKey(wui.KeyJ, "j")
	if took != 1 {
		t.Fatal("Keys 没接到 J")
	}
	if got := b.String(); got != "x\n" {
		t.Fatalf("接了的键还打出了字：%q", got)
	}
	typeKey(wui.KeyK, "k")
	if got := b.String(); got != "kx\n" {
		t.Fatalf("没接的键没打出字：%q", got)
	}
	typeKey(wui.KeyJ, "") // 接了、没有字跟着来：松开以后来的字（鼠标选的候选）不能丢
	tt.Type("好")
	if got := b.String(); got != "k好x\n" {
		t.Fatalf("后来的字被丢了：%q", got)
	}
}

// 输入法：拼着的字不进缓冲区、给的上下文是光标那一行（按字数）、打完换成定下的字；带 replace 的换掉那几个字；
// 不能改字时不让拼。
func TestMountCompose(t *testing.T) {
	tt, d, b := editable(t, "😀中文ab\n")
	tt.ClickAt(charAt(t, d, 0, len("😀中文")))
	st := d.m.TextInputState()
	if st.Text != "😀中文ab" || st.Start != 3 || st.End != 3 {
		t.Fatalf("给输入法的上下文：%+v", st)
	}
	if box := charAt(t, d, 0, len("😀中文")); st.Caret.H <= 0 || st.Caret.X < box.X-4 || st.Caret.X > box.X+4 {
		t.Errorf("候选框的位置 %+v，光标在 %+v", st.Caret, box)
	}
	tt.Compose("hao", 3)
	if d.compose != "hao" || b.String() != "😀中文ab\n" {
		t.Fatalf("拼着字：compose = %q，缓冲区 %q", d.compose, b.String())
	}
	tt.Key(0, wui.KeyEnter) // 拼着字时 ↩ 是输入法的
	if b.String() != "😀中文ab\n" {
		t.Fatalf("拼着字时 ↩ 进了缓冲区：%q", b.String())
	}
	tt.Type("好")
	if d.compose != "" || b.String() != "😀中文好ab\n" {
		t.Fatalf("定了字：compose = %q，缓冲区 %q", d.compose, b.String())
	}
	d.m.InsertText("é", true, 4, 5) // 长按 a 选重音
	if got := b.String(); got != "😀中文好éb\n" {
		t.Fatalf("换掉第 4 个字：%q", got)
	}
	if d.m.RefusesComposition() {
		t.Error("能改字时不该拒绝拼字")
	}
	ro := NewEditor()
	th := DefaultTheme(wui.LightTheme())
	tt = mounted(ro, func() Style {
		ro.SetBuffer(b, nil)
		return Style{Code: th, Font: wui.Font{Size: 13}, Buf: b, ReadOnly: true}
	}, 600, 400)
	tt.Frame()
	tt.ClickAt(charAt(t, ro, 0, 0))
	if !ro.m.RefusesComposition() {
		t.Error("只读时该拒绝拼字")
	}
	before := b.String()
	tt.Type("x")
	if b.String() != before {
		t.Errorf("只读时打进了字：%q", b.String())
	}
}

// 编辑菜单的命令：问能不能做时不动东西，没选字时“复制”灰着。
func TestMountCommands(t *testing.T) {
	b := text.NewBuffer("abc\n")
	d := NewEditor()
	th := DefaultTheme(wui.LightTheme())
	copied := ""
	tt := mounted(d, func() Style {
		d.SetBuffer(b, nil)
		return Style{Code: th, Font: wui.Font{Size: 13}, Buf: b,
			Copy: func(s string) { copied = s }, Paste: func() string { return "P" }}
	}, 600, 400)
	tt.Frame()
	tt.ClickAt(charAt(t, d, 0, 0))
	can := func(name string, want bool) {
		t.Helper()
		if got := d.m.Command(name, false); got != want {
			t.Errorf("%s 能不能做 = %v，应 %v", name, got, want)
		}
	}
	can("copy", false)
	can("cut", false)
	can("undo", false)
	can("paste", true)
	can("selectAll", true)
	if b.String() != "abc\n" || copied != "" {
		t.Fatal("只是问，却做了")
	}
	tt.Command("selectAll")
	can("copy", true)
	tt.Command("copy")
	if copied != "abc\n" {
		t.Errorf("复制了 %q", copied)
	}
	tt.Command("paste")
	if b.String() != "P" {
		t.Errorf("粘贴以后 %q", b.String())
	}
	can("undo", true)
}

// 停稳的悬停由定时器报，不靠别的帧；指针走了报 (-1, 0)。
func TestMountHover(t *testing.T) {
	b := text.NewBuffer("abc def\n")
	d := NewEditor()
	th := DefaultTheme(wui.LightTheme())
	var got []int
	tt := &tester{wui.NewTester(func() {
		wui.Column().Style(style.Width(600), style.Height(400)).Children(func() {
			wui.Box().Style(style.Height(50))
			View(d, func() Style {
				d.SetBuffer(b, nil)
				return Style{Code: th, Font: wui.Font{Size: 13}, Buf: b, Hover: func(line, off int) { got = append(got, line, off) }}
			})
		})
	}, 600, 400), d}
	tt.Frame()
	tt.MoveTo(charAt(t, d, 0, 4))
	tt.Tester.Advance(HoverDelay / 2)
	if len(got) != 0 {
		t.Fatalf("没停稳就报了：%v", got)
	}
	tt.Tester.Advance(HoverDelay)
	if len(got) != 2 || got[0] != 0 || got[1] != 4 {
		t.Fatalf("停稳以后报了 %v，应为 [0 4]", got)
	}
	if d.hover != 0 {
		t.Errorf("指针下的行 = %d", d.hover)
	}
	tt.MoveTo(wui.Point{X: 300, Y: 10}) // 出了视图
	if len(got) != 4 || got[2] != -1 || d.hover != -1 {
		t.Errorf("指针走了：报了 %v，hover = %d", got, d.hover)
	}
}

// 改动上那排按钮：指针到那处改动上才有，竖着对齐改动的头一行，点它归按钮；换一处重建，查找条盖过来时让到下面。
func TestMountHunkBar(t *testing.T) {
	var before, after []string
	for i := range 60 {
		s := "line " + strconv.Itoa(i)
		before = append(before, s)
		if i == 5 || i == 40 {
			s += " changed"
		}
		after = append(after, s)
	}
	for _, unified := range []bool{false, true} {
		d := NewDiff()
		d.SetLayout(layoutOf(unified))
		d.Set(1, func() ([]string, []string) { return before, after }, nil)
		th := DefaultTheme(wui.LightTheme())
		clicked, made := []int(nil), 0
		tt := mounted(d, func() Style {
			return Style{Code: th, Font: wui.Font{Size: 13}, HunkBarW: 60,
				FoldLabel: func(int) string { return "…" },
				HunkBar: func(bar wui.Element, i int, h Hunk) {
					made++
					bar.Children(func() {
						wui.Box().Label("按钮").Style(style.Width(20), style.Height(16)).OnClick(func() { clicked = append(clicked, i) })
					})
				},
				FindBar: func(bar wui.Element) {
					bar.Children(func() { wui.Box().Label("查找").Style(style.Width(560), style.Height(30)) })
				}}
		}, 600, 400)
		tt.Frame()
		if _, ok := tt.Find("按钮"); ok {
			t.Fatal("指针不在改动上就有按钮")
		}
		y := d.nav.top(0) + d.lh/2
		tt.MoveTo(wui.Point{X: 500, Y: y})
		r, ok := tt.Find("按钮")
		if !ok {
			t.Fatalf("unified=%v：指针到了改动上没有按钮", unified)
		}
		if c := center(r); c.Y < y-2 || c.Y > y+2 {
			t.Errorf("按钮的中间在 %v，那一行的中间在 %v", c.Y, y)
		}
		tt.MoveTo(center(r))
		tt.ClickAt(center(r))
		if len(clicked) != 1 || clicked[0] != 0 {
			t.Fatalf("点按钮：%v", clicked)
		}
		if !d.sel.empty() || d.selecting {
			t.Error("点按钮变成了选字")
		}
		n := made
		tt.Frame()
		tt.Frame()
		if made != n {
			t.Errorf("没换改动却重建了按钮：%d → %d", n, made)
		}
		tt.MoveTo(wui.Point{X: 500, Y: 395})
		for i := range 2 { // 一处直接换到另一处：先建新的那排再收旧的，新的照样摆上、点得到
			d.nav.GoTo(i)
			d.Refresh()
			tt.Frame()
			if r, ok := tt.Find("按钮"); !ok || r.H != 16 {
				t.Fatalf("unified=%v：跳到第 %d 处后按钮在 %+v（%v）", unified, i+1, r, ok)
			}
		}
		d.Find.Open = true
		tt.Frame()
		tt.Frame()
		f, ok := tt.Find("查找")
		if !ok {
			t.Fatal("查找条没出来")
		}
		if want := float32(600 - rulerW - 10 - 560); f.X != want || f.Y != findTop || f.W != 560 {
			t.Errorf("查找条在 %+v，左边该是 %v", f, want)
		}
		if d.search.box != f {
			t.Errorf("记着的查找条 %+v，实际 %+v", d.search.box, f)
		}
		d.Find.Open = false
		tt.Frame()
		if _, ok := tt.Find("查找"); ok || d.search.box.W != 0 {
			t.Error("查找条没收掉")
		}
	}
}

// 卸下以后 Refresh、排着的定时器都不再动它；再挂上照样画，状态（滚到哪、光标）还在。两处先后挂同一个时后挂的算数。
func TestMountAgain(t *testing.T) {
	lines := make([]string, 200)
	for i := range lines {
		lines[i] = "line " + strconv.Itoa(i)
	}
	b := text.NewBuffer(strings.Join(lines, "\n"))
	d := NewEditor()
	th := DefaultTheme(wui.LightTheme())
	on := wui.NewSignal(true)
	tt := &tester{wui.NewTester(func() {
		wui.Column().Style(style.Width(600), style.Height(400)).Children(func() {
			wui.Show(on, func() {
				View(d, func() Style {
					d.SetBuffer(b, nil)
					return Style{Code: th, Font: wui.Font{Size: 13}, Buf: b, Hover: func(int, int) {}}
				})
			})
		})
	}, 600, 400), d}
	tt.Frame()
	d.PlaceCaret(100, 2)
	tt.Frame()
	y := d.ScrollY
	if y <= 0 {
		t.Fatal("没滚到光标")
	}
	tt.MoveTo(wui.Point{X: 200, Y: 100})
	on.Set(false)
	tt.Frame()
	if d.m != nil {
		t.Fatal("卸下以后还挂着")
	}
	d.Refresh()
	tt.Tester.Advance(2 * HoverDelay)
	on.Set(true)
	tt.Frame()
	tt.Frame()
	if line, off, _ := d.Caret(); d.m == nil || d.ScrollY != y || line != 100 || off != 2 {
		t.Errorf("再挂上：滚到 %v（原来 %v），光标 %d:%d", d.ScrollY, y, line, off)
	}
}

// style 读的信号变了（换深浅色），不叫 Refresh 也重画。
func TestMountFollowsSignals(t *testing.T) {
	d := plainEd(t, []string{"a", "b"})
	dark := wui.NewSignal(false)
	tt := mounted(d, func() Style {
		th := wui.LightTheme()
		if dark.Get() {
			th = wui.DarkTheme()
		}
		return Style{Code: DefaultTheme(th), Font: wui.Font{Size: 13}}
	}, 200, 100)
	tt.Frame()
	before := tt.Image().RGBAAt(150, 80)
	dark.Set(true)
	tt.Tester.Frame()
	if after := tt.Image().RGBAAt(150, 80); after == before {
		t.Errorf("换了深浅色底色没变：%v", after)
	}
}

// 什么都没变时不再要帧：不然开着的文件一直占着 CPU。
func TestMountIdle(t *testing.T) {
	tt, d, _ := editable(t, "abc\n")
	tt.ClickAt(charAt(t, d, 0, 1))
	tt.Tester.Advance(2 * time.Second)
	n := 0
	st := d.m.style
	d.m.style = func() Style { n++; return st() }
	tt.Tester.Advance(2 * time.Second)
	if n != 0 {
		t.Errorf("闲着时刷新了 %d 次", n)
	}
}

// 旁边的东西变了不重画编辑器（0.11 里窗口的每一帧都重建、重画它）。
func TestMountLeftAloneBySiblings(t *testing.T) {
	d := plainEd(t, []string{"a", "b"})
	th := DefaultTheme(wui.LightTheme())
	label := wui.NewSignal("0")
	asked, painted := 0, 0
	tt := &tester{wui.NewTester(func() {
		wui.Column().Style(style.Width(400), style.Height(200)).Children(func() {
			wui.Text(label).Style(style.Height(20))
			View(d, func() Style {
				asked++
				return Style{Code: th, Font: wui.Font{Size: 13}, LineMarks: func(int) []Mark { painted++; return nil }}
			})
		})
	}, 400, 200), d}
	tt.Frame()
	tt.Frame()
	if painted == 0 {
		t.Fatal("没画")
	}
	asked, painted = 0, 0
	for i := range 5 {
		label.Set(strconv.Itoa(i + 1))
		tt.Tester.Frame()
	}
	if asked != 0 || painted != 0 {
		t.Errorf("旁边的字变了五次，问了 %d 次样子、画了 %d 行", asked, painted)
	}
}

// 挂上以前就跳到了某处改动：不用动指针、不用再叫 Refresh，按钮自己出来，摆在那处改动上。
func TestMountHunkBarAtFirst(t *testing.T) {
	var before, after []string
	for i := range 200 {
		before = append(before, "line "+strconv.Itoa(i))
		after = append(after, "line "+strconv.Itoa(i))
	}
	after[150] += " changed"
	d := NewDiff()
	d.Set(1, func() ([]string, []string) { return before, after }, nil)
	d.nav.GoTo(0)
	th := DefaultTheme(wui.LightTheme())
	tt := mounted(d, func() Style {
		return Style{Code: th, Font: wui.Font{Size: 13}, HunkBarW: 60, FoldLabel: func(int) string { return "…" },
			HunkBar: func(bar wui.Element, i int, h Hunk) {
				bar.Children(func() { wui.Box().Label("按钮").Style(style.Width(20), style.Height(16)) })
			}}
	}, 600, 400)
	for range 3 {
		tt.Tester.Frame()
	}
	r, ok := tt.Find("按钮")
	if !ok {
		t.Fatal("按钮没出来")
	}
	if c, y := center(r).Y, d.nav.top(0)+d.lh/2; c < y-2 || c > y+2 {
		t.Errorf("按钮的中间在 %v，改动那行的中间在 %v", c, y)
	}
}

// 右键：先记下按在哪、挪光标，菜单才开；⌃点也是；按在滚动条那一列上没有菜单。
func TestMountContextMenu(t *testing.T) {
	b := text.NewBuffer(strings.Repeat("abc def\n", 100))
	d := NewEditor()
	th := DefaultTheme(wui.LightTheme())
	var at []int
	tt := &tester{wui.NewTester(func() {
		wui.Column().Style(style.Width(600), style.Height(400)).Children(func() {
			View(d, func() Style {
				d.SetBuffer(b, nil)
				return Style{Code: th, Font: wui.Font{Size: 13}, Buf: b}
			}).ContextMenu(func(m *wui.Menu) {
				if d.ContextMenu().None() {
					return
				}
				at = append(at, d.ContextMenu().Spot().Line)
				m.Item("复制")
			})
		})
	}, 600, 400), d}
	tt.Frame()
	tt.RightClickAt(charAt(t, d, 2, 1))
	if len(tt.Menu()) != 1 || len(at) != 1 || at[0] != 2 {
		t.Fatalf("右键：菜单 %v，对着第 %v 行", tt.Menu(), at)
	}
	if line, _, _ := d.Caret(); line != 2 || d.selecting {
		t.Errorf("右键以后光标在第 %d 行，拖选 = %v", line, d.selecting)
	}
	tt.CloseMenu()
	tt.RightClickAt(wui.Point{X: 600 - rulerW/2, Y: 100})
	if len(tt.Menu()) != 0 || len(at) != 1 || d.vp.drag {
		t.Errorf("滚动条上右键：菜单 %v，拖着滚动条 = %v", tt.Menu(), d.vp.drag)
	}
	p := charAt(t, d, 4, 1)
	tt.Press(p, wui.Ctrl)
	tt.Release(p)
	if n := len(at); len(tt.Menu()) != 1 || at[n-1] != 4 {
		t.Errorf("⌃点：菜单 %v，对着 %v", tt.Menu(), at)
	}
}

// Placed：第一次画出来、滚动、改了窗口里的大小以后都叫，叫的时候 CharBox 已经是新的位置（叠在上面的卡照它摆）。
func TestMountPlaced(t *testing.T) {
	d := NewEditor()
	b := text.NewBuffer(strings.Repeat("line\n", 200))
	th := DefaultTheme(wui.LightTheme())
	h := wui.NewSignal[float32](400)
	var box wui.Rect
	n := 0
	tt := wui.NewTester(func() {
		d.SetBuffer(b, nil)
		wui.Column().Style(style.Width(600), style.Height(h)).Children(func() {
			View(d, func() Style {
				return Style{Code: th, Font: wui.Font{Family: "monospace", Size: 13}, Buf: b, Placed: func() { n++; box, _ = d.CharBox(10, 0) }}
			})
		})
	}, 600, 400)
	tt.Frame()
	if box.H <= 0 {
		t.Fatal("画出来以后没叫 Placed")
	}
	y := box.Y
	tt.Scroll(center(d.Bounds()), 0, 60)
	tt.Advance(time.Second)
	tt.Frame()
	if box.Y >= y || box.Y != y-d.ScrollY {
		t.Errorf("滚了 %v，Placed 里第 11 行从 %v 到 %v", d.ScrollY, y, box.Y)
	}
	n = 0
	h.Set(300)
	tt.Frame() // 布局时排上，下一轮叫
	tt.Frame()
	if n == 0 {
		t.Error("改了大小没叫 Placed")
	}
}

// 指针不在编辑器上：粘住的行、折叠箭头的悬停都去掉。
func TestHoverClearedOffEditor(t *testing.T) {
	th := DefaultTheme(wui.LightTheme())
	d := NewEditor()
	d.SetBuffer(text.NewBuffer("a\nb\n"), editor.LanguageFor("a.go"))
	d.sticky.hover, d.fold.hover = stickyHit{side: 1, k: 0, ok: true}, true
	st := Style{Code: th, Font: wui.Font{Family: "monospace", Size: 13}}
	tt := mounted(d, func() Style { return st }, 400, 200)
	tt.Frame()
	if d.sticky.hover != (stickyHit{}) || d.fold.hover {
		t.Errorf("未悬停时未清状态：sticky.hover=%+v fold.hover=%v", d.sticky.hover, d.fold.hover)
	}
}

// 按着的时候视图没了（卸下再挂上，或原地重建：界面那边换页签就是原地重建）：mygo 不给没了的元素松开，再挂上以后不算按着——
// 指针一动，选的字、选的行、滚到哪、两边的宽都不该跟着变。
func TestMountPressEndsWithElement(t *testing.T) {
	th := DefaultTheme(wui.LightTheme())
	lines := make([]string, 300)
	for i := range lines {
		lines[i] = "line " + strconv.Itoa(i) + strings.Repeat(" long", 60)
	}
	old := slices.Clone(lines)
	for i := 0; i < len(old); i += 5 { // 隔几行改一行：没有折起来的，够高、能滚
		old[i] += " was"
	}
	type held struct {
		sel   selection
		y, at float32
		x     [2]float32
		picks int
	}
	type drag struct {
		name  string
		press wui.Point   // 按在这（不松开）
		pull  wui.Point   // 按着挪到这（零值不挪）
		on    func() bool // 正拖着
		to    wui.Point   // 再挂上以后指针挪到这
	}
	for _, inPlace := range []bool{false, true} {
		for _, plain := range []bool{true, false} {
			how := "卸下再挂上"
			if inPlace {
				how = "原地重建"
			}
			b := text.NewBuffer(strings.Join(lines, "\n"))
			d, picks := NewDiff(), 0
			if plain {
				d = NewEditor()
			}
			st := func() Style {
				s := Style{Code: th, Font: wui.Font{Family: "monospace", Size: 13}, Minimap: true,
					Lines:    func() (int, int, int, bool) { return 0, 0, 0, false },
					SetLines: func(int, int, int, bool) { picks++ }}
				if plain {
					d.SetBuffer(b, nil)
					s.Buf = b
				} else {
					d.Set(1, func() ([]string, []string) { return old, lines }, nil)
				}
				return s
			}
			shown, gen := wui.NewSignal(true), wui.NewSignal(0)
			tt := &tester{wui.NewTester(func() {
				wui.Column().Style(style.Width(800), style.Height(400)).Children(func() {
					if inPlace {
						wui.DynamicOn(gen.Get, func(int) { View(d, st) })
					} else {
						wui.Show(shown, func() { View(d, st) })
					}
				})
			}, 800, 400), d}
			tt.Frame()
			tt.Frame()
			g := d.geomNow(&d.style)
			hb := d.vp.hbar(g, 1)
			hx, hn := hb.Thumb()
			hy := g.h - hbarW/2
			drags := []drag{
				{"竖滚动条", wui.Point{X: g.ruler.X + 3, Y: 5}, wui.Point{}, func() bool { return d.vp.drag }, wui.Point{X: g.ruler.X + 3, Y: 300}},
				{"横滚动条", wui.Point{X: hx + hn/2, Y: hy}, wui.Point{}, func() bool { return d.vp.hdrag != 0 }, wui.Point{X: hx + hn/2 + 200, Y: hy}},
				{"选行", wui.Point{X: d.LineX(1) - 8, Y: d.lh * 1.5}, wui.Point{}, func() bool { return d.picking }, wui.Point{X: d.LineX(1) - 8, Y: d.lh * 8.5}},
			}
			if plain {
				how += "，单栏"
				drags = append(drags,
					drag{"小地图", wui.Point{X: g.mm.X + 5, Y: 5}, wui.Point{}, func() bool { return d.mm.drag }, wui.Point{X: g.mm.X + 5, Y: 300}},
					drag{"选字", charAt(t, d, 2, 3), charAt(t, d, 4, 6), func() bool { return d.selecting }, charAt(t, d, 10, 2)})
			} else {
				how += "，并排"
				drags = append(drags,
					drag{"中间那道线", wui.Point{X: g.paneW[0], Y: 200}, wui.Point{}, func() bool { return d.split.drag }, wui.Point{X: 200, Y: 200}})
			}
			for _, c := range drags {
				tt.Press(c.press, 0)
				if c.pull != (wui.Point{}) {
					tt.MoveTo(c.pull)
				}
				if !c.on() {
					t.Fatalf("%s：按在 %v 上没开始拖%s", how, c.press, c.name)
				}
				was := d.m
				if inPlace {
					gen.Update(func(n int) int { return n + 1 })
					tt.Tester.Frame()
					tt.Release(c.press) // 松开时元素已经换了一个
				} else {
					shown.Set(false)
					tt.Tester.Frame()
					tt.Release(c.press) // 松开时没挂着
					shown.Set(true)
				}
				tt.Frame()
				tt.Frame()
				if d.m == nil || d.m == was {
					t.Fatalf("%s：没换一个元素挂上", how)
				}
				if c.on() {
					t.Errorf("%s：元素没了以后还算拖着%s", how, c.name)
				}
				before := held{d.sel, d.ScrollY, d.split.at, d.scrollX, picks}
				tt.MoveTo(c.to)
				if after := (held{d.sel, d.ScrollY, d.split.at, d.scrollX, picks}); after != before {
					t.Errorf("%s：拖着%s时元素没了，再挂上以后没按着，指针一动 %+v → %+v", how, c.name, before, after)
				}
				tt.ClickAt(wui.Point{X: 300, Y: 100}) // 没修好时靠这一下松开，下一种照样测
			}
		}
	}
}

// 输入法正拼着字时视图没了（卸下再挂上，或原地重建）：mygo 不给没了的元素 EndComposition，再挂上以后拼着的字该没了——
// 留着的话它还画在那一行里，不带修饰键的键（→、⌫）都当成输入法的，不动光标、不删字。
func TestMountComposeEndsWithElement(t *testing.T) {
	th := DefaultTheme(wui.LightTheme())
	for _, inPlace := range []bool{false, true} {
		how := "卸下再挂上"
		if inPlace {
			how = "原地重建"
		}
		b := text.NewBuffer("hello world\nsecond line\n")
		d := NewEditor()
		st := func() Style {
			d.SetBuffer(b, nil)
			return Style{Code: th, Font: wui.Font{Family: "monospace", Size: 13}, Buf: b}
		}
		shown, gen := wui.NewSignal(true), wui.NewSignal(0)
		tt := &tester{wui.NewTester(func() {
			wui.Column().Style(style.Width(600), style.Height(400)).Children(func() {
				if inPlace {
					wui.DynamicOn(gen.Get, func(int) { View(d, st) })
				} else {
					wui.Show(shown, func() { View(d, st) })
				}
			})
		}, 600, 400), d}
		tt.Frame()
		tt.ClickAt(charAt(t, d, 0, 5))
		tt.Compose("hao", 3)
		if d.compose != "hao" {
			t.Fatalf("%s：没拼上字：%q", how, d.compose)
		}
		was := d.m
		if inPlace {
			gen.Update(func(n int) int { return n + 1 })
		} else {
			shown.Set(false)
			tt.Tester.Frame()
			shown.Set(true)
		}
		tt.Frame()
		tt.Frame()
		if d.m == nil || d.m == was {
			t.Fatalf("%s：没换一个元素挂上", how)
		}
		if d.compose != "" {
			t.Errorf("%s：元素没了以后拼着的字还在：%q", how, d.compose)
		}
		tt.ClickAt(charAt(t, d, 1, 2))
		tt.Key(0, wui.KeyRight)
		if line, off, _ := d.Caret(); line != 1 || off != 3 {
			t.Errorf("%s：再挂上以后按 →，光标在 %d:%d，应在 1:3", how, line, off)
		}
		tt.Key(0, wui.KeyBackspace)
		if got := b.String(); got != "hello world\nseond line\n" {
			t.Errorf("%s：再挂上以后按 ⌫，缓冲区 %q", how, got)
		}
	}
}

// 输入法正拼着字时点、拖、双击光标那一行：那一行排的时候插着拼的字，点到的位置得换回缓冲区里的。
// 没换时光标落在后面 len(拼的字) 个字节，过了行尾；接着定一个字就在 runeAround 里切片越界，整个程序崩掉。
func TestMountComposeClick(t *testing.T) {
	const src = "abc def ghi\nsecond\n" // 第 0 行 11 个字节
	const ime = "nihao"                 // 在 0:3 拼着：画出来是 "abcnihao def ghi"
	const kana = "にほ"                   // 两个字、六个字节：换回去按字节数
	col := func(d *Diff, p0 wui.Point, cw float32, n int) wui.Point {
		return wui.Point{X: p0.X + float32(n)*cw, Y: p0.Y}
	}
	for _, c := range []struct {
		name   string
		ime    string
		col    int // 点画出来的第几个字（等宽，一个字节一格）
		clicks int
		a, b   int // 点完选的是第 0 行的哪一段
		typed  string
		want   string // 接着定了 typed 以后的第 0 行
	}{
		{"拼的字前面", ime, 1, 1, 1, 1, "X", "aXbc def ghi"},
		{"拼的字中间", ime, 5, 1, 3, 3, "X", "abcX def ghi"},
		{"拼的字刚过", ime, 8, 1, 3, 3, "X", "abcX def ghi"},
		{"拼的字后面一个字", ime, 9, 1, 4, 4, "X", "abc Xdef ghi"},
		{"后面的 g", ime, 13, 1, 8, 8, "X", "abc def Xghi"},
		{"行尾右边", ime, 40, 1, 11, 11, "X", "abc def ghiX"},
		{"行尾右边，定两个字", ime, 40, 1, 11, 11, "你好", "abc def ghi你好"},
		{"行尾右边，拼的是假名", kana, 40, 1, 11, 11, "X", "abc def ghiX"},
		{"双击后面的 ghi", ime, 14, 2, 8, 11, "X", "abc def X"},
	} {
		tt, d, b := editable(t, src)
		p0 := charAt(t, d, 0, 0)
		cw := charAt(t, d, 0, 1).X - p0.X
		tt.ClickAt(charAt(t, d, 0, 3))
		tt.Compose(c.ime, utf8.RuneCountInString(c.ime))
		if d.compose != c.ime {
			t.Fatalf("%s：没拼上字", c.name)
		}
		tt.ClickCount(col(d, p0, cw, c.col), c.clicks)
		if want := (selection{side: 1, a: pos{0, c.a}, b: pos{0, c.b}}); d.sel != want {
			t.Fatalf("%s：拼着 %q 时点第 %d 格，选的是 %+v，应是 %+v（第 0 行只有 %d 个字节）", c.name, c.ime, c.col, d.sel, want, len("abc def ghi"))
		}
		tt.Type(c.typed)
		if got, _, _ := strings.Cut(b.String(), "\n"); got != c.want {
			t.Errorf("%s：接着定了 %q，第 0 行 %q，应是 %q", c.name, c.typed, got, c.want)
		}
	}

	// 拖着选：按在 e（画出来的第 10 格）上，拖到行尾右边
	tt, d, b := editable(t, src)
	p0 := charAt(t, d, 0, 0)
	cw := charAt(t, d, 0, 1).X - p0.X
	tt.ClickAt(charAt(t, d, 0, 3))
	tt.Compose(ime, len(ime))
	tt.Press(col(d, p0, cw, 10), 0)
	tt.MoveTo(col(d, p0, cw, 40))
	tt.Release(col(d, p0, cw, 40))
	if want := (selection{side: 1, a: pos{0, 5}, b: pos{0, 11}}); d.sel != want {
		t.Fatalf("拼着字时从 e 拖到行尾右边：选的是 %+v，应是 %+v", d.sel, want)
	}
	tt.Type("X")
	if got, _, _ := strings.Cut(b.String(), "\n"); got != "abc dX" {
		t.Errorf("拖着选完定了 X：第 0 行 %q，应是 %q", got, "abc dX")
	}
}

// 双击选词、三击选行，松开前指针挪了一个点（手抖）：选的词、行不变——原来按着一动就从词头选到指针，词只剩半个。
// 接着拖出那个词、那一行：它整个留着，从它的另一头选到指针。单击按下的拖动照旧。
func TestMountMultiClickDrag(t *testing.T) {
	tt, d, b := editable(t, "hello world foo\nsecond line\nthird\n")
	sel := func(al, ao, bl, bo int) selection { return selection{side: 1, a: pos{al, ao}, b: pos{bl, bo}} }
	check := func(what string, want selection, text string) {
		t.Helper()
		if d.sel != want || d.Selected() != text {
			t.Errorf("%s：选的是 %+v %q，应是 %+v %q", what, d.sel, d.Selected(), want, text)
		}
	}
	p := charAt(t, d, 0, 8) // world 的 r 前面
	tt.PressButton(p, 0, 2)
	check("双击按下", sel(0, 6, 0, 11), "world")
	tt.MoveTo(wui.Point{X: p.X + 1, Y: p.Y})
	check("双击按着挪了一个点", sel(0, 6, 0, 11), "world")
	tt.MoveTo(wui.Point{X: p.X - 2, Y: p.Y + 1})
	check("双击按着又挪了两个点", sel(0, 6, 0, 11), "world")
	tt.MoveTo(charAt(t, d, 0, 13))
	check("双击按着拖到后面的 foo 里", sel(0, 6, 0, 13), "world f")
	tt.MoveTo(charAt(t, d, 0, 2))
	check("双击按着拖到前面的 hello 里", sel(0, 11, 0, 2), "llo world")
	tt.MoveTo(charAt(t, d, 1, 3))
	check("双击按着拖到下一行", sel(0, 6, 1, 3), "world foo\nsec")
	tt.MoveTo(p)
	check("双击按着拖回那个词里", sel(0, 6, 0, 11), "world")
	tt.ReleaseButton(p, 0)
	check("双击松开", sel(0, 6, 0, 11), "world")

	q := charAt(t, d, 1, 4)
	tt.PressButton(q, 0, 3)
	check("三击按下", sel(1, 0, 2, 0), "second line\n")
	tt.MoveTo(wui.Point{X: q.X + 1, Y: q.Y})
	check("三击按着挪了一个点", sel(1, 0, 2, 0), "second line\n")
	tt.MoveTo(charAt(t, d, 0, 4))
	check("三击按着拖到上一行", sel(2, 0, 0, 4), "o world foo\nsecond line\n")
	tt.MoveTo(charAt(t, d, 2, 3))
	check("三击按着拖到下一行", sel(1, 0, 2, 3), "second line\nthi")
	tt.ReleaseButton(charAt(t, d, 2, 3), 0)

	tt.Press(p, 0) // 单击按下：上次双击、三击留的不算数
	tt.MoveTo(charAt(t, d, 0, 7))
	check("单击按着往前拖一个字", sel(0, 8, 0, 7), "o")
	tt.MoveTo(charAt(t, d, 0, 13))
	check("单击按着往后拖", sel(0, 8, 0, 13), "rld f")
	tt.Release(charAt(t, d, 0, 13))

	// 双击按着的时候别处把字改短了：留着的那个词夹回文档里，不越界
	tt.PressButton(charAt(t, d, 1, 8), 0, 2)
	check("双击第 1 行的 line", sel(1, 7, 1, 11), "line")
	b.Edit(text.Edit{Start: 0, End: b.Len(), Text: "ab\ncd"})
	tt.Frame()
	tt.MoveTo(charAt(t, d, 0, 1))
	if a, z := d.sel.span(); a != (pos{0, 1}) || z != (pos{1, 2}) {
		t.Errorf("双击按着时文档变短了再拖：选的是 %+v，应是 0:1 到 1:2（文档只有 ab、cd 两行）", d.sel)
	}
	tt.ReleaseButton(charAt(t, d, 0, 1), 0)
}

// 没指定怎么排的 Diff 看宽度：两边都放得下 autoCols 个字才并排；变窄、变宽、字变大时换，顶上那行还在顶上；指定了的不管多宽都不换。
func TestAutoLayout(t *testing.T) {
	var before, after []string
	for i := range 200 {
		s := "line " + strconv.Itoa(i)
		before = append(before, s)
		if i%10 == 5 {
			s += " changed"
		}
		after = append(after, s)
	}
	d := NewDiff()
	d.Collapse().SetFull(true)
	d.SetLayout(LayoutAuto)
	d.Set(1, func() ([]string, []string) { return before, after }, nil)
	th, w, size, placed := DefaultTheme(wui.LightTheme()), wui.NewSignal(float32(1200)), wui.NewSignal(float32(13)), 0
	tt := &tester{wui.NewTester(func() {
		wui.Column().Style(style.Dynamic(func() style.Attr { return style.Width(w.Get()) }), style.Height(300)).Children(func() {
			View(d, func() Style {
				return Style{Code: th, Font: wui.Font{Family: "monospace", Size: size.Get()}, Placed: func() { placed++ }}
			})
		})
	}, 1300, 300), d}
	tt.Frame()
	if d.Unified() || d.Narrow() {
		t.Fatal("1200 宽放得下两栏")
	}
	d.Viewport().ScrollToLine(100)
	d.Refresh()
	tt.Frame()
	top := func() float64 {
		t.Helper()
		line, ok := d.Viewport().TopLine()
		if !ok {
			t.Fatal("还没画过")
		}
		return line
	}
	if got := top(); got != 100 {
		t.Fatalf("顶上该是第 100 行，是 %v", got)
	}
	step := func(what string, unified bool) {
		t.Helper()
		placed = 0
		tt.Frame()
		tt.Frame()
		if d.Unified() != unified {
			t.Errorf("%s：一栏 = %v", what, d.Unified())
		}
		if got := top(); math.Abs(got-100) > 1 {
			t.Errorf("%s：顶上跑到了第 %v 行", what, got)
		}
		if placed == 0 {
			t.Errorf("%s：没告诉外面摆好了", what)
		}
	}
	w.Set(700)
	step("变窄", true)
	w.Set(1200)
	step("变宽", false)
	size.Set(24)
	step("字变大", true)
	size.Set(13)
	step("字变回来", false)
	d.SetLayout(LayoutSplit)
	w.Set(700)
	step("指定并排", false)
	if !d.Narrow() {
		t.Error("指定了并排，也该说得出放不下")
	}
}

// 还没摆过就跳到一处改动、一行，再摆进放不下两栏的宽度里：滚到的还是那里（跳的时候按并排记的是第几行，一栏时行多出来了）。
func TestJumpBeforeNarrow(t *testing.T) {
	var before, after []string
	for i := range 600 {
		s := "line " + strconv.Itoa(i)
		before = append(before, s)
		if i%10 >= 4 && i%10 <= 7 {
			s += " changed"
		}
		after = append(after, s)
	}
	th := DefaultTheme(wui.LightTheme())
	for _, wrap := range []bool{false, true} {
		for name, jump := range map[string]func(d *Diff){
			"改动": func(d *Diff) { d.HunkNav().GoTo(40) },
			"行":  func(d *Diff) { d.GoToLine(405) },
			"顶":  func(d *Diff) { d.Viewport().ScrollToLineFrac(402.5) },
		} {
			var got [2]float32
			for i, l := range []Layout{LayoutUnified, LayoutAuto} { // 一上来就是一栏的，和先当并排跳的，该停在一处
				d := NewDiff()
				d.Collapse().SetFull(true)
				d.SetLayout(l)
				d.Set(1, func() ([]string, []string) { return before, after }, nil)
				jump(d)
				tt := mounted(d, func() Style {
					return Style{Code: th, Font: wui.Font{Family: "monospace", Size: 13}, Wrap: wrap}
				}, 600, 400)
				tt.Frame()
				tt.Frame()
				if !d.Unified() {
					t.Fatal("600 宽该是一栏")
				}
				got[i] = d.ScrollY
			}
			if got[0] != got[1] || got[0] == 0 {
				t.Errorf("跳到%s（换行 %v）：滚到了 %v，应是 %v", name, wrap, got[1], got[0])
			}
		}
	}
}

// 换怎么排：折起来的还折着，删掉的一大段里看到哪就还在哪，来回换不会越挪越远。
func TestLayoutKeepsPlace(t *testing.T) {
	var before, after []string
	for i := range 600 {
		s := "line " + strconv.Itoa(i)
		before = append(before, s)
		if i >= 200 && i < 400 { // 删掉的一大段
			continue
		}
		if i%60 == 30 {
			s += " changed"
		}
		after = append(after, s)
	}
	th := DefaultTheme(wui.LightTheme())
	for _, wrap := range []bool{false, true} {
		d := NewDiff()
		d.SetLayout(LayoutSplit)
		d.Set(1, func() ([]string, []string) { return before, after }, nil)
		tt := mounted(d, func() Style {
			return Style{Code: th, Font: wui.Font{Family: "monospace", Size: 13}, Wrap: wrap}
		}, 1200, 300)
		tt.Frame()
		folds := func() (n int) {
			for _, r := range d.rows {
				if r.Kind == Fold {
					n++
				}
			}
			return n
		}
		top := func() (Row, float32) {
			v := d.ScrollY / d.lh
			i := d.wrap.rowIndex(int(v))
			return d.rows[i], v - float32(d.wrap.top(i))
		}
		same := func(a, b Row) bool {
			return a.Kind == Fold && b.Kind == Fold && a.Old == b.Old || a.Old >= 0 && a.Old == b.Old || a.Old < 0 && a.New == b.New
		}
		want, last := folds(), len(d.rows)-int(d.h/d.lh)-2
		if want == 0 {
			t.Fatal("没有折起来的，测不到")
		}
		for start := 1; start < last; start += 3 {
			d.SetLayout(LayoutSplit)
			d.ScrollY = (float32(start) + 0.5) * d.lh
			tt.Frame()
			r, frac := top()
			for _, l := range []Layout{LayoutUnified, LayoutSplit, LayoutUnified} {
				d.SetLayout(l)
				tt.Frame()
				if got, f := top(); !same(r, got) || math.Abs(float64(f-frac)) > 0.01 {
					t.Fatalf("换行 %v，顶上是 %+v 过 %v：换成 %v 以后是 %+v 过 %v", wrap, r, frac, l, got, f)
				}
				if n := folds(); n != want {
					t.Fatalf("换行 %v，顶上是 %+v：换成 %v 以后折着 %d 段，原来 %d 段", wrap, r, l, n, want)
				}
			}
		}
	}
}

// 按着 ⌘K 等第二个键，等过了头：告诉外面（状态栏写着“等第二个键”），不等下一个输入。
func TestChordTimeoutTells(t *testing.T) {
	d, b, told := NewEditor(), text.NewBuffer("one\ntwo\n"), 0
	th := DefaultTheme(wui.LightTheme())
	tt := mounted(d, func() Style {
		d.SetBuffer(b, nil)
		return Style{Code: th, Font: wui.Font{Family: "monospace", Size: 13}, Buf: b, Changed: func() { told++ }}
	}, 600, 400)
	tt.Frame()
	tt.ClickAt(charAt(t, d, 0, 1))
	tt.Key(wui.Cmd, wui.KeyK)
	if d.Chord().Key == 0 {
		t.Fatal("没在等第二个键")
	}
	told = 0
	tt.Advance(ChordWait + time.Second)
	tt.Tester.Frame()
	if d.Chord().Key != 0 || told == 0 {
		t.Errorf("等过了头：还在等 %v，说了 %d 声", d.Chord().Key != 0, told)
	}
}
