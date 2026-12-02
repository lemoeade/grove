package ui

import (
	"path/filepath"
	"strings"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/search"
	"github.com/lemoeade/grove/internal/workspace"
)

// paletteRows 是面板列表最多同时显示几行，多了滚动。
const (
	paletteRows = 12
	paletteRowH = 28
)

// paletteAppActs 是 palette（连同它传下去的函数）用到的 App 方法。
type paletteAppActs interface {
	ListSel(l app.ListID, r *app.Repo) *int
}

// palette 是快速打开 / 命令面板（⌘P、⇧⌘P、⌘K）：窗口上方居中的浮层，输入框加列表。
// ↑ ↓ 选，回车或点一项执行，Esc 或点外面关掉。按输入的开头分哪几种模式、每项做什么见 app/palette.go。
func palette(win *app.Window, wsp *app.Workspace, actApp paletteAppActs, actPalette app.PaletteMod, actWin app.WinMod, c *wui.Context) {
	p, v := actPalette.State(), wsOf(win, wsp)
	if !p.Open {
		v.palShown = false
		return
	}
	if !v.palShown { // 刚打开：指针上一帧的位置作废（面板开在不动的指针下面不算动）
		v.palShown, v.palPtrIn = true, false
	}
	actPalette.UpdatePalette()
	t := c.Theme()
	open, text := actPalette.PaletteInputs()
	wui.DialogBase(c, open, func(back, panel wui.Element) {
		back.Justify(wui.Start).Padding(56, 16, 16, 16)
		frostFill(c, panel.Width(640).Padding(6).Gap(4).Radius(dlgRadius), paletteBg(t)).Border(1, t.Border).
			Shadow(shadowDialog()) // 和 dialogFrame 一样的圆角、阴影；磨砂的（frost.go）
		paletteHeading(c, p)
		wui.Row(c).Padding(2, 8).Gap(8).AlignItems(wui.Center).Children(func() {
			// 一直是放大镜：命令模式的 ">" 已经在输入框里了，图标再换成 › 就成了 "› >"；改名时是铅笔
			ic := iconSearch
			label, hint := i18n.T("快速打开或命令"), i18n.T("按名字找文件；> 命令，>git 运行 git 命令，:行号 跳行")
			switch p.Mode() { // 语言服务器的写操作借面板问（app/lsprename.go、lspaction.go）
			case app.PaletteRename:
				ic, label, hint = iconPencil, i18n.T("新名字"), i18n.T("输入新名字，回车改名")
			case app.PaletteCodeAction:
				label, hint = i18n.T("代码操作"), i18n.T("筛选代码操作，回车执行")
			}
			wui.Icon(c, ic).FontSize(iconTool).TextColor(t.TextMuted)
			in := wui.TextInputBase(c.Key("in"), text).Label(label).
				Placeholder(hint).FontSize(14).Grow(1).MinWidth(0).Height(30).AutoFocus().
				OnTextKey(func(k wui.TextKey) bool {
					switch {
					case k.Mods == wui.Alt && k.Key == wui.KeyEnter:
						actPalette.AcceptPaletteSide(p.Sel) // 文件项在侧边打开
					case k.Mods != 0:
						return false
					case k.Key == wui.KeyDown:
						actPalette.MovePalette(1)
					case k.Key == wui.KeyUp:
						actPalette.MovePalette(-1)
					default:
						return false
					}
					return true
				})
			if p.TakeSelectAll() { // 改名：旧名字选着，直接打字就换掉
				in.Focus().SetTextSelection(0, len([]rune(p.Text)))
			}
			if in.Submitted() {
				actPalette.AcceptPalette(p.Sel)
			}
		})
		if note := p.Busy(); note != "" {
			wui.Row(c).Gap(6).AlignItems(wui.Center).Padding(0, 10, 2, 10).Children(func() {
				wui.Spinner(c)
				wui.Text(c, note).FontSize(11).TextColor(t.TextMuted).SingleLine().Ellipsis("…").MinWidth(0).Tooltip(note)
			})
		} else if p.Note != "" {
			wui.Text(c, p.Note).FontSize(11).TextColor(t.TextMuted).Padding(0, 10, 2, 10).SingleLine().Ellipsis("…").Tooltip(p.Note)
		}
		if len(p.Items) == 0 {
			return
		}
		wui.Divider(c)
		paletteList(win.Settings(), wsp.PaletteView(), wsOf(win, wsp), actPalette, actApp, actWin, c, panel)
	})
	if !p.Open {
		actPalette.ClosePalette()
	}
}

