package ui

import (
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/i18n"
)

// 预览的右键菜单：最上面是按着的地方的（menuTop），下面是选中文字的复制、全选（gmd 的，大文件的在 mdcopy.go）。

// mdPics 是画出来的图片和它们的地址：右键菜单看按着哪一张。滚出去、收掉的自己拿走。
type mdPics map[wui.Element]string

// keepPic 记下画出来的一张图（gmd.Options.OnImage）。
func (m *mdPane) keepPic(el wui.Element, u string) {
	if m.pics == nil {
		m.pics = mdPics{}
	}
	m.pics[el] = u
	wui.OnCleanup(func() { delete(m.pics, el) })
}

// at 是画在窗口的 p 那里的图片。
func (ps mdPics) at(p wui.Point) (string, bool) {
	for el, u := range ps {
		if r := el.Bounds(); el.Valid() && p.X >= r.X && p.X < r.X+r.W && p.Y >= r.Y && p.Y < r.Y+r.H {
			return u, true
		}
	}
	return "", false
}

// menuTop 是右键菜单最上面的几项：按在本地的图片上时"打开图片"（在标签里打开），然后是"转到这一行源码"，和双击一样。
func (m *mdPane) menuTop(wm *wui.Menu) {
	mn := &wuiMenu{m: wm, h: m.h}
	some := false
	if u, ok := m.pics.at(m.press); ok {
		if _, local := mdLinkRawPath(u); local {
			mn.Item(i18n.T("打开图片")).Do(func() { m.md.MarkdownLink(m.d, u) })
			some = true
		}
	}
	if m.sourceItem(mn) || some {
		wm.Separator()
	}
}

// sourceItem 往菜单里加"转到这一行源码"，按着的地方没有源码（空白的底下）就不加。
func (m *mdPane) sourceItem(mn *wuiMenu) bool {
	L, ok := m.sourceLine(m.press.Y)
	if ok {
		mn.Item(i18n.T("转到这一行源码")).Do(func() { m.ed.RevealSource(m.d, L) })
	}
	return ok
}
