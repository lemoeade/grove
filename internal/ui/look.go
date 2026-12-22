package ui

import (
	"github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
)

// 这个文件是界面的颜色和侧栏的尺寸。照 VS Code 1.147 起的两个默认主题 Light 2026 / Dark 2026，是不透明的平面：
// 标题栏、侧栏、状态栏和右栏是 sideBg，编辑器组和终端是 editorBg，中间一道 lineColor 的线（比 2026 主题的那几档分得开一点），
// 没有圆角、阴影和缝。界面是中性的灰：列表的选中是灰的、有键盘的列表选中行左边一道墨色的竖条（accent.go）、
// 当前标签顶上是黑线（深色浅灰），命中只加粗；带颜色的只有代码怎么变了和哪里停住了要处理（tones.go）；
// 强调色默认是黑（#333333，深色中灰 #5C5C61），只用在按钮、开关和选中的文字上，选了「蓝」才是 VS Code 的 #0069CC / #297AA0。
// 代码的配色在 codetheme.go。

// 界面的三种面，一种颜色只有一个名字。
var (
	sideLight, sideDark     = style.Hex("#f5f5f7"), style.Hex("#1b1c1e")
	editorLight, editorDark = style.Hex("#ffffff"), app.EditorDark
	lineLight, lineDark     = style.Hex("#e0e0e4"), style.Hex("#303236")
)

// sideBg 是标题栏、侧栏、右栏、标签条、状态栏的底，窗口的底也是它。
func sideBg(t *wui.Theme) style.Color { return pick(t, sideLight, sideDark) }

// editorBg 是编辑器、Diff、预览、终端的底。
func editorBg(t *wui.Theme) style.Color { return pick(t, editorLight, editorDark) }

// lineColor 是它们之间、卡头底下、相邻标签之间的线。
func lineColor(t *wui.Theme) style.Color { return pick(t, lineLight, lineDark) }

// activeLine 是当前标签顶上、底栏当前标题底下、视图切换（活动栏）当前那个底下的线（tab.activeBorderTop、
// panelTitle.activeBorder、activityBarTop.activeBorder）：浅色是黑的，深色不照 2026 的 #3994BC（蓝），用正文色。
func activeLine(t *wui.Theme) style.Color {
	return pick(t, style.Hex("#000000"), t.Text)
}

// overlayBg 是浮层的底：menu.background（菜单）、quickInput.background（命令面板）、editorWidget / editorHoverWidget /
// editorSuggestWidget.background（对话框、悬停提示、补全）在 2026 主题里是同一个颜色。磨砂时盖的也是它（frost.go）。
func overlayBg(t *wui.Theme) style.Color { return pick(t, style.Hex("#fafafd"), style.Hex("#202122")) }

// tipLine 是提示框的边（widget.border）。
func tipLine(t *wui.Theme) style.Color { return pick(t, style.Hex("#e2e2e5"), style.Hex("#2a2b2c")) }

// guideColor 是文件树缩进参考线的颜色（VS Code 默认的 tree.indentGuidesStroke，2026 主题没改它）。
func guideColor(t *wui.Theme) style.Color {
	return pick(t, style.Hex("#a9a9a9"), style.Hex("#585858"))
}

// secondaryFill 是次要按钮（对话框的“取消”）的底和框：button.secondaryBackground / secondaryBorder，浅色 #EAEAEA，
// 深色透明（这里给对话框的底色）描 #333536。
func secondaryFill(t *wui.Theme) (bg, border style.Color) {
	return pick(t, style.Hex("#eaeaea"), overlayBg(t)), pick(t, style.Hex("#eaeaea"), style.Hex("#333536"))
}

// pick 是 t 的深浅对应的那个。
func pick[T any](t *wui.Theme, light, dark T) T {
	if t.Dark {
		return dark
	}
	return light
}

