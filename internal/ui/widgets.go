package ui

import (
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/fonts"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/uikit"
	"github.com/lemoeade/grove/internal/workspace"
)

// 这个文件是各区域共用的小部件：图标按钮、开关按钮、胶囊、状态字母、居中的提示。

const (
	barHeight    = 38 // 标题栏：固定这么高，红绿灯按 TrafficLights 居中在里面
	headerHeight = 32 // 标签条、右栏和底栏的标题行
	statusHeight = 22 // 状态栏

	cardRadius = 8 // 卡片（编辑器组、底栏、右栏）的圆角
	rowRadius  = 5 // 侧栏、右栏列表里选中行的圆角
	ctlRadius  = 5 // 小控件的圆角：标签上关掉的 ×、面包屑、筛选开关、分段的一段、行里的小按钮和下拉、对话框里的小列表
	cardGap    = 6 // 卡片之间、卡片和侧栏 / 标题栏 / 状态栏 / 窗口右边之间露出材质的缝，也是拖着改大小的地方
	splitGap   = 4 // 同一张卡片里分出来的格（终端分屏）之间的缝

	defaultSidebarW = 280
	defaultRightW   = 320
	defaultBottomH  = 240
	defaultTermW    = 420
)

// 图标只有三档（参考 Claude 桌面端），各处的 Icon(...).FontSize 只能取这几个（TestIconSizes 扫源码）：
const (
	iconInline = 11 // 行内跟着字的小标：分支、作者、胶囊里的、下拉的 ▾
	iconRow    = 13 // 列表行、标签、卡片头和输入框里的图标，行里的小按钮
	iconTool   = 16 // 标题栏、卡片头、侧栏头的图标按钮，快速打开面板输入框前面那个（框里的字 14）
	iconEmpty  = 26 // 空着的区域中央那个大图标（message），不算一档
)

// 图标按钮的热区（见方的边长）。squareButton / iconActionSize 的大小、ButtonBase / ToggleBase 的 Size 只取这几个，
// 不写数字（TestButtonSizes 扫源码）。常用的是两档：标题栏、卡片头、侧栏头的 toolSize（图标 iconTool），
// 列表行里的 rowToolSize（图标 iconRow）。别的几档是排得紧、或者要和旁边的东西一样高的那几处专用的，新按钮先用这两档。
const (
	toolSize      = 28 // 标题栏、卡片头、侧栏头的图标按钮（toolButton / iconButton / toggleButton），图标 iconTool
	headToolSize  = 26 // 右栏历史头部的图标按钮和开关（头部一行 histHeadH 46）
	midToolSize   = 24 // Git 栏仓库段头的拉取 / 推送（syncButton 的高）；展开的提交里的按钮；工作树行上的审查 / 合并
	smallToolSize = 22 // 工作树一行、摘要行上的按钮（跳到终端、审查、移除、上一个 / 下一个）；筛选开关 filterToggle
	rowToolSize   = 20 // 列表行里的小按钮（rowButton、iconAction）
	closeSize     = 18 // 标签上关掉的 ×（编辑器标签、终端标签）
	tinyToolSize  = 16 // 跟着一行小字的按钮：状态栏批量进度后面的停止（图标 iconInline）
	segIconW      = 30 // segIconTabs 每段的宽（侧栏顶上的四个图标靠左一组）
)

// 字号（侧栏的 sideFont() / sideSub / sideMono / repoFont() 在 sidebar.go）。12、12.5 不写数字（TestVisualConsts 扫源码），按用途取：
const (
	barFont  = 12   // 标题栏（面包屑、快速打开）、卡片头标签、分段标签里的字，标签上的计数、终端标签的改名框
	noteFont = 12   // 面板、对话框、设置、关于、起始页里小一号的字：说明、提示、复选框、小标题、问题列表的一行
	bodyFont = 12.5 // 对话框、设置、关于、起始页、面板里列表行的标题和正文、输入框、下拉、按钮；标题栏上的工作区名
)

// 阴影配方：el.Style(shadowXxx())。
// 卡片和分段（贴着底的一层）最轻，浮条、提示、菜单、对话框一层比一层重。
func shadow(x, y, blur, spread float32, c style.Color) style.Attr {
	return style.Shadow(style.BoxShadow{X: x, Y: y, Blur: blur, Spread: spread, Color: c})
}

func shadowCard() style.Attr { // 卡片（浅色才加）
	return shadow(0, 1, 2, 0, style.RGBA(0, 0, 0, 0.06))
}

func shadowRaised() style.Attr { // 分段标签里选中的那段
	return shadow(0, 1, 2, 0, style.RGBA(0, 0, 0, 0.10))
}

func shadowLow() style.Attr { // 贴着内容的一层：编辑器的粘性滚动、文件树吸顶栈（浅色）、分屏格的 ×
	return shadow(0, 2, 6, 0, style.RGBA(0, 0, 0, 0.12))
}

func shadowTip() style.Attr { // 提示框（tipStyle）
	return shadow(0, 2, 8, 0, style.RGBA(0, 0, 0, 0.2))
}

func shadowFloat() style.Attr { // 浮在面板上的条和卡片：终端的查找条、退出条、编辑器里的速览
	return shadow(0, 4, 12, 0, style.RGBA(0, 0, 0, 0.18))
}

func shadowDialog() style.Attr { // 对话框、命令面板
	return shadow(0, 12, 32, 0, style.RGBA(0, 0, 0, 0.22))
}

