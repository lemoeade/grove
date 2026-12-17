package ui

import (
	"github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/i18n"
)

// dlgKind 是对话框头上的图标块：问的、提示是强调色，警告、危险、出错是红色；dlgPlain 不画（表单）。
type dlgKind int

const (
	dlgPlain dlgKind = iota
	dlgInfo
	dlgQuestion
	dlgWarning
	dlgDanger
	dlgError
)

// dialogOpts 是 dialogFrame 的头和键：标题、一句说明、右端的仓库名（多仓库时说清是谁在问，说明里有了就空着）、宽度（0 = dlgWidth）。
// Enter 是没有输入框时 ⏎ 做的事（主按钮，危险的也是），有输入框的靠输入框自己的 OnSubmit；Hint 是左下角"⏎ …"写的字，空就只写"Esc 取消"。
type dialogOpts struct {
	Kind  dlgKind
	Title string
	Note  string
	// LiveNote（可以没有）是跟着应用变的说明，写在 Note 的地方：打字时"克隆到 …"跟着变。
	LiveNote func() string
	Repo     string
	Width    float32
	Hint     string
	Enter    func()
	// Single 是只有一个按钮（出错 / 提示的"好"）：没有可取消的，底部提示写成"Esc / ⏎ 好"
	Single bool
	// Keep（可以没有）为真时 Esc、点遮罩关不掉
	Keep func() bool
}

// 对话框的尺寸（设计稿 C 居中精修）。
const (
	dlgWidth   = 400 // 表单
	dlgConfirm = 380 // 确认、出错
	dlgPad     = 16
	dlgRadius  = 12
	dlgIconBox = 28
)

// dialogFrame 是所有对话框的框（不用 mygo 的 AlertDialog / Modal）：淡遮罩上一张居中略偏上的卡片，
// 头（图标块、标题、说明、仓库名）、body（字段、勾选框、命令预览）、底部一行（左边键的提示，右边 footer 画的按钮）。
// 点遮罩、Esc 跑 cancel（要把它从栈里拿掉，见 dialogOpen）。基于 wui.DialogBase，命令面板（palette）也是同一种脸。
func dialogFrame(o dialogOpts, cancel func(), body, footer func()) {
	t := theme()
	w := o.Width
	if w == 0 {
		w = dlgWidth
	}
	size := wui.Current().Size()
	open := dialogOpen(cancel, o.Keep)
	wui.DialogBase(open, func(back, panel wui.Element) {
		// 居中在去掉底下 20% 的那块里：矮的确认框顶边落在窗高三成左右，高的表单照样放得下
		back.Style(style.Background(style.RGBA(0, 0, 0, dlgShade(t))), style.Dynamic(func() style.Attr {
			return style.Padding(16, 16, 16+size.Get().Height*0.2, 16)
		}))
		panel.Style(style.Width(w), style.Padding(14, dlgPad, 14, dlgPad), style.Gap(12), style.Radius(dlgRadius), style.BorderWidth(1), style.BorderColor(style.Palette.Border), shadowDialog(),
			style.Dynamic(func() style.Attr {
				sz := size.Get()
				return style.Of(style.MaxWidth(max(sz.Width-32, 200)), style.MaxHeight(max(sz.Height*0.8-32, 120)))
			})).Label(o.Title)
		observe(frostFill(panel, dialogBg(t))) // 磨砂的（frost.go）
		if o.Enter != nil {
			enter := act(o.Enter)
			panel.OverlayShortcut(0, wui.KeyEnter, func() {
				if !wui.Current().ShortcutRepeated() { // 命令面板、菜单里按 ⏎ 开的框：手还没松时连发的不算答应
					enter()
				}
			})
		}
		dlgHeader(o)
		if body != nil {
			wui.Column().Style(style.Gap(10), style.MinWidth(0)).Children(body)
		}
		// 底部一行反着排：按钮先建（Tab 和按名字找都先到按钮，提示里的"取消""删除分支"是同样的字），画出来提示在左
		wui.Row().Style(style.Reverse(true), style.Gap(8), style.Align(style.Center), style.MinWidth(0)).Children(func() {
			wui.Row().Style(style.Gap(8), style.Align(style.Center), style.NoShrink(true)).Children(func() {
				if footer != nil {
					footer()
				}
			})
			wui.Row().Style(style.Grow(1), style.MinWidth(0), style.Gap(10), style.Align(style.Center)).Children(func() {
				if o.Single {
					dlgHint("Esc", "/", "⏎", o.Hint)
					return
				}
				dlgHint("Esc", i18n.T("取消"))
				if o.Hint != "" {
					dlgHint("⏎", o.Hint)
				}
			})
		})
	})
}

