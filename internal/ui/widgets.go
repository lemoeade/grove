package ui

import (
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/fonts"
	"github.com/lemoeade/grove/internal/uikit"
	"github.com/lemoeade/grove/internal/workspace"
)

// 这个文件是各区域共用的小部件：图标按钮、开关按钮、胶囊、状态字母、居中的提示。

const (
	// 一条横着的东西只有五档高（TestVisualConsts 扫源码）：38 标题栏；32 面板头；28 一条工具、横幅和弹出面板里的一行；
	// 26 分组标题（sideHeadH）；22 列表的一行（treeRowH、histRowH）和状态栏。
	barHeight    = 38 // 标题栏：固定这么高，红绿灯按 TrafficLights 居中在里面
	headerHeight = 32 // 面板头：侧栏的页签那一行、标签条、右栏和底栏的标题行
	stripHeight  = 28 // 横幅、查找和图片的工具条、命令面板和设置导航的一行、侧栏里的仓库（文件树的仓库行、Git 栏的段头）
	statusHeight = 22 // 状态栏

	grabW = 6 // 拖条的宽：看得见的只有两块之间那道 1 pt 的线，抓得住要宽一点，盖在两边上，不占地方

	// 侧栏四页只有一套左线（离侧栏左边多远，TestSideLines 量画出来的）。一行是：三角那一格（16 见方）、空 6、字；
	// 它下面一层的图标对着它的字，没有三角的行让出那一格。往里一层是 treeStep（文件树、大纲、几个仓库时的 Git 栏）。
	sideArrowX = 6                                // 最外一层的三角
	sideCell   = 16 + 6                           // 三角那一格和它后面的空
	sideRowX   = sideArrowX + sideCell            // 最外一层三角后面的字，和它下面一行的图标
	sideTextX  = 12                               // 没有三角的一句话：搜索的结果数、说明（和三角画出来的左边齐）；右栏和底栏的头也是它
	sidePadR   = 8                                // 右边：看得见的东西（字、个数、按钮里的图标）到这里为止
	headToolR  = sidePadR - (toolSize-iconTool)/2 // 右栏、底栏的头上最后一个按钮离右边多远：里面的图标停在 sidePadR

	defaultSidebarW = 280
	defaultRightW   = 320
	defaultBottomH  = 240
	defaultTermW    = 420
)

// 图标只有三档（参考 Claude 桌面端），各处的 Icon(...).FontSize 只能取这几个（TestIconSizes 扫源码）：
const (
	iconInline = 11 // 行内跟着字的小标：分支、作者、胶囊里的、下拉的 ▾
	iconRow    = 13 // 列表行、标签、面板头和输入框里的图标，行里的小按钮
	iconTool   = 16 // 标题栏、面板头、侧栏头的图标按钮，快速打开面板输入框前面那个（框里的字 14）
	iconEmpty  = 26 // 空着的区域中央那个大图标（message），不算一档
)

// 图标按钮的热区（见方的边长）。squareButton / iconActionSize 的大小、ButtonBase / ToggleBase 的 Size 只取这几个，
// 不写数字（TestButtonSizes 扫源码）。常用的是两档：标题栏、面板头的 toolSize（图标 iconTool），
// 列表行里的 rowToolSize（图标 iconRow）。别的几档是排得紧、或者要和旁边的东西一样高的那几处专用的，新按钮先用这两档。
const (
	toolSize      = 28 // 标题栏、面板头的图标按钮（toolButton / iconButton / toggleButton），图标 iconTool
	midToolSize   = 24 // 侧栏页签那一行的按钮（pageToolBar，图标 iconTool）；Git 栏段头的拉取 / 推送；展开的提交里的；展开的工作树的审查 / 合并
	smallToolSize = 22 // 工作树一行上的按钮（跳到终端、审查、移除）；横幅里的文字按钮（barCtlHeight）
	rowToolSize   = 20 // 列表行里的小按钮（rowButton、iconAction）
	closeSize     = 18 // 标签上关掉的 ×（编辑器标签、终端标签）
	segIconW      = 30 // segIconTabs 每段的宽（侧栏顶上的四个图标靠左一组）
)