// tipStyle 是提示框统一的样子：主题 Inverse 的底和字（Grove 风格是反色的，VS Code 风格是浮层的浅底加一道框）、圆角、
// 内边距、小一号的字、阴影。整个窗口的 Tooltip 都用它（root 里 SetTooltipStyle），自己摆的提示（tooltip）也是。
func tipStyle(t *wui.Theme) style.Attr {
	fill, text := t.Inverse, t.InverseText // 同 mygo 的 Theme.inverse
	if !fill.IsSet() {
		fill = t.Text
	}
	if !text.IsSet() {
		text = t.Background
	}
	a := style.Of(style.Padding(t.Space(1.25), t.Space(2)), style.Radius(t.Space(1.25)), style.Background(fill), style.TextColor(text),
		style.FontSize(t.FontSize-1), shadowTip(), style.MaxWidth(t.Space(80)))
	if vscode() { // VS Code 的悬停提示是浅底，靠一道细框和底下分开
		a = style.Of(a, style.BorderWidth(1), style.BorderColor(vsTipLine(t)))
	}
	return a
}

// raisedBg 是浮起来的一层的不透明底：浅色白，深色 #2C2C30（比卡片亮一档）。
func raisedBg(t *wui.Theme) style.Color {
	if t.Dark {
		return style.RGBA(44, 44, 48, 1)
	}
	return style.RGBA(255, 255, 255, 1)
}

// textNudge 是标题栏、标签条上的字底下多留的边距：字在行里居中时墨迹的中心比图标低 0.5–0.75 pt
// （TestTitleBarAlign 4 倍渲染量的），底下多留 1，整个往上挪 0.5，和图标、红绿灯一条中线。
const textNudge = 1

// trafficLightH 是红绿灯按钮的高（macOS 量的：启动日志里"标题栏：窗口按钮"的 Height − 2×Y）。
const trafficLightH = 14

// TrafficLights 是红绿灯在窗口里的位置（关闭按钮的左上角，mygo.WindowOptions.TrafficLightPosition）：
// 上下留一样多，按钮正好居中在 barHeight 高的标题栏里，和标题栏上的图标、文字一条中线。
var TrafficLights = mygo.Point{X: 12, Y: (barHeight - trafficLightH) / 2}

func mono() string { return fonts.Mono() }

// tipBelowY：元素上一帧的上沿比这高（离窗口顶不到标题栏加一个单行提示的高），提示就往下弹。
const tipBelowY = barHeight + 32

// tipGap 是 mygo 的提示离元素多远。
const tipGap = 6

// tooltip 是 el.Tooltip(s)，只是紧贴在标题栏下面的元素（侧栏的分段、标签条、右栏标题行）提示往下弹：
// mygo 的提示总在上面，那里只要还放得下就往上，会盖住标题栏上的红绿灯和按钮。样子和 Tooltip 一样。
func tooltip[V wui.StringValue](el wui.Element, s V) wui.Element {
	t := theme()
	wui.TooltipBase(el, s, func(tip wui.Element) {
		b := el.Bounds()
		if b.Y >= tipBelowY || b.Y < barHeight { // 标题栏上的：上面放不下，mygo 自己往下翻
			return // 里面没东西：照 SetTooltipStyle 的样子
		}
		txt := tipText(s)
		if txt == "" {
			return
		}
		tip.Style(tipStyle(t), style.Dynamic(func() style.Attr { // 摆在上面的整个挪到下面：自己的高、元素的高、两边的缝
			return style.Pose(style.Transform{Y: tip.Size().Get().Height + b.H + 2*tipGap})
		}))
		wui.Text(txt)
	})
	return el
}

// iconButton 是只有图标的方按钮（toolSize 见方）：平时只有次级色的图标，悬停一层淡底、图标变深，按下底再深一点。
// tip 也是它在辅助功能和测试里的名字。
func iconButton[V wui.StringValue](ic *wui.SVG, tip V, fn func()) wui.Element {
	return toolButton(ic, tip, nil, fn)
}

// toolButton 是可以禁用的图标按钮：disabled（nil 是从不）为真时变淡、点了没反应。
func toolButton[V wui.StringValue](ic *wui.SVG, tip V, disabled func() bool, fn func()) wui.Element {
	return squareButton(ic, tip, tip, toolSize, iconTool, disabled, fn)
}

// rowButton 是列表行里更小的图标按钮（rowToolSize 见方）：Git 栏分组标题上的暂存、贮藏上的"应用"之类。
// label 是名字（读屏念它、测试按它点），tip 是悬停时的说明（一般带上 git 命令）。
func rowButton[L, T wui.StringValue](ic *wui.SVG, label L, tip T, fn func()) wui.Element {
	return squareButton(ic, label, tip, rowToolSize, iconRow, nil, fn)
}

// squareButton 是图标按钮的本体：size 见方的热区，图标 iconSize（只取 iconInline / iconRow / iconTool）居中。
func squareButton[L, T wui.StringValue](ic *wui.SVG, label L, tip T, size, iconSize float32, disabled func() bool, fn func()) wui.Element {
	b := wui.Box().Style(style.Width(size), style.Height(size)).Label(label)
	tooltip(b, tip)
	if disabled == nil {
		b.Style(toolStyle(false))
	} else {
		off := read(disabled)
		b.Style(style.Dynamic(func() style.Attr {
			if off.Get() {
				return toolOff()
			}
			return toolStyle(false)
		})).AccessDisabled(off)
	}
	b.Children(func() { wui.Icon(ic).Style(style.FontSize(iconSize)) })
	return b.OnClick(func() {
		if disabled == nil || !disabled() {
			fn()
		}
	})
}