// dlgShade 是遮罩的深浅：浅色 .18，深色底本来就暗、压到 .26 才看得出。
func dlgShade(t *wui.Theme) float32 {
	if t.Dark {
		return 0.26
	}
	return 0.18
}

// dlgHeader 是对话框的头：图标块（dlgPlain 没有）、标题 13.5 / 600 和说明 11.5 次级色、右端的仓库名。
func dlgHeader(o dialogOpts) {
	t := theme()
	wui.Row().Style(style.Gap(10), style.Align(style.Start), style.MinWidth(0)).Children(func() {
		ic, fg := dlgIcon(t, o.Kind)
		top := float32(0)
		if ic != nil {
			top = 5 // 一行标题和图标块的中线对齐
			wui.Box().Style(style.Width(dlgIconBox), style.Height(dlgIconBox), style.Radius(7), style.Background(fg.Alpha(0.12)), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true)).
				Children(func() {
					wui.Icon(ic).Style(style.FontSize(iconTool), style.TextColor(fg))
				})
		}
		wui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2), style.Padding(top, 0, 0, 0)).Children(func() {
			wui.Text(o.Title).Style(style.FontSize(13.5), style.FontWeight(600), style.LineHeight(18.0/13.5), style.MinWidth(0))
			note := style.Of(style.FontSize(11.5), style.LineHeight(16.0/11.5), style.TextColor(style.Palette.TextMuted), style.MinWidth(0))
			switch {
			case o.LiveNote != nil:
				wui.Text(read(o.LiveNote)).Style(note)
			case o.Note != "":
				wui.Text(o.Note).Style(note)
			}
		})
		if o.Repo != "" {
			wui.Text(o.Repo).Style(style.FontSize(11), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.Ellipsis("…"), style.MaxWidth(120), style.NoShrink(true), style.Padding(3, 0, 0, 0))
		}
	})
}

// dlgIcon 是 kind 的图标和颜色。
func dlgIcon(t *wui.Theme, k dlgKind) (*wui.SVG, style.Color) {
	switch k {
	case dlgInfo:
		return iconInfo, t.Accent
	case dlgQuestion:
		return iconQuestion, t.Accent
	case dlgWarning, dlgDanger:
		return iconAlert, t.Danger
	case dlgError:
		return iconCircleX, t.Danger
	}
	return nil, style.Color{}
}

// dlgHint 是左下角的一条键提示：描边的键胶囊（等宽 10.5）后面一句次级色的字。
// 等宽字里没有 ⏎，退回去的字形只有一半大，所以 ⏎ 用界面字体、大一号（键胶囊一样高）。
// 参数是键和字交替：("Esc", "取消")；只有一个按钮时 ("Esc", "/", "⏎", "好")，两个键共用后面的字。
func dlgHint(parts ...string) {
	wui.Row().Style(style.Gap(4), style.Align(style.Center), style.Shrink(1), style.MinWidth(0)).Children(func() {
		for i, s := range parts {
			if i%2 == 1 {
				wui.Text(s).Style(style.FontSize(11), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0))
				continue
			}
			k := wui.Text(s).Style(style.TextColor(style.Palette.TextMuted), style.Padding(0, 4), style.Radius(4), style.BorderWidth(1), style.BorderColor(style.Palette.Border), style.NoShrink(true))
			if s == "⏎" {
				k.Style(style.FontSize(noteFont), style.LineHeight(10.5/noteFont*1.3))
			} else {
				k.Style(style.Font(mono()), style.FontSize(10.5))
			}
		}
	})
}

// btnKind 是对话框按钮的样子：普通（描边）、主（强调色）、危险（红）。
type btnKind int

const (
	btnPlain btnKind = iota
	btnPrimary
	btnDanger
)

