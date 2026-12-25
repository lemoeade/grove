package ui

import (
	"slices"
	"time"

	"github.com/egoist/mygo/transfer"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/ged"
)

// 别的应用拖文字到编辑器上：松手落在指针那里，拖在上面时那里画着光标。mygo 只在进来和离开（松手）时说一声，
// 不带指针在哪，拖着的这会儿隔一小会儿自己问一次系统（Window.PointerAt）。

// dropPoll 是拖着文字停在编辑器上时隔多久看一次指针在哪。
const dropPoll = 33 * time.Millisecond

// takeDrops 让 el（g 的元素）接别的应用拖来的东西；pointer 是指针现在在窗口里的哪，drop 是松手，put 把文字放在那里，放不了返回 false。
func takeDrops(el wui.Element, g *ged.Diff, pointer func() (wui.Point, bool), drop func(d transfer.Drop, put func(text string) bool)) {
	c, stop := wui.Current(), func() {}
	var follow func()
	follow = func() {
		if at, ok := pointer(); ok {
			g.HoverText(at)
			stop = c.After(dropPoll, follow)
		}
	}
	wui.OnCleanup(func() { stop() })
	put := func(text string) bool {
		at, ok := pointer()
		return ok && g.DropText(at, text)
	}
	el.OnDataDrop(app.DataDrop, act1(func(d transfer.Drop) { drop(d, put) })).
		OnDataDragOver(func(offer transfer.Offer, over bool) {
			stop()
			stop = func() {}
			if !over {
				g.HoverEnd()
			} else if !slices.Contains(offer.Formats, transfer.FileList) { // 文件是打开，不往里插
				follow()
			}
		})
}
