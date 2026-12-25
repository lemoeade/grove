package ui

import (
	"time"

	"github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/i18n"
)

// 文字按钮、输入框、下拉的样子都只在这里定一次，别处不直接用 wui.Button / wui.TextInput / wui.Select（TestOneControl 会查）：
//
//   - pushButton：带底的按钮（次要 / 主 / 危险），对话框底下的 dlgButton 和横幅里矮一点的 bannerButton 也是它的样子；
//   - linkButton：横幅、面板里没有底的动作，正文色；textButton 更轻，次级色，跟在一行字后面；
//   - textField / textArea / searchBox / selectBox：同一种底、边和高；boxedField 是里面右边带小按钮的；
//   - switchBox / checkBox：开关和勾选框，开着和主按钮一个颜色。
//
// 图标按钮在 widgets.go（toolStyle）。

// 一行里的控件一样高：设置、对话框里的输入框、下拉、按钮、步进的 − + 都是 ctlHeight，并排时上下对得齐；
// 横幅、行里的是 barCtlHeight。
const (
	ctlHeight    = toolSize
	barCtlHeight = smallToolSize
	bannerPadX   = 8 // 横幅按钮的字离边
	fieldPadX    = 8 // 输入框、下拉里的字离左边
)

// btnKind 是带底的按钮的三种：次要的（取消……）、主按钮、危险的（丢弃、删除……）。
type btnKind uint8

const (
	btnPlain btnKind = iota
	btnPrimary
	btnDanger
)

// buttonFace 是一种按钮的颜色：底、悬停、按下和字。主按钮是强调色（primaryFace），危险的是红的，次要的是一层灰。
// mygo 的 Button / PrimaryButton 没有红的，覆上底色后它的悬停就不变色了，所以三种都自己画。
func buttonFace(k btnKind) (base, hover, press, fg style.Color) {
	t := theme()
	switch k {
	case btnPrimary:
		return primaryFace(t)
	case btnDanger:
		return dangerFace(t)
	}
	return gray(t, grayOn), gray(t, grayPress), gray(t, grayNow), t.Text
}

// buttonLook 是带底的按钮平时的样子：底、字色、悬停 / 按下。
func buttonLook(k btnKind) style.Attr {
	base, hover, press, fg := buttonFace(k)
	return style.Of(style.Radius(ctlRadius), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true), style.Cursor(style.CursorPointer),
		style.TextColor(fg), style.Background(base), style.Hover(style.Background(hover)), style.Pressed(style.Background(press)))
}

// buttonOff 是点不了的按钮，三种一个样：淡淡的底、一圈细线、淡字。不留原来的颜色：点不了的主按钮要是一大块实心的灰，
// 每个仓库的提交框里都有一块。Opacity 写明 1：mygo 会把禁用的控件再变淡一半，淡字就看不清了。
func buttonOff() style.Attr {
	t := theme()
	return style.Of(style.Opacity(1), style.Background(gray(t, grayRow)), innerRing(lineColor(t), 1), style.TextColor(faintInk(t)), style.Cursor(style.CursorDefault))
}

// pushButton 是带底的文字按钮（高 ctlHeight）。接着调 OnClick、Tooltip、Disabled；禁用时变淡。
func pushButton[V wui.StringValue](label V, k btnKind) wui.Element {
	return pushButtonWith(label, k, nil)
}

// pushButtonWith 是字后面还画着 tail 的 pushButton。
func pushButtonWith[V wui.StringValue](label V, k btnKind, tail func()) wui.Element {
	return wui.ButtonBase().Label(label).Style(style.Height(ctlHeight), style.Padding(0, 12), style.Gap(6), buttonLook(k), style.Disabled(buttonOff())).Children(func() {
		wui.Text(label).Style(style.FontSize(bodyFont), style.FontWeight(500), style.SingleLine(true))
		if tail != nil {
			tail()
		}
	})
}