// dlgButton 是对话框底部的按钮，三种一样高（26）、一样的圆角和字号；disabled（nil 是从不）为真时变淡、点不了。
// mygo 的 Button / PrimaryButton 没有红的，覆上底色后它的悬停就不变色了，所以三种都自己画（ButtonBase，同标题栏的按钮）。
// focus 的那个是 ⏎ 的默认按钮（确认框里主按钮拿着焦点，Tab 能换到取消）。
func dlgButton(label string, k btnKind, disabled func() bool, focus bool, fn func()) wui.Element {
	t := theme()
	b := wui.ButtonBase().Label(label).Style(style.Height(26), style.Padding(0, 12), style.Radius(6), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true))
	base, fg := style.Palette.Surface, style.Palette.Text
	hover, press := toolFill(t, 0.06).Over(base), toolFill(t, 0.12).Over(base) // 同图标按钮的悬停 / 按下，盖在不透明的底上
	switch k {
	case btnPrimary:
		base, hover, press, fg = style.Palette.Accent, style.Palette.AccentHover, style.Palette.AccentPressed, style.Palette.AccentText
	case btnDanger:
		black := style.RGBA(0, 0, 0, 1)
		base, hover, press, fg = style.Palette.Danger, t.Danger.Mix(black, 0.1), t.Danger.Mix(black, 0.18), style.Palette.AccentText
	default:
		border := style.Palette.Border
		if vscode() { // VS Code 2026 的次要按钮：浅灰的面（深色是透明的、描一道框）
			base, border = vsSecondary(t)
			hover, press = toolFill(t, 0.06).Over(base), toolFill(t, 0.12).Over(base)
		}
		b.Style(style.BorderWidth(1), style.BorderColor(border))
	}
	b.Style(style.Background(base), style.TextColor(fg), style.Hover(style.Background(hover)), style.Pressed(style.Background(press)),
		style.Disabled(style.Background(base.Alpha(0.5)), style.TextColor(fg.Alpha(0.5))))
	if disabled != nil {
		b.Disabled(read(disabled))
	}
	if focus {
		b.AutoFocus()
	}
	run := act(fn)
	return b.OnClick(run).OnKey(func(k wui.KeyEvent) bool { // 有焦点的按钮自己接 ⏎：不然先到对话框的 Enter，焦点在"取消"上也是主按钮
		if k.Key != wui.KeyEnter || k.Mods != 0 {
			return false
		}
		if !k.Repeat {
			run()
		}
		return true
	}).Children(func() {
		wui.Text(label).Style(style.FontSize(bodyFont), style.FontWeight(500), style.SingleLine(true))
	})
}

// dlgField 是表单里的一项：上面 11.5 次级色的名字，下面 fn 画的输入框，有错时再下面一行红字。
// 还是 wui.Field（点名字聚焦输入框、红字读给辅助技术），名字的字号颜色由 Field 往下传（输入框 dlgInput 自己定回来）。
func dlgField[V wui.StringValue](label string, errMsg V, fn func()) {
	wui.Field(label, fn).Error(errMsg).Style(style.Gap(4), style.MinWidth(0), style.FontSize(11.5), style.TextColor(style.Palette.TextMuted))
}

// dlgInput 给对话框里的输入框统一的样子：26 高、描边、圆角 6、底是窗口底色（不要灰底）、正文色（不跟 dlgField 的次级色）；
// 连发的 ⏎ 不算提交。
func dlgInput(in *wui.TextInputElement) *wui.TextInputElement {
	in.Style(style.Height(26), style.MinHeight(0), style.Radius(6), style.Background(style.Palette.Background), style.BorderWidth(1), style.BorderColor(style.Palette.Border), style.FontSize(bodyFont), style.TextColor(style.Palette.Text))
	return skipHeldReturn(in)
}

// dlgCommand 是表单底下"会跑的命令"：等宽 11 次级色，浅底圆角，一行放不下截断。
func dlgCommand[V wui.StringValue](s V) {
	wui.Text(s).Style(style.Font(mono()), style.FontSize(11), style.TextColor(style.Palette.TextMuted), style.Background(style.Palette.Text.Alpha(0.05)), style.Radius(6), style.Padding(5, 8), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0)).Tooltip(s)
}

// dialogOpen 是一个开着的对话框的 open：它在应用的栈里（Dialogs）才建，所以一开始就是真；Esc、点遮罩把它置假时跑
// cancel，由应用从栈里拿掉。keep（可以没有）为真时不让关（正在跑的活儿）。
func dialogOpen(cancel func(), keep func() bool) *wui.Signal[bool] {
	open := wui.NewSignal(true)
	done := act(cancel)
	wui.Watch(open.Get, func(v, _ bool) {
		switch {
		case v:
		case keep != nil && keep():
			open.Set(true)
		default:
			done()
		}
	})
	return open
}

// closeWhen 在 gone 时（它说的仓库关了、工作树没了）让应用把对话框拿掉；现在就 gone 返回真，框不用建了。
func closeWhen(gone func() bool, cancel func()) bool {
	h := hook()
	onBeat(func() {
		if gone() {
			cancel()
			h.changed()
		}
	})
	return gone()
}
