package ui

import (
	"github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/i18n"
)

// dlgKind 是对话框头上的图标块：提示和问的（要不要保存、关终端也是）是灰的；红的只给危险（丢东西、改远程、改写历史，
// 就是 AskDanger 那些）和出错；dlgPlain 不画（表单）。
type dlgKind int

const (
	dlgPlain dlgKind = iota
	dlgInfo
	dlgQuestion
	dlgDanger
	dlgError
)

// dialogOpts 是 dialogFrame 的头和键：标题（有几个仓库时前面是仓库名，app.Workspace.InRepo）、一句说明、宽度（0 = dlgWidth）。
// Enter 是没有输入框时 ⏎ 做的事（主按钮，危险的也是），有输入框的靠输入框自己的 OnSubmit。键不另外写一行：⏎ 画在主按钮上
// （dlgButton），Esc 在取消的提示里（dlgCancel）。
type dialogOpts struct {
	Kind  dlgKind
	Title string
	Note  string
	// LiveTitle（可以没有）是跟着填的变的标题（"贮藏 3 个文件"），Title 还是框的名字（读屏的）。
	LiveTitle func() string
	// LiveNote（可以没有）是跟着应用变的说明，写在 Note 的地方：打字时"从 … 新建"跟着变。
	LiveNote func() string
	Width    float32
	Enter    func()
}

// 对话框的尺寸（设计稿 C 居中精修）。
const (
	dlgWidth   = 420 // 确认、表单
	dlgWide    = 480 // 有 git 的原话、长路径、地址的
	dlgPad     = 16
	dlgIconBox = 28
	dlgEdge    = 16 // 离窗口边至少这么远
)

// dialogFrame 是所有对话框的框（不用 mygo 的 AlertDialog / Modal）：淡遮罩上一张居中略偏上的卡片，
// 头（图标块、标题、说明）、body（字段、勾选框、命令预览）、底部靠右一排 footer 画的按钮。
// 点遮罩、Esc 跑 cancel（要把它从栈里拿掉，见 dialogOpen）。基于 wui.DialogBase，命令面板（palette）也是同一种脸。
func dialogFrame(o dialogOpts, cancel func(), body, footer func()) {
	t := theme()
	w := o.Width
	if w == 0 {
		w = dlgWidth
	}
	size := wui.Current().Size()
	open := dialogOpen(cancel)
	wui.DialogBase(open, func(back, panel wui.Element) {
		// 居中在去掉底下 20% 的那块里：矮的确认框顶边落在窗高三成左右，高的表单照样放得下。按刚打开时的高定一次顶边：
		// 打字冒出一行红字、命令折成两行时只往下长，标题和正在打字的框不跳
		tall := wui.NewSignal(float32(0))
		top := func() float32 { return max((size.Get().Height*0.8-tall.Get())/2, dlgEdge) }
		back.Style(style.Background(scrimColor(t)), style.Justify(style.Start), style.Dynamic(func() style.Attr {
			return style.Padding(top(), dlgEdge, dlgEdge, dlgEdge)
		}))
		panel.Style(style.Width(w), style.Padding(dlgPad), style.Gap(12), style.NoShrink(true),
			style.Dynamic(func() style.Attr {
				sz := size.Get()
				return style.Of(style.MaxWidth(max(sz.Width-2*dlgEdge, 200)), style.MaxHeight(max(sz.Height-top()-dlgEdge, 120)))
			})).Label(o.Title)
		observe(floatLook(panel, floatDialog)) // 磨砂的（frost.go）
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
			wui.Column().Style(style.Gap(12), style.MinWidth(0)).Children(body)
		}
		wui.Row().Style(style.Gap(8), style.Align(style.Center), style.Justify(style.End), style.Wrap(true), style.MinWidth(0)).Children(footer)
		_, h := panel.MeasureWithin(min(w, max(size.Peek().Width-2*dlgEdge, 200)), 1e30)
		tall.Set(h)
	})
}

// dlgHeader 是对话框的头：图标块（dlgPlain 没有）、标题 bodyFont / 600 和说明 noteFont 次级色。
func dlgHeader(o dialogOpts) {
	t := theme()
	wui.Row().Style(style.Gap(12), style.Align(style.Start), style.MinWidth(0)).Children(func() {
		ic, fg := dlgIcon(t, o.Kind)
		top := float32(0)
		if ic != nil {
			top = 5 // 一行标题和图标块的中线对齐
			wui.Box().Style(style.Width(dlgIconBox), style.Height(dlgIconBox), style.Radius(cardRadius), style.Background(markTint(t, fg)), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true)).
				Children(func() {
					wui.Icon(ic).Style(style.FontSize(iconTool), style.TextColor(fg))
				})
		}
		wui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2), style.Padding(top, 0, 0, 0)).Children(func() {
			title := func() string { return o.Title }
			if o.LiveTitle != nil {
				title = read(o.LiveTitle).Get
			}
			wui.Text(title).Style(style.FontSize(bodyFont), style.FontWeight(600), style.LineHeight(18.0/bodyFont), style.MinWidth(0))
			note := style.Of(style.FontSize(noteFont), style.LineHeight(16.0/noteFont), style.TextColor(style.Palette.TextMuted), style.MinWidth(0))
			switch {
			case o.LiveNote != nil:
				wui.Text(read(o.LiveNote)).Style(note)
			case o.Note != "":
				wui.Text(o.Note).Style(note)
			}
		})
	})
}

