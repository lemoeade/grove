package ui

import (
	s "github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"
)

// 界面的颜色只说两件事：代码怎么变了、哪里停住了要处理。整张表在这里：
//   - 要处理（合并或变基停住、有冲突、磁盘上的文件变了要选一边）：琥珀色，只画成带字的实心块（alertBlock）
//     和横条的淡底（barAlert），不单独当字色，也没有小圆点——红绿色盲分不清琥珀的字和红的字；
//   - 改过、改名：蓝（modifiedColor）；新增、没跟踪：绿（Success）；删除、出错：红（Danger）。文件名、行号旁的标记、
//     缩略图和滚动条上的标记、Diff、就地看改动、冲突都是这三种，淡底也从它们算（changeLine、changeWord）；
//   - 别的（分支、路径、时间、个数、可合并、做完了）：次级的灰。搜索命中是灰底加粗（gray）。
//
// 主题的 Warning 不用：它也是黄的，用了就又多一种“要看一眼的黄”。TestAmberOnlyAlerts 扫源码守着这两条。
// 编辑器里的语法色和诊断的波浪线是代码的配色（codetheme.go 的 fullCodeTheme），不归这张表管。

// alertFill 是要处理的实心块的琥珀底，alertInk 是它上面的字（浅色 7.0:1、深色 8.4:1）。
func alertFill(t *wui.Theme) s.Color { return pick(t, s.Hex("#E8950C"), s.Hex("#F2A93B")) }

var alertInk = s.Hex("#2A1A00")

// alertTint 是要处理的横条的底：琥珀的 16% 盖在面板上，上面是正文色的字。
func alertTint(t *wui.Theme) s.Color { return pick(t, s.Hex("#F3E6D1"), s.Hex("#3D3323")) }

// modifiedColor 是“改过”的蓝：M、R、C 的字母和文件名、有改动的目录的圆点。
func modifiedColor(t *wui.Theme) s.Color { return pick(t, s.Hex("#1F5FA8"), s.Hex("#7DB0E8")) }

// dangerFill 是危险按钮的红底，上面是白字：深色主题的 Danger 是当字用的浅红，垫在白字底下只有 2.5:1。
func dangerFill(t *wui.Theme) s.Color { return pick(t, s.Hex("#B3261E"), s.Hex("#C0352B")) }

// dangerFace 是危险按钮的四种颜色：底、悬停、按下、字。
func dangerFace(t *wui.Theme) (base, hover, press, fg s.Color) {
	black, red := s.Hex("#000000"), dangerFill(t)
	return red, red.Mix(black, 0.1), red.Mix(black, 0.18), s.Hex("#ffffff")
}

// changeLine 是改了的那几行的底：变更色 c（Success、Danger、modifiedColor，冲突里共同祖先那段是次级的灰）淡淡一层，
// 三种颜色一样重。changeWord 是行里改了的字，叠在行底上。
func changeLine(t *wui.Theme, c s.Color) s.Color { return c.Alpha(pick[float32](t, 0.12, 0.14)) }
func changeWord(t *wui.Theme, c s.Color) s.Color { return c.Alpha(pick[float32](t, 0.18, 0.24)) }

// markTint 是垫在一个带颜色的图标、字母、小标签底下的同色淡底（对话框的图标块、变更的状态字母、提交图的分支标签）。
func markTint(t *wui.Theme, c s.Color) s.Color { return c.Alpha(pick[float32](t, 0.12, 0.16)) }

// applyTones 把主题的绿和红换成这张表的：在选中行的灰底上当字也有 4.5:1。
func applyTones(t *wui.Theme) {
	t.Success, t.Danger = pick(t, s.Hex("#146B34"), s.Hex("#5DBB7B")), pick(t, s.Hex("#B3261E"), s.Hex("#F5857B"))
}

// alertBlock 是要处理的实心块：琥珀底、深褐的字。写着是什么（“合并中”“2 个冲突”）。
func alertBlock[V wui.StringValue](text V) wui.Element {
	return wui.Box().Style(s.Padding(2, 4), s.Radius(tinyRadius), s.NoShrink(true), s.Background(alertFill(theme())), s.TextColor(alertInk)).Children(func() {
		wui.Text(text).Style(s.FontSize(capFont), s.FontWeight(600), s.SingleLine(true))
	})
}