// toggleButton 是区域开关（侧栏 / 右栏 / 底栏）：开着的是一块浅底、图标是字色，关着的没有底、图标是次级色
// （Claude 桌面端的面板开关那样；不用强调色，标题栏上不会有一排蓝的）。
func toggleButton[V wui.StringValue](ic *wui.SVG, tip V, on func() bool, fn func()) wui.Element {
	b := wui.Box().Style(style.Width(toolSize), style.Height(toolSize), look(func() style.Attr { return toolStyle(on()) })).Label(tip).OnClick(fn)
	tooltip(b, tip)
	return b.Children(func() { wui.Icon(ic).Style(style.FontSize(iconTool)) })
}

// iconAction 是面板里的动作按钮（冲突条、进行中横幅、提交框、替换条、终端退出浮条……）：只有图标，rowToolSize 见方，
// 平时没有底、悬停一层淡底（toolStyle）。用 ButtonBase，能用 Tab 按到（squareButton 的 Box 不行）；label 是读屏名和
// 测试按它点的名字，和原来文字按钮上的字一样。why（nil 是总能点）不空时画灰、提示里写原因、点了没反应——不调 Disabled
// （那样 Tab 停不到它，读屏也就念不到原因）。fg 设了时图标平时用这个颜色（强调色、绿……）。
func iconAction[L wui.StringValue](ic *wui.SVG, label L, tip string, why func() string, fg style.Color, fn func()) wui.Element {
	return iconActionSize(rowToolSize, ic, label, tip, why, fg, fn)
}

// iconActionSize 是 iconAction，热区 size 见方（工作树行上的合并和旁边的审查一样 midToolSize）。
func iconActionSize[L wui.StringValue](size float32, ic *wui.SVG, label L, tip string, why func() string, fg style.Color, fn func()) wui.Element {
	if why == nil {
		why = func() string { return "" }
	}
	no := read(why)
	b := wui.ButtonBase().Style(style.Width(size), style.Height(size), style.Dynamic(func() style.Attr {
		switch {
		case no.Get() != "":
			return toolOff()
		case fg.IsSet() && fg != style.Transparent:
			return style.Of(toolStyle(false), style.TextColor(fg), style.Hover(style.TextColor(fg)))
		}
		return toolStyle(false)
	})).Label(label)
	tooltip(b, func() string {
		name := tipText(label)
		full := name
		if w := no.Get(); w != "" {
			full = withWhy(name, w)
		}
		if tip != "" && tip != name {
			full += "\n" + tip
		}
		return full
	})
	b.Children(func() { wui.Icon(ic).Style(style.FontSize(iconRow)) })
	return b.OnClick(func() {
		if why() == "" {
			fn()
		}
	})
}

// filterToggle 是筛选开关（历史的 所有分支 / 提交图，搜索的 Aa ab .* 和包含 / 排除）：smallToolSize 见方、没有边，
// 开着是强调色的浅底和强调色（面板开关 toggleButton 是浅底 + 字色，不动），关着是次级色、悬停一层淡底。
// 还是切换按钮（读屏念"开 / 关"）；fn 画里面（图标，或几个等宽字，颜色照这里的，不用自己设）。on 一般是 bound 的。
func filterToggle(on *wui.Signal[bool], label, tip string, fn func()) wui.Element {
	t := theme()
	b := wui.ToggleBase(on).Label(label).Style(style.Width(smallToolSize), style.Height(smallToolSize), style.Align(style.Center), style.Justify(style.Center),
		style.Radius(ctlRadius), style.NoShrink(true), style.Cursor(style.CursorPointer), style.TextColor(t.TextMuted),
		style.Hover(style.Background(toolFill(t, 0.06)), style.TextColor(t.Text)), style.Pressed(style.Background(toolFill(t, 0.12)), style.TextColor(t.Text)),
		style.Checked(style.Background(t.Accent.Alpha(0.14)), style.TextColor(t.Accent)))
	tooltip(b, tip)
	return b.Children(fn)
}

// linkButton 是横幅里的动作（重新读取、保留我的、换编码…、转成 UTF-8…）：没有边和底的正文色字（11.5、500），悬停一层淡的灰底
// （横幅本身的字是次级色，动作靠字色深、字重和悬停的底认出来）。返回按钮（OnClick，换编码… 接 menuButton）。
func linkButton(label, tip string) wui.Element {
	t := theme()
	return wui.ButtonBase().Label(label).Style(style.Padding(2, 6), style.Radius(4), style.Align(style.Center), style.NoShrink(true), style.Cursor(style.CursorPointer),
		style.Hover(style.Background(toolFill(t, 0.06))), style.Pressed(style.Background(toolFill(t, 0.12)))).Tooltip(tip).Children(func() {
		wui.Text(label).Style(style.FontSize(11.5), style.FontWeight(500), style.TextColor(t.Text), style.SingleLine(true))
	})
}

// toolStyle 是图标按钮统一的样子：图标居中、圆角 6、不被挤小，悬停 / 按下 / 开着时的底色（toolFill）。图标的颜色跟着按钮的
// 字色：开着、悬停、按下时是字色，平时次级色。按钮的大小由调用的人定，里面的图标别自己设颜色。
func toolStyle(on bool) style.Attr {
	t := theme()
	base, fg := float32(0), t.TextMuted
	if on {
		base, fg = 0.08, t.Text
	}
	a := style.Of(toolBox, style.Cursor(style.CursorPointer), style.TextColor(fg),
		style.Hover(style.Background(toolFill(t, base+0.06)), style.TextColor(t.Text)),
		style.Pressed(style.Background(toolFill(t, base+0.12)), style.TextColor(t.Text)))
	if on {
		a = style.Of(a, style.Background(toolFill(t, base)))
	}
	return a
}

