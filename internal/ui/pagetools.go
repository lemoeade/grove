package ui

import (
	"slices"

	"github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/i18n"
)

// 侧栏每一页的按钮都在页签那一行的右边（VS Code 在视图的标题上，这里少占一行），一直画着；放不下的和不常用的收进"更多"。

// pageTool 是一页的一个按钮。
type pageTool struct {
	icon *wui.SVG
	name string        // 读屏念的，也是菜单里的字
	id   string        // 它的命令：快捷键照它写，没有命令的为空
	tip  func() string // 悬停时的说明，nil 是名字；都带上快捷键
	run  func()

	show func() bool // 现在有没有它，nil 是一直有
	off  func() bool // 按不了
	why  string      // 按不了的原因（中文原文），菜单里写
	on   func() bool // 是开关的：开着没有
	spin func() bool // 正在做：转圈
	rare bool        // 不常用，一直在"更多"里
}

// 页签那一行：四个页签占 pageTabsW，至少空 pageTabsGap，剩下的给按钮，一个 midToolSize 见方，隔 pageToolGap。
const (
	pageRowPad  = 4
	pageToolGap = 2
	pageTabsW   = 4*segIconW + 3*2
	pageTabsGap = 8 // 再近，第一个按钮就像又一个页签
)

// pageToolSlots 是侧栏宽 w 时放得下几个按钮，至少一个（"更多"）。
func pageToolSlots(w float32) int {
	return max(1, int((w-2*pageRowPad-pageTabsW-pageTabsGap+pageToolGap)/(midToolSize+pageToolGap)))
}

// pageToolBar 建当前那一页（mode）的按钮，w 是侧栏现在多宽。哪几个在、放得下几个变了才重做。
func pageToolBar(mode func() string, w func() float32, tools map[string][]pageTool) {
	type bar struct {
		mode  string
		shown uint32 // 第 i 位是第 i 个在不在
		slots int
	}
	remake(func() bar {
		b := bar{mode: mode(), slots: pageToolSlots(w())}
		for i, v := range tools[b.mode] {
			if v.show == nil || v.show() {
				b.shown |= 1 << i
			}
		}
		return b
	}, func(b bar) {
		var row, more []pageTool
		for i, v := range tools[b.mode] {
			switch {
			case b.shown&(1<<i) == 0:
			case v.rare:
				more = append(more, v)
			default:
				row = append(row, v)
			}
		}
		if len(row) > b.slots || len(more) > 0 && len(row) == b.slots { // 右边的先收
			more = append(slices.Clone(row[b.slots-1:]), more...)
			row = row[:b.slots-1]
		}
		wui.Row().Style(style.Gap(pageToolGap), style.Align(style.Center), style.NoShrink(true)).Children(func() {
			for _, v := range row {
				v.button()
			}
			if len(more) > 0 {
				moreTools(more)
			}
		})
	})
}

// button 是页签那一行上的一个按钮。
func (v pageTool) button() {
	draw := func() {
		tip := read(v.tipText)
		if v.on == nil {
			squareButton(v.icon, v.name, tip, midToolSize, iconTool, v.off, v.run)
			return
		}
		b := wui.Box().Style(style.Width(midToolSize), style.Height(midToolSize), look(func() style.Attr { return toolStyle(v.on()) })).Label(v.name).OnClick(v.run)
		tooltip(b, tip)
		b.Children(func() { wui.Icon(v.icon).Style(style.FontSize(iconTool)) })
	}
	if v.spin == nil {
		draw()
		return
	}
	when(v.spin, func() { spinnerIn(midToolSize, iconTool) }, draw)
}

// tipText 是悬停时的说明。
func (v pageTool) tipText() string {
	tip := v.name
	if v.tip != nil {
		tip = v.tip()
	}
	if v.id == "" {
		return tip
	}
	return app.Tip(tip, v.id)
}

// moreTools 是"更多"：里面有正在做的时它转圈，点开还是菜单。
func moreTools(tools []pageTool) {
	busy := read(func() bool {
		return slices.ContainsFunc(tools, func(v pageTool) bool { return v.spin != nil && v.spin() })
	})
	name := i18n.T("更多")
	b := wui.Box().Style(style.Width(midToolSize), style.Height(midToolSize), toolStyle(false)).Label(name).Children(func() {
		wui.Show(busy.Get, func() { spinner(iconTool) }, func() { wui.Icon(iconMore).Style(style.FontSize(iconTool)) })
	})
	tooltip(b, name)
	menuButton(b, func(m menu) {
		for _, v := range tools {
			why := emptyWhy(v.off != nil && v.off(), v.why)
			var it menuItem
			if v.id != "" {
				it = cmdItemAs(m, v.id, v.name, why)
			} else {
				it = m.Item(v.name).Why(why)
			}
			if v.on != nil {
				it.Checked(v.on())
			}
			it.Do(v.run)
		}
	})
}
