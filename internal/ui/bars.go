package ui

import (
	"github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/i18n"
)

// 横在面板里的一条（标签内容上面的提示、冲突、重构、进行中的合并、选中几行……）只有一种样子：
// 至少 noticeH 高、左右留 barPadX，底色和图标的颜色只看它说的是哪种事（barTone）。

// barTone 是一条说的是哪种事。
type barTone uint8

const (
	barNote  barTone = iota // 说明：只读、快照、怎么用
	barAlert                // 要处理：磁盘上变了要选一边、合并或变基停在半路、有冲突要解决
	barBad                  // 出错了，或做不成
)

const (
	noticeH = stripHeight
	barPadX = sideTextX
	barGap  = 8
)

// fill 是这一条的底：说明是灰的（gray），要处理是琥珀的淡底（alertTint），出错是红的淡淡一层。
func (b barTone) fill(t *wui.Theme) style.Color {
	switch b {
	case barAlert:
		return alertTint(t)
	case barBad:
		return changeLine(t, t.Danger)
	}
	return gray(t, grayRow)
}

// ink 是这一条的图标的颜色：琥珀不当字色，要处理的图标和字一样是正文色。
func (b barTone) ink(t *wui.Theme) style.Color {
	switch b {
	case barAlert:
		return t.Text
	case barBad:
		return t.Danger
	}
	return t.TextMuted
}

// text 是这一条的字的颜色：说明用次级色，要人看见的两种用正文色。
func (b barTone) text(t *wui.Theme) style.Color {
	if b == barNote {
		return t.TextMuted
	}
	return t.Text
}

// barLook 是一条的底、线、留白和间隔；放在内容上面的线在下边，under 为真（放在内容底下）时线在上边。
func barLook(tone barTone, under bool) style.Attr {
	t := theme()
	line := style.BorderWidth(0, 0, 1, 0)
	if under {
		line = style.BorderWidth(1, 0, 0, 0)
	}
	return style.Of(style.MinHeight(noticeH), style.Padding(2, barPadX), style.Gap(barGap), style.Align(style.Center), style.NoShrink(true),
		style.Background(tone.fill(t)), style.BorderColor(t.Border), line)
}

// noticeBar 是最常见的那种：图标、一行放不下就截断的话（提示是整句）、右边的动作 right（可以没有）。
func noticeBar[V wui.StringValue](tone barTone, ic *wui.SVG, msg V, right func()) {
	noticeRow(tone, false, ic, msg, right)
}

// noticeUnder 是放在内容底下的 noticeBar。
func noticeUnder[V wui.StringValue](tone barTone, ic *wui.SVG, msg V, right func()) {
	noticeRow(tone, true, ic, msg, right)
}

func noticeRow[V wui.StringValue](tone barTone, under bool, ic *wui.SVG, msg V, right func()) {
	t := theme()
	wui.Row().Style(barLook(tone, under)).Children(func() {
		wui.Icon(ic).Style(style.FontSize(iconRow), style.TextColor(tone.ink(t)), style.NoShrink(true))
		wui.Text(msg).Style(style.FontSize(noteFont), style.TextColor(tone.text(t)), oneLine(), style.Grow(1)).Tooltip(msg)
		if right != nil {
			right()
		}
	})
}

// barItem 是一条里的一个动作，放不下时收进"更多"。
type barItem struct {
	show  func() bool    // 现在有没有它，nil 是一直有
	width func() float32 // 画出来多宽
	fold  int            // 大的先收
	draw  func()         // 画在条上
	item  func(m menu)   // "更多"里的那一项
}

// barItems 建一排动作，avail 是留给它们的宽度（0 是还不知道，全画），gap 是这一排的间隔。放不下时按 fold 从大到小
// 一个个收进"更多"；哪几个在、哪几个收着变了才重做。
func barItems(avail func() float32, gap float32, items []barItem) {
	type key struct{ shown, folded uint32 } // 第 i 位是第 i 个
	remake(func() key {
		var k key
		var used float32
		for i, v := range items {
			if v.show == nil || v.show() {
				k.shown |= 1 << i
				used += v.width() + gap
			}
		}
		room := avail()
		if room <= 0 {
			return k
		}
		for used-gap > room {
			next := -1
			for i, v := range items {
				if k.shown&^k.folded&(1<<i) != 0 && (next < 0 || v.fold > items[next].fold) {
					next = i
				}
			}
			if next < 0 {
				break
			}
			if k.folded == 0 {
				used += smallToolSize + gap // "更多"自己
			}
			k.folded |= 1 << next
			used -= items[next].width() + gap
		}
		return k
	}, func(k key) {
		var more []barItem
		for i, v := range items {
			switch {
			case k.folded&(1<<i) != 0:
				more = append(more, v)
			case k.shown&(1<<i) != 0:
				v.draw()
			}
		}
		if len(more) > 0 {
			menuButton(squareButton(iconMore, i18n.T("更多"), i18n.T("更多"), smallToolSize, iconRow, nil, func() {}), func(m menu) {
				for _, v := range more {
					v.item(m)
				}
			})
		}
	})
}