// toolFill 是按钮的底色：浅色是黑色 a，深色是白色 a×4/3（悬停 a = 6%：浅色黑 6%、深色白 8%；开着的开关 8%，
// 按下 12%，开着再悬停 / 按下叠上去）。都是半透明，盖在底下的颜色上。
func toolFill(t *wui.Theme, a float32) style.Color {
	if t.Dark {
		return style.RGBA(255, 255, 255, a*4/3)
	}
	return style.RGBA(0, 0, 0, a)
}

// seg 是 segTabs 的一段：图标（可以没有）、文字和悬停在这一段上的说明（可以没有）。
type seg struct {
	icon  *wui.SVG
	label string
	tip   string
}

// segTabs 是等分的分段标签（侧栏的 文件 | 搜索 | Git、右栏的 当前仓库 | 所有仓库）：浅灰的槽里每段一样宽、
// 图标加文字居中，选中的一段是浮起来的底色。返回槽；换了一段就是 sel 变了。
func segTabs(sel *wui.Signal[int], segs ...seg) wui.Element { return segTabsOf(sel, false, segs) }

// segIconTabs 是只有图标的 segTabs（侧栏顶上的 文件 / 搜索 / Git / 大纲）：图标 iconTool，读屏念 label，悬停提示照旧。
func segIconTabs(sel *wui.Signal[int], segs ...seg) wui.Element { return segTabsOf(sel, true, segs) }

func segTabsOf(sel *wui.Signal[int], iconOnly bool, segs []seg) wui.Element {
	t := theme()
	p := wui.SegmentedBase(sel)
	flat := iconOnly && vscode() // VS Code 风格的视图切换照它放在顶上的活动栏：没有胶囊，图标平放，当前那个字色深、底下一道黑线（深色是正文色）
	if flat {
		p.Group.Style(style.Height(toolSize), style.Align(style.Stretch), style.Gap(2), style.MinWidth(0))
	} else {
		p.Group.Style(style.Height(26), style.Padding(2), style.Gap(2), style.Radius(7), style.Background(t.Text.Alpha(0.055)), style.Align(style.Stretch), style.MinWidth(0))
	}
	p.Group.Children(func() {
		for i, sg := range segs {
			s := p.Segment().Style(style.MinWidth(0), style.Radius(ctlRadius), style.Align(style.Center), style.Justify(style.Center), style.Cursor(style.CursorPointer),
				style.TextColor(t.TextMuted), style.Hover(style.TextColor(t.Text)), style.Checked(style.TextColor(t.Text)))
			if iconOnly { // 只有图标的一组靠左、每段固定宽，不铺满（#56）
				s.Style(style.Width(segIconW), style.NoShrink(true)).Label(sg.label)
			} else {
				s.Style(style.Grow(1), style.Basis(0))
			}
			tooltip(s, sg.tip)
			if flat {
				s.Draw(func(p *wui.Painter, r wui.Rect) {
					if i == sel.Peek() {
						p.Fill(wui.Rect{X: r.X + 6, Y: r.Y + r.H - 1, W: r.W - 12, H: 1}, vsActiveLine(t), 0)
					}
				})
				wui.Watch(sel.Get, func(_, _ int) { s.Repaint() })
			} else {
				s.Style(style.Hover(style.Background(toolFill(t, 0.06))), style.Checked(style.Background(t.Background), shadowRaised()))
			}
			s.Children(func() {
				wui.Row().Style(style.Gap(5), style.Align(style.Center), style.Justify(style.Center), style.MinWidth(0), style.Padding(0, 6)).Children(func() {
					if iconOnly {
						wui.Icon(sg.icon).Style(style.FontSize(iconTool))
						return
					}
					if sg.icon != nil {
						wui.Icon(sg.icon).Style(style.FontSize(iconRow))
					}
					wui.Text(sg.label).Style(style.FontSize(barFont), style.FontWeight(500), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0))
				})
			})
		}
	})
	return p.Group
}

// 无捕获绘制回调：直接从 p.Theme() 取色，避免每帧为边线/指示线分配闭包。
func drawVSTopLine(p *wui.Painter, r wui.Rect) {
	p.Fill(wui.Rect{X: r.X, Y: r.Y, W: r.W, H: 1}, vsLine(p.Theme()), 0)
}

func drawVSActiveTop(p *wui.Painter, r wui.Rect) {
	p.Fill(wui.Rect{X: r.X, Y: r.Y, W: r.W, H: 1}, vsActiveLine(p.Theme()), 0)
}

func drawVSActiveBottom(p *wui.Painter, r wui.Rect) {
	p.Fill(wui.Rect{X: r.X + 6, Y: r.Y + r.H - 1, W: r.W - 12, H: 1}, vsActiveLine(p.Theme()), 0)
}

func drawCardBottomLine(p *wui.Painter, rc wui.Rect) {
	p.Fill(wui.Rect{X: rc.X, Y: rc.Y + rc.H - 1, W: rc.W, H: 1}, cardLine(p.Theme()), 0)
}