// applyLook 把主题的绿和红换成 tones.go 的，再换字色、线色和弹出层的底：
// 正文 #1E1E21（深色 #D2D2D5）、次要的字 #5E5E63（#A0A0A6，在选中行的灰底上也有 4.5:1），底和线照上面，
// 控件的面（mygo 的输入框、下拉框、步进器拿它垫底）是白（#1B1C1E），悬停、按下深一档。强调色另由 applyAccent 换。
func applyLook(t *wui.Theme) {
	applyTones(t)
	if t.Dark {
		t.Text, t.TextMuted = style.Hex("#d2d2d5"), style.Hex("#a0a0a6")
		t.Surface, t.SurfaceHover, t.SurfacePressed = sideDark, style.Hex("#323233"), style.Hex("#3c3d3e")
	} else {
		t.Text, t.TextMuted = style.Hex("#1e1e21"), style.Hex("#5e5e63")
		t.Surface, t.SurfaceHover, t.SurfacePressed = style.Hex("#ffffff"), style.Hex("#e3e3e5"), style.Hex("#d6d6d8")
	}
	t.Background, t.Border = editorBg(t), lineColor(t)
	t.ScrollbarStyle = scrollbarLook(t)
	// 提示和 toast 不是反色的黑块：照 VS Code 的 editorHoverWidget，浮层的浅底、正文色的字，再描 tipLine 的框（tipStyle）
	t.Inverse, t.InverseText = overlayBg(t), t.Text
}

// scrollbarLook 是滚动条，照 VS Code：方的、贴着两头、10 宽（列表和编辑器；Diff 自己的概览条 14 宽），
// 轨道透明，滑块是淡淡的灰：不照 2026 主题那块几乎不透的（#646464 的 75%），比 VS Code 以前的默认主题（Light+ / Dark+，40%）
// 还淡：#646464（深色 #797979）的 25%，悬停 40%、拖着 55%，盖在代码上底下的字看得清。
func scrollbarLook(t *wui.Theme) wui.ScrollbarStyle {
	s := wui.ScrollbarStyle{TrackWidth: 10, ThumbWidth: 10, Square: true, Flush: true, MinLength: 20}
	g := pick[uint8](t, 100, 121)
	s.Thumb, s.Hover, s.Active = style.RGBA(g, g, g, 0x40/255.0), style.RGBA(g, g, g, 0x66/255.0), style.RGBA(g, g, g, 0x8c/255.0)
	return s
}

// accentTint 是拿强调色叠淡底时用的颜色（编辑器里的选中、配对括号、查找命中，ged 文件标签里的当前项）：一般是强调色；
// 深色主题里强调色是灰的（默认的黑是中灰配白字）时，中灰叠在深底上几乎看不出，换成浅灰 #D4D4D4。
func accentTint(t *wui.Theme) style.Color {
	a := t.Accent
	if t.Dark && neutral(a) {
		return style.Hex("#d4d4d4")
	}
	return a
}

// accentInk 是当字、当图标、当细线用的强调色（HEAD 的胶囊和圆圈、开着的筛选开关、有键盘的输入框的边、拖放的落点……）。
// 深色主题里默认的黑是中灰，是给白字当底的，自己当字只有 2.6:1：换成正文色。
func accentInk(t *wui.Theme) style.Color {
	if t.Dark && neutral(t.Accent) {
		return t.Text
	}
	return t.Accent
}

// neutral 报颜色是不是灰的（三个分量差不过 12）。
func neutral(c style.Color) bool {
	hi, lo := max(c.R, c.G, c.B), min(c.R, c.G, c.B)
	return hi-lo <= 12
}

// 侧栏和右栏里一行的高，照 VS Code：文件树和源代码管理图都是 22。
const (
	treeRowH  = 22           // 侧栏里一行文件：文件树、打开的编辑器、Git 栏的变更和贮藏、搜索结果（吸顶层也按它对齐）
	sideHeadH = treeRowH + 4 // 侧栏里分组标题、工作树这种比文件行高一档的行：上下多 2，看得出是一段的头
	histRowH  = 22           // 右栏历史一个提交一行
)
