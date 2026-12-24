package app

import (
	"strings"

	"github.com/egoist/mygo/ui"
)

// 这个文件是面板的几种找法，和面板开着时输入框里先接的键。

// finder 是一种找法：输入以 prefix 开头，cmd 是直接开到这一种的命令（它的快捷键在面板里也管用）。
type finder struct{ prefix, cmd string }

// finders 是全部找法；一个开头是另一个的开头时长的在前。
var finders = [...]finder{
	{">git ", "git.command"},
	{">term ", "term.newProfile"},
	{">snip ", "edit.insertSnippet"},
	{">restore ", "file.restoreFromHistory"},
	{">", "palette.commands"},
	{":", "edit.goToLine"},
	{"@", "editor.symbol"},
	{"#", "palette.symbols"},
	{"!", "task.run"},
	{"", "file.quickOpen"},
}

// finderOf 是输入 q（半角写的，query）用的是哪种找法的开头。
func finderOf(q string) string {
	for _, f := range finders {
		if strings.HasPrefix(q, f.prefix) {
			return f.prefix
		}
	}
	return ""
}

// FindWith 开面板用 prefix 那种找法（开面板的命令都走这里）。面板已经开着时换到那一种，输入重来；本来就是那一种就往下走一行：
// ⌘P ⌘P 回车是上上个文件。改名、代码操作正借着面板问的时候不换，不然打了一半的新名字就没了。
func (pa PaletteMod) FindWith(prefix string) {
	p := pa.st()
	switch {
	case !p.Open:
		pa.OpenPalette(prefix)
	case p.Mode() != PaletteNormal:
	case finderOf(p.query()) == prefix:
		pa.MovePalette(1)
	default:
		pa.OpenPalette(prefix)
	}
}

// PaletteKey 是面板开着时输入框先问它的键，返回接没接：↓ ↑（⌃N ⌃P）走一行，PageDown PageUp 走一屏（page 是一屏几行），
// ⌘回车、⌥回车在侧边打开，各种找法的快捷键换过去。窗口的快捷键这时被浮层挡着；有菜单栏时菜单先接到，走的也是 FindWith。
// 找法的键排在前面：在设置里改成了 ⌃P 的，听设置的。
func (pa PaletteMod) PaletteKey(mods ui.Modifiers, key ui.Key, page int) bool {
	if mods != 0 {
		for _, f := range finders {
			if c := Find(f.cmd); c.Key == key && c.Mods == mods {
				if pa.a.CanRun(c) {
					c.Run(pa.a)
				}
				return true
			}
		}
	}
	switch {
	case key == ui.KeyEnter && (mods == ui.Alt || mods == ui.Cmd):
		pa.AcceptPaletteSide(pa.st().Sel)
	case key == ui.KeyDown && mods == 0, key == ui.KeyN && mods == ui.Ctrl:
		pa.MovePalette(1)
	case key == ui.KeyUp && mods == 0, key == ui.KeyP && mods == ui.Ctrl:
		pa.MovePalette(-1)
	case key == ui.KeyPageDown && mods == 0:
		pa.pagePalette(page - 1) // 留一行接着看
	case key == ui.KeyPageUp && mods == 0:
		pa.pagePalette(1 - page)
	default:
		return false
	}
	return true
}

// pagePalette 把选中项上下移 d 项，到头就停。
func (pa PaletteMod) pagePalette(d int) {
	p := pa.st()
	if n := len(p.Items); n > 0 {
		p.Sel, p.moved = min(max(max(p.Sel, 0)+d, 0), n-1), true
		pa.a.Win().ListDo(ListPalette, ScrollIntoView, p.Sel)
	}
}