// 字号只有五档，FontSize(…) 只写这几个常量（TestVisualConsts 扫源码），一档差一号，选不准时先看它是正文还是正文旁边的：
// 列表行的名字、对话框的标题、按钮是 bodyFont；它旁边的说明、分支、分组标题是 noteFont；计数、时间、快捷键、状态栏是 capFont。
// 侧栏的正文也是 bodyFont；编辑器、终端、Markdown 的字号是用户设的，不归这里管。
const (
	capFont   = 11 // 计数、时间、快捷键、胶囊里的字、状态栏、等宽的哈希和路径
	noteFont  = 12 // 说明、分支、分组标题、筛选框、标题栏和面板头、横幅
	bodyFont  = 13 // 正文：列表行、对话框、设置、输入框、按钮（mygo 控件默认也是它）
	titleFont = 14 // 快速打开的输入框
	headFont  = 20 // 一页的大标题：起始页的工作区名、设置的分组、关于
)

// 圆角只有四档加胶囊，Radius(…) 只写这几个常量和 0（TestVisualConsts 扫源码）。套在一起的里面比外面小一档：
// 分段控件外面 cardRadius，内缩 2 的段是 ctlRadius。
const (
	tinyRadius = 3   // 比一行字还小的：命中的底、键帽、状态字母的小方块
	ctlRadius  = 6   // 能点的和框住一段字的：按钮、输入框、命令预览、提示（列表行是方的）
	cardRadius = 8   // 卡片：提交框、设置的一组、浮在面板上的条
	dlgRadius  = 12  // 对话框、命令面板
	pillRadius = 999 // 胶囊、圆点、细条
)

// oneLine 是放不下时从尾巴截断的一行字。
func oneLine() style.Attr {
	return style.Of(style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0))
}

// textNudge 是标题栏、标签条上的字底下多留的边距：字在行里居中时墨迹的中心比图标低 0.5–0.75 pt
// （TestTitleBarAlign 4 倍渲染量的），底下多留 1，整个往上挪 0.5，和图标、红绿灯一条中线。
const textNudge = 1

// hairline 是连在一起的两块之间的缝（分裂按钮的两半、路径栏的各段）：间距档位（TestVisualConsts）以外只有它。
const hairline = 1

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
//
// 该在哪边要到弹的时候才知道，那时改 TooltipPlacement 已经晚了。所以摆在上面的那层高是 0，看得见的框在它里面往下撑出去：
// 框多高、折成几行都不用量。别用 tip.Size() 算着挪：第一帧它还是 0，从一个页签移到下一个时提示先盖在页签上、再跳下去。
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
		tip.Role(wui.RoleNone).Style(style.Height(0))
		below := style.Margin(b.H+2*tipGap, 0, 0, 0) // 元素的高、两边的缝
		wui.Box().Role(wui.RoleTooltip).Style(tipStyle(t), style.NoShrink(true), below).Children(func() { wui.Text(txt) })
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

// panelToggle 是标题栏上一个面板（侧栏 / 底栏 / 右栏）的开关：开着的把图标里那一块填实（icOn），关着的只有轮廓（ic）。
// 底色和旁边的按钮一样只在悬停、按下时有：侧栏一直开着，垫一块灰底它就一直是标题栏上最重的东西。
func panelToggle[V wui.StringValue](ic, icOn *wui.SVG, tip V, on func() bool, fn func()) wui.Element {
	b := wui.Box().Style(style.Width(toolSize), style.Height(toolSize), toolStyle(false)).Label(tip).OnClick(fn)
	tooltip(b, tip)
	open := read(on)
	size := style.FontSize(iconTool)
	return b.Children(func() {
		wui.Show(open.Get, func() { wui.Icon(icOn).Style(size) }, func() { wui.Icon(ic).Style(size) })
	})
}

