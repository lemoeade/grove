package ui

import (
	s "github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/workspace"
)

// 这个文件是设置里的强调色和"选中行用淡底"。mygo 的主题跟着系统的强调色；选了别的强调色时在
// 浅色、深色两份主题上换掉 Accent 那几个颜色（applyAccent），交给窗口（followTheme）。列表的选中行默认是中性的灰底、
// 字不换色，列表有键盘时左边一道墨色的竖条（listLook）；设置里关掉淡底是 mygo 原来的实心强调色块、行上的字换成 AccentText。
//
// 少画：强调色只留给“这里是焦点 / 可以放”——焦点环、主按钮、勾选和开关、拖放的落点、对话框的信息 / 提问图标、
// 几处按类别分的色板（泳道、ours / theirs）、进度条。
// 别的角标、胶囊、横幅、文字按钮、图标都是灰的（gray 的底、TextMuted 或正文色的字）；带颜色的见 tones.go。
//
// 强调色有两种用法：给白字当底（Palette.Accent：实心的选中、开关、进度），和当字、当线、当淡底（accentInk：落点、开着的筛选、
// 拖条的线）。深色主题里默认的黑是中灰，拿它自己淡化就看不见了（落点只有 1.09:1），所以淡底和线都从 accentInk 算。

// accentColors 是能选的强调色（跟随系统的 "system" 不在这里）：浅色、深色主题各一个；
// darkText 是深色主题里强调色上的字，零值是白色（石墨的深色太浅，白字看不清）。
var accentColors = map[string]struct{ light, dark, darkText s.Color }{
	"black":    {s.Hex("#333333"), s.Hex("#5C5C61"), s.Color{}},        // 默认：中性的黑（浅色白字 12.6:1；深色是中灰配白字 6.6:1，开关的白钮看得清），界面里不剩带颜色的强调
	"blue":     {s.Hex("#0069CC"), s.Hex("#297AA0"), s.Color{}},        // VS Code 2026 的强调色（button.background），白字 5.4:1、深色 4.8:1
	"forest":   {s.Hex("#2B7A57"), s.Hex("#5DBB8C"), s.Hex("#0E1A14")}, // 白字 5.2:1；深色的白字只有 2.3:1，换墨绿的深字（7.6:1）
	"steel":    {s.Hex("#4E6E8E"), s.Hex("#8FA9C6"), s.Hex("#18181B")}, // 白字 5.3:1；深色的太亮，白字只有 2.4:1，换深字
	"ink":      {s.Hex("#3B5B84"), s.Hex("#7A9CC6"), s.Color{}},
	"graphite": {s.Hex("#6E7075"), s.Hex("#9A9CA3"), s.Hex("#18181B")},
	"teal":     {s.Hex("#2E8B78"), s.Hex("#4FB8A2"), s.Color{}},
	"indigo":   {s.Hex("#5E5CE6"), s.Hex("#7D7AFF"), s.Color{}},
}

// themeSettings 是设置里管主题的那几项，加上系统的外观设置（强调色、对比度、字号）。
type themeSettings struct {
	accent string
	frost  int
	prefs  wui.Preferences
}

// followTheme 让窗口的主题跟着设置和系统：三种窗口建的时候各调一次。
func followTheme(settings func() *workspace.Settings) {
	c := wui.Current()
	wui.Watch(read(func() themeSettings {
		set := settings()
		return themeSettings{accent: set.Accent, frost: set.FrostPercent(), prefs: c.Preferences()}
	}).Get, func(k, _ themeSettings) {
		frostPct.Store(int32(k.frost))
		light, dark := wui.LightTheme().WithPreferences(k.prefs), wui.DarkTheme().WithPreferences(k.prefs)
		applyAccent(settings(), light)
		applyAccent(settings(), dark)
		c.SetThemes(light, dark)
	})
}

// applyAccent 把界面的颜色（applyLook）和设置里的强调色套到主题 t 上。强调色跟随系统时不动。
// 悬停 / 按下浅色主题里深 8% / 16%，深色主题里亮 8% / 16%；选中的字和焦点环的透明度和 mygo 跟系统时一样，
// 高对比度时焦点环照旧不透明。
func applyAccent(set *workspace.Settings, t *wui.Theme) {
	applyLook(t) // look.go
	k, ok := accentColors[workspace.AccentOf(set.Accent)]
	if !ok {
		return
	}
	black, white := s.Hex("#000000"), s.Hex("#ffffff")
	solidFocus := t.Focus.A == 255
	c, to, text := k.light, black, white
	sel, focus := float32(0.25), float32(0.55)
	if t.Dark {
		c, to, sel, focus = k.dark, white, 0.4, 0.6
		if k.darkText.A > 0 {
			text = k.darkText
		}
	}
	t.Accent, t.AccentHover, t.AccentPressed, t.AccentText = c, c.Mix(to, 0.08), c.Mix(to, 0.16), text
	t.Selection, t.Focus = c.Alpha(sel), c.Alpha(focus)
	if solidFocus {
		t.Focus.A = 255
	}
}