// dlgButton 是对话框底部的按钮：disabled（nil 是从不）为真时变淡、点不了；focus 的那个拿着焦点（确认框里的主按钮，
// Tab 能换到取消）。主按钮（危险的也是）⏎ 就是点它，字后面画着一个淡淡的 ⏎；取消用 dlgCancel。
func dlgButton(label string, k btnKind, disabled func() bool, focus bool, fn func()) wui.Element {
	var key func()
	if k != btnPlain {
		key = returnMark
	}
	b := pushButtonWith(label, k, key)
	if disabled != nil {
		b.Disabled(read(disabled))
	}
	if focus {
		b.AutoFocus()
	}
	return pressOnReturn(b, act(fn))
}

// dlgButtonWhy 是灰着时说得出原因的主按钮（label 会变）：why 不空时变淡、点了和按 ⏎ 都没用，提示里写原因。不调 Disabled，
// 照 bannerButton：Tab 停得到它，读屏念得到原因。
func dlgButtonWhy(label func() string, k btnKind, why func() string, focus bool, fn func()) wui.Element {
	no, name := read(why), read(label)
	b := pushButtonWith(name, k, returnMark).Style(style.Dynamic(func() style.Attr {
		if no.Get() == "" {
			return style.Of()
		}
		off := buttonOff()
		return style.Of(off, style.Hover(off), style.Pressed(off))
	})).AccessDisabled(func() bool { return no.Get() != "" }).Tooltip(func() string {
		if w := no.Get(); w != "" {
			return withWhy(name.Get(), w)
		}
		return ""
	})
	if focus {
		b.AutoFocus()
	}
	return pressOnReturn(b, act(func() {
		if why() == "" {
			fn()
		}
	}))
}

// returnMark 是主按钮上字后面那个淡淡的 ⏎：读屏念按钮的名字，不念它。
func returnMark() { wui.Text("⏎").Style(style.FontSize(noteFont), style.Opacity(returnInk)) }