// toggleButton 是一个面板里的开关（问题页只看错误、diff 只看改动附近）：开着的是一块浅底、图标是字色，关着的没有底、
// 图标是次级色（不用强调色）。面板本身的开关是 panelToggle。
func toggleButton[V wui.StringValue](ic *wui.SVG, tip V, on func() bool, fn func()) wui.Element {
	return toggleButtonWhy(ic, tip, on, func() string { return "" }, fn)
}

// toggleButtonWhy 是有时按不了的 toggleButton：why 不空时变淡、点了没反应，提示里写原因。
func toggleButtonWhy[V wui.StringValue](ic *wui.SVG, tip V, on func() bool, why func() string, fn func()) wui.Element {
	no := read(why)
	b := wui.Box().Style(style.Width(toolSize), style.Height(toolSize), look(func() style.Attr {
		if no.Get() != "" {
			return toolOff()
		}
		return toolStyle(on())
	})).Label(tip).AccessDisabled(func() bool { return no.Get() != "" }).OnClick(func() {
		if why() == "" {
			fn()
		}
	})
	tooltip(b, func() string {
		if w := no.Get(); w != "" {
			return withWhy(tipText(tip), w)
		}
		return tipText(tip)
	})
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
	return action(label, tip, why, fg, fn).Style(style.Width(size), style.Height(size)).Children(func() { wui.Icon(ic).Style(style.FontSize(iconRow)) })
}

// wordAction 是写字的 iconAction（替换框里的"全部替换"）：强调色的小字，高和旁边的图标一样；word 是画的字，label 是名字。
func wordAction[L wui.StringValue](word string, label L, tip string, why func() string, fn func()) wui.Element {
	return action(label, tip, why, accentInk(theme()), fn).Style(wordLook()).Children(func() { actionWord(word) })
}

// linkAction 是一条里写字的动作（冲突条的"两个都要"、改动卡的"暂存"、替换预览的"重新生成"）：样子同 linkButton，
// why（nil 是总能点）不空时灰着、提示里写原因。一条里认图标认不出来的动作都写字，图标只留给一看就懂的（上 / 下一处、关闭）。
func linkAction(label, tip string, why func() string, fn func()) wui.Element {
	return action(label, tip, why, theme().Text, fn).Style(wordLook()).Children(func() { actionWord(label) })
}

// markedAction 是字前面有一个色点的 linkAction（冲突条的"用我的"）：点的颜色就是编辑器里那一段的颜色。
func markedAction(mark style.Color, label, tip string, why func() string, fn func()) wui.Element {
	return action(label, tip, why, theme().Text, fn).Style(wordLook(), style.Gap(wordDotGap)).Children(func() {
		wui.Box().Style(style.Width(wordDot), style.Height(wordDot), style.Radius(pillRadius), style.Background(mark), style.NoShrink(true))
		actionWord(label)
	})
}

// linkActionW、markedActionW 是写着 label 的 linkAction、markedAction 多宽（barItems 要）。
func linkActionW(label string) float32 {
	return textWidth(label, style.FontSize(noteFont), style.FontWeight(500)) + 2*textBtnPad
}

func markedActionW(label string) float32 { return linkActionW(label) + wordDot + wordDotGap }

// markedAction 的色点多大、离字多远。
const (
	wordDot    = 6
	wordDotGap = 4
)

// wordLook 是写字的动作的大小，actionWord 是里面的字。
func wordLook() style.Attr {
	return style.Of(style.Height(rowToolSize), style.PaddingX(textBtnPad), style.NoShrink(true))
}

func actionWord(word string) {
	wui.Text(word).Style(style.FontSize(noteFont), style.FontWeight(500), style.SingleLine(true))
}

