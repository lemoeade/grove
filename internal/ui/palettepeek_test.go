package ui

import (
	"fmt"
	"strings"
	"testing"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/uitest"
)

// 面板开着时：⌘P 再按往下走，⇧⌘P、⌃G 换过去；输行号编辑器滚到面板底下标出来，Esc 回到原处，回车就留在那儿。
func TestPalettePeek(t *testing.T) {
	one := testutil.NewRepo(t, "one")
	var b strings.Builder
	b.WriteString("package a\n")
	for i := range 100 {
		fmt.Fprintf(&b, "\nfunc F%d() {\n}\n", i)
	}
	for _, f := range []string{"a.go", "b.go", "c.go"} {
		one.Write(f, b.String())
	}
	one.Commit("初始")
	a, tt, wait := newUI(t, testutil.Workspace(t, one.Root), "")
	r := uitest.Repos(a)[0]
	a.Tree().EnsureAllFiles()
	wait("文件列表", func() bool { return uitest.Files(r).Loaded })
	for _, f := range []string{"a.go", "b.go", "c.go"} {
		a.Ed().OpenFile(r, f, true)
		d := a.Ed().CurrentDoc()
		wait("读 "+f, func() bool { return uitest.Buf(d) != nil })
		tt.Frame()
	}
	key := func(m wui.Modifiers, k wui.Key) {
		tt.Key(m, k)
		tt.Frame()
		tt.Frame()
	}
	typed := func(s string) {
		tt.Type(s)
		tt.Frame()
		tt.Frame()
	}

	// ⌘P ⌘P 回车：上上个文件
	key(wui.Cmd, wui.KeyP)
	key(wui.Cmd, wui.KeyP)
	if uitest.PaletteSel(a) != 1 {
		t.Fatalf("第二次 ⌘P 该往下走一行，选中 %d", uitest.PaletteSel(a))
	}
	key(0, wui.KeyEnter)
	d := a.Ed().CurrentDoc()
	if uitest.Rel(d) != "a.go" {
		t.Fatalf("⌘P ⌘P 回车开了 %s，应为 a.go", uitest.Rel(d))
	}
	wait("画好", func() bool { tt.Frame(); return edViewOf(d).ed != nil && edViewOf(d).ed.RowHeight() > 0 })

	key(wui.Cmd, wui.KeyP)
	for _, c := range []struct {
		m    wui.Modifiers
		k    wui.Key
		text string
	}{{wui.Shift | wui.Cmd, wui.KeyP, ">"}, {wui.Cmd, wui.KeyT, "#"}, {wui.Ctrl, wui.KeyG, ":"}} {
		if key(c.m, c.k); uitest.PaletteText(a) != c.text {
			t.Errorf("%v+%v 没换过去：%q，应为 %q", c.m, c.k, uitest.PaletteText(a), c.text)
		}
	}

	g := edViewOf(d).ed
	from, cursor := g.ScrollY, g.Selection()
	if from != 0 {
		t.Fatalf("开头该在顶上：%v", from)
	}
	shown := func(what string, line int, last string) { // 第 line 行（从 1 数）露在面板下面；last 是面板最底下的字
		t.Helper()
		y := g.Bounds().Y + g.Viewport().LineTop(line-1)
		r, ok := tt.Find(last)
		if !ok || y < r.Y+r.H || y+g.RowHeight() > g.Bounds().Y+g.Bounds().H {
			t.Errorf("%s：第 %d 行在 %v，面板最底下的 %q 在 %+v（%v），编辑器 %+v", what, line, y, last, r, ok, g.Bounds())
		}
	}
	typed("200")
	const note = "第 200 行 · 回车留在这里，Esc 回到第 1 行"
	shown(":200", 200, note)
	if g.Selection() != cursor {
		t.Errorf("预看动了光标：%+v", g.Selection())
	}
	key(0, wui.KeyEscape)
	if uitest.PaletteOpen(a) || g.ScrollY != from {
		t.Errorf("Esc 该回到原处：open=%v 滚到 %v", uitest.PaletteOpen(a), g.ScrollY)
	}

	key(wui.Ctrl, wui.KeyG)
	typed("200")
	at := g.ScrollY
	key(0, wui.KeyEnter)
	if c, _ := d.Cursor(); uitest.PaletteOpen(a) || c.Line != 199 || g.ScrollY != at || at == 0 {
		t.Errorf("回车该留在那里：open=%v 光标 %+v，滚到 %v（预看时 %v）", uitest.PaletteOpen(a), c, g.ScrollY, at)
	}

	// @ 从光标所在的符号开始，往下挑，编辑器跟着
	key(wui.Ctrl|wui.Shift, wui.KeyO)
	items := uitest.PaletteItems(a)
	sel := uitest.PaletteSel(a)
	if len(items) != 100 || uitest.ItemText(items[sel]) != "F65" || g.ScrollY != at {
		t.Fatalf("@ 该先选着 F65、不滚：%d 项，选着 %d，滚到 %v；说明 %q", len(items), sel, g.ScrollY, uitest.PaletteNote(a))
	}
	mustText(t, tt, "F65")
	key(0, wui.KeyPageDown)
	key(0, wui.KeyPageDown)
	if uitest.PaletteSel(a) != sel+22 {
		t.Fatalf("PageDown 两次走到 %d，应为 %d", uitest.PaletteSel(a), sel+22)
	}
	shown("PageDown", 3+3*(sel+22), fmt.Sprintf("F%d", sel+22))
	key(0, wui.KeyEscape)
	if g.ScrollY != at {
		t.Errorf("Esc 该回到 %v，在 %v", at, g.ScrollY)
	}
}

// "?" 列出全部找法：每行怎么敲、找什么、快捷键；回车换过去，接着敲的字在它后面；读屏念得出这一行。
func TestPaletteHelp(t *testing.T) {
	one := testutil.NewRepo(t, "one")
	one.Write("a.txt", "a\n")
	one.Commit("初始")
	a, tt, _ := newUI(t, testutil.Workspace(t, one.Root), "")
	key := func(m wui.Modifiers, k wui.Key) {
		tt.Key(m, k)
		tt.Frame()
		tt.Frame()
	}
	key(wui.Cmd, wui.KeyP)
	tt.Type("？")
	tt.Frame()
	tt.Frame()
	items := uitest.PaletteItems(a)
	if len(items) < 10 || uitest.PaletteSel(a) != 0 {
		t.Fatalf("“？”列了 %d 种，选中 %d", len(items), uitest.PaletteSel(a))
	}
	for _, s := range []string{"名字:行", ">git", "命令和设置", "⇧⌘P", "文件和命令一起找", "仓库里的符号"} { // 单仓库的说法
		mustText(t, tt, s)
	}
	for range 3 {
		key(0, wui.KeyDown)
	}
	key(0, wui.KeyEnter)
	tt.Type("git")
	tt.Frame()
	if !uitest.PaletteOpen(a) || uitest.PaletteText(a) != ">git" {
		t.Errorf("在 > 那一行回车、再敲 git：open=%v %q", uitest.PaletteOpen(a), uitest.PaletteText(a))
	}
}