// panelTab 是卡片头里的一个标签（编辑器标签、终端标签、输出 / 问题）：通栏平铺，所有标签一样高（headerHeight）、
// 没有圆角，相邻的靠右边一条 1 px 的 cardLine 分开（第一个贴着卡片左边，卡片自己有描边，不画左边线）。
// 当前标签是卡身底色，盖住卡片头底下那条线（标签"长"在卡身上）；别的没有底色，悬停一层淡底。
// 两种标签的内边距一样，字在同一条线上。字和图标的颜色跟着标签（当前的和悬停的字深，别的 TextMuted），里面别自己设。
// 返回整个标签，调用的人接着加内容、Label、右键菜单、点击。
func panelTab(active func() bool) wui.Element {
	t := theme()
	b := wui.Row().Style(tabBox, style.BorderWidth(0, 1, 0, 0), style.BorderColor(cardLine(t)), look(func() style.Attr {
		if active() {
			return style.Of(style.Background(t.Background), style.TextColor(t.Text))
		}
		return style.Of(style.TextColor(t.TextMuted), style.Hover(style.Background(toolFill(t, 0.06)), style.TextColor(t.Text)))
	}))
	if vscode() { // VS Code 2026：当前标签顶上一道线（tab.activeBorderTop：浅色黑；深色不用 2026 的 #3994BC，用正文色，见 vsActiveLine）
		drawWhen(b, active, drawVSActiveTop)
	}
	return b
}

// panelTitle 是底栏标题行里的标签（终端、输出、问题）。Grove 风格同 panelTab；VS Code 风格照它面板的标题：
// 不分格、不垫底色，当前的那个字深、底下一道 1 pt 的线（panelTitle.activeBorder：浅色黑、深色正文色，见 vsActiveLine），别的字淡、悬停变深。
func panelTitle(active func() bool) wui.Element {
	if !vscode() {
		return panelTab(active)
	}
	t := theme()
	b := wui.Row().Style(tabBox, look(func() style.Attr {
		if active() {
			return style.TextColor(t.Text)
		}
		return style.Of(style.TextColor(t.TextMuted), style.Hover(style.TextColor(t.Text)))
	}))
	return drawWhen(b, active, drawVSActiveBottom)
}

// focusBar 是分屏时当前那一格顶上 2 pt 的强调色条。两头让开卡片的圆角：通栏的话，条的平底在圆角那里被裁成一个斜茬。
func focusBar() {
	if vscode() { // 当前标签自己有一道线
		return
	}
	wui.Box().Style(style.Position(style.Absolute), style.Top(0), style.Left(cardRadius), style.Right(cardRadius), style.Height(2), style.Radius(1),
		style.Background(theme().Accent.Alpha(0.8)))
}

// panelTabText 是卡片头标签里的标题：barFont / 500、单行，长了省略（最多 panelTabMaxW 宽）。
func panelTabText[V wui.StringValue](s V) wui.Element {
	return wui.Text(s).Style(style.FontSize(barFont), style.FontWeight(500), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.MaxWidth(panelTabMaxW), style.Margin(0, 0, textNudge, 0))
}

// panelTabMaxW 是标签标题最宽多少，长名字省略。
const panelTabMaxW = 200

// cardBg 是卡片的底色：浅色是主题的白底；深色是 #202023（app.CardDark），比窗口的材质亮一档。VS Code 风格是编辑器的底。
func cardBg(t *wui.Theme) style.Color {
	if vscode() {
		return vsEditor(t)
	}
	if t.Dark {
		return app.CardDark
	}
	return t.Background
}

// cardLine 是卡片的描边和卡片头底下的线：浅色是字色 7%，深色是白 8%（一圈亮边）。
func cardLine(t *wui.Theme) style.Color {
	if vscode() {
		return vsLine(t)
	}
	if t.Dark {
		return style.RGBA(255, 255, 255, 0.08)
	}
	return t.Text.Alpha(0.07)
}

// headerBg 是卡片头的底色：卡片色上浅色盖 3% 的黑、深色盖 3% 的白（混好的不透明色，卡片底透明时也一样）。
func headerBg(t *wui.Theme) style.Color {
	if vscode() { // VS Code 的标签条和侧栏一色
		return vsSide(t)
	}
	if t.Dark {
		return cardBg(t).Mix(style.Hex("#ffffff"), 0.03)
	}
	return cardBg(t).Mix(style.Hex("#000000"), 0.03)
}

// windowBg 是不通透（柔和、纯色，或者系统不给材质）时窗口的底色：浅 #EDEDF0、深 #1F1F22；VS Code 风格是侧栏色。
func windowBg(t *wui.Theme) style.Color {
	if vscode() {
		return vsSide(t)
	}
	if t.Dark {
		return style.Hex("#1f1f22")
	}
	return style.Hex("#ededf0")
}

// softBackdrop 是这一帧窗口底要不要画柔和底的色斑：设置里是柔和（默认）、窗口没有材质。
func softBackdrop(set *workspace.Settings) bool {
	return !wui.Untrack(wui.Current().Vibrancy().Get) && set.Backdrop == "" && !vscode()
}

// blob 是柔和底上的一团颜色：中心在窗口宽高的比例 (x, y)，大小 w×h pt 固定，颜色带着浓淡。
// accent 的那团颜色从主题的强调色推出来（blobColor），c 只给浓淡。
type blob struct {
	x, y, w, h float32
	c          style.Color
	accent     bool
}