// paletteHeading 是改名、代码操作模式在输入框上面的一行：做什么、对着的符号（等宽）、哪个语言服务器（灰），
// 如“重命名 helper · gopls”。普通模式没有。
func paletteHeading(c *wui.Context, p *app.PaletteState) {
	what, sym, server := p.Heading()
	if what == "" {
		return
	}
	t := c.Theme()
	label := what
	if sym != "" {
		label += " " + sym
	}
	if server != "" {
		label += " · " + server
	}
	wui.Row(c).Padding(4, 10, 0, 10).Gap(5).AlignItems(wui.Baseline).MinWidth(0).Label(label).Children(func() {
		wui.Text(c, what).FontSize(noteFont).FontWeight(600).TextColor(t.Text).SingleLine().Shrink(0)
		if sym != "" {
			wui.Text(c, sym).Font(mono()).FontSize(noteFont).FontWeight(600).TextColor(t.Accent).SingleLine().Ellipsis("…").MinWidth(0).Shrink(1)
		}
		if server != "" {
			wui.Text(c, "· "+server).FontSize(11.5).TextColor(t.TextMuted).SingleLine().Shrink(0)
		}
	})
}

// paletteListPaletteActs 是 paletteList 要命令面板模块做的事（app.PaletteMod 满足它）。
type paletteListPaletteActs interface {
	AcceptPalette(i int)
	SelectPaletteRow(i int)
}

// paletteListAppActs 是 paletteList 要应用做的事（*app.App 满足它）。
type paletteListAppActs interface {
	ListSel(l app.ListID, r *app.Repo) *int
}

// paletteListWinActs 是 paletteList 要窗口模块做的事（app.WinMod 满足它）。
type paletteListWinActs interface {
	TakeListReq(l app.ListID, built bool) (app.ListReq, bool)
}

// paletteList 是面板的列表：文件（名字、灰的仓库和目录，命中的字高亮）、命令（名字、分组、快捷键）、git 命令。
//
// 鼠标和键盘共用一个选中（Spotlight 那样）：指针在面板里动了，选中就跟到它下面那行，所以不画悬停的底，
// 不然键盘移走选中以后指针下面还剩一块灰，像选中了两行。指针位置拿 panel 的（不随列表滚），
// 面板开在不动的指针下面、上下键、滚轮都不会把选中拽到指针那行。
func paletteList(set *workspace.Settings, pal *app.PaletteState, ws *wsView, actPalette paletteListPaletteActs, actApp paletteListAppActs, actWin paletteListWinActs, c *wui.Context, panel wui.Element) {
	p, v := pal, ws
	ws.paletteList.Selected = actApp.ListSel(app.ListPalette, nil)
	listReq(actWin.TakeListReq, c, app.ListPalette, &ws.paletteList, false)
	ws.paletteList.Label = func(i int) string {
		it := p.Items[i]
		switch it.Kind {
		case app.ItemFile:
			return i18n.Tf("打开 %s", it.Text)
		case app.ItemCommand:
			return i18n.Tf("命令 %s", it.Text)
		case app.ItemCodeAction:
			if it.Off {
				return i18n.Tf("%s，不能用：%s", it.Text, it.Detail)
			}
			if it.Preferred {
				return i18n.Tf("代码操作 %s", it.Text) + i18n.Comma() + i18n.T("推荐") + i18n.Comma() + it.Detail
			}
			return i18n.Tf("代码操作 %s", it.Text) + i18n.Comma() + it.Detail
		case app.ItemRename:
			if it.Off {
				return i18n.Tf("%s，不能用：%s", it.Text, it.Detail)
			}
		case app.ItemProfile:
			return i18n.Tf("用 %s 新建终端", it.Text)
		case app.ItemTask:
			return i18n.Tf("运行 %s", it.Text)
		case app.ItemSymbol:
			if it.Loc != "" {
				return i18n.Tf("%s，在 %s", it.Text, it.Loc)
			}
		}
		return it.Text
	}
	x, y, in := panel.PointerPosition()
	moved := in && v.palPtrIn && (x != v.palPtrX || y != v.palPtrY)
	v.palPtrX, v.palPtrY, v.palPtrIn = x, y, in
	clicked, hovered := -1, -1
	h := float32(min(len(p.Items), paletteRows) * paletteRowH)
	// 出滚动条时行的右边让出滚动条的宽，快捷键、右边的灰字不压在滑块底下
	right := float32(10)
	if len(p.Items) > paletteRows {
		t := c.Theme()
		w := t.ScrollbarStyle.TrackWidth // VS Code 风格 10；Grove 风格没设，按 mygo 的细滚动条
		if w <= 0 {
			w = t.ScrollbarWidth
		}
		right += max(w, 6)
	}
	l := newListLook(set, c, 0)
	l.active = true // 键盘在输入框里，上下键移的是这个列表
	l.noHover()
	l.build(c, func() {
		wui.List(c, &ws.paletteList, len(p.Items)).Height(h).Shrink(0).Rows(l.rows(func(row wui.ListRow) {
			if row.Hovered() {
				hovered = row.Index
			}
			if paletteRow(set, pal, row, p.Items[row.Index], right) {
				clicked = row.Index
			}
		}))
	})
	if moved && hovered >= 0 && hovered != p.Sel {
		actPalette.SelectPaletteRow(hovered)
		c.Invalidate() // 这一帧的行已经按旧的选中画了
	}
	if clicked >= 0 {
		actPalette.AcceptPalette(clicked)
	}
}

