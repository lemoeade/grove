package ui

import (
	"path/filepath"
	"strings"
	"unicode/utf8"

	s "github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/keys"
	"github.com/lemoeade/grove/internal/search"
	"github.com/lemoeade/grove/internal/workspace"
)

// paletteRows 是面板列表最多同时显示几行，多了滚动。
const (
	paletteRows  = 12
	paletteRowH  = stripHeight
	palettePadX  = 8                                   // 面板里一行的左右，面板自己还有 6
	paletteGap   = 8                                   // 图标和字之间
	paletteTextX = palettePadX + iconTool + paletteGap // 名字从哪起：每种行都和输入的字对齐
	paletteMax   = 640                                 // 面板多宽
	finderHowW   = 72                                  // "?" 列表里“怎么敲”那一列多宽：放得下 >restore
)

// paletteWidth 是面板多宽：窗口窄了跟着窄。
func paletteWidth(window float32) float32 { return min(paletteMax, max(280, window-32)) }

// paletteAt 是面板（⌃Tab 的列表也是）离窗口顶边、两边多远：盖在标题栏中间的快速打开上，像是从那个框展开的；
// 窗口窄到会碰着窗口按钮时开在标题栏下面。
func paletteAt() s.Attr {
	c := wui.Current()
	size, bar := c.Size(), c.TitleBar()
	return s.Dynamic(func() s.Attr {
		w, b := size.Get().Width, bar.Get()
		top := float32(4)
		if (w-paletteWidth(w))/2 < max(b.Left, b.Right)+8 {
			top += barHeight
		}
		return s.Padding(top, 16, 16, 16)
	})
}

// palette 是快速打开 / 命令面板（⌘P、⇧⌘P）：窗口上方居中的浮层，输入框加列表，说明在最下面。
// ↑ ↓ 选，回车或点一项执行，Esc 或点外面关掉。不带前缀时文件、仓库、命令一起找；按输入的开头分哪几种模式、每项做什么见 app/palette.go。
// 开着时执行一条命令可能接着开另一种模式（改名、">git "），浮层不重建，所以里面的字都跟着状态走。
func palette(set *workspace.Settings, p *app.PaletteState, actPalette app.PaletteMod, actWin app.WinMod) {
	open := bound(func() *bool { on, _ := actPalette.PaletteInputs(); return on }, func() {
		if !p.Open { // Esc、点外面
			actPalette.ClosePalette()
		}
	})
	size := wui.Current().Size()
	wui.DialogBase(open, func(back, panel wui.Element) {
		back.Style(s.Justify(s.Start), paletteAt())
		panel.Style(s.Width(func() float32 { return paletteWidth(size.Get().Width) }), s.Padding(6), s.Gap(4))
		observe(floatLook(panel, floatDialog)) // 和 dialogFrame 一样；磨砂的（frost.go）
		hook().palette = panel
		field := paletteField(p, actPalette)
		when(func() bool { return len(p.Items) > 0 }, func() {
			wui.Divider()
			paletteList(set, p, actPalette, actWin, panel, field)
		})
		paletteNote(p) // 在列表下面：说明来了、没了，列表不跳
	})
}

// paletteField 是面板的输入框和它左边的图标：一直是放大镜（命令模式的 ">" 已经在输入框里了，图标再换成 › 就成了 "› >"），
func paletteField(p *app.PaletteState, actPalette app.PaletteMod) wui.Element {
	text := bound(func() *string { _, text := actPalette.PaletteInputs(); return text }, nil)
	var in *wui.TextInputElement
	wui.Row().Style(s.Padding(2, palettePadX), s.Gap(paletteGap), s.Align(s.Center)).Children(func() {
		wui.Icon(iconSearch).Style(s.FontSize(iconTool), s.TextColor(s.Palette.TextMuted))
		in = skipHeldReturn(wui.TextInputBase(text)).Placeholder(func() string {
			if actPalette.FindsWorkspaces() {
				return i18n.T("找最近的工作区和命令，? 看全部找法")
			}
			if actPalette.FindsRepos() {
				return i18n.T("找文件、命令和仓库，? 看全部找法")
			}
			return i18n.T("找文件和命令，? 看全部找法")
		}).OnTextKey(func(k wui.TextKey) bool { return actPalette.PaletteKey(k.Mods, k.Key, paletteRows) }).OnSubmit(func() { actPalette.AcceptPalette(p.Sel) })
		in.Label(i18n.T("快速打开或命令")).Style(s.FontSize(titleFont), s.Grow(1), s.MinWidth(0), s.Height(headerHeight), s.PlaceholderColor(faintInk(theme()))).AutoFocus()
	})
	onBeat(func() {
		if p.CaretToEnd() {
			in.Focus()
			end := utf8.RuneCountInString(p.Text)
			in.SetTextSelection(end, end)
		}
	})
	return in.Element
}