// 柔和底的色斑：设计样稿 .wall 的位置和原色，α 直接盖在 windowBg 上（样稿是糊开的壁纸上盖 84% 的窗色，约等于 16%）。
// 晕开 blobBlur（σ 是一半）、再往外撑 blobSpread。先画的在下面。
var (
	lightBlobs = []blob{
		{0.30, 0.75, 250, 250, style.Hex("#9fe0c8").Alpha(0.14), false}, // 薄荷
		{0.55, 0.92, 320, 260, style.Hex("#f0a3c8").Alpha(0.16), false}, // 粉
		{0.88, 0.22, 300, 230, style.Hex("#ffc48a").Alpha(0.16), false}, // 桃
		{0.12, 0.18, 260, 210, style.Hex("#8fb6ff").Alpha(0.18), true},  // 左上：强调色（原来是蓝）
	}
	darkBlobs = []blob{
		{0.55, 0.92, 320, 260, style.Hex("#7a3a62").Alpha(0.26), false},
		{0.88, 0.22, 300, 230, style.Hex("#8a4e2a").Alpha(0.26), false},
		{0.12, 0.18, 260, 210, style.Hex("#2d4f9a").Alpha(0.30), true},
	}
)

const (
	blobBlur   = 110
	blobSpread = 40
)

// paintBackdrop 在 win（整个窗口）里画柔和底的色斑，底色另外铺。每团是一个晕开的胶囊形：mygo 的 Shadow 只画在
// 矩形外面，矩形是空的（宽或高是 0）时整团都画，所以拿一条线段当投影的盒子、spread 把它撑成 w×h 再往外 blobSpread、
// 再晕开——中间不用补一块 Fill，没有接缝。不用 Element.Blur（整层离屏位图，窗口那么大十几 MiB），也不用 Canvas。
// 卡片不透明，看得到色斑的只有标题栏、侧栏、状态栏和卡片之间的缝。
func paintBackdrop(p *wui.Painter, win wui.Rect, t *wui.Theme) {
	blobs := lightBlobs
	if t.Dark {
		blobs = darkBlobs
	}
	for _, b := range blobs {
		cx, cy := win.X+b.x*win.W, win.Y+b.y*win.H
		short := min(b.w, b.h)
		seg := wui.Rect{X: cx - (b.w-short)/2, Y: cy - (b.h-short)/2, W: b.w - short, H: b.h - short}
		p.Shadow(seg, 1, 0, 0, blobBlur, short/2+blobSpread, blobColor(t, b))
	}
}

// blobColor 是一团色斑的颜色：accent 的那团是强调色调成样稿那种粉彩（浅色往白挪、深色往黑挪），浓淡照 b.c。
func blobColor(t *wui.Theme, b blob) style.Color {
	if !b.accent {
		return b.c
	}
	c := t.Accent.MixOklab(style.Hex("#ffffff"), 0.35)
	if t.Dark {
		c = t.Accent.MixOklab(style.Hex("#000000"), 0.3)
	}
	return c.Alpha(float32(b.c.A) / 255)
}

// underBackdrop 给盖在窗口底上的不透明元素（Git 栏贴在顶上的段头）画上同一片色斑，接得上、没有一条平带。
func underBackdrop(set *workspace.Settings, el wui.Element) {
	if !softBackdrop(set) {
		return
	}
	t, size := theme(), wui.Current().Size()
	el.Draw(func(p *wui.Painter, r wui.Rect) {
		w := size.Peek()
		p.Clip(r, 0, func() { paintBackdrop(p, wui.Rect{W: w.Width, H: w.Height}, t) })
	})
}

// sideList 是侧栏的列表（文件树、搜索结果、Git 栏）：选中行左右内缩 4、圆角 5（Finder 侧栏那样），样子见 listLook。
// 行函数里先 lk.row。
//
// 滚动（issue #58）：鼠标滚轮一格走一个行高（mygo 一行是 40，等于 1.67 个树行，加速后一次好几行，一顿一顿的），往累计的
// 目标滑（uikit.SideScroll）；触控板（precise）的照旧交给 mygo。
func sideList[T any, K comparable, V wui.ListValue[T]](set *workspace.Settings, items V, key func(T) K, row func(lk *listLook, it T, r wui.ListRow)) (*listLook, *wui.ListElement[T, K]) {
	return sideListAt(set, wui.NewScrollState(), items, key, row)
}

// sideListAt 是滚动位置记在 st 里的 sideList（wsView.scroll：换页、收起侧栏再回来还在那里）。
func sideListAt[T any, K comparable, V wui.ListValue[T]](set *workspace.Settings, st *wui.ScrollState, items V, key func(T) K, row func(lk *listLook, it T, r wui.ListRow)) (*listLook, *wui.ListElement[T, K]) {
	lk := newListLook(set, sideRowRadius())
	s := &uikit.SideScroll{S: st}
	var list *wui.ListElement[T, K]
	box := wui.Column().Style(style.Grow(1), style.MinHeight(0))
	box.Children(func() {
		list = wui.List(items, key, func(it T, r wui.ListRow) { row(lk, it, r) })
		lookList(lk, list, true).Style(style.Grow(1), style.MinHeight(0), style.PaddingX(sidePadX()), style.PaddingY(2))
	})
	s.Attach(box, list.Element, treeRowH)
	return lk, list
}

// themeWithBg 是底色换成 bg 的主题。
func themeWithBg(t *wui.Theme, bg style.Color) *wui.Theme {
	out := *t
	out.Background = bg
	return &out
}

// card 是一张卡片：不透明的底、圆角 8、1 px 极淡的描边，浅色再加一点阴影；里面的东西裁在圆角里。竖着排，attrs 加在上面。
// fn 里建的元素用卡片的主题：底色换成卡片色，编辑器、Diff、浮在上面的小条跟卡片一色。
func card(fn func(), attrs ...style.Attr) wui.Element {
	t := theme()
	bg := cardBg(t)
	e := wui.Themed(themeWithBg(t, bg)).Style(style.Background(bg), style.BorderWidth(1), style.BorderColor(cardLine(t)), style.Overflow(style.Clip))
	if !vscode() { // VS Code 是平的：没有圆角、阴影，一道它的线
		e.Style(style.Radius(cardRadius))
		if !t.Dark {
			e.Style(shadowCard())
		}
	}
	return e.Style(attrs...).Children(fn)
}