// pressOnReturn 让对话框底部的按钮点了、有焦点时按 ⏎ 都是 run。
func pressOnReturn(b wui.Element, run func()) wui.Element {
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

// returnInk 是主按钮上的 ⏎ 比字淡多少。
const returnInk = 0.6

// dlgCancel 是对话框的"取消"：Esc 和点遮罩也是它，键写在提示里。
func dlgCancel(fn func()) wui.Element {
	return dlgButton(i18n.T("取消"), btnPlain, nil, false, fn).Tooltip(i18n.T("取消（Esc）"))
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

// bannerButtonW 是写着 label 的横幅按钮多宽。
func bannerButtonW(label string) float32 {
	return textWidth(label, style.FontSize(noteFont), style.FontWeight(500)) + 2*bannerPadX
}

// liveBannerButton 是字和做的事会变的横幅按钮：一直是同一个按钮，变了键盘还在它上面。
func liveBannerButton(look func() bannerLook, fn func()) wui.Element {
	l := read(look)
	b := wui.ButtonBase().Label(func() string { return l.Get().label }).Style(style.Height(barCtlHeight), style.Padding(0, bannerPadX), style.Dynamic(func() style.Attr {
		k := btnPlain
		if l.Get().primary {
			k = btnPrimary
		}
		if l.Get().why == "" {
			return buttonLook(k)
		}
		off := buttonOff()
		return style.Of(buttonLook(k), off, style.Hover(off), style.Pressed(off)) // 没真的禁用（见 bannerButton），悬停和按下也得压住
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
		style.TextColor(t.Text), style.Hover(style.Background(gray(t, grayHover))), style.Pressed(style.Background(gray(t, grayPress)))).Tooltip(tip).Children(func() {
		wui.Text(label).Style(style.FontSize(noteFont), style.FontWeight(500), style.SingleLine(true))
	})
}

// textBtnPad 是 textButton 的字离它自己（悬停时的底）的边。
const textBtnPad = 6

// endText 让行尾的 textButton 的字到行的右边为止，和别的行的字对齐：它自己的留白算在外面。
func endText() style.Attr { return style.Margin(0, -textBtnPad, 0, 0) }

// startText 让自己占一行的 textButton 的字从这一行的左边起，和上下的字对齐。
func startText() style.Attr { return style.Margin(0, 0, 0, -textBtnPad) }

// textButton 是跟在一行字后面的小动作（摘要后面的"再读 5000"，最近搜索的"清除"）：次级色的字，悬停换正文色、
// 一层淡的灰底。用 Box，点它不把键盘从列表、输入框里拿走。
func textButton[L, T wui.StringValue](label L, tip T, fn func()) wui.Element {
	return textButtonOn(label, tip, nil, nil, fn)
}

// textButtonOn 同 textButton；on（listLook.on，nil 是从不）为真时它在选中（强调色）的行上，换成反白的底和字，不然看不清；
// cur（nil 是从不）为真时它是一排里现在的那个（图片工具条的 适应 / 100%）：灰胶囊、正文色的字。
func textButtonOn[L, T wui.StringValue](label L, tip T, on, cur func() bool, fn func()) wui.Element {
	t := theme()
	plain := style.Of(style.TextColor(t.TextMuted), style.Hover(style.TextColor(t.Text), style.Background(gray(t, grayHover))))
	b := wui.Box().Style(style.Padding(2, textBtnPad), style.Radius(ctlRadius), style.Cursor(style.CursorPointer), style.NoShrink(true)).Label(label)
	if on == nil && cur == nil {
		b.Style(plain)
	} else {
		b.Style(look(func() style.Attr {
			switch {
			case on != nil && on():
				return style.Of(style.TextColor(t.AccentText), style.Background(onAccentFill(t)))
			case cur != nil && cur():
				return style.Of(style.TextColor(t.Text), style.Background(gray(t, grayOn)))
			}
			return plain
		}))
	}
	tooltip(b, tip)
	return b.OnClick(fn).Children(func() {
		wui.Text(label).Style(style.FontSize(noteFont), style.FontWeight(500), style.SingleLine(true))
	})
}

// fieldLook 是一行高的输入框、下拉的样子；有键盘时的强调色边是 mygo 的。字色写明：不跟 dlgField 往下传的次级色。
func fieldLook() style.Attr {
	return style.Of(fieldBox(), style.Height(ctlHeight), style.MinHeight(0), style.PaddingY(4))
}

func fieldBox() style.Attr {
	t := theme()
	return style.Of(style.Radius(ctlRadius), style.Background(style.Palette.Surface), style.BorderWidth(1), style.BorderColor(fieldLine(t)),
		style.FontSize(bodyFont), style.TextColor(style.Palette.Text), style.PlaceholderColor(faintInk(t)))
}

// textField 是一行的输入框；连发的 ⏎ 不算提交（skipHeldReturn）。宽、等宽字体、名字由调的人接着设。
func textField(text *wui.Signal[string]) *wui.TextInputElement {
	in := wui.TextInput(text)
	in.Style(fieldLook(), style.PaddingX(fieldPadX))
	return skipHeldReturn(in)
}

// pathField 是填路径的 textField：放不下时，没在里面打字就省略开头、露出末尾（名字在那儿）。mygo 的单行框没有焦点时
// 总从头画起，所以末尾是盖在上面的一行字，点它点的是底下的框。⏎ 是 submit。
func pathField(path *wui.Signal[string], label string, submit func()) wui.Element {
	return wui.Column().Style(style.MinWidth(0)).Children(func() {
		in := textField(path).OnSubmit(submit)
		in.Label(label)
		when(func() bool { return path.Get() != "" && !in.Focused() }, func() {
			wui.Row().Style(style.Position(style.Absolute), style.Insets(1), style.PaddingX(fieldPadX-1), style.Radius(ctlRadius-1),
				style.Background(style.Palette.Surface), style.Align(style.Center)).PassThrough(true).AccessHidden(true).Children(func() {
				wui.Text(path).Style(style.FontSize(bodyFont), style.MinWidth(0), oneLine()).TruncateStart()
			})
		})
	})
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
	in.Style(style.Radius(ctlRadius), style.Background(style.Palette.Surface), style.BorderColor(fieldLine(t)), style.PlaceholderColor(faintInk(t)))
	return skipHeldReturn(in)
}

// searchBox 是单行的搜索框（文件树筛选、搜索页、历史、快捷键、设置）：左边放大镜，有字时右边有清空按钮，Esc 也是清空，
// 清空后焦点留在框里。撑满给它的宽度。
func searchBox(text *wui.Signal[string], label, placeholder string) *wui.TextInputElement {
	f := wui.SearchField(text).Placeholder(placeholder)
	f.Label(label).Style(fieldLook(), style.FontSize(noteFont), style.Grow(1), style.MinWidth(0)) // 左右留的地方给放大镜和清空按钮，不改
	return f
}

// boxedField 是右边带几个小按钮的输入框（搜索页的搜索框、替换框）：底和边画在外面这一层，键盘在里面时边是强调色。
// field 建里面的输入框（样子加上 inBox：自己没有底和边），tools 建右边的按钮（rowToolSize 高），框长成几行时它们留在第一行。
// mygo 里悬停压过 FocusWithin，所以键盘在里面时悬停的边也写成强调色。
func boxedField(field, tools func()) wui.Element {
	on := style.BorderColor(style.Palette.Accent)
	box := wui.Row()
	return box.Style(fieldBox(), style.Align(style.Start), style.Hover(style.BorderColor(style.Palette.BorderStrong)), style.FocusWithin(on),
		style.When(box.FocusWithin, style.Hover(on))).Children(func() {
		field()
		wui.Row().Style(style.Height(boxedLineH), style.Padding(0, 4, 0, 0), style.Align(style.Center), style.NoShrink(true)).Children(tools)
	})
}

// badField 是 bad 时 box（boxedField、textField）的边：框里写的不能用（正则写错了），红的，键盘在不在里面都是。
func badField(box wui.Element, bad func() bool) wui.Element {
	red := style.BorderColor(style.Palette.Danger)
	return box.Style(style.When(bad, red, style.Hover(red), style.Focused(red), style.FocusWithin(red)), style.When(func() bool { return bad() && box.FocusWithin() }, style.Hover(red)))
}

// boxedLineH 是 boxedField 里一行的高：上下的边画在外面那一层。
const boxedLineH = ctlHeight - 2

// 开关的轨道和勾选框的大小。
const (
	switchW, switchH = 36, 20
	checkSize        = 16
	switchTime       = 140 * time.Millisecond // 开关滑过去要多久
)

// switchBox 是开关。开着和主按钮一个颜色（primaryFace）：mygo 的 Switch 用强调色，深色主题里默认的黑是中灰，
// 开着、关着只差一点灰。名字由调的人接着设（Label，或设置行的 LabelledBy）。
func switchBox(on *wui.Signal[bool]) wui.Element {
	t := theme()
	fill, _, _, ink := primaryFace(t)
	off, knob := switchOff(t), switchKnob
	at := wui.AnimateTo(func() float32 {
		if on.Get() {
			return 1
		}
		return 0
	}, wui.Animation{Duration: switchTime, Ease: wui.EaseInOut})
	el := wui.SwitchBase(on).Style(style.Width(switchW), style.Height(switchH), style.Radius(pillRadius), style.NoShrink(true))
	el.Draw(func(p *wui.Painter, r wui.Rect) {
		const in = 2
		x, d := at.Peek(), r.H-2*in
		p.Fill(r, off.Mix(fill, x), r.H/2)
		k := wui.Rect{X: r.X + in + x*(r.W-r.H), Y: r.Y + in, W: d, H: d}
		p.Shadow(k, d/2, 0, 1, 3, 0, knobShadow)
		p.Fill(k, knob.Mix(ink, x), d/2)
	})
	wui.Effect(func() { at.Get(); el.Repaint() })
	return el
}

// checkBox 是带一句话的勾选框，点字也算；勾上和主按钮一个颜色，和 switchBox 一样。
func checkBox(checked *wui.Signal[bool], label string) wui.Element {
	t := theme()
	fill, _, _, ink := primaryFace(t)
	el := wui.CheckboxBase(checked).Label(label).Group().Style(style.Direction(style.Horizontal), style.Align(style.Center), style.Gap(8), style.NoShrink(true), style.Radius(tinyRadius))
	el.Children(func() {
		box := wui.Box().Style(style.Width(checkSize), style.Height(checkSize), style.Radius(tinyRadius), style.BorderWidth(1), style.NoShrink(true), style.Dynamic(func() style.Attr {
			if checked.Get() {
				return style.Of(style.Background(fill), style.BorderColor(style.Transparent))
			}
			return style.Of(style.Background(style.Palette.Background), style.BorderColor(style.Palette.BorderStrong), style.GroupHover(style.BorderColor(style.Palette.TextMuted)))
		}))
		box.Draw(func(p *wui.Painter, r wui.Rect) {
			if checked.Peek() {
				var tick wui.Path
				tick.MoveTo(r.X+r.W*0.22, r.Y+r.H*0.52).LineTo(r.X+r.W*0.42, r.Y+r.H*0.71).LineTo(r.X+r.W*0.78, r.Y+r.H*0.31)
				p.StrokePath(&tick, 2, ink)
			}
		})
		wui.Effect(func() { checked.Get(); box.Repaint() })
		wui.Text(label)
	})
	return el
}

// inBox 是 boxedField 里的输入框：没有自己的底和边。
func inBox() style.Attr {
	return style.Of(style.Background(style.Transparent), style.BorderWidth(0))
}

// selectBox 是一个下拉：和 textField 一样的底、边和高，名字一样靠左 fieldPadX。name（nil 是照写）给值换个显示的名字。
// 点开的列表是菜单的样子（menuLook），也不超过 menuMaxW；wui.SelectNamed 的列表没有地方给样子，所以用 SelectBase 自己拼。
func selectBox(cur *wui.Signal[string], values func() []string, name func(v string) string) wui.Element {
	if name == nil {
		name = func(v string) string { return v }
	}
	shown := func() string { return name(cur.Get()) }
	sel := wui.SelectBase(cur)
	el := sel.Trigger.Value(shown).Style(fieldLook(), style.Direction(style.Horizontal), style.Align(style.Center), style.Justify(style.SpaceBetween), style.Gap(8),
		style.PaddingX(fieldPadX), style.PaddingY(0), style.MinWidth(settingCtlW),
		style.Hover(style.Background(style.Palette.SurfaceHover)), style.Pressed(style.Background(style.Palette.SurfacePressed)))
	el.Children(func() {
		wui.Text(shown).Style(oneLine())
		wui.Icon(iconChevron).Style(style.FontSize(iconInline), style.TextColor(style.Palette.TextMuted), style.NoShrink(true))
	})
	sel.Popup(func(panel wui.Element) {
		panel.Style(menuLook(theme()), style.Padding(4), style.MaxWidth(menuMaxW))
		fill := func(v string, item wui.Element) { selectRow(item, v == cur.Peek(), name(v)) }
		vs := values()
		if len(vs) > selectAllMax {
			long := ""
			for _, v := range vs {
				if n := name(v); len(n) > len(long) {
					long = n
				}
			}
			panel.Style(style.Width(min(menuMaxW, menuWidth(long)+selectRowPad)))
			sel.Items(vs, fill).ItemLabel(name) // 它自己滚
			return
		}
		panel.Style(style.Overflow(style.Scroll))
		for _, v := range vs {
			fill(v, sel.Item(v))
		}
	})
	return el
}

// selectAllMax 是下拉的列表最多几项时一次画全；再多的（分支、终端配色）只画看得见的，没画的撑不开宽度，所以按字节最长的
// 那个名字算，selectRowPad 是一行里名字以外的宽：边线、列表和行的留白、打勾的那一格和它后面的空，再多留 2。
const (
	selectAllMax = 50
	selectRowPad = 2 + 8 + 16 + 12 + 8 + 2
	selectRowH   = 24 // mygo 画的菜单一项的高
)

// selectRow 是下拉列表里的一项，和菜单的项一样：前面是打勾的那一格，键盘和指针在哪一项哪一项就亮。
func selectRow(item wui.Element, on bool, name string) {
	item.Label(name).Style(style.Direction(style.Horizontal), style.Align(style.Center), style.Gap(8), style.Padding(4, 8), style.MinHeight(selectRowH),
		style.Radius(ctlRadius), style.NoShrink(true), style.Focused(style.Background(style.Palette.Accent), style.TextColor(style.Palette.AccentText)))
	item.Children(func() {
		mark := ""
		if on {
			mark = "✓"
		}
		wui.Text(mark).Style(style.Width(12), style.NoShrink(true))
		wui.Text(name).Style(oneLine())
	})
}