// action 是 iconAction、wordAction 的按钮，大小和里面由它们定。
func action[L wui.StringValue](label L, tip string, why func() string, fg style.Color, fn func()) wui.Element {
	if why == nil {
		why = func() string { return "" }
	}
	no := read(why)
	b := wui.ButtonBase().Style(style.Dynamic(func() style.Attr {
		switch {
		case no.Get() != "":
			return toolOff()
		case fg.IsSet():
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
	return b.OnClick(func() {
		if why() == "" {
			fn()
		}
	})
}

// filterToggle 是搜索框里的筛选开关（Aa ab .*）：rowToolSize 见方、没有边，
// 开着是强调色的浅底和强调色（toggleButton 是浅底 + 字色，不动），关着是次级色、悬停一层淡底。
// 还是切换按钮（读屏念"开 / 关"）；点它键盘留在框里，接着打字（Tab 照样停得到）。fn 画里面（图标，或几个等宽字，颜色照这里的，不用自己设）。on 一般是 bound 的。
func filterToggle(on *wui.Signal[bool], label, tip string, fn func()) wui.Element {
	t := theme()
	b := wui.ToggleBase(on).KeepFocus().Label(label).Style(style.Width(rowToolSize), style.Height(rowToolSize), style.Align(style.Center), style.Justify(style.Center),
		style.Radius(ctlRadius), style.NoShrink(true), style.Cursor(style.CursorPointer), style.TextColor(t.TextMuted),
		style.Hover(style.Background(gray(t, grayHover)), style.TextColor(t.Text)), style.Pressed(style.Background(gray(t, grayPress)), style.TextColor(t.Text)),
		style.Checked(style.Background(accentWash(t)), style.TextColor(accentInk(t))))
	tooltip(b, tip)
	return b.Children(fn)
}

// toolStyle 是图标按钮统一的样子：图标居中、圆角 6、不被挤小，悬停 / 按下 / 开着时的底色（gray）。图标的颜色跟着按钮的
// 字色：开着、悬停、按下时是字色，平时次级色。按钮的大小由调用的人定，里面的图标别自己设颜色。
func toolStyle(on bool) style.Attr {
	t := theme()
	fg, hover, press := t.TextMuted, grayHover, grayPress
	if on { // 开着的从 grayOn 起，悬停、按下各深一档
		fg, hover, press = t.Text, grayPress, grayNow
	}
	a := style.Of(toolBox, style.Cursor(style.CursorPointer), style.TextColor(fg),
		style.Hover(style.Background(gray(t, hover)), style.TextColor(t.Text)),
		style.Pressed(style.Background(gray(t, press)), style.TextColor(t.Text)))
	if on {
		a = style.Of(a, style.Background(gray(t, grayOn)))
	}
	return a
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
	if iconOnly { // 照 VS Code 放在顶上的活动栏：没有胶囊，图标平放，当前那个字色深、底下一道线（activeLine）
		p.Group.Style(style.Height(toolSize), style.Align(style.Stretch), style.Gap(2), style.MinWidth(0))
	} else {
		p.Group.Style(style.Height(ctlHeight), style.Padding(2), style.Gap(2), style.Radius(cardRadius), style.Background(gray(t, grayHover)), style.Align(style.Stretch), style.MinWidth(0))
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
			if iconOnly {
				drawWhen(s, func() bool { return sel.Get() == i }, drawActiveBottom)
			} else {
				s.Style(style.Hover(style.Background(gray(t, grayHover))), style.Checked(style.Background(t.Background), shadowRaised()))
			}
			s.Children(func() {
				wui.Row().Style(style.Gap(6), style.Align(style.Center), style.Justify(style.Center), style.MinWidth(0), style.Padding(0, 6)).Children(func() {
					if iconOnly {
						wui.Icon(sg.icon).Style(style.FontSize(iconTool))
						return
					}
					if sg.icon != nil {
						wui.Icon(sg.icon).Style(style.FontSize(iconRow))
					}
					wui.Text(sg.label).Style(style.FontSize(noteFont), style.FontWeight(500), oneLine())
				})
			})
		}
	})
	return p.Group
}

// 无捕获绘制回调：直接从 p.Theme() 取色，避免每帧为边线/指示线分配闭包。
func drawTopLine(p *wui.Painter, r wui.Rect) {
	p.Fill(wui.Rect{X: r.X, Y: r.Y, W: r.W, H: 1}, lineColor(p.Theme()), 0)
}

func drawActiveTop(p *wui.Painter, r wui.Rect, c style.Color) {
	p.Fill(wui.Rect{X: r.X, Y: r.Y, W: r.W, H: 1}, c, 0)
}

func drawActiveBottom(p *wui.Painter, r wui.Rect) {
	p.Fill(wui.Rect{X: r.X + 6, Y: r.Y + r.H - 1, W: r.W - 12, H: 1}, activeLine(p.Theme()), 0)
}

func drawBottomLine(p *wui.Painter, rc wui.Rect) {
	p.Fill(wui.Rect{X: rc.X, Y: rc.Y + rc.H - 1, W: rc.W, H: 1}, lineColor(p.Theme()), 0)
}

// panelTab 是面板头里的一个标签（编辑器标签、终端标签）：通栏平铺，所有标签一样高（headerHeight）、
// 没有圆角，相邻的靠右边一条 1 px 的 lineColor 分开。当前标签是编辑器的底色，盖住面板头底下那条线（标签"长"在内容上），
// 顶上一道线（tab.activeBorderTop，activeLine；分屏时键盘不在的那组 focused 为假，线是灰的，tab.unfocusedActiveBorderTop）；
// 别的没有底色，悬停一层淡底。
// 两种标签的内边距一样，字在同一条线上。字和图标的颜色跟着标签（当前的和悬停的字深，别的 TextMuted），里面别自己设。
// 返回整个标签，调用的人接着加内容、Label、右键菜单、点击。
func panelTab(active, focused func() bool) wui.Element {
	t := theme()
	b := wui.Row().Style(tabBox, style.BorderWidth(0, 1, 0, 0), style.BorderColor(lineColor(t)), look(func() style.Attr {
		if active() {
			return style.Of(style.Background(t.Background), style.TextColor(t.Text))
		}
		return style.Of(style.TextColor(t.TextMuted), style.Hover(style.Background(gray(t, grayHover)), style.TextColor(t.Text)))
	}))
	type line uint8
	top := read(func() line {
		switch {
		case !active():
			return 0
		case focused():
			return 2
		}
		return 1
	})
	b.Draw(func(p *wui.Painter, r wui.Rect) {
		switch top.Peek() {
		case 1:
			drawActiveTop(p, r, offInk(p.Theme()))
		case 2:
			drawActiveTop(p, r, activeLine(p.Theme()))
		}
	})
	wui.Watch(top.Get, func(_, _ line) { b.Repaint() })
	return b
}

// panelTitle 是底栏标题行里的标签（终端、输出、问题），照 VS Code 面板的标题：不分格、不垫底色，
// 当前的那个字深、底下一道 1 pt 的线（panelTitle.activeBorder，activeLine），别的字淡、悬停变深。kept（可以是 nil）是不在显示、
// 点回来就是它的那个（底栏在问题、输出页时的当前终端标签）：线是灰的，和编辑器里别的组的当前标签一样。
func panelTitle(active, kept func() bool) wui.Element {
	t := theme()
	b := wui.Row().Style(tabBox, look(func() style.Attr {
		if active() {
			return style.TextColor(t.Text)
		}
		return style.Of(style.TextColor(t.TextMuted), style.Hover(style.TextColor(t.Text)))
	}))
	line := read(func() style.Color {
		switch {
		case active():
			return activeLine(t)
		case kept != nil && kept():
			return offInk(t)
		}
		return style.Color{}
	})
	b.Draw(func(p *wui.Painter, r wui.Rect) {
		if c := line.Peek(); c != (style.Color{}) {
			p.Fill(wui.Rect{X: r.X + 6, Y: r.Y + r.H - 1, W: r.W - 12, H: 1}, c, 0)
		}
	})
	wui.Watch(line.Get, func(_, _ style.Color) { b.Repaint() })
	return b
}

// panelTabText 是面板头标签里的标题：noteFont / 500、单行，长了省略（最多 panelTabMaxW 宽）。
func panelTabText[V wui.StringValue](s V) wui.Element {
	return wui.Text(s).Style(style.FontSize(noteFont), style.FontWeight(500), oneLine(), style.MaxWidth(panelTabMaxW), style.Margin(0, 0, textNudge, 0))
}

// panelTabMaxW 是标签标题最宽多少，长名字省略。
const panelTabMaxW = 200

// sideList 是侧栏的列表（搜索结果、Git 栏、变基的提交；文件树要吸顶、拖放，自己搭，尺寸照它）：行满宽，样子见 listLook。
// 行函数里先 lk.row。滚到哪记在 st 里（wsView.scroll：换页、收起侧栏再回来还在那里）。
//
// 滚动（issue #58）：鼠标滚轮一格走一个行高（mygo 一行是 40，等于 1.67 个树行，加速后一次好几行，一顿一顿的），往累计的
// 目标滑（uikit.SideScroll）；触控板（precise）的照旧交给 mygo。
func sideList[T any, K comparable, V wui.ListValue[T]](set *workspace.Settings, st *wui.ScrollState, items V, key func(T) K, row func(lk *listLook, it T, r wui.ListRow)) (*listLook, *wui.ListElement[T, K]) {
	lk := newListLook(set)
	lk.scrolls(st)
	s := &uikit.SideScroll{S: st}
	var list *wui.ListElement[T, K]
	box := wui.Column().Style(style.Grow(1), style.MinHeight(0))
	box.Children(func() {
		list = wui.List(items, key, func(it T, r wui.ListRow) { row(lk, it, r) })
		lookList(lk, list, true).Style(style.Grow(1), style.MinHeight(0), style.PaddingY(2))
	})
	s.Attach(box, list.Element, func() float32 { return treeRowH })
	return lk, list
}

// themeWithBg 是底色换成 bg 的主题。
func themeWithBg(t *wui.Theme, bg style.Color) *wui.Theme {
	out := *t
	out.Background = bg
	return &out
}

// card 是一块编辑器底色的面，描一道 1 px 的线：编辑器组、浮在编辑器上的框。里面的东西裁在边里，竖着排，attrs 加在上面。
// fn 里建的元素的主题底色也是它：编辑器、Diff、浮在上面的小条跟它一色。
func card(fn func(), attrs ...style.Attr) wui.Element {
	t := theme()
	bg := editorBg(t)
	return wui.Themed(themeWithBg(t, bg)).Style(style.Background(bg), style.BorderWidth(1), style.BorderColor(lineColor(t)), style.Overflow(style.Clip)).
		Style(attrs...).Children(fn)
}

// panelCard 是底栏、右栏：自己不铺底，直接画在窗口底上（VS Code 的面板、辅助侧栏），标题栏底下那道线从上面接着画过去；
// 和编辑器组之间只有编辑器组那一道线。主题的底色还是换成侧栏的：钉着的段头、标签条两头的过渡拿它铺底。
func panelCard(fn func(), attrs ...style.Attr) wui.Element {
	t := theme()
	return wui.Themed(themeWithBg(t, sideBg(t))).Style(style.Background(style.Transparent), style.Overflow(style.Clip)).Style(attrs...).Children(fn)
}

// cardHeader 是面板头（标签行、右栏的标题行）：高 32，侧栏色，底下一条 1 px 的线。
// 线画在底色上、子元素下面，当前标签（panelTab）的底就把它下面那一段盖掉了。
func cardHeader() wui.Element {
	return wui.Row().Style(style.Height(headerHeight), style.Align(style.Center), style.NoShrink(true), style.Background(sideBg(theme()))).Draw(drawBottomLine)
}

// groupTitle 是侧栏里一组的标题（"改动""贮藏""打开的编辑器"），那一行高 sideHeadH。
func groupTitle(name string) wui.Element {
	return wui.Text(name).Style(style.FontSize(noteFont), style.FontWeight(600), style.TextColor(style.Palette.TextMuted), oneLine())
}

// gapLine 给拖条（两块之间、分屏的两半之间）b 放上悬停或拖着时正中那条 2 pt、强调色 60% 的线；平时看不见。
func gapLine(b wui.Element, vertical bool) {
	line := accentLine(theme())
	b.Group().Children(func() {
		el := wui.Box().Style(style.GroupHover(style.Background(line)), style.GroupPressed(style.Background(line)))
		if vertical {
			el.Style(style.Width(2))
		} else {
			el.Style(style.Height(2))
		}
	})
}

// skipHeldReturn 让输入框不理按住的 ⏎ 连发的那几下：菜单、命令面板里按 ⏎ 开的输入框，手还没松就替人提交了。
func skipHeldReturn(in *wui.TextInputElement) *wui.TextInputElement {
	in.OnKey(func(k wui.KeyEvent) bool { return k.Key == wui.KeyEnter && k.Repeat })
	return in
}

// pill 是一个小圆角计数标签；on（listLook.on）为真时在选中（强调色）的行上，换成反白。灰的（color 是 TextMuted）底是 gray 的 grayOn。
func pill[V wui.StringValue](text V, color style.Color, on func() bool) wui.Element {
	t := theme()
	bg := markTint(t, color)
	if color == t.TextMuted {
		bg = gray(t, grayOn)
	}
	return wui.Box().Style(style.Padding(0, 6), style.Radius(pillRadius), style.NoShrink(true), chipBack(on, bg), onAccentText(on, color)).Children(func() {
		wui.Text(text).Style(style.FontSize(capFont), style.FontWeight(600), style.SingleLine(true))
	})
}

// pillWidth 是写着 text 的 pill 占多宽。
func pillWidth(text string) float32 {
	return wui.ShapeText(text, style.Of(style.FontSize(capFont), style.FontWeight(600)), 0).Width + 2*6
}

// 小标签只有两种：pill 是一个数或一个词；前面带图标的（分支、标签、筛选条件、出错）都照 chipLook 排，只有颜色不同。
const (
	chipH   = 18
	chipPad = 6 // 两头的留白
	chipGap = 4 // 图标和字之间
)

// chipLook 是带图标的小标签的样子：高、留白、圆角。
func chipLook() style.Attr {
	return style.Of(style.Height(chipH), style.Padding(0, chipPad), style.Gap(chipGap), style.Align(style.Center), style.Radius(pillRadius))
}

// codeColor 是 git 状态字母 code 的颜色（tones.go）。
func codeColor(t *wui.Theme, code byte) style.Color {
	switch code {
	case 'A', '?':
		return t.Success
	case 'M', 'R', 'C':
		return modifiedColor(t)
	case 'D':
		return t.Danger
	case 'U': // 冲突要解决：字母是琥珀的实心块（codeLetter），名字就是正文色
		return t.Text
	}
	return t.TextMuted
}

// message 是区域中央的提示：图标、标题和一行说明。
func message(ic *wui.SVG, title, sub string) { emptyNote(ic, title, sub, faintIcon(theme()), nil) }

// messageBad 是没做成的 message（读历史失败、终端启动失败）：图标是红的。
func messageBad(ic *wui.SVG, title, sub string) { emptyNote(ic, title, sub, theme().Danger, nil) }

// emptyNote 是空着的一块地方中间的那几行：图标（color）、标题、说明，下面是 more 建的（按钮；nil 是没有）。
func emptyNote(ic *wui.SVG, title, sub string, color style.Color, more func()) {
	t := theme()
	wui.Column().Style(style.Grow(1), style.MinHeight(0), style.Align(style.Center), style.Justify(style.Center), style.Gap(4), style.Padding(16)).Children(func() {
		wui.Icon(ic).Style(style.FontSize(iconEmpty), style.TextColor(color))
		wui.Text(title).Style(style.FontSize(bodyFont), style.FontWeight(600), style.TextColor(t.TextMuted), style.TextAlign(style.Center))
		if sub != "" {
			wui.Text(sub).Style(style.FontSize(capFont), style.TextColor(faintInk(t)), style.TextAlign(style.Center))
		}
		if more != nil {
			wui.Column().Style(style.Gap(8), style.Align(style.Stretch), style.Margin(12, 0, 0)).Children(more) // 按钮一样宽，上下摞着不参差
		}
	})
}

// spinner 是转圈，大小和它替下来的（或旁边的）图标一档：行里、一句话前面 iconRow，跟着小字的 iconInline，图标按钮的位置 iconTool。
func spinner(size float32) wui.Element {
	return wui.Spinner().Style(style.Width(size), style.Height(size))
}

// spinnerIn 是占着 box 见方的转圈：图标按钮忙的时候换成它，旁边的按钮不挪。
func spinnerIn(box, size float32) {
	wui.Box().Style(style.Width(box), style.Height(box), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true)).Children(func() { spinner(size) })
}

// loading 是一块地方还没内容时的一行"转圈 + 在做什么"，左上角起。
func loading(what string) {
	wui.Row().Style(style.Padding(12), style.Gap(8), style.Align(style.Center), style.NoShrink(true)).Children(func() {
		spinner(iconRow)
		wui.Text(what).Style(style.FontSize(noteFont), style.TextColor(style.Palette.TextMuted), oneLine())
	})
}

// divider 是标题栏里两组按钮之间的竖线。
func divider() {
	wui.Box().Style(style.Width(1), style.Height(16), style.Background(style.Palette.Border), style.Margin(0, 4), style.NoShrink(true))
}

// resizer 是两块之间可以拖的一条（grabW 宽，盖在那一栏的边上，见 center）：侧栏和主区之间、右栏 / 底栏和主区之间。
// size 是那一栏的宽（vertical）或高，hi 是现在最多能到多大；before 为那一栏在缝的左边（侧栏），往右拖变大，否则往主区拖变大。
// 平时不画线，悬停 / 拖着时正中一条强调色的线；松手时调 done（存 state.json）。
func resizer(label string, vertical, before bool, size *float32, lo float32, hi func() float32, done func()) wui.Element {
	var b wui.Element
	if vertical {
		b = wui.Row().Style(style.Width(grabW), style.Justify(style.Center), style.Cursor(style.CursorResizeColumn))
	} else {
		b = wui.Column().Style(style.Height(grabW), style.Justify(style.Center), style.Cursor(style.CursorResizeRow))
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
	return b
}

// clearGrab 让侧栏里的列表 lk 的滚动条让开盖在侧栏右边的拖条（见 root）。
func clearGrab(lk *listLook) {
	lk.barR = grabW
	lk.el.ScrollbarInsets(style.Pad(0, grabW, 0, 0))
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

// toolBox、tabBox 是图标按钮、面板头标签不变的那部分。
var (
	toolBox = style.Of(style.Align(style.Center), style.Justify(style.Center), style.Radius(ctlRadius), style.NoShrink(true))
	tabBox  = style.Of(style.Height(headerHeight), style.Padding(0, 4, 0, 12), style.Gap(6), style.Align(style.Center), style.NoShrink(true), style.Cursor(style.CursorPointer))
)

// toolOff 是禁用的图标按钮：更淡，悬停没有底。
func toolOff() style.Attr { return style.Of(toolBox, style.TextColor(offInk(theme()))) }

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