// listLook 是一个列表的选中行怎么画，照 VS Code：满行、方的（弹出来的面板里是圆的，见 inset）。淡底（默认）时列表自己的选中块是透明的，由 row 画：
// 一层中性的灰，列表有键盘时左边再加一道墨色的竖条（焦点在编辑器里时树上的选中没有竖条）。设置里关掉淡底（solid）
// 是 mygo 原来的实心强调色块，行上的字换成 AccentText（fg、on）。
type listLook struct {
	solid bool
	inset bool            // 弹出来的面板里的列表（命令面板、⌃Tab）：四边留着空，选中块和补全列表、设置的导航一样是圆角的，没有竖条
	el    wui.Element     // 列表，建好之后才有
	over  *wui.Memo[bool] // 行多得要滚了，有滚动条（scrolls）；nil 是不会有
	barR  float32         // 滚动条离列表的右边多远（clearGrab）
}

// scrolls 告诉 lk 列表滚到哪记在 st 里：能滚的时候行尾的按钮要让开滚动条（room）。
func (lk *listLook) scrolls(st *wui.ScrollState) {
	lk.over = wui.NewMemo(func() bool { return st.MaxY() > 0.5 }) // mygo 也是超出半点才有滚动条
}

// room 是滚动条占掉行的右边多宽，不能滚时是 0。它盖在行上，按下先归它：底下的按钮看得见、点不着，点一下列表翻一页。
func (lk *listLook) room() float32 {
	if lk.over == nil || !lk.over.Get() {
		return 0
	}
	return lk.barR + theme().ScrollbarStyle.TrackWidth
}

// newListLook 照设置给列表一个 listLook。
func newListLook(set *workspace.Settings) *listLook {
	return &listLook{solid: set.SolidSelection}
}

// lookList 给列表 l 套上行的样子：方的、悬停、选中块；行里有输入框时字母归它（fieldsType）。hover 为假时不画悬停的底
// （命令面板：选中跟着鼠标走，悬停就是选中）。
func lookList[T any, K comparable](lk *listLook, l *wui.ListElement[T, K], hover bool) *wui.ListElement[T, K] {
	lk.el = l.Element
	over, chosen := rowFills(theme()).hover, s.Transparent // 选中的行悬停时还是选中的样子
	if lk.solid {
		over, chosen = theme().SurfaceHover, theme().Accent
	}
	if !hover {
		over = s.Transparent
	}
	row := s.Of(s.Radius(lk.radius()), s.Hover(s.Background(over)), s.Checked(s.Background(chosen)))
	if lk.solid { // SelectionColor 会把行的样子换回列表原来的，RowStyle 要在后面
		l.KeepAccent()
	} else {
		l.SelectionColor(s.Transparent)
	}
	fieldsType(l.Element)
	return l.RowStyle(row)
}

// fieldsType 让列表的行里的输入框（提交框、文件树的改名、变基的提交信息）打得进字。有 RowLabel 的列表按字母跳到那个名字的行，
// 键盘在行里的框上时，键冒泡上来也被它接走，而 macOS 只给没人接的键出字。mygo 没有关掉这个的口子，但窗口有这个键的快捷键时
// 列表让开，快捷键又让着正在打字的框（Context.FocusTakesText）：键盘在行里时登记一份什么也不做的。
func fieldsType(list wui.Element) {
	wui.Show(func() bool { return list.FocusWithin() && !list.Focused() }, func() {
		for _, mods := range []wui.Modifiers{0, wui.Shift} {
			for k := wui.KeyA; k <= wui.KeyZ; k++ {
				wui.Shortcut(mods, k, func() {})
			}
			for k := wui.Key0; k <= wui.Key9; k++ {
				wui.Shortcut(mods, k, func() {})
			}
			wui.Shortcut(mods, wui.KeySpace, func() {})
		}
	})
}

// on 是"这一行现在按在强调色上画"：实心选中、又选中了。淡底时是 nil：永远不是，行里的颜色不用跟着选中变。
func (l *listLook) on(r wui.ListRow) func() bool {
	if !l.solid {
		return nil
	}
	return r.Selected
}

// onAccentText 是平时颜色 c 的字：on 为真（在强调色的选中块上）时换成 AccentText。
func onAccentText(on func() bool, c s.Color) s.Attr {
	return onColor(on, c, theme().AccentText)
}

// chipBack 是行上的小胶囊、小图标块平时底色 c 的底：on 为真（在强调色的选中块上）时换成 22% 的 AccentText。
func chipBack(on func() bool, c s.Color) s.Attr {
	t := theme()
	return s.Background(func() s.Color {
		if on != nil && on() {
			return onAccentFill(t)
		}
		return c
	})
}

// radius 是选中块的圆角：贴着面板两边的满行是方的，四边留着空的是圆的。
func (l *listLook) radius() float32 {
	if l.inset {
		return ctlRadius
	}
	return 0
}