// panelCard 是底栏、右栏的卡片：Grove 风格同 card；VS Code 风格是侧栏色、不描边，和窗口底连成一片（VS Code 的面板、
// 辅助侧栏），和编辑器组之间只有编辑器组那一道线。
func panelCard(fn func(), attrs ...style.Attr) wui.Element {
	if !vscode() {
		return card(fn, attrs...)
	}
	t := theme()
	bg := vsSide(t)
	return wui.Themed(themeWithBg(t, bg)).Style(style.Background(bg), style.Overflow(style.Clip)).Style(attrs...).Children(fn)
}

// cardHeader 是卡片头（标签行、右栏的标题行）：高 32，淡淡一层底色，底下一条 1 px 的线。
// 线画在底色上、子元素下面，当前标签（panelTab）的底就把它下面那一段盖掉了。
func cardHeader() wui.Element {
	return wui.Row().Style(style.Height(headerHeight), style.Align(style.Center), style.NoShrink(true), style.Background(headerBg(theme()))).Draw(drawCardBottomLine)
}

// gapLine 给缝（卡片之间、分屏格之间）b 放上悬停或拖着时正中那条 2 pt、强调色 60% 的线；平时看不见。
func gapLine(b wui.Element, vertical bool) {
	line := theme().Accent.Alpha(0.6)
	b.Group().Children(func() {
		el := wui.Box().Style(style.GroupHover(style.Background(line)), style.GroupPressed(style.Background(line)))
		if vertical {
			el.Style(style.Width(2))
		} else {
			el.Style(style.Height(2))
		}
	})
}

// textButton 是一个很小的文字按钮，用在分组标题右边（"全部暂存"这种）：次级色的字，悬停换正文色、一层淡的灰底。
func textButton(label, tip string, fn func()) wui.Element {
	return textButtonOn(label, tip, nil, nil, fn)
}

// textButtonOn 同 textButton；on（listLook.on，nil 是从不）为真时它在选中（强调色）的行上，换成反白的底和字，不然看不清；
// cur（nil 是从不）为真时它是一排里现在的那个（图片工具条的 适应 / 100%）：灰胶囊、正文色的字。
func textButtonOn(label, tip string, on, cur func() bool, fn func()) wui.Element {
	t := theme()
	plain := style.Of(style.TextColor(t.TextMuted), style.Hover(style.TextColor(t.Text), style.Background(toolFill(t, 0.06))))
	b := wui.Box().Style(style.Padding(1, 6), style.Radius(6), style.Cursor(style.CursorPointer), style.NoShrink(true)).Label(label)
	if on == nil && cur == nil {
		b.Style(plain)
	} else {
		b.Style(look(func() style.Attr {
			switch {
			case on != nil && on():
				return style.Of(style.TextColor(t.AccentText), style.Background(t.AccentText.Alpha(0.16)), style.Hover(style.Background(t.AccentText.Alpha(0.28))))
			case cur != nil && cur():
				return style.Of(style.TextColor(t.Text), style.Background(quietFill(t)))
			}
			return plain
		}))
	}
	tooltip(b, tip)
	return b.OnClick(fn).Children(func() {
		wui.Text(label).Style(style.FontSize(10.5), style.FontWeight(500), style.SingleLine(true))
	})
}

// skipHeldReturn 让输入框不理按住的 ⏎ 连发的那几下：菜单、命令面板里按 ⏎ 开的输入框，手还没松就替人提交了。
func skipHeldReturn(in *wui.TextInputElement) *wui.TextInputElement {
	in.OnKey(func(k wui.KeyEvent) bool { return k.Key == wui.KeyEnter && k.Repeat })
	return in
}

// pill 是一个小圆角计数标签；on（listLook.on）为真时在选中（强调色）的行上，换成反白。灰的（color 是 TextMuted）底用 quietFill。
func pill[V wui.StringValue](text V, color style.Color, on func() bool) wui.Element {
	t := theme()
	bg := color.Alpha(0.14)
	if color == t.TextMuted || color == style.Palette.TextMuted {
		bg = quietFill(t)
	}
	b := wui.Box().Style(style.Padding(1, 7), style.Radius(999), style.NoShrink(true), style.Background(bg), style.TextColor(color))
	if on != nil {
		b.Style(style.Dynamic(func() style.Attr {
			if on() {
				return style.Of(style.Background(t.AccentText.Alpha(0.22)), style.TextColor(t.AccentText))
			}
			return style.Attr{}
		}))
	}
	return b.Children(func() {
		wui.Text(text).Style(style.FontSize(11), style.FontWeight(600), style.SingleLine(true))
	})
}

// chip 是小标签：可选图标 + 文字。
func chip(ic *wui.SVG, text string, fg, bg style.Color) wui.Element {
	return wui.Row().Style(style.Gap(5), style.Align(style.Center), style.Padding(2, 8), style.Radius(999), style.Background(bg), style.NoShrink(true)).Children(func() {
		if ic != nil {
			wui.Icon(ic).Style(style.FontSize(iconInline), style.TextColor(fg))
		}
		wui.Text(text).Style(style.FontSize(11), style.FontWeight(500), style.TextColor(fg), style.SingleLine(true), style.Ellipsis("…"))
	})
}

func codeColor(t *wui.Theme, code byte) style.Color {
	switch code {
	case 'A', '?':
		return t.Success
	case 'M':
		return t.Warning
	case 'D', 'U':
		return t.Danger
	case 'R', 'C':
		return t.Accent
	}
	return t.TextMuted
}

