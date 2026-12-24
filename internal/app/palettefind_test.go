package app

import (
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/text"
)

// peekView 记下编辑器被叫去预看过什么。
type peekView struct {
	stubEdView
	log *[]string
}

func (v peekView) Peek(line int) { *v.log = append(*v.log, "看 "+lineText(docs.Jump{Line: line})) }
func (v peekView) PeekEnd(back bool) {
	*v.log = append(*v.log, map[bool]string{true: "回去", false: "留下"}[back])
}

// 每种找法都认得出来，命令也都在；">git " 这种比 ">" 长的认长的。
func TestFinders(t *testing.T) {
	for _, f := range finders() {
		if f.cmd != "" && Find(f.cmd) == nil {
			t.Errorf("没有命令 %s", f.cmd)
		}
		if got, rest := finderOf(f.prefix + " x "); got.prefix != f.prefix || rest != "x" || got.items == nil {
			t.Errorf("%q 认成了 %q，后面是 %q", f.prefix+" x ", got.prefix, rest)
		}
	}
	for q, want := range map[string]string{"a.go:12": "", "a.go@x": "", ">gitk": ">", ">  git x": ">git ", "": "", "?": "?", "?git": "?"} {
		if got, _ := finderOf(q); got.prefix != want {
			t.Errorf("%q 认成了 %q，应为 %q", q, got.prefix, want)
		}
	}
}

// "?" 列出全部找法，每种一行，写着快捷键；后面的字中英文都能筛，回车换过去、接着敲；⌘P 从这里回到找文件。
func TestPaletteHelp(t *testing.T) {
	a, _ := newTestApp(t, testutil.Workspace(t, testutil.NewRepo(t, "one").Root))
	t.Cleanup(a.Close)
	pal, p := a.Palette(), &a.Ws.Palette
	ask := func(q string) []string {
		pal.OpenPalette(q)
		pal.UpdatePalette()
		return itemTexts(p.Items)
	}
	got := ask("？")
	if len(got) != len(finders())-1 || got[0] != "名字 文件和命令一起找" || p.Items[0].Keys != "⌘P" || p.Sel != 0 || p.Note != "" {
		t.Fatalf("? 列的：%q 选中 %d，快捷键 %q", got, p.Sel, p.Items[0].Keys)
	}
	for q, want := range map[string]string{"?git": ">git 运行 git 命令", "?符号": "名字@ 那个文件里的符号", "?snippet": ">snip 插入代码片段", "?#": "# 仓库里的符号"} {
		if got := ask(q); len(got) == 0 || got[0] != want {
			t.Errorf("%s：%q，第一个应为 %q", q, got, want)
		}
	}
	if got := ask("?zzqx"); len(got) != 0 || p.Note != "没有这种找法" {
		t.Errorf("?zzqx：%q %q", got, p.Note)
	}
	ask("?git")
	pal.AcceptPalette(0)
	if !p.Open || p.Text != ">git " {
		t.Errorf("回车该换到 >git ：open=%v %q", p.Open, p.Text)
	}
	ask("?")
	pal.FindWith("")
	if !p.Open || p.Text != "" {
		t.Errorf("? 里按 ⌘P 该回到找文件：open=%v %q", p.Open, p.Text)
	}
}

// 面板开着时的键：再按一次同一种找法往下走一行，别种找法换过去；⌃N ⌃P 是一行，PageDown PageUp 是一屏、到头就停；
// 改名借着面板问时换找法的键不管用。
func TestPaletteKey(t *testing.T) {
	a, _ := newTestApp(t, testutil.Workspace(t, testutil.NewRepo(t, "one").Root))
	t.Cleanup(a.Close)
	pal, p := a.Palette(), &a.Ws.Palette
	press := func(mods ui.Modifiers, key ui.Key) {
		t.Helper()
		if !pal.PaletteKey(mods, key, 12) {
			t.Errorf("没接 %v+%v", mods, key)
		}
		pal.UpdatePalette()
	}
	want := func(text string, sel int) {
		t.Helper()
		if !p.Open || p.Text != text || p.Sel != sel {
			t.Errorf("open=%v %q 选中 %d，应为 %q %d", p.Open, p.Text, p.Sel, text, sel)
		}
	}
	a.Exec("palette.commands")
	pal.UpdatePalette()
	n := len(p.Items)
	if n < 40 {
		t.Fatalf("命令只有 %d 个", n)
	}
	want(">", 0)
	press(ui.Shift|ui.Cmd, ui.KeyP)
	want(">", 1)
	press(ui.Ctrl, ui.KeyN)
	want(">", 2)
	press(ui.Ctrl, ui.KeyP)
	press(ui.Ctrl, ui.KeyP)
	press(ui.Ctrl, ui.KeyP)
	want(">", n-1) // 一行一行走是绕的
	press(0, ui.KeyPageDown)
	want(">", n-1)
	press(0, ui.KeyDown)
	press(0, ui.KeyPageDown)
	want(">", 11)
	press(0, ui.KeyPageDown)
	want(">", 22)
	press(0, ui.KeyPageUp)
	press(0, ui.KeyPageUp)
	press(0, ui.KeyPageUp)
	want(">", 0)

	press(ui.Cmd, ui.KeyT)
	if want("#", p.Sel); p.moved {
		t.Error("换了找法，选中要重来")
	}
	press(ui.Cmd, ui.KeyP)
	if p.Text != "" {
		t.Errorf("⌘P 没换回快速打开：%q", p.Text)
	}
	press(ui.Ctrl, ui.KeyG) // 没有打开的文件：接了，不做什么
	if p.Text != "" {
		t.Errorf("没有文件时 ⌃G 不该换：%q", p.Text)
	}
	for _, k := range []struct {
		m ui.Modifiers
		k ui.Key
	}{{0, ui.KeyLeft}, {ui.Cmd, ui.KeyA}, {ui.Shift, ui.KeyDown}, {0, ui.KeyHome}} {
		if pal.PaletteKey(k.m, k.k, 12) {
			t.Errorf("%v+%v 该留给输入框", k.m, k.k)
		}
	}

	p.ask, p.Text = paletteAsk{mode: PaletteRename}, "helper"
	if !pal.PaletteKey(ui.Cmd, ui.KeyP, 12) || p.Text != "helper" || p.Mode() != PaletteRename {
		t.Errorf("改名时 ⌘P 把打着的字弄没了：%q", p.Text)
	}
	p.ask = paletteAsk{}
}