// row 建列表的一行：选中的行底下铺一层满行的灰，列表有键盘时左边再加一道竖条。都是满行、方的，
// 多选时上下相邻的几行自己就接成一整块、一整条（inset 的没有多选，也没有竖条）。
func (l *listLook) row(r wui.ListRow, fn func()) wui.Element {
	if l.solid {
		fn()
		return wui.Element{}
	}
	t := theme()
	fill, bar := rowFills(t).selected, t.Text
	type state struct{ sel, active bool }
	st := wui.NewMemo(func() state {
		sel := r.Selected()
		return state{sel, sel && !l.inset && l.el.Valid() && l.el.FocusWithin()}
	})
	box := wui.Box().Style(s.NoShrink(true)).Children(fn)
	box.Draw(func(p *wui.Painter, rc wui.Rect) {
		v := st.Peek()
		if v.sel {
			p.Fill(rc, fill, l.radius())
		}
		if v.active {
			p.Fill(wui.Rect{X: rc.X, Y: rc.Y, W: rowBarW, H: rc.H}, bar, 0)
		}
	})
	wui.Watch(st.Get, func(_, _ state) { box.Repaint() })
	return box
}

// rowBarW 是有键盘的选中行左边那道竖条的宽。
const rowBarW = 3

// rowFills 是列表行的两档底色，都是中性的灰：悬停和选中。
func rowFills(t *wui.Theme) (f struct{ hover, selected s.Color }) {
	f.hover = gray(t, grayRow)
	f.selected = pick(t, s.Hex("#e4e4e8"), s.Hex("#34363a"))
	return f
}

// plainRow 是不在列表里的一行（打开的编辑器、最近搜索、工作树的终端）的样子，和 listLook 画的列表行一样：
// 悬停的底，cur 为真（它是"当前"的那个；nil 是从不）时是选中的底，设置里关掉淡底（solid）时是实心的强调色。
func plainRow(cur func() bool, solid bool) s.Attr {
	t := theme()
	f := rowFills(t)
	over, chosen := f.hover, f.selected
	if solid {
		over, chosen = t.SurfaceHover, t.Accent
	}
	base := s.Of(s.Align(s.Center), s.Cursor(s.CursorPointer), s.NoShrink(true))
	if cur == nil {
		return s.Of(base, s.Hover(s.Background(over)))
	}
	return s.Of(base, s.Dynamic(func() s.Attr {
		if cur() {
			return s.Background(chosen)
		}
		return s.Hover(s.Background(over))
	}))
}

// onAccentFill、onAccentFaint 是实心的强调色块上面的淡底（小胶囊、小按钮）和淡字：都从 AccentText 算。
func onAccentFill(t *wui.Theme) s.Color  { return t.AccentText.Alpha(0.22) }
func onAccentFaint(t *wui.Theme) s.Color { return t.AccentText.Alpha(0.75) }

// accentWash 是强调色的淡底：开着的筛选开关、能放下的落点。accentLine 是强调色的线：落点的边、插入线、拖条正中那道。
func accentWash(t *wui.Theme) s.Color { return accentInk(t).Alpha(0.12) }
func accentLine(t *wui.Theme) s.Color { return accentInk(t).Alpha(0.6) }

// accentRows 是点行号选中的那几行（按行暂存）：盖在变更色的淡底上也要看得出，所以比 accentWash 浓一点；再浓就压住了字和变更色。
func accentRows(t *wui.Theme) s.Color { return accentInk(t).Alpha(0.15) }

// dropLook 是能放下的落点（文件树的目录和仓库、标签条、编辑器和终端的一格）：淡底加一圈里面的线，只有这一种画法。
// 线用往里的阴影画，不占地方，拖到上面时行里的东西不挪。
func dropLook(t *wui.Theme) s.Attr {
	return s.Of(s.Background(accentWash(t)), innerRing(accentLine(t), dropRingW))
}

// dropRingW 是落点那一圈线的宽；插入线（标签之间、仓库行之间）是 dropLineW。
const (
	dropRingW = 1.5
	dropLineW = 2
)

// innerRing 是贴着里边的一圈线，不像 BorderWidth 那样占地方。
func innerRing(c s.Color, w float32) s.Attr {
	return s.Shadow(s.BoxShadow{Spread: w, Color: c, Inset: true})
}

// primaryFace 是主按钮的四种颜色。默认的黑在深色主题里是中灰（给开关、选中的字当底的），做主按钮和次要按钮分不开：
// 反过来用浅底深字（正文色的底、侧栏色的字，11:1）。别的强调色照旧。
func primaryFace(t *wui.Theme) (base, hover, press, fg s.Color) {
	if t.Dark && t.Accent == accentColors["black"].dark {
		black, white := s.Hex("#000000"), s.Hex("#ffffff")
		return t.Text, t.Text.Mix(white, 0.3), t.Text.Mix(black, 0.12), sideDark
	}
	return t.Accent, t.AccentHover, t.AccentPressed, t.AccentText
}