// paletteNote 是最下面的一行说明，没有列表时就在输入框下面；还在后台读时前面转圈。
func paletteNote(p *app.PaletteState) {
	note := read(func() string { return p.Note })
	wui.Show(func() bool { return note.Get() != "" }, func() {
		when(func() bool { return len(p.Items) > 0 }, func() { wui.Divider() })
		wui.Row().Style(s.Gap(6), s.Align(s.Center), s.Padding(2, palettePadX)).Children(func() {
			when(p.Reading, func() { spinner(iconRow) })
			wui.Text(note).Style(s.FontSize(capFont), s.TextColor(s.Palette.TextMuted), s.MinWidth(0), s.Shrink(1)) // 长的折行：这些写法只在这里说
		})
	})
}

// paletteItem 是列表一行上画的。it 指着 PaletteState.Items 里的一项：每次重算换一整份新的，其中的字段不再动，
// 会就地刷新的那两个（说明、能不能用）单独拿出来，所以指针能比。
type paletteItem struct {
	i      int
	it     *app.PaletteItem
	detail string
	off    bool
	plain  bool // 仓库那一行是普通文件夹
}

// paletteList 是面板的列表：文件（名字、灰的仓库和目录，命中的字高亮）、命令（名字、分组、快捷键）、git 命令。
//
// 鼠标和键盘共用一个选中（Spotlight 那样）：指针在面板里动了，选中就跟到它下面那行，所以不画悬停的底，
// 不然键盘移走选中以后指针下面还剩一块灰，像选中了两行。指针位置拿 panel 的（不随列表滚），
// 面板开在不动的指针下面、上下键、滚轮都不会把选中拽到指针那行。
func paletteList(set *workspace.Settings, p *app.PaletteState, actPalette app.PaletteMod, actWin app.WinMod, panel, field wui.Element) {
	items := readList(func() []paletteItem {
		vs := make([]paletteItem, len(p.Items))
		for i := range p.Items {
			it := p.Item(i)
			vs[i] = paletteItem{i, it, it.Detail, it.Off, it.Plain()}
		}
		return vs
	})
	lk := newListLook(set)
	lk.inset = true
	under := -1 // 指针下面那一行
	sel := bound(func() *int { return actPalette.PaletteSel() }, nil)
	list := wui.List(items, func(v paletteItem) int { return v.i }, func(v paletteItem, r wui.ListRow) {
		row := r.Element().Style(s.Cursor(s.CursorPointer)).OnClick(func() { actPalette.AcceptPalette(v.i) })
		row.OnHover(func(in bool) {
			if in {
				under = v.i
			} else if under == v.i {
				under = -1
			}
		})
		wui.Effect(func() { // 读屏跟着选中走，键盘还在输入框里
			if r.Selected() {
				field.ActiveDescendant(row)
			}
		})
		lk.row(r, func() { paletteRow(set, v, lk.on(r), r.Selected, func() { actPalette.AcceptPaletteSide(v.i) }) })
	}).Select(sel).KeepFocus().RowHeight(paletteRowH).RowLabel(paletteLabel)
	lookList(lk, list, false).Style(s.Height(func() float32 { return float32(min(len(items.Get()), paletteRows) * paletteRowH) }), s.NoShrink(true))
	listReqs(actWin.TakeListReq, app.ListPalette, list)

	// 指针刚进面板只记位置，再动才算动
	var at wui.Point
	inside := false
	h := hook()
	panel.OnHover(func(in bool) { inside = inside && in })
	panel.OnPointerMove(func(x, y float32) {
		moved := inside && at != wui.Point{X: x, Y: y}
		at, inside = wui.Point{X: x, Y: y}, true
		if moved && under >= 0 && under != p.Sel {
			actPalette.SelectPaletteRow(under)
			h.changed()
		}
	})
}

