package ui

import (
	"github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"
)

// 文字按钮、输入框、下拉的样子都只在这里定一次，别处不直接用 wui.Button / wui.TextInput / wui.Select（TestOneControl 会查）：
//
//   - pushButton：带底的按钮（次要 / 主 / 危险），对话框底下的 dlgButton 和横幅里矮一点的 bannerButton 也是它的样子；
//   - linkButton：横幅、面板里没有底的动作，正文色；textButton 更轻，次级色，跟在一行字后面；
//   - textField / textArea / searchBox / selectBox：同一种底、边和高。
//
// 图标按钮在 widgets.go（toolStyle）。

// 一行里的控件一样高：设置、对话框里的输入框、下拉、按钮、步进的 − + 都是 ctlHeight，并排时上下对得齐；
// 横幅、行里的是 barCtlHeight。
const (
	ctlHeight    = toolSize
	barCtlHeight = smallToolSize
	fieldPadX    = 10 // 输入框、下拉里的字离左边
)

// btnKind 是带底的按钮的三种：次要的（取消……）、主按钮、危险的（丢弃、删除……）。
type btnKind uint8

const (
	btnPlain btnKind = iota
	btnPrimary
	btnDanger
)

// buttonFace 是一种按钮的颜色：底、悬停、按下、字和边（只有次要的画边）。
// mygo 的 Button / PrimaryButton 没有红的，覆上底色后它的悬停就不变色了，所以三种都自己画。
func buttonFace(k btnKind) (base, hover, press, fg, border style.Color) {
	t := theme()
	switch k {
	case btnPrimary:
		return style.Palette.Accent, style.Palette.AccentHover, style.Palette.AccentPressed, style.Palette.AccentText, style.Color{}
	case btnDanger:
		black, red := style.RGBA(0, 0, 0, 1), dangerFill(t)
		return red, red.Mix(black, 0.1), red.Mix(black, 0.18), style.Hex("#ffffff"), style.Color{}
	}
	base, border = secondaryFill(t)
	return base, toolFill(t, 0.06).Over(base), toolFill(t, 0.12).Over(base), style.Palette.Text, border // 悬停、按下同图标按钮，盖在不透明的底上
}

// buttonLook 是带底的按钮平时的样子：底、边、字色、悬停 / 按下。
func buttonLook(k btnKind) style.Attr {
	base, hover, press, fg, border := buttonFace(k)
	a := style.Of(style.Radius(ctlRadius), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true), style.Cursor(style.CursorPointer),
		style.TextColor(fg), style.Background(base), style.Hover(style.Background(hover)), style.Pressed(style.Background(press)))
	if k == btnPlain {
		a = style.Of(a, style.BorderWidth(1), style.BorderColor(border))
	}
	return a
}

// buttonOff 是点不了时变淡的底和字。
func buttonOff(k btnKind) style.Attr {
	base, _, _, fg, _ := buttonFace(k)
	ink := float32(0.5)
	if k != btnPlain {
		ink = 0.8 // 实心的底变淡以后已经很灰，字再淡就看不清了
	}
	return style.Of(style.Background(base.Alpha(0.5)), style.TextColor(fg.Alpha(ink)), style.Cursor(style.CursorDefault))
}

// pushButton 是带底的文字按钮（高 ctlHeight）。接着调 OnClick、Tooltip、Disabled；禁用时变淡。
func pushButton(label string, k btnKind) wui.Element {
	return wui.ButtonBase().Label(label).Style(style.Height(ctlHeight), style.Padding(0, 12), buttonLook(k), style.Disabled(buttonOff(k))).Children(func() {
		wui.Text(label).Style(style.FontSize(bodyFont), style.FontWeight(500), style.SingleLine(true))
	})
}

// dlgButton 是对话框底部的按钮：disabled（nil 是从不）为真时变淡、点不了；focus 的那个是 ⏎ 的默认按钮
// （确认框里主按钮拿着焦点，Tab 能换到取消）。
func dlgButton(label string, k btnKind, disabled func() bool, focus bool, fn func()) wui.Element {
	b := pushButton(label, k)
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
	})
}

// bannerButton 是横幅里带底的按钮（高 barCtlHeight）：primary 是主按钮（继续、应用），其余是次要的；
// why（nil 是总能点）不空时灰着、点了没用，提示里写原因、不写 tip——不调 Disabled（那样 Tab 停不到它，读屏也念不到原因）。
func bannerButton(label, tip string, why func() string, primary bool, fn func()) wui.Element {
	return liveBannerButton(func() bannerLook {
		l := bannerLook{label: label, tip: tip, primary: primary}
		if why != nil {
			l.why = why()
		}
		return l
	}, fn)
}

// bannerLook 是横幅按钮现在的样子：字、提示、灰着的原因（"" 是能点）、是不是主按钮。
type bannerLook struct {
	label, tip, why string
	primary         bool
}

// liveBannerButton 是字和做的事会变的横幅按钮：一直是同一个按钮，变了键盘还在它上面。
func liveBannerButton(look func() bannerLook, fn func()) wui.Element {
	l := read(look)
	b := wui.ButtonBase().Label(func() string { return l.Get().label }).Style(style.Height(barCtlHeight), style.Padding(0, 10), style.Dynamic(func() style.Attr {
		k := btnPlain
		if l.Get().primary {
			k = btnPrimary
		}
		if l.Get().why == "" {
			return buttonLook(k)
		}
		off := buttonOff(k)
		return style.Of(buttonLook(k), off, style.Hover(off), style.Pressed(off))
	}))
	tooltip(b, func() string {
		switch l := l.Get(); {
		case l.why != "":
			return withWhy(l.label, l.why)
		case l.tip != "":
			return l.label + "\n" + l.tip
		default:
			return l.label
		}
	})
	return b.OnClick(func() {
		if look().why == "" {
			fn()
		}
	}).Children(func() {
		wui.Text(func() string { return l.Get().label }).Style(style.FontSize(noteFont), style.FontWeight(500), style.SingleLine(true))
	})
}