// message 是区域中央的提示：图标、标题和一行说明。
func message(ic *wui.SVG, title, sub string, color style.Color) {
	t := theme()
	wui.Column().Style(style.Grow(1), style.MinHeight(0), style.Align(style.Center), style.Justify(style.Center), style.Gap(4), style.Padding(16)).Children(func() {
		wui.Icon(ic).Style(style.FontSize(iconEmpty), style.TextColor(color.Alpha(0.8)))
		wui.Text(title).Style(style.FontSize(13), style.FontWeight(600), style.TextColor(t.TextMuted), style.TextAlign(style.Center))
		if sub != "" {
			wui.Text(sub).Style(style.FontSize(11), style.TextColor(t.TextMuted.Alpha(0.8)), style.TextAlign(style.Center))
		}
	})
}

// loading 是一行"转圈 + 读取中…"。
func loading() {
	wui.Row().Style(style.Padding(16), style.Gap(8), style.Align(style.Center), style.NoShrink(true)).Children(func() {
		wui.Spinner()
		wui.Text(i18n.T("读取中…")).Style(style.TextColor(style.Palette.TextMuted))
	})
}

// divider 是标题栏里两组按钮之间的竖线。
func divider() {
	wui.Box().Style(style.Width(1), style.Height(16), style.Background(style.Palette.Border), style.Margin(0, 4), style.NoShrink(true))
}

// resizer 是两块之间可以拖的缝（6 pt，露出材质）：侧栏和卡片之间、右栏 / 底栏的卡片和主区之间。
// size 是那一栏的宽（vertical）或高，hi 是现在最多能到多大；before 为那一栏在缝的左边（侧栏），往右拖变大，否则往主区拖变大。
// 平时不画线，悬停 / 拖着时缝的正中一条强调色的线；松手时调 done（存 state.json）。
func resizer(label string, vertical, before bool, size *float32, lo float32, hi func() float32, done func()) {
	var b wui.Element
	if vertical {
		b = wui.Row().Style(style.Width(cardGap), style.Justify(style.Center), style.Cursor(style.CursorResizeColumn))
	} else {
		b = wui.Column().Style(style.Height(cardGap), style.Justify(style.Center), style.Cursor(style.CursorResizeRow))
	}
	b.Style(style.NoShrink(true), style.Align(style.Stretch)).Label(label).Tooltip(label)
	var from wui.Point
	var was float32
	drag := false
	b.OnPointer(act1(func(ev wui.PointerEvent) {
		switch ev.Kind {
		case wui.PointerPress:
			if ev.Button != 0 {
				return
			}
			from, was, drag = ev.Window, min(*size, hi()), true // 记着的比现在能放下的大时从放得下的那里算起，不然要先拖过那一截才动
		case wui.PointerMove:
			if !drag {
				return
			}
			d := ev.Window.Y - from.Y
			if vertical {
				d = ev.Window.X - from.X
			}
			if !before {
				d = -d
			}
			*size = min(max(was+d, lo), hi())
		default:
			if drag {
				drag = false
				done()
			}
		}
	}))
	gapLine(b, vertical)
}

func abs32(x float32) float32 {
	if x < 0 {
		return -x
	}
	return x
}

// tipText 是提示现在的字。
func tipText(v any) string {
	switch v := v.(type) {
	case string:
		return v
	case func() string:
		return wui.Untrack(v)
	case interface{ Peek() string }:
		return v.Peek()
	}
	return ""
}

// toolBox、tabBox 是图标按钮、卡片头标签不变的那部分。
var (
	toolBox = style.Of(style.Align(style.Center), style.Justify(style.Center), style.Radius(6), style.NoShrink(true))
	tabBox  = style.Of(style.Height(headerHeight), style.Padding(0, 4, 0, 10), style.Gap(6), style.Align(style.Center), style.NoShrink(true), style.Cursor(style.CursorPointer))
)

// toolOff 是禁用的图标按钮：更淡，悬停没有底。
func toolOff() style.Attr { return style.Of(toolBox, style.TextColor(theme().TextMuted.Alpha(0.4))) }

// drawWhen 让 el 在 on 为真时多画 fn（当前标签的那道线）。
func drawWhen(el wui.Element, on func() bool, fn func(*wui.Painter, wui.Rect)) wui.Element {
	m := read(on)
	el.Draw(func(p *wui.Painter, r wui.Rect) {
		if m.Peek() {
			fn(p, r)
		}
	})
	wui.Watch(m.Get, func(_, _ bool) { el.Repaint() })
	return el
}

// readWait：仓库重读状态要读这么久还没读完，界面才把段头的改动数 / 勾、刷新按钮、状态栏的"刷新"换成"在读"。
// git 操作跑完、监听报 .git 变了都会重读，一般几十毫秒就读完；马上换的话段头右边在数字和转圈之间来回跳，
// 宽度一变后面的拉取 / 推送按钮也跟着左右挪，看着就是在闪。
const readWait = 400 * time.Millisecond

// showReading 是 r 现在要不要显示"在读"：还没读过的、手动刷新的马上显示，别的读满 readWait 才显示；
// 没到点时到点再看一次。在绑定里调。
func showReading(r *app.Repo) bool {
	if !r.Loading {
		return false
	}
	elapsed := time.Since(r.LoadStart())
	if !r.Loaded || r.LastWhy() == app.WhyManual || elapsed >= readWait {
		return true
	}
	hook().wakeIn(readWait - elapsed)
	return false
}