// 输行号、挑符号时编辑器跟着滚；换了找法、关掉就回去，回车留在那里。说明里写着回车、Esc 各是什么。
func TestPalettePeek(t *testing.T) {
	one := testutil.NewRepo(t, "one")
	src := "package a\n\nfunc A() {\n}\n\nfunc B() {\n}\n\nfunc C() {\n}\n"
	one.Write("a.go", src)
	one.Commit("初始")
	a, wait := newTestApp(t, testutil.Workspace(t, one.Root))
	t.Cleanup(a.Close)
	a.Ed().OpenFile(a.Ws.Repos[0], "a.go", true)
	d := a.Ed().CurrentDoc()
	wait("读 a.go", func() bool { return d.Buf != nil })
	var log []string
	d.SetEditorView(peekView{stubEdView{first: 0, last: 9}, &log})
	d.GoTo(text.Pos{Line: 6}) // 在 B 里
	pal, p := a.Palette(), &a.Ws.Palette
	did := func(what string, want ...string) {
		t.Helper()
		if !slices.Equal(log, want) {
			t.Errorf("%s：%q，应为 %q", what, log, want)
		}
		log = nil
	}
	typed := func(q string) { p.Text = q; pal.UpdatePalette() }

	a.Exec("edit.goToLine")
	pal.UpdatePalette()
	did("刚打开")
	typed(":3")
	if did(":3", "看 第 3 行"); p.Note != "第 3 行 · 回车留在这里，Esc 回到第 7 行" {
		t.Errorf("说明 %q", p.Note)
	}
	d.GoTo(text.Pos{Line: 6})
	d.SetEditorView(peekView{stubEdView{first: 8, last: 9}, &log}) // 滚过去了，光标不在眼前：记着的还是原来的
	typed(":4")
	if did(":4", "看 第 4 行"); p.Note != "第 4 行 · 回车留在这里，Esc 回到第 7 行" {
		t.Errorf("说明 %q", p.Note)
	}
	pal.UpdatePalette()
	did("没变不再滚")
	typed(":")
	did("删掉行号", "回去")
	typed(":7")
	if did(":7", "看 第 7 行"); p.Note != "第 7 行 · 回车留在这里，Esc 回到原处" {
		t.Errorf("光标不在眼前时的说明 %q", p.Note)
	}
	pal.ClosePalette()
	did("Esc", "回去")
	if c, _ := d.Cursor(); c.Line != 6 || a.Ed().CanBack() {
		t.Errorf("预看动了光标 %+v 或 ‹ ›", c)
	}

	a.Exec("editor.symbol")
	pal.UpdatePalette()
	if got := itemTexts(p.Items); !slices.Equal(got, []string{"A", "B", "C"}) || p.Sel != 1 {
		t.Fatalf("@ 该先选着光标所在的 B：%v 选中 %d", got, p.Sel)
	}
	did("@ 刚打开")
	pal.MovePalette(1)
	pal.UpdatePalette()
	did("往下", "看 第 9 行")
	typed("@a")
	did("敲名字", "看 第 3 行")
	pal.AcceptPalette(0)
	did("回车", "留下")
	if c, _ := d.Cursor(); c.Line != 2 {
		t.Errorf("光标在 %+v，应在第 3 行", c)
	}
	a.Ed().Back()
	if c, _ := d.Cursor(); c.Line != 6 {
		t.Errorf("‹ 该回到跳之前的第 7 行，在 %+v", c)
	}

	a.Exec("editor.symbol")
	typed("@c")
	pal.FindWith(">")
	pal.UpdatePalette()
	did("换了找法", "看 第 9 行", "回去")
}

// 找法的快捷键听设置里改过的，排在 ⌃P 这些固定的键前面。
func TestPaletteKeyCustom(t *testing.T) {
	a, _ := newTestApp(t, testutil.Workspace(t, testutil.NewRepo(t, "one").Root))
	t.Cleanup(a.Close)
	resetKeys(t)
	if errs := keymap().apply([]Keybinding{{Command: "palette.symbols", Key: "ctrl+p"}}); len(errs) > 0 {
		t.Fatal(errs)
	}
	a.Exec("palette.commands")
	a.Palette().UpdatePalette()
	if !a.Palette().PaletteKey(ui.Ctrl, ui.KeyP, 12) || a.Ws.Palette.Text != "#" {
		t.Errorf("⌃P 改给了找符号，输入是 %q", a.Ws.Palette.Text)
	}
	if a.Palette().PaletteKey(ui.Cmd, ui.KeyT, 12) {
		t.Error("⌘T 已经不是找符号了")
	}
}