// paletteLabel 是读屏念的一项。
func paletteLabel(v paletteItem) string {
	it := v.it
	switch it.Kind {
	case app.ItemFile:
		return i18n.Tf("打开 %s", it.Text)
	case app.ItemCommand:
		if it.Alt != "" {
			return i18n.Tf("命令 %s", it.Text) + i18n.Comma() + it.Alt
		}
		return i18n.Tf("命令 %s", it.Text)
	case app.ItemSetting:
		if it.Value != "" {
			return i18n.Tf("设置 %s", it.Text) + i18n.Comma() + it.Value
		}
		return i18n.Tf("设置 %s", it.Text)
	case app.ItemRepo:
		return i18n.Tf("切到仓库 %s", it.Text)
	case app.ItemWorkspace:
		return i18n.Tf("打开工作区 %s", it.Text)
	case app.ItemFinder:
		return it.Text[:it.Name-1] + i18n.Comma() + it.Text[it.Name:]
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

// paletteRow 画一项；on 见 listLook.on。每种的左半边是图标和名字（名字和输入的字对齐），中间撑开，右边是灰字，
// 再右边一直留着滚动条的宽：列表长了短了，快捷键不挪。文件和别的文件里的符号，选中时最右边有“在侧边打开”（openSide），
// 它的地方一直空着：选中哪一行，字都不挪。
func paletteRow(set *workspace.Settings, v paletteItem, on, picked func() bool, openSide func()) {
	t := theme()
	it := v.it
	onMuted := onAccentFaint(t)
	text, muted := onAccentText(on, t.Text), mutedText(on)
	if v.off {
		text = onColor(on, offInk(t), onMuted)
	}
	left := float32(palettePadX)
	if it.Kind == app.ItemCommand && !it.Mixed || it.Kind == app.ItemFinder { // ">" 里的命令、"?" 里的找法没有图标
		left = paletteTextX
	}
	name := func(size float32, more ...s.Attr) { // Text 里从 Name 开始的那段
		hitText(it.Text[it.Name:], it.Hits, it.Name).Style(s.FontSize(size), text).Style(more...)
	}
	lead := func(sep string, more ...s.Attr) wui.Element { // Name 前面的那段（目录、仓库、外层符号），灰的小一号
		return hitText(strings.TrimSuffix(it.Text[:it.Name], sep), it.Hits, 0).Style(s.FontSize(noteFont), muted).Style(more...)
	}
	icon := func(ic *wui.SVG) { paletteIcon(func() { wui.Icon(ic).Style(s.FontSize(iconRow), muted) }) }
	tail := func(str string, more ...s.Attr) { // 右边的灰字
		wui.Text(str).Style(s.FontSize(capFont), muted, s.SingleLine(true), s.NoShrink(true)).Style(more...)
	}
	where := func() { // 名字后面的灰字；查询是在另一种语言的名字里找到的，先写那个名字
		if it.Alt == "" {
			tail(v.detail)
			return
		}
		wui.Row().Style(s.Align(s.Center), cutW()).Children(func() {
			hitText(it.Alt, it.AltHits, 0).Style(s.FontSize(capFont), muted, cutW())
			if v.detail != "" {
				tail(" · " + v.detail)
			}
		})
	}
	side := func() {
		if it.Side() {
			wui.Box().Style(s.Width(rowToolSize), s.Height(rowToolSize), s.NoShrink(true), s.MarginRight(-float32(rowToolSize-iconRow+1)/2)).Children(func() {
				wui.Show(picked, func() {
					if it.Kind == app.ItemWorkspace {
						rowButton(iconExternal, i18n.T("在新窗口中打开"), i18n.T("在新窗口中打开")+" "+keys.Label(wui.Cmd, wui.KeyEnter), openSide)
						return
					}
					rowButton(iconColumns, i18n.T("在侧边打开"), i18n.T("在侧边打开")+" "+keys.Label(wui.Cmd, wui.KeyEnter), openSide)
				}, func() {})
			})
		}
	}
	if it.Rule {
		wui.Box().PassThrough(true).Style(s.Position(s.Absolute), s.Top(0), s.Left(palettePadX), s.Right(palettePadX), s.Height(1), s.Background(lineColor(t)))
	}
	wui.Row().Style(s.Height(paletteRowH), s.PaddingLeft(left), s.PaddingRight(palettePadX+t.ScrollbarStyle.TrackWidth), s.Gap(paletteGap), s.Align(s.Center)).Children(func() {
		switch it.Kind {
		case app.ItemFile, app.ItemDeleted: // 删掉的文件：右边是本地历史里有几条、最后一条多久以前
			paletteIcon(func() { fileGlyph(set, it.Text[it.Name:], on) })
			name(13, keepW(360))
			lead(string(filepath.Separator), cutW()).TruncateMiddle() // 目录长了省略号放中间：开头是哪一块，结尾是文件在哪
			wui.Spacer()
			if it.Kind == app.ItemDeleted {
				tail(v.detail)
			} else if it.Recent {
				tail(i18n.T("最近打开"))
			}
			side()
		case app.ItemCommand, app.ItemRepo:
			switch {
			case it.Kind == app.ItemCommand && it.Mixed: // 和文件混着列才画：命令模式里全是命令
				icon(iconCommand)
			case it.Kind == app.ItemRepo && v.plain:
				icon(iconFolder)
			case it.Kind == app.ItemRepo:
				icon(iconBranch)
			}
			name(13, cutW())
			where()
			wui.Spacer()
			if it.Recent {
				tail(i18n.T("最近用过"))
			}
			if it.Keys != "" {
				tail(it.Keys, s.FontSize(noteFont))
			}
		case app.ItemWorkspace: // 名字后面是它所在的目录；选中时右边有“在新窗口中打开”
			icon(spaceIcon(it.Path()))
			name(bodyFont, keepW(360))
			tail(v.detail, cutW())
			wui.Spacer()
			side()
		case app.ItemSetting:
			icon(iconSettings)
			name(13, cutW())
			where()
			wui.Spacer()
			tail(it.Value, s.Ellipsis("…"), s.MaxWidth(200))
		case app.ItemFinder: // 怎么敲（等宽，一样宽的一列）、找什么
			hitText(it.Text[:it.Name-1], it.Hits, 0).Style(s.Font(mono()), s.FontSize(noteFont), text, s.SingleLine(true), s.Width(finderHowW), s.NoShrink(true))
			name(bodyFont, cutW())
			wui.Spacer()
			tail(it.Keys, s.FontSize(noteFont))
		case app.ItemSearch:
			icon(iconSearch)
			name(13, cutW())
			tail(v.detail)
			wui.Spacer()
			tail(it.Keys, s.FontSize(noteFont))
		case app.ItemTerm: // 只有要跑的那段是等宽字
			icon(iconTerminal)
			wui.Text(strings.TrimSpace(it.Text[:it.Name])).Style(s.FontSize(bodyFont), text, s.NoShrink(true))
			wui.Text(it.Text[it.Name:]).Style(s.Font(mono()), s.FontSize(bodyFont), text, oneLine(), s.Shrink(1), s.Grow(1))
			tail(v.detail)
		case app.ItemGit, app.ItemGitHistory:
			if it.Kind == app.ItemGitHistory {
				icon(iconHistory)
			} else {
				icon(iconTerminal)
			}
			wui.Text(it.Text).Style(s.Font(mono()), s.FontSize(bodyFont), text, oneLine(), s.Shrink(1))
			wui.Spacer()
			tail(v.detail)
		case app.ItemSymbol:
			paletteIcon(func() {
				wui.Text(symbolGlyph(it.Sym)).Style(s.FontSize(noteFont), s.FontWeight(600), onColor(on, symbolColor(t, it.Sym, t.TextMuted), onMuted))
			})
			name(13, keepW(360))
			if it.Loc == "" {
				lead(" › ", cutW())
				wui.Spacer()
				tail(v.detail)
				break
			}
			// "#"：名字、签名，右边是在哪
			tail(v.detail, s.FontSize(noteFont), s.Ellipsis("…"), cutW())
			wui.Spacer()
			loc := wui.Text(it.Loc).Style(s.FontSize(capFont), muted, oneLine(), s.Shrink(1), s.MaxWidth(420))
			if strings.HasPrefix(it.Loc, "/") || strings.HasPrefix(it.Loc, "~") {
				// 仓库外的（语言服务器给的，比如模块缓存里的）：路径长，省略号放中间，留住文件名和行号
				loc.TruncateMiddle()
			}
			side()
		case app.ItemProfile:
			icon(iconTerminal)
			name(13, keepW(260))
			wui.Spacer()
			tail(v.detail, s.Font(mono()), s.FontSize(noteFont), s.Ellipsis("…"), cutW())
		case app.ItemTask: // 命令（等宽，命中高亮）在前、仓库灰字在后，右边是哪个文件认出来的
			icon(iconPlay)
			name(noteFont, s.Font(mono()), cutW(), s.MaxWidth(420))
			lead(" · ", keepW(160))
			wui.Spacer()
			if it.Recent {
				tail(i18n.T("最近跑过"), s.FontSize(capFont))
			}
			tail(v.detail)
		case app.ItemSnippet: // 前缀（等宽，命中高亮），右边是说明
			icon(iconCode)
			name(noteFont, s.Font(mono()), keepW(260))
			wui.Spacer()
			tail(v.detail, s.Ellipsis("…"), cutW())
		case app.ItemLine:
			icon(iconChevronRight)
			wui.Text(it.Text).Style(s.FontSize(bodyFont), text, s.SingleLine(true), s.NoShrink(true))
			wui.Spacer()
			tail(v.detail, s.Ellipsis("…"), cutW())
		}
	})
}

// paletteIcon 是一行最前面的图标，占着和输入框的放大镜一样宽的一格，居中。
func paletteIcon(fn func()) {
	wui.Row().Style(s.Width(iconTool), s.Justify(s.Center), s.Align(s.Center), s.NoShrink(true)).Children(fn)
}

// keepW 是不让挤、最宽 w 的一段字；cutW 是挤不下时先缩它、截断的一段。
func keepW(w float32) s.Attr { return s.Of(s.NoShrink(true), s.MaxWidth(w)) }
func cutW() s.Attr           { return s.Of(s.MinWidth(0), s.Shrink(1)) }

// hitText 画 str（在原文里从 off 开始），hits 里落在它上面的字加粗：照 VS Code 的列表命中不加底，也不换成它那个蓝
// （list.highlightForeground），字色跟着行。字号、颜色、删除线都在返回的元素上设。
func hitText(str string, hits []int, off int) wui.Element {
	var spans []wui.Span
	at := 0
	for k := 0; k < len(hits); k++ {
		i := hits[k] - off
		if i < at || i >= len(str) {
			continue
		}
		if at < i {
			spans = append(spans, wui.Span{Text: str[at:i]})
		}
		at = search.RuneCeil(str, i+1)
		for k+1 < len(hits) && hits[k+1]-off == at && at < len(str) { // 连着的合成一段
			k++
			at = search.RuneCeil(str, at+1)
		}
		spans = append(spans, wui.Span{Text: str[i:at], Style: s.FontWeight(600)})
	}
	if at < len(str) || len(spans) == 0 {
		spans = append(spans, wui.Span{Text: str[at:]})
	}
	return wui.Spans(spans).Style(s.SingleLine(true), s.Ellipsis("…"))
}
