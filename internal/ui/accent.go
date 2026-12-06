package ui

import (
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/workspace"
)

// 这个文件是设置里的强调色和"选中行用淡底"。mygo 的主题跟着系统的强调色；选了别的强调色时，每帧开头
// （root、设置窗口、关于窗口）在这一帧的主题上换掉 Accent 那几个颜色（applyAccent）。列表的选中行默认是淡底：
// 强调色淡淡的一层、字不换色、左边一道强调色的竖条，列表没有键盘时换成中性的灰（listLook）；关掉淡底是 mygo 原来的实心块、行上的字换成 AccentText。
//
// 少画：强调色只留给“这里是当前 / 焦点 / 可以放”——焦点环、主按钮、勾选和开关、当前标签组和底栏标签的 2 pt 条、
// 选中行的底和竖条、拖放的落点、搜索命中的高亮、对话框的信息 / 提问图标、几处按类别分的色板（泳道、ours / theirs、R / C）、进度条。
// 别的角标、胶囊、横幅、文字按钮、图标都是灰的（quietFill 的底、TextMuted 或正文色的字）。

// accentColors 是能选的强调色（跟随系统的 "system" 不在这里）：浅色、深色主题各一个；
// darkText 是深色主题里强调色上的字，零值是白色（石墨的深色太浅，白字看不清）。
var accentColors = map[string]struct{ light, dark, darkText wui.Color }{
	"black":    {wui.Hex("#333333"), wui.Hex("#5C5C61"), wui.Color{}},        // 默认：中性的黑（浅色白字 12.6:1；深色是中灰配白字 6.6:1，开关的白钮看得清），界面里不剩带颜色的强调
	"blue":     {wui.Hex("#0069CC"), wui.Hex("#297AA0"), wui.Color{}},        // VS Code 2026 的强调色（button.background），白字 5.4:1、深色 4.8:1
	"forest":   {wui.Hex("#2B7A57"), wui.Hex("#5DBB8C"), wui.Hex("#0E1A14")}, // 白字 5.2:1；深色的白字只有 2.3:1，换墨绿的深字（7.6:1）
	"steel":    {wui.Hex("#4E6E8E"), wui.Hex("#8FA9C6"), wui.Hex("#18181B")}, // 白字 5.3:1；深色的太亮，白字只有 2.4:1，换深字
	"ink":      {wui.Hex("#3B5B84"), wui.Hex("#7A9CC6"), wui.Color{}},
	"graphite": {wui.Hex("#6E7075"), wui.Hex("#9A9CA3"), wui.Hex("#18181B")},
	"teal":     {wui.Hex("#2E8B78"), wui.Hex("#4FB8A2"), wui.Color{}},
	"indigo":   {wui.Hex("#5E5CE6"), wui.Hex("#7D7AFF"), wui.Color{}},
}