// paletteRow 画一项，返回它是不是被点了；right 是行右边的内边距（出滚动条时加宽）。
func paletteRow(set *workspace.Settings, pal *app.PaletteState, row wui.ListRow, it app.PaletteItem, right float32) bool {
	c := row.Context
	t := c.Theme()
	// 选中的行由列表画成强调色，上面的字跟着换成强调色上的字（淡底时不换）
	sel := onAccent(set, row.Selected())
	text, muted, hl := t.Text, t.TextMuted, t.Accent.Alpha(0.22)
	if sel {
		text, muted, hl = t.AccentText, t.AccentText.Alpha(0.75), t.AccentText.Alpha(0.28)
	}
	if it.Off {
		text = muted.Alpha(0.7)
	}
	left := float32(10)
	if it.Under {
		left = 30 // "名字@符号"：符号缩在文件下面
	}
	el := wui.Row(c).Height(paletteRowH).Padding(0, right, 0, left).Gap(8).AlignItems(wui.Center).Cursor(wui.CursorPointer)
	el.Children(func() {
		switch it.Kind {
		case app.ItemFile:
			name, dir := it.Text[it.Name:], strings.TrimSuffix(it.Text[:it.Name], "/")
			fileGlyph(set, c, name, sel).Shrink(0)
			hitSpans(c, name, it.Hits, it.Name, 13, text, hl).Shrink(0).MaxWidth(360)
			hitSpans(c, dir, it.Hits, 0, 11.5, muted, hl).MinWidth(0).Shrink(1)
			wui.Spacer(c).Grow(1)
			if it.Recent {
				wui.Text(c, i18n.T("最近打开")).FontSize(10.5).TextColor(muted).SingleLine().Shrink(0)
			}
		case app.ItemCodeAction, app.ItemRename:
			actionRow(pal, c, it, sel, text, muted, hl)
		case app.ItemCommand:
			hitSpans(c, it.Text, it.Hits, 0, 13, text, hl).MinWidth(0).Shrink(1)
			wui.Text(c, it.Detail).FontSize(11).TextColor(muted).SingleLine().Shrink(0)
			wui.Spacer(c).Grow(1)
			if it.Keys != "" {
				wui.Text(c, it.Keys).FontSize(11.5).TextColor(muted).SingleLine().Shrink(0)
			}
		case app.ItemGit, app.ItemGitHistory, app.ItemTerm:
			ic := iconTerminal
			if it.Kind == app.ItemGitHistory {
				ic = iconHistory
			}
			wui.Icon(c, ic).FontSize(iconRow).TextColor(muted).Shrink(0)
			wui.Text(c, it.Text).Font(mono()).FontSize(bodyFont).TextColor(text).SingleLine().Ellipsis("…").MinWidth(0).Shrink(1)
			wui.Spacer(c).Grow(1)
			wui.Text(c, it.Detail).FontSize(11).TextColor(muted).SingleLine().Shrink(0)
		case app.ItemSymbol:
			glyph := muted
			if !sel {
				glyph = symbolColor(t, it.Sym, muted)
			}
			wui.Text(c, symbolGlyph(it.Sym)).FontSize(noteFont).FontWeight(600).TextColor(glyph).Width(14).Shrink(0)
			if it.Loc != "" { // "#"：名字、签名，右边是在哪
				hitSpans(c, it.Text, it.Hits, 0, 13, text, hl).Shrink(0).MaxWidth(360)
				wui.Text(c, it.Detail).FontSize(11.5).TextColor(muted).SingleLine().Ellipsis("…").MinWidth(0).Shrink(1)
				wui.Spacer(c).Grow(1)
				loc := wui.Text(c, it.Loc).FontSize(11).TextColor(muted).SingleLine().Ellipsis("…").MinWidth(0).Shrink(1).MaxWidth(420)
				if strings.HasPrefix(it.Loc, "/") || strings.HasPrefix(it.Loc, "~") {
					// 仓库外的（语言服务器给的，比如模块缓存里的）：路径长，省略号放中间，留住文件名和行号
					loc.TruncateMiddle()
				}
				break
			}
			hitSpans(c, it.Text[it.Name:], it.Hits, it.Name, 13, text, hl).Shrink(0).MaxWidth(360)
			hitSpans(c, strings.TrimSuffix(it.Text[:it.Name], " › "), it.Hits, 0, 11.5, muted, hl).MinWidth(0).Shrink(1)
			wui.Spacer(c).Grow(1)
			wui.Text(c, it.Detail).FontSize(11).TextColor(muted).SingleLine().Shrink(0)
		case app.ItemProfile:
			wui.Icon(c, iconTerminal).FontSize(iconRow).TextColor(muted).Shrink(0)
			hitSpans(c, it.Text, it.Hits, 0, 13, text, hl).Shrink(0).MaxWidth(260)
			wui.Spacer(c).Grow(1)
			wui.Text(c, it.Detail).Font(mono()).FontSize(11.5).TextColor(muted).SingleLine().Ellipsis("…").MinWidth(0).Shrink(1)
		case app.ItemTask: // 命令（等宽，命中高亮）在前、仓库灰字在后，右边是哪个文件认出来的
			wui.Icon(c, iconPlay).FontSize(iconRow).TextColor(muted).Shrink(0)
			hitSpans(c, it.Text[it.Name:], it.Hits, it.Name, 12.5, text, hl).Font(mono()).MinWidth(0).Shrink(1).MaxWidth(420)
			hitSpans(c, strings.TrimSuffix(it.Text[:it.Name], " · "), it.Hits, 0, 11.5, muted, hl).Shrink(0).MaxWidth(160)
			wui.Spacer(c).Grow(1)
			if it.Recent {
				wui.Text(c, i18n.T("最近跑过")).FontSize(10.5).TextColor(muted).SingleLine().Shrink(0)
			}
			wui.Text(c, it.Detail).FontSize(11).TextColor(muted).SingleLine().Shrink(0)
		case app.ItemSnippet: // 前缀（等宽，命中高亮），右边是说明
			wui.Icon(c, iconCode).FontSize(iconRow).TextColor(muted).Shrink(0)
			hitSpans(c, it.Text, it.Hits, 0, 12.5, text, hl).Font(mono()).Shrink(0).MaxWidth(260)
			wui.Spacer(c).Grow(1)
			wui.Text(c, it.Detail).FontSize(11).TextColor(muted).SingleLine().Ellipsis("…").MinWidth(0).Shrink(1)
		case app.ItemDeleted: // 同文件：名字在前、所在目录灰字在后，右边是本地历史里有几条、最后一条多久以前
			name, dir := it.Text[it.Name:], strings.TrimSuffix(it.Text[:it.Name], string(filepath.Separator))
			fileGlyph(set, c, name, sel).Shrink(0)
			hitSpans(c, name, it.Hits, it.Name, 13, text, hl).Shrink(0).MaxWidth(360)
			hitSpans(c, dir, it.Hits, 0, 11.5, muted, hl).MinWidth(0).Shrink(1)
			wui.Spacer(c).Grow(1)
			wui.Text(c, it.Detail).FontSize(11).TextColor(muted).SingleLine().Shrink(0)
		case app.ItemLine:
			wui.Icon(c, iconChevronRight).FontSize(iconRow).TextColor(muted).Shrink(0)
			wui.Text(c, it.Text).FontSize(13).TextColor(text).SingleLine().Shrink(0)
			wui.Spacer(c).Grow(1)
			wui.Text(c, it.Detail).FontSize(11).TextColor(muted).SingleLine().Ellipsis("…").MinWidth(0).Shrink(1)
		}
	})
	return el.Clicked()
}