// dlgIcon 是 kind 的图标和颜色。
func dlgIcon(t *wui.Theme, k dlgKind) (*wui.SVG, style.Color) {
	switch k {
	case dlgInfo:
		return iconInfo, t.TextMuted
	case dlgQuestion:
		return iconQuestion, t.TextMuted
	case dlgDanger:
		return iconAlert, t.Danger
	case dlgError:
		return iconCircleX, t.Danger
	}
	return nil, style.Color{}
}

// dlgField 是表单里的一项：上面 noteFont 次级色的名字，下面 fn 画的输入框，有错时再下面一行红字。
// 还是 wui.Field（点名字聚焦输入框、红字读给辅助技术），名字的字号颜色由 Field 往下传（输入框 dlgInput 自己定回来）。
// 红字之外还要说一句的，接着写 .Description(…)。
func dlgField[V wui.StringValue](label string, errMsg V, fn func()) *wui.FieldElement {
	return wui.Field(label, fn).Error(errMsg).Style(style.Gap(4), style.MinWidth(0), style.FontSize(noteFont), style.TextColor(style.Palette.TextMuted))
}

// dlgCommand 是表单底下"会跑的命令"：等宽 11 次级色，浅底圆角，最多两行，还放不下省略中间（末尾是名字和目录），全文在
// 提示里。一打开就在那儿，还没填的写成 cmdBlank：等填好了才冒出来的话整个框会跳。
func dlgCommand[V wui.StringValue](s V) {
	wui.Text(s).Style(dlgMono(), quoteLook(theme()), style.MaxLines(2), style.BreakAll(true)).TruncateMiddle().Tooltip(s)
}

// cmdBlank 是命令预览里还没填（或填得不对）的那一段。
const cmdBlank = "…"

// orBlank 是命令预览里的一段：ok 不成立（没填、名字用不了）时是 cmdBlank。
func orBlank(s string, ok bool) string {
	if !ok || s == "" {
		return cmdBlank
	}
	return s
}

// dlgOutput 是对话框里要拷走的字（git 的原话、要到终端里跑的命令）：和命令预览一样的底和字，右上角一个"复制"，也能选中。
// name 是复制的是什么（读屏和提示里）。
func dlgOutput(text, name string, copyText func(text string)) {
	wui.Row().Style(quoteLook(theme()), style.Gap(8), style.Align(style.Start), style.MinWidth(0)).Children(func() {
		selectText(wui.Column(), nil).Style(style.Grow(1), style.MinWidth(0)).Children(func() { wui.Text(text).Style(dlgMono()) })
		// 字和左边第一行对齐，悬停的底伸进块的留白里
		textButton(i18n.T("复制"), name, func() { copyText(text) }).Style(style.Margin(-2, -textBtnPad, -2, 0))
	})
}

// dlgQuote 是对话框里只用看的原文（ssh 说的话）：同一种块，没有"复制"。
func dlgQuote(text string) {
	selectText(wui.Column(), nil).Style(quoteLook(theme()), style.MinWidth(0)).Children(func() { wui.Text(text).Style(dlgMono()) })
}

// dlgFacts 是对话框里几行"名字 值"（主机的地址、类型、指纹）：和 dlgOutput 同一种块，名字一列对齐，值能选中；空的那行不画。
func dlgFacts(rows [][2]string) {
	wui.Row().Style(quoteLook(theme()), style.Gap(12), style.MinWidth(0)).Children(func() {
		col := func(i int, attr style.Attr) {
			for _, r := range rows {
				if r[1] != "" {
					wui.Text(r[i]).Style(style.FontSize(capFont), style.LineHeight(16.0/capFont), style.SingleLine(true), attr)
				}
			}
		}
		wui.Column().Style(style.NoShrink(true)).Children(func() { col(0, style.TextColor(style.Palette.TextMuted)) })
		selectText(wui.Column(), nil).Style(style.Grow(1), style.MinWidth(0)).Children(func() {
			col(1, style.Of(style.Font(mono()), style.TextColor(style.Palette.Text)))
		})
	})
}

// dlgMono 是对话框里命令、路径、原话的字。
func dlgMono() style.Attr {
	return style.Of(style.Font(mono()), style.FontSize(capFont), style.LineHeight(16.0/capFont), style.TextColor(style.Palette.TextMuted), style.MinWidth(0))
}

// dialogOpen 是一个开着的对话框的 open：它在应用的栈里（Dialogs）才建，所以一开始就是真；Esc、点遮罩把它置假时跑
// cancel，由应用从栈里拿掉。
func dialogOpen(cancel func()) *wui.Signal[bool] {
	open := wui.NewSignal(true)
	done := act(cancel)
	wui.Watch(open.Get, func(v, _ bool) {
		if !v {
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