// applyAccent 把设置里的强调色套到这一帧的主题 t 上（mygo 每帧给一份新的，可以直接改）。跟随系统时不动。
// 悬停 / 按下浅色主题里深 8% / 16%，深色主题里亮 8% / 16%；选中的字和焦点环的透明度和 mygo 跟系统时一样，
// 高对比度时焦点环照旧不透明。
func applyAccent(set *workspace.Settings, t *wui.Theme) {
	setLook(set) // 风格（look.go）也在每帧开头这里套
	applyLook(t)
	k, ok := accentColors[workspace.AccentOf(set.Accent)]
	if !ok {
		return
	}
	black, white := wui.Hex("#000000"), wui.Hex("#ffffff")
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

// onAccent 是这一行要不要按"在强调色上"画（字、图标换成 AccentText）：选中了、选中行又是实心的。
func onAccent(set *workspace.Settings, sel bool) bool { return sel && set.SolidSelection }

// listLook 是一个列表的选中行怎么画。mygo 的列表拿建列表时的主题画选中块（Accent 的底、AccentText 的字），
// 行也在这份主题下建；淡底时建列表用一份 Accent 换成透明、AccentText 换成正文色、SurfaceHover 换成更淡的悬停色的主题，
// 选中块的底由 row 自己画：列表有键盘时是强调色淡淡的一层加左边一道竖条（活动选中），没有时是中性的灰（非活动选中，
// 和 VS Code 一样，焦点在编辑器里时树上的选中变灰）。悬停 < 非活动选中 < 活动选中，三档都从主题的颜色来（softFills）。
// 行里的东西（按钮、勾选框、胶囊）还在真的主题下建。实心、圆角又没改时 list 就是 c.Theme()，什么都不换。
type listLook struct {
	soft   bool
	active bool         // 选中行总按活动选中画（命令面板：键盘在输入框里，上下键移的是列表）
	list   *wui.Theme   // 建列表用的
	real   *wui.Theme   // 建行用的（淡底时）：真的主题，圆角和列表一样
	chosen map[int]bool // 这一帧建过的行选没选中（rows 记）：连着选中的几行底色和竖条接成一片
}

type listLookLocalKey struct{}

// listLookCache 挂在窗口根的 wui.Local 上，缓存最多 4 组列表派生主题，稳态帧免去拷贝整份 wui.Theme。
type listLookCache struct {
	slots [4]listLookCacheEntry
	next  int
}

func newListLookCache() listLookCache { return listLookCache{} }

// newListLook 照设置给列表一个 listLook；radius > 0 时选中块的圆角换成它（侧栏那样内缩的圆角行）。
func newListLook(set *workspace.Settings, c *wui.Context, radius float32) *listLook {
	t := c.Theme()
	soft, vs := !set.SolidSelection, vscode()
	key := listLookCacheKey{theme: *t, soft: soft, radius: radius, vs: vs}
	cache := wui.Local(c.Root(), listLookLocalKey{}, newListLookCache)
	for i := range cache.slots {
		e := &cache.slots[i]
		if e.valid && e.key == key {
			return &listLook{soft: soft, list: &e.list, real: &e.real}
		}
	}
	realT, listT := *t, *t
	if radius > 0 && radius != t.Radius {
		realT.Radius = radius
		listT = realT
	}
	if vs && !soft && t.Radius != 0 { // VS Code 风格的选中块是方的；行里的按钮、胶囊还按真的主题的圆角
		listT.Radius = 0
	}
	if soft {
		listT = realT
		// mygo v0.11+ 非聚焦列表选中行默认铺 Theme.SurfacePressed，淡底模式下也清零，交由 rowAt 统一绘制活动/非活动底色
		listT.Accent, listT.AccentText, listT.SurfacePressed = wui.Color{}, t.Text, wui.Color{}
		listT.SurfaceHover = softFills(t).hover
		if vs { // mygo 的列表按这份主题的圆角画悬停块：VS Code 的悬停和选中一样是满行、方的
			listT.Radius = 0
		}
	}
	slot := &cache.slots[cache.next%len(cache.slots)]
	cache.next++
	*slot = listLookCacheEntry{valid: true, key: key, list: listT, real: realT}
	return &listLook{soft: soft, list: &slot.list, real: &slot.real}
}

// noHover 让列表不画悬停的底（命令面板：选中跟着鼠标走，悬停就是选中）。
func (l *listLook) noHover() {
	lt := *l.list
	lt.SurfaceHover = wui.Color{}
	l.list = &lt
}

// softAlpha 是淡底的选中行（活动选中）上强调色的透明度。
func softAlpha(t *wui.Theme) float32 {
	if t.Dark {
		return 0.28
	}
	return 0.2 // 钢蓝、石墨很灰，再淡就和非活动选中的灰分不开了
}

// softFills 是淡底列表行的三档底色：悬停是字色 4%（深色 6%），非活动选中是字色 8%（深色 12%），
// 活动选中是强调色 softAlpha。深色主题里 mygo 的 SurfaceHover 和淡底的选中几乎一样亮，所以悬停也换掉。
func softFills(t *wui.Theme) (f struct{ hover, inactive, active wui.Color }) {
	if vscode() { // VS Code 2026 的列表全是中性的灰：list.hoverBackground、inactiveSelectionBackground、activeSelectionBackground；
		// 活动选中另外描一道 focusBorder 的框（rowAt）
		f.hover = pick(t, wui.RGBA(0, 0, 0, 0x14/255.0), wui.RGBA(255, 255, 255, 0x14/255.0))
		f.inactive = pick(t, wui.Hex("#dadada").Alpha(0x99/255.0), wui.Hex("#2c2d2e"))
		f.active = pick(t, wui.RGBA(0, 0, 0, 0x25/255.0), wui.RGBA(255, 255, 255, 0x22/255.0))
		return f
	}
	f.hover, f.inactive = t.Text.Alpha(0.04), t.Text.Alpha(0.08)
	if t.Dark {
		f.hover, f.inactive = t.Text.Alpha(0.06), t.Text.Alpha(0.12)
	}
	f.active = accentTint(t).Alpha(softAlpha(t))
	return f
}

// prep 按当前选中样式同步 ListState.KeepAccent：实心模式下保持强调色（与 onAccent 的 AccentText 字色一致）。
func (l *listLook) prep(st *wui.ListState) *wui.ListState {
	st.KeepAccent = !l.soft
	return st
}

// build 在列表的主题下建 fn 里的列表。
func (l *listLook) build(c *wui.Context, fn func()) {
	if l.list == c.Theme() {
		fn()
		return
	}
	withTheme(c, l.list, fn)
}

// rows 包一层列表的行函数（见 row）。
func (l *listLook) rows(fn func(wui.ListRow)) func(wui.ListRow) {
	if !l.soft {
		return fn
	}
	vs := vscode()
	return func(row wui.ListRow) {
		sel := row.Selected()
		// 仅 Grove 风格在绘制相邻多选行时需要 chosen 表（VS Code 风格始终满行无圆角拼接，不分配 map）
		if !vs && sel {
			if l.chosen == nil {
				l.chosen = map[int]bool{}
			}
			l.chosen[row.Index] = true
		}
		l.rowAt(row.Context, row.Index, sel, row.ListFocused(), func() { fn(row) })
	}
}

// row 建一行：淡底时换回真的主题建。选中的行底下铺一层满行的底，列表有键盘时是强调色的淡底、
// 左边再加一道强调色的竖条，没有时是中性的灰、不加竖条。
func (l *listLook) row(c *wui.Context, sel, focused bool, fn func()) {
	l.rowAt(c, -1, sel, focused, fn)
}

// rowAt 同 row，i 是这一行在列表里的下标（不知道是 -1）。多选时上下相邻的行也选中的话，这一行的底在那一边
// 不留圆角、竖条通到行边，几行接成一整块、一整条（Finder、VS Code 都这样），不是一格一格的。
// 邻行选没选中等画的时候才看（chosen 在建行时记，下面那行这时还没建），所以底和竖条都在 Draw 里画。
func (l *listLook) rowAt(c *wui.Context, i int, sel, focused bool, fn func()) {
	if !l.soft {
		fn()
		return
	}
	withTheme(c, l.real, func() {
		// 选中块的底画在一层包着整行的 Box 上：mygo 的绝对定位子元素画在正常子元素上面，铺一层 Absolute 的底会盖住字、
		// 还会挡住点击。没选中的行也包一层（透明），这样选中与否行里元素的层级不变，悬停、提示、拖动的状态不会断。
		fill := wui.Color{}
		active := focused || l.active
		if sel {
			f := softFills(l.real)
			fill = f.inactive
			if active {
				fill = f.active
			}
		}
		bar := l.real.Accent
		rad := l.real.Radius
		if vscode() { // VS Code 的列表：满行、方的；活动选中只是深一档的灰，不画竖条，也不描 VS Code 那道 focusOutline 的蓝框（太花）
			box := wui.Box(c).Shrink(0).Children(fn)
			if sel {
				box.Background(fill)
			}
			return
		}
		box := wui.Box(c).Shrink(0).Radius(rad).Children(fn)
		if sel {
			box.Draw(func(p *wui.Painter, r wui.Rect) {
				up, down := i > 0 && l.chosen[i-1], i >= 0 && l.chosen[i+1]
				fr, br := [4]float32{rad, rad, rad, rad}, [4]float32{1, 1, 1, 1}
				top, bottom := float32(softBarInset), float32(softBarInset)
				if up {
					fr[0], fr[1], br[0], br[1], top = 0, 0, 0, 0, 0
				}
				if down {
					fr[2], fr[3], br[2], br[3], bottom = 0, 0, 0, 0, 0
				}
				p.FillRadii(r, fr, fill)
				if active {
					p.FillRadii(wui.Rect{X: r.X, Y: r.Y + top, W: softBarW, H: r.H - top - bottom}, br, bar)
				}
			})
		}
	})
}

// softBarInset 是淡底选中行左边竖条上下离行边的距离；softBarW 是竖条的宽。
const (
	softBarInset = 4
	softBarW     = 3
)

// quietFill 是少画以后灰胶囊、灰角标的底：浅色字色 7%，深色 12%。
func quietFill(t *wui.Theme) wui.Color {
	if t.Dark {
		return t.Text.Alpha(0.12)
	}
	return t.Text.Alpha(0.07)
}

// bannerFill 是标签上面那些横幅（终端快照、设置文档、搜索编辑器、替换预览、选中几行、变基）的底：浅色字色 5%，深色 8%。
func bannerFill(t *wui.Theme) wui.Color {
	if t.Dark {
		return t.Text.Alpha(0.08)
	}
	return t.Text.Alpha(0.05)
}