// actionRow 是代码操作、改名那一项的内容：分组的图标（快速修复 / 重构 / 源代码操作 / 其他；改名是铅笔）、标题、推荐的标“推荐”，
// 右边是分组名或者改名的“旧 → 新”；不能用的灰着、右边写原因；正在向服务器要改动的那一项右边转圈。
func actionRow(pal *app.PaletteState, c *wui.Context, it app.PaletteItem, sel bool, text, muted, hl wui.Color) {
	t := c.Theme()
	ic, icFg := iconPencil, muted
	if it.Kind == app.ItemCodeAction {
		ic = actionIcon(it.Group)
		if !it.Off && !sel {
			icFg = actionColor(t, it.Group)
		}
	}
	if it.Off {
		icFg = muted.Alpha(0.6)
	}
	wui.Icon(c, ic).FontSize(iconRow).TextColor(icFg).Shrink(0)
	hitSpans(c, it.Text, it.Hits, 0, 13, text, hl).MinWidth(0).Shrink(1)
	if it.Preferred {
		pill(c, i18n.T("推荐"), t.Text, sel).Shrink(0) // 强调色可能是灰的（深色里看不清）：用正文色
	}
	wui.Spacer(c).Grow(1)
	if pal.Resolving(it) {
		wui.Spinner(c)
		return
	}
	detail := wui.Text(c, it.Detail).FontSize(11).TextColor(muted).SingleLine().Ellipsis("…").MinWidth(0).Shrink(1).MaxWidth(320)
	if it.Off {
		detail.Tooltip(it.Detail)
	}
}

