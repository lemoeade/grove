package ui

import (
	"github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"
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
	return style.Of(style.MinHeight(noticeH), style.Padding(2, barPadX), style.Gap(8), style.Align(style.Center), style.NoShrink(true),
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
