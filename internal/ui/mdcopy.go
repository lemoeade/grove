package ui

import (
	"github.com/egoist/mygo/transfer"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/gmd"
)

// 大文件的预览里复制（gmd.Pieces）。选区由列表管，列表只排看得见的几段：
//
//   - ⌘A、⇧⌘↓ 只到得了排着的最后一个字，复制时把没排着的补上；
//   - 选中的字滚出去就没了，选区跟着没：⌘A 以后滚一滚再 ⌘C，靠 all 记着要的是整篇。
type mdCopy struct {
	all  bool // 全选了，还没再点过、没按 ⇧ 改过
	menu bool // 右键菜单刚打开：接下来选到了头尾就是菜单里的"全选"，它不经过按键
}

// pieces 是画着的这篇的各段。
func (m *mdPane) pieces() gmd.Pieces {
	v := m.v
	chunks := v.chunks.Peek()
	prep := v.prep
	return gmd.Pieces{
		N:    len(chunks),
		View: func(i int) gmd.Blocks { return chunks[i].blocks },
		Source: func(i int) string {
			at, to := chunks[i].at.Peek(), chunks[i].end.Peek()
			if to < 0 {
				to = len(prep.Src)
			}
			return prep.Restore(prep.Src[at:to])
		},
		Defs:  prep.WithDefs,
		Whole: func() string { return prep.Restore(prep.Src) },
	}
}

// copying 让 list 复制整篇：⌘C 有文字、HTML 和 Markdown，⇧⌘C 和右键"复制为 Markdown"只要 Markdown，什么都没选是整篇。
// 和不分段的（gmd 的 view）一样。返回的 list 已经能选字。
func (m *mdPane) copying(list wui.Element) wui.Element {
	c := &m.copy
	markdown := func() { m.h.c.Clipboard().SetData(m.pieces().Markdown(list.SelectedTexts(), c.all)) }
	// 这两个要在 Selectable 前面给：选区不认的键、自己的菜单才留着
	list.OnKey(func(k wui.KeyEvent) bool {
		switch {
		case k.Mods == wui.Cmd|wui.Shift && k.Key == wui.KeyC:
			markdown()
		case k.Mods == wui.Cmd && k.Key == wui.KeyC && c.all: // 选中的字滚出去了，选区不认这个键
			m.h.c.Clipboard().SetData(m.pieces().Data(nil, true))
		default:
			return false
		}
		return true
	})
	list.ContextMenu(func(wm *wui.Menu) {
		c.menu = true
		m.menuTop(wm)
		wm.EditItems()
		wm.Item(m.strings.CopyAsMarkdown).Shortcut(wui.Cmd|wui.Shift, wui.KeyC).OnClick(markdown)
	})
	list.Selectable().CopyData(func(parts []wui.SelectedText) transfer.Data { return m.pieces().Data(parts, c.all) })
	wui.Watch(func() bool { return len(list.SelectedTexts()) > 1 }, func(some, _ bool) {
		if some && c.menu && m.pieces().All(list.SelectedTexts()) {
			c.all = true
		}
	})
	return list
}

// seen 看着预览 el 收到的按键和按下（track）：什么时候是全选，什么时候不是了。
func (c *mdCopy) seen(el wui.Element, ev wui.InputEvent) {
	switch {
	case ev.Kind == wui.InputPointerDown:
		c.menu = false
		if ev.Button == 0 || len(el.SelectedTexts()) == 0 {
			c.all = false
		}
	case ev.Kind == wui.InputCommand && ev.Text == "selectAll",
		ev.Kind == wui.InputKeyDown && ev.Mods == wui.Cmd && ev.Key == wui.KeyA:
		c.all = true
	case ev.Kind == wui.InputKeyDown && ev.Mods&wui.Shift != 0:
		switch ev.Key {
		case wui.KeyUp, wui.KeyDown, wui.KeyLeft, wui.KeyRight, wui.KeyHome, wui.KeyEnd:
			c.all = false
		}
	}
}