// actionIcon 是代码操作分组的图标：快速修复是锤子、重构是交换、源代码操作是尖括号、其他是闪光。
func actionIcon(group int) *wui.SVG {
	switch group {
	case 0:
		return iconHammer
	case 1:
		return iconReplace
	case 2:
		return iconCode
	}
	return iconSparkle
}

// actionColor 是代码操作分组图标的颜色：快速修复黄（和问题的警告一色，修的多是它）、重构强调色、其他灰。
func actionColor(t *wui.Theme, group int) wui.Color {
	switch group {
	case 0:
		return t.Warning
	case 1:
		return t.Accent
	}
	return t.TextMuted
}

// hitSpans 画 s（在原文里从 off 开始），hits 里落在它上面的字加底色。
func hitSpans(c *wui.Context, s string, hits []int, off int, size float32, color, hl wui.Color) wui.Element {
	return hitText(c, s, hits, off, hl).FontSize(size).TextColor(color)
}

// hitText 和 hitSpans 一样，只是字号、颜色、粗细、删除线都跟着元素（调用方在返回的元素上设，文件树筛选的行用）。
//
// VS Code 风格照它的列表命中不加底，但不换成它那个蓝（list.highlightForeground）：只加粗，字色跟着行。
func hitText(c *wui.Context, s string, hits []int, off int, hl wui.Color) wui.Element {
	var spans []wui.Span
	vs := vscode()
	plain := func(from, to int) {
		if from < to {
			spans = append(spans, wui.Span{Text: s[from:to]})
		}
	}
	at := 0
	for _, h := range hits {
		i := h - off
		if i < at || i >= len(s) {
			continue
		}
		plain(at, i)
		n := search.RuneCeil(s, i+1) - i
		if vs {
			spans = append(spans, wui.Span{Text: s[i : i+n], Weight: 700})
		} else {
			spans = append(spans, wui.Span{Text: s[i : i+n], Background: hl, Radius: 2})
		}
		at = i + n
	}
	plain(at, len(s))
	if len(spans) == 0 {
		spans = append(spans, wui.Span{})
	}
	return wui.RichText(c, spans...).SingleLine().Ellipsis("…")
}