// linkButton 是横幅里的动作（重新读取、保留我的、换编码…、转成 UTF-8…）：没有边和底的正文色字（noteFont、500），悬停一层淡的灰底
// （横幅本身的字是次级色，动作靠字色深、字重和悬停的底认出来）。返回按钮（OnClick，换编码… 接 menuButton）。
func linkButton(label, tip string) wui.Element {
	t := theme()
	return wui.ButtonBase().Label(label).Style(style.Padding(2, 6), style.Radius(ctlRadius), style.Align(style.Center), style.NoShrink(true), style.Cursor(style.CursorPointer),
		style.Hover(style.Background(toolFill(t, 0.06))), style.Pressed(style.Background(toolFill(t, 0.12)))).Tooltip(tip).Children(func() {
		wui.Text(label).Style(style.FontSize(noteFont), style.FontWeight(500), style.TextColor(t.Text), style.SingleLine(true))
	})
}

// textButton 是跟在一行字后面的小动作（摘要后面的"再读 5000"，最近搜索的"清除"）：次级色的字，悬停换正文色、
// 一层淡的灰底。用 Box，点它不把键盘从列表、输入框里拿走。
func textButton[L, T wui.StringValue](label L, tip T, fn func()) wui.Element {
	return textButtonOn(label, tip, nil, nil, fn)
}

// textButtonOn 同 textButton；on（listLook.on，nil 是从不）为真时它在选中（强调色）的行上，换成反白的底和字，不然看不清；
// cur（nil 是从不）为真时它是一排里现在的那个（图片工具条的 适应 / 100%）：灰胶囊、正文色的字。
func textButtonOn[L, T wui.StringValue](label L, tip T, on, cur func() bool, fn func()) wui.Element {
	t := theme()
	plain := style.Of(style.TextColor(t.TextMuted), style.Hover(style.TextColor(t.Text), style.Background(toolFill(t, 0.06))))
	b := wui.Box().Style(style.Padding(1, 6), style.Radius(ctlRadius), style.Cursor(style.CursorPointer), style.NoShrink(true)).Label(label)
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
		wui.Text(label).Style(style.FontSize(noteFont), style.FontWeight(500), style.SingleLine(true))
	})
}

// fieldLine 是输入框（和下拉、提交框）的边（input.border）；底是 Palette.Surface，applyLook 把它换成了 input.background。
func fieldLine(t *wui.Theme) style.Color {
	return pick(t, style.Hex("#d8d8d8"), style.Hex("#333536"))
}

// fieldLook 是一行高的输入框、下拉的样子；有键盘时的强调色边是 mygo 的。字色写明：不跟 dlgField 往下传的次级色。
func fieldLook() style.Attr {
	return style.Of(fieldBox(), style.Height(ctlHeight), style.MinHeight(0), style.PaddingY(4))
}

func fieldBox() style.Attr {
	t := theme()
	return style.Of(style.Radius(ctlRadius), style.Background(style.Palette.Surface), style.BorderWidth(1), style.BorderColor(fieldLine(t)),
		style.FontSize(bodyFont), style.TextColor(style.Palette.Text), style.PlaceholderColor(placeholderInk(t)))
}

// textField 是一行的输入框；连发的 ⏎ 不算提交（skipHeldReturn）。宽、等宽字体、名字由调的人接着设。
func textField(text *wui.Signal[string]) *wui.TextInputElement {
	in := wui.TextInput(text)
	in.Style(fieldLook(), style.PaddingX(fieldPadX))
	return skipHeldReturn(in)
}

// textArea 是多行的输入框，和 textField 一样的底、边和字；高由调的人定（Lines 或 Height）。
func textArea(text *wui.Signal[string]) *wui.TextAreaElement {
	in := wui.TextArea(text)
	in.Style(fieldBox())
	return in
}

// rowField 是行里就地改名的框（文件树、终端标签）：和 textField 一样的底和边，高和字号跟着那一行。
func rowField(text *wui.Signal[string]) *wui.TextInputElement {
	in, t := wui.TextInput(text), theme()
	in.Style(style.Radius(ctlRadius), style.Background(style.Palette.Surface), style.BorderColor(fieldLine(t)), style.PlaceholderColor(placeholderInk(t)))
	return skipHeldReturn(in)
}

// searchBox 是单行的搜索框（文件树筛选、搜索页、历史、快捷键、设置）：左边放大镜，有字时右边有清空按钮，Esc 也是清空，
// 清空后焦点留在框里。撑满给它的宽度。
func searchBox(text *wui.Signal[string], label, placeholder string) *wui.TextInputElement {
	f := wui.SearchField(text).Placeholder(placeholder)
	f.Label(label).Style(fieldLook(), style.FontSize(noteFont), style.Grow(1), style.MinWidth(0)) // 左右留的地方给放大镜和清空按钮，不改
	return f
}

// selectBox 是一个下拉：和 textField 一样的底、边和高，名字一样靠左 fieldPadX。name（nil 是照写）给值换个显示的名字。
func selectBox(cur *wui.Signal[string], values func() []string, name func(v string) string) wui.Element {
	el := wui.SelectNamed(cur, values, name)
	el.Style(fieldLook(), style.PaddingX(fieldPadX), style.PaddingY(0), style.MinWidth(settingCtlW))
	return el
}
