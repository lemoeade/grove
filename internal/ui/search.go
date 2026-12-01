package ui

import (
	"path"
	"path/filepath"
	"strconv"
	"strings"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/search"
	"github.com/lemoeade/grove/internal/textenc"
	"github.com/lemoeade/grove/internal/workspace"
)

// searchViewAppActs 是 searchView（连同它传下去的函数）用到的 App 方法。
type searchViewAppActs interface {
	Exec(id string)
	ListSel(l app.ListID, r *app.Repo) *int
	RepoFor(root string) *app.Repo
}

// searchView 是侧栏的搜索页：搜索框和三个开关（区分大小写、全字匹配、正则），可展开的包含 / 排除，
// 一行摘要，下面是按文件分组的结果。点一处在预览标签里打开并选中它，双击 / 回车固定标签；
// 点文件行收起 / 展开，← → 也行；在搜索框里按 ↓ 进结果列表，↑ 翻最近搜索。
// 搜索框左边的箭头（⇧⌘H）展开替换框：结果里画出换成什么，行上的按钮逐处 / 逐个文件替换、排除，"全部替换"先问。
// 搜索框空着时下面是最近搜索。
func searchView(win *app.Window, wsp *app.Workspace, actApp searchViewAppActs, actOps app.OpsMod, actRepos app.ReposMod, actSearch app.SearchMod, actWin app.WinMod, c *wui.Context) {
	t := c.Theme()
	s := actSearch.State()
	wui.Column(c).Grow(1).MinWidth(0).MinHeight(0).Children(func() {
		if len(wsp.Repos) == 0 {
			noRepos(wsp.WsPath, wsp.Hidden, actRepos, actApp, actOps, c)
			return
		}
		searchInputs(win, wsp, actSearch, actWin, c)
		text, failed := actSearch.SearchSummary()
		if text != "" || s.Running || s.CanUndoReplace() { // 撤销上次替换在搜索框清空之后也还在
			row := wui.Row(c).Padding(0, 12, 4, 12).Gap(6).AlignItems(wui.Center).Shrink(0)
			if s.CanOpenSearchEditor() {
				ctxMenu(wsOf(win, wsp), c, row, menuOwner{"searchSummary", ""}, func(m menu) {
					if m.Item(i18n.T("在编辑器里打开")).Chosen() {
						actSearch.OpenSearchEditor()
					}
				})
			}
			row.Children(func() {
				st := wui.Text(c, text).FontSize(sideSub).TextColor(t.TextMuted).SingleLine().Ellipsis("…").Grow(1).MinWidth(0).Tooltip(text)
				if failed {
					st.TextColor(t.Danger)
				}
				switch {
				case s.CanSearchMore():
					more := i18n.Tf("再读 %d", app.MoreStep)
					if summaryLink(c, more, i18n.Tf("再多搜 %d 处（最多 %d 处）", app.MoreStep, search.MaxLimit)).Clicked() {
						actSearch.SearchMore()
					}
				case s.AtMaxLimit():
					wui.Text(c, i18n.T("最多 50 000 处")).FontSize(sideSub).TextColor(t.TextMuted).SingleLine().Shrink(0)
				}
				if s.Done && !s.Running && summaryLink(c, i18n.T("重新搜索"), i18n.T("按同样的条件再搜一遍：结果里的文件改了会自己跟着变，新配上的文件要重新搜")).Clicked() {
					actSearch.Research()
				}
				undo := i18n.T("撤销上次替换")
				if s.UndoIsRefactor() {
					undo = i18n.T("撤销上次重构")
				}
				if s.CanUndoReplace() && summaryLink(c, undo, s.UndoReplaceTip()).Clicked() {
					actSearch.UndoReplace()
				}
				if s.Running {
					wui.Spinner(c)
				}
				if s.Done && s.Res.Err == nil && len(s.Rows) > 0 {
					squareButton(c, iconSearchDoc, i18n.T("在编辑器里打开"), app.Tip(i18n.T("在编辑器里打开：整页的纯文本，每处带上下文（⌥回车）"), "search.openInEditor"),
						rowToolSize, iconRow, false, actSearch.OpenSearchEditor)
				}
			})
		}
		switch {
		case !s.Done && !s.Running && s.Query.Text == "" && len(win.Shared.SearchHistory) > 0:
			recentSearches(win.Shared, actSearch, c)
		case !s.Done && !s.Running:
			message(c, iconSearch, i18n.T("在所有仓库里搜文字"), i18n.T("敲字就搜，回车立刻搜"), t.TextMuted)
		case s.Done && len(s.Rows) == 0:
			wui.Spacer(c).Grow(1)
		default:
			searchResults(win, wsp, actApp, actSearch, actWin, c)
		}
	})
	if actWin.TakeFocus(app.FocusSearch) {
		wsOf(win, wsp).searchField.Focus(c)
	}
	if actWin.TakeFocus(app.FocusReplace) {
		wsOf(win, wsp).replField.Focus(c)
	}
}

// searchInputs 是搜索页顶上的搜索框（左边是展开替换的箭头）、替换框、范围胶囊、开关和包含 / 排除。
func searchInputs(win *app.Window, wsp *app.Workspace, actSearch app.SearchMod, actWin app.WinMod, c *wui.Context) {
	s, in := actSearch.State(), actSearch.SearchInputs()
	wui.Column(c).Padding(2, 8, 6, 4).Gap(5).Shrink(0).Children(func() {
		wui.Row(c).Gap(2).AlignItems(wui.Stretch).Children(func() {
			replaceToggle(actWin.RequestFocus, actSearch.State, actSearch.SetReplacing, c)
			wui.Column(c).Gap(5).Grow(1).MinWidth(0).Children(func() {
				queryField(win, wsp, actSearch, actWin, c)
				if s.Replacing {
					replaceField(win.Update, wsp.SearchView(), wsOf(win, wsp), actSearch, actWin, c)
				}
			})
		})
		wui.Column(c).Gap(5).Padding(0, 0, 0, 18).Children(func() {
			if sc := s.Scope; sc != nil {
				wui.Row(c).Children(func() {
					full := filepath.Join(sc.Root, filepath.FromSlash(sc.Dir))
					filterPill(c, iconFolder, sc.Label(), i18n.Tf("只在 %s 里搜", full), i18n.T("清除范围"), actSearch.ClearScope)
				})
			}
			searchToggles(actSearch.SearchGlobsToggled, actSearch.SearchInputs, actSearch.SearchNow, c)
			if !s.Globs {
				return
			}
			for _, g := range []struct {
				v            *string
				label, place string
			}{
				{in.Include, i18n.T("包含的文件"), i18n.T("包含，如 *.go, docs/")},
				{in.Exclude, i18n.T("排除的文件"), i18n.T("排除，如 *_test.go, vendor/")},
			} {
				f := wui.TextInput(c.Key(g.label), g.v).Label(g.label).Placeholder(g.place).
					Tooltip(i18n.T("逗号分开；不带 / 的比文件名或任一级目录名，带 / 的比路径；支持 * ** ? {a,b}")).FontSize(sideSub)
				if f.Changed() {
					actSearch.SearchChanged()
				}
				if f.Submitted() {
					actSearch.SearchNow()
				}
			}
			for _, o := range []struct {
				on        *bool
				text, tip string
			}{
				{in.Ignored, i18n.T("也搜被忽略的文件（.gitignore）"), i18n.T("被 .gitignore 忽略的文件一个个列出来一起搜（node_modules 那些，会慢）；不是 Git 仓库的文件夹没有这一说")},
				{in.Big, i18n.T("也搜 2 MB 以上的大文件"), i18n.T("32 MB 以下的大文件也搜；再大的照旧跳过")},
			} {
				if wui.Checkbox(c, o.on, o.text).FontSize(sideSub).Tooltip(o.tip).Changed() {
					actSearch.SearchNow()
				}
			}
		})
	})
}

// summaryLink 是摘要那一行后面的链接样子的按钮（"再读 5000""重新搜索"那些）：次级色，悬停正文色。
func summaryLink(c *wui.Context, text, tip string) wui.Element {
	t := c.Theme()
	l := wui.Text(c, text).FontSize(sideSub).FontWeight(500).TextColor(t.TextMuted).SingleLine().Shrink(0).Cursor(wui.CursorPointer).Label(text).Tooltip(tip)
	if l.Hovered() {
		l.TextColor(t.Text)
	}
	return l
}

// replaceToggle 是搜索框左边的箭头：展开 / 收起替换框，和搜索框（展开时连同替换框）一样高。
func replaceToggle(requestFocus func(to app.FocusTarget), search func() *app.SearchState, setReplacing func(on bool), c *wui.Context) {
	s := search()
	label := i18n.T("显示替换")
	if s.Replacing {
		label = i18n.T("隐藏替换")
	}
	b := wui.Box(c).Width(16).Label(label)
	tooltip(c, b, app.Tip(i18n.T("搜索并替换"), "view.replace"))
	fg := toolStyle(c, b, false, false)
	b.Radius(4) // 只有 16 宽，toolStyle 的圆角 6 太圆
	b.Children(func() {
		ic := wui.Icon(c, iconChevronRight).FontSize(iconRow).TextColor(fg)
		if s.Replacing {
			ic.Rotate(90)
		}
	})
	if b.Clicked() {
		setReplacing(!s.Replacing)
		if s.Replacing {
			requestFocus(app.FocusReplace)
		}
	}
}

// queryField 是搜索框：↓ 进结果列表（翻最近搜索时是往回翻），↑ 翻最近搜索。
// ⇧⏎ 在光标处换行，有了换行就换成多行的框（最多 4 行；⏎ 搜、⇧⏎ 换行，没有 ↑ ↓ 翻最近搜索），清空了回到一行。
// 单行的是 TextInput 加上叠在上面的放大镜和清空按钮（searchBox），不用 mygo 的 SearchField：它里面的输入框拿不到，
// ⇧⏎ 只能从 Submitted 加上"这一帧按着的键"猜，真窗口里 ⇧ 在建帧之前就松开了，成了搜索。
func queryField(win *app.Window, wsp *app.Workspace, actSearch app.SearchMod, actWin app.WinMod, c *wui.Context) {
	s, v := actSearch.State(), wsOf(win, wsp)
	tip := app.Tip(i18n.T("在所有仓库的文件里搜文字，回车立刻搜，⇧回车换行，⌥回车开成搜索编辑器"), "view.search")
	if multiLine(actWin.RequestFocus, c, app.FocusSearch, &v.multiQ, s.Query.Text, &v.searchField) {
		f := wui.TextArea(c.Key("qm"), actSearch.SearchInputs().Text).Lines(1, 4).MinHeight(0).Label(i18n.T("搜索文字")).Tooltip(tip).
			FontSize(sideSub).Font(mono()).Bind(&wsOf(win, wsp).searchField).Grow(1).MinWidth(0)
		if placeCaret(f, &v.caretQ) {
			actWin.RequestFocus(app.FocusSearch)
		}
		f.OnTextKey(func(k wui.TextKey) bool {
			if k.Key != wui.KeyEnter || k.Mods != 0 && k.Mods != wui.Alt {
				return false // ⇧⏎ 换行
			}
			text, alt := k.Text(), k.Mods == wui.Alt
			win.Update(func() {
				actSearch.SetSearchText(text)
				if alt {
					actSearch.SearchToEditor()
				} else {
					actSearch.SearchSubmitted()
				}
			})
			return true
		})
		if f.Changed() {
			actSearch.SearchEdited()
		}
		return
	}
	f := searchBox(wsOf(win, wsp), actSearch.SearchEdited, actSearch.SearchInputs, c)
	wsOf(win, wsp).searchField.OnShortcut(c, 0, wui.KeyDown, func() {
		if actSearch.StepSearch(-1) || len(s.Rows) < 2 {
			return
		}
		actSearch.SelectSearchRow(1) // 第一处（第 0 行是它的文件）
		wsOf(win, wsp).searchList.Focus(c)
		actSearch.OpenSearchMatch(s.Rows[1].Match, false)
	})
	if len(win.Shared.SearchHistory) > 0 {
		wsOf(win, wsp).searchField.OnShortcut(c, 0, wui.KeyUp, func() { actSearch.StepSearch(1) })
	}
	shiftEnter(win.Update, f, s.Query.Text, func(text string, caret int) {
		actSearch.SetSearchText(text)
		v.multiQ, v.caretQ = true, caret+1
		actSearch.SearchEdited()
	}, func(text string) {
		actSearch.SetSearchText(text)
		actSearch.SearchToEditor()
	})
	if f.Changed() {
		actSearch.SearchEdited()
	}
	if f.Submitted() {
		actSearch.SearchSubmitted()
	}
}

// searchBox 是侧栏搜索页的搜索框（filterBox），清空时重新搜。
func searchBox(ws *wsView, searchEdited func(), searchInputs func() app.SearchInputs, c *wui.Context) wui.Element {
	tip := app.Tip(i18n.T("在所有仓库的文件里搜文字，回车立刻搜，⇧回车换行，⌥回车开成搜索编辑器"), "view.search")
	return filterBox(c, searchInputs().Text, &ws.searchField, i18n.T("搜索文字"), i18n.T("搜索"), searchEdited).Tooltip(tip)
}

// filterBox 是单行的搜索框：TextInput 留出左边放大镜、右边清空按钮的地方，两个都叠在框上（和 SearchField 一样的位置：
// 放大镜 15 宽、离边 8，清空按钮 16 见方的圆、离边 8，和字隔 6）。有字时 Esc 和点清空按钮都是清空（清完调 cleared，可以为 nil）、
// 焦点留在框里。返回输入框；外面包着的一行撑满给它的宽度。
func filterBox(c *wui.Context, text *string, h *wui.Handle, label, placeholder string, cleared func()) wui.Element {
	t := c.Theme()
	const edge, glyph, knob, gap = 8, 15, 16, 6
	end := float32(edge)
	if *text != "" {
		end += knob + gap
	}
	var f wui.Element
	clear := func() {
		*text = ""
		if cleared != nil {
			cleared()
		}
		h.Focus(c)
	}
	wui.Row(c).Grow(1).MinWidth(0).AlignItems(wui.Center).Children(func() {
		f = wui.TextInput(c.Key("q"), text).Label(label).Placeholder(placeholder).
			FontSize(sideSub).Bind(h).Grow(1).MinWidth(0).PaddingStart(edge + glyph + gap).PaddingEnd(end)
		wui.Row(c).Absolute().Left(edge).Top(0).Bottom(0).Width(glyph).AlignItems(wui.Center).Justify(wui.Center).
			PassThrough().Children(func() {
			wui.Icon(c, iconSearch).FontSize(iconRow).TextColor(t.TextMuted)
		})
		if *text == "" {
			return
		}
		wui.Row(c).Absolute().Right(edge).Top(0).Bottom(0).AlignItems(wui.Center).Children(func() {
			x := wui.Box(c).Size(knob, knob).Radius(knob / 2).Background(t.TextMuted.Alpha(0.5)).Label(i18n.T("清除")).
				Cursor(wui.CursorDefault).Draw(func(p *wui.Painter, r wui.Rect) {
				k := r.W * 0.3
				var path wui.Path
				path.MoveTo(r.X+k, r.Y+k).LineTo(r.X+r.W-k, r.Y+r.H-k).MoveTo(r.X+r.W-k, r.Y+k).LineTo(r.X+k, r.Y+r.H-k)
				p.StrokePath(&path, 1.5, t.Background)
			})
			if x.Clicked() {
				clear()
			}
		})
	})
	if *text != "" {
		h.OnShortcut(c, 0, wui.KeyEscape, clear)
	}
	return f
}

// replaceFieldSearchActs 是 replaceField 要搜索模块做的事（app.SearchMod 满足它）。
type replaceFieldSearchActs interface {
	PreviewReplaceFirst()
	ReplaceAll()
	SearchInputs() app.SearchInputs
	SetReplaceText(text string)
}

// replaceFieldWinActs 是 replaceField 要窗口模块做的事（app.WinMod 满足它）。
type replaceFieldWinActs interface {
	RequestFocus(to app.FocusTarget)
}

// replaceField 是替换框和"全部替换（N 处）"：框里回车也是全部替换（都先问）；⇧⏎ 换行，和搜索框一样换成多行的框。
func replaceField(update func(func()), s *app.SearchState, ws *wsView, actSearch replaceFieldSearchActs, actWin replaceFieldWinActs, c *wui.Context) {
	v := ws
	n, _ := s.Count()
	wui.Row(c).Gap(4).AlignItems(wui.Center).Children(func() {
		tip := i18n.T("空着就是删掉；⇧回车换行；开着的文件改编辑器里的，没开的直接写盘")
		if multiLine(actWin.RequestFocus, c, app.FocusReplace, &v.multiR, s.Replace, &v.replField) {
			in := wui.TextArea(c.Key("replm"), actSearch.SearchInputs().Replace).Lines(1, 4).MinHeight(0).Label(i18n.T("替换为")).Tooltip(tip).
				FontSize(sideSub).Font(mono()).Bind(&ws.replField).Grow(1).MinWidth(0)
			if placeCaret(in, &v.caretR) {
				actWin.RequestFocus(app.FocusReplace)
			}
			in.OnTextKey(func(k wui.TextKey) bool {
				if k.Key != wui.KeyEnter || k.Mods != 0 {
					return false
				}
				text := k.Text()
				update(func() {
					actSearch.SetReplaceText(text)
					if n, _ := s.Count(); n > 0 && s.CanReplace() {
						actSearch.ReplaceAll()
					}
				})
				return true
			})
			return
		}
		place := i18n.T("替换为…")
		if s.Query.Regexp {
			place = i18n.T("替换为…（$1 是第一个括号）")
		}
		in := wui.TextInput(c.Key("repl"), actSearch.SearchInputs().Replace).Label(i18n.T("替换为")).Placeholder(place).FontSize(sideSub).
			Tooltip(tip).Bind(&ws.replField).Grow(1).MinWidth(0)
		shiftEnter(update, in, s.Replace, func(text string, caret int) {
			actSearch.SetReplaceText(text)
			v.multiR, v.caretR = true, caret+1
		}, nil)
		if in.Submitted() && n > 0 && s.CanReplace() {
			actSearch.ReplaceAll()
		}
	})
	// 一行字说有几处，右边两个图标：全部替换（强调色）、预览（开第一个文件的替换预览）
	why := ""
	switch {
	case n == 0:
		why = i18n.T("没有要替换的")
	case !s.CanReplace():
		why = i18n.T("等搜索完成")
	}
	wui.Row(c).Gap(4).AlignItems(wui.Center).Children(func() {
		wui.Text(c, i18n.Tn("%d 处", n)).FontSize(11).TextColor(c.Theme().TextMuted).SingleLine().Ellipsis("…").Grow(1).MinWidth(0).Margin(0, 0, 0, 2)
		if iconAction(c.Key("replaceAll"), iconReplace, i18n.Tf("全部替换（%d 处）", n), app.Tip(i18n.T("全部替换…"), "search.replaceAll"), why, c.Theme().Accent) {
			actSearch.ReplaceAll()
		}
		if iconAction(c.Key("preview"), iconEye, i18n.T("预览"), i18n.T("先在一个 diff 标签里看第一个文件换完的样子，不写盘"), why, wui.Transparent) {
			actSearch.PreviewReplaceFirst()
		}
	})
}

// multiLine 是框这一帧画不画成多行的：字里有换行、或换过行还没清空。清空了回到一行时，
// 原来键盘在多行的框里就请求下一帧把焦点交给新的单行框（to）。
func multiLine(requestFocus func(to app.FocusTarget), c *wui.Context, to app.FocusTarget, multi *bool, text string, h *wui.Handle) bool {
	switch {
	case strings.Contains(text, "\n"):
		*multi = true
	case *multi && text == "":
		*multi = false
		if h.Focused(c) {
			requestFocus(to)
		}
	}
	return *multi
}

// shiftEnter 让单行框的 ⇧⏎ 在光标处插一个换行（选中的换掉），set 拿到新的字和换行后面的光标（字数），框下一帧换成多行的。
// 光标是这一帧建框时的；按键之前又打了字（框里的和 built 不一样）就加在最后。alt 不为 nil 时 ⌥⏎ 拿框里的字调它（搜索框开成搜索编辑器）。
func shiftEnter(update func(func()), f wui.Element, built string, set func(text string, caret int), alt func(text string)) {
	start, end := f.TextSelection()
	f.OnTextKey(func(k wui.TextKey) bool {
		if alt != nil && k.Key == wui.KeyEnter && k.Mods == wui.Alt {
			text := k.Text()
			update(func() { alt(text) })
			return true
		}
		if k.Key != wui.KeyEnter || k.Mods != wui.Shift {
			return false
		}
		now := k.Text()
		r := []rune(now)
		st, en := min(start, len(r)), min(max(end, start), len(r))
		if now != built {
			st, en = len(r), len(r)
		}
		text := string(r[:st]) + "\n" + string(r[en:])
		update(func() { set(text, st+1) })
		return true
	})
}

// placeCaret 在换成多行的框那一帧把光标放到第 *caret−1 个字后面（0 是不放），放了就返回真：这一帧把焦点给它
// （焦点要等新的框建出来才给得上，换的那一帧给的还是旧的单行框）。
func placeCaret(f wui.Element, caret *int) bool {
	if *caret == 0 {
		return false
	}
	f.SetTextSelection(*caret-1, *caret-1)
	*caret = 0
	return true
}

// searchToggles 是三个开关和"包含 / 排除"的展开按钮。
func searchToggles(searchGlobsToggled func(), searchInputs func() app.SearchInputs, searchNow func(), c *wui.Context) {
	in := searchInputs()
	wui.Row(c).Gap(4).AlignItems(wui.Center).Children(func() {
		for _, o := range []struct {
			on          *bool
			text, label string
		}{
			{in.Case, "Aa", i18n.T("区分大小写")},
			{in.Word, "ab", i18n.T("全字匹配")},
			{in.Regexp, ".*", i18n.T("正则表达式")},
		} {
			if filterToggle(c, o.label, o.on, o.label, o.label, func(fg wui.Color) {
				wui.Text(c, o.text).Font(mono()).FontSize(11).TextColor(fg).SingleLine()
			}).Changed() {
				searchNow()
			}
		}
		wui.Spacer(c).Grow(1)
		g := filterToggle(c, "globs", in.Globs, i18n.T("包含 / 排除的文件"), i18n.T("只搜 / 不搜哪些文件"),
			func(fg wui.Color) { wui.Icon(c, iconFilter).FontSize(iconRow).TextColor(fg) })
		if g.Changed() {
			searchGlobsToggled()
		}
	})
}

// searchTail 是最近搜索一行后面的灰字：当时开着的开关（Aa ab .*）、包含的、"−"排除的、两个"也搜"。没有是 ""。
func searchTail(e workspace.SearchEntry) string {
	var parts []string
	for _, f := range []struct {
		on   bool
		text string
	}{
		{e.Case, "Aa"}, {e.Word, "ab"}, {e.Regexp, ".*"},
		{e.Include != "", e.Include}, {e.Exclude != "", "−" + e.Exclude},
		{e.Ignored, i18n.T("忽略")}, {e.Big, i18n.T("大")},
	} {
		if f.on {
			parts = append(parts, f.text)
		}
	}
	return strings.Join(parts, " ")
}

// recentSearchesActs 是 recentSearches 要搜索模块做的事（app.SearchMod 满足它）。
type recentSearchesActs interface {
	ClearSearches()
	ForgetSearch(i int)
	UseSearch(i int)
}

// recentSearches 是搜索框空着时的最近搜索：点一条拿它来搜，× 去掉一条，"清除"全清。
func recentSearches(shared *workspace.Shared, act recentSearchesActs, c *wui.Context) {
	t := c.Theme()
	wui.Row(c).Padding(4, 12, 4, 12).Gap(6).AlignItems(wui.Center).Shrink(0).Children(func() {
		wui.Text(c, i18n.T("最近搜索")).FontSize(sideSub).FontWeight(600).TextColor(t.TextMuted).SingleLine().Grow(1)
		b := wui.Text(c, i18n.T("清除")).FontSize(sideSub).FontWeight(500).TextColor(t.TextMuted).Cursor(wui.CursorPointer).
			Label(i18n.T("清除最近搜索")).Tooltip(i18n.T("清除最近搜索"))
		if b.Hovered() {
			b.TextColor(t.Text)
		}
		if b.Clicked() {
			act.ClearSearches()
		}
	})
	wui.Scroll(c.Key("recent")).Grow(1).MinHeight(0).Padding(0, 4, 4, 4).Children(func() {
		for i, e := range shared.SearchHistory {
			q, tail := strings.ReplaceAll(e.Text, "\n", "⏎"), searchTail(e)
			label := q
			if tail != "" {
				label += "  " + tail
			}
			el := wui.Row(c.Key(i)).Height(24).Padding(0, 4, 0, 8).Gap(6).Radius(rowRadius).AlignItems(wui.Center).
				Cursor(wui.CursorPointer).Label(i18n.Tf("最近搜索 %s", label)).Tooltip(label)
			hover := el.Hovered()
			if hover {
				el.Background(toolFill(t, 0.06))
			}
			el.Children(func() {
				wui.Icon(c, iconHistory).FontSize(iconRow).TextColor(t.TextMuted).Shrink(0)
				wui.Text(c, q).Font(mono()).FontSize(sideMono).SingleLine().Ellipsis("…").MinWidth(0).Shrink(0).MaxWidth(320)
				if tail != "" {
					wui.Text(c, tail).Font(mono()).FontSize(sideSub).TextColor(t.TextMuted).SingleLine().Ellipsis("…").MinWidth(0).Shrink(1)
				}
				wui.Spacer(c).Grow(1)
				if hover {
					rowButton(c, iconClose, i18n.Tf("从最近搜索里去掉 %s", q), i18n.T("从最近搜索里去掉"), func() { act.ForgetSearch(i) })
				}
			})
			if el.Clicked() {
				act.UseSearch(i)
			}
		}
	})
}

// searchResultsAppActs 是 searchResults（连同它传下去的函数）用到的 App 方法。
type searchResultsAppActs interface {
	ListSel(l app.ListID, r *app.Repo) *int
	RepoFor(root string) *app.Repo
}

// searchResults 是按文件分组的结果列表。键盘在列表上时 ⌘↩ 替换选中的一处 / 文件（替换框开着时），⌫ 排除它。
func searchResults(win *app.Window, wsp *app.Workspace, actApp searchResultsAppActs, actSearch app.SearchMod, actWin app.WinMod, c *wui.Context) {
	s := actSearch.State()
	wsOf(win, wsp).searchList.Selected = actApp.ListSel(app.ListSearch, nil)
	listReq(actWin.TakeListReq, c, app.ListSearch, &wsOf(win, wsp).searchList, false)
	wsOf(win, wsp).searchList.Key = func(i int) any {
		if i >= len(s.Rows) {
			return nil
		}
		if r := s.Rows[i]; r.File {
			return -1 - r.Match
		}
		return s.Rows[i].Match
	}
	wsOf(win, wsp).searchList.Label = func(i int) string {
		if i >= len(s.Rows) || s.Rows[i].Match >= len(s.Res.Matches) {
			return ""
		}
		r := s.Rows[i]
		m := s.Res.Matches[r.Match]
		if r.File {
			return i18n.Tf("结果文件 %s/%s", m.Repo, m.Path)
		}
		return i18n.Tf("结果 %s/%s:%s:%s", m.Repo, m.Path, strconv.Itoa(m.Line+1), strconv.Itoa(m.Col+1))
	}
	wsOf(win, wsp).searchHover = -1
	// 行上的按钮、右键菜单会改 Rows：等整个列表建完再做，不然后面几行拿着旧的下标越界
	var later func()
	do := func(fn func()) { later = fn }
	again := false // 这一帧单击了某一行：点已经选着的那行不算 Changed，也要再开一次 / 再折一次
	list := sideList(win.Settings(), wsOf(win, wsp), c, &wsOf(win, wsp).searchList, len(s.Rows), func(row wui.ListRow) {
		if searchRow(win, wsp, actApp, actSearch, row, s.Rows[row.Index], do) {
			again = true
		}
	})
	if later != nil {
		later()
	}
	if list.Changed() {
		actSearch.OnSearchRow(wsOf(win, wsp).searchHover == s.Sel, false)
	}
	if list.Submitted() {
		actSearch.OnSearchRow(false, true)
	}
	if again && !list.Changed() && !list.Submitted() {
		actSearch.OnSearchRow(true, false)
	}
	wsOf(win, wsp).searchList.OnShortcut(c, 0, wui.KeyLeft, func() { actSearch.FoldSearchFile(false) })
	wsOf(win, wsp).searchList.OnShortcut(c, 0, wui.KeyRight, func() { actSearch.FoldSearchFile(true) })
	// 只在列表自己有焦点时登记：⌫ 在搜索框里是删字
	if wsOf(win, wsp).searchList.Focused(c) && s.Sel >= 0 && s.Sel < len(s.Rows) {
		sr := s.Rows[s.Sel]
		if s.Replacing && s.CanReplace() {
			onKey(c, &wsOf(win, wsp).searchList.Handle, "search.replaceOne", func() { replaceRow(actSearch.ReplaceFile, actSearch.ReplaceOne, sr) })
		}
		onKey(c, &wsOf(win, wsp).searchList.Handle, "search.dismiss", func() { dismissRow(actSearch.DismissFile, actSearch.DismissMatch, sr) })
	}
}

// replaceRow 替换结果列表的一行：文件行是这个文件里没排除的全部，一处就是那一处。
func replaceRow(replaceFile func(i int), replaceOne func(i int), sr app.SearchRow) {
	if sr.File {
		replaceFile(sr.Match)
	} else {
		replaceOne(sr.Match)
	}
}

// dismissRow 排除结果列表的一行：文件行排除整个文件。
func dismissRow(dismissFile func(i int), dismissMatch func(i int), sr app.SearchRow) {
	if sr.File {
		dismissFile(sr.Match)
	} else {
		dismissMatch(sr.Match)
	}
}

// searchRowAppActs 是 searchRow（连同它传下去的函数）用到的 App 方法。
type searchRowAppActs interface {
	RepoFor(root string) *app.Repo
}

// searchRow 画结果列表的一行：文件（箭头、名字、目录和仓库、处数），或一处（行号和那一行，命中的字高亮；
// 替换框开着时命中的字划掉、后面跟着换成的字）。指针在上面时右边是替换 / 排除按钮。返回这一行这一帧被单击了
// （双击的第二下不算）。
func searchRow(win *app.Window, wsp *app.Workspace, actApp searchRowAppActs, actSearch app.SearchMod, row wui.ListRow, sr app.SearchRow, do func(func())) (clicked bool) {
	c := row.Context
	t := c.Theme()
	s := actSearch.State()
	m := s.Res.Matches[sr.Match]
	sel := onAccent(win.Settings(), row.Selected())
	muted, hl := t.TextMuted, t.Warning.Alpha(0.3)
	del, add := t.Danger.Alpha(0.18), t.Success.Alpha(0.2)
	if sel {
		muted, hl = t.AccentText.Alpha(0.75), t.AccentText.Alpha(0.28)
		del, add = t.AccentText.Alpha(0.16), t.AccentText.Alpha(0.32)
	}
	replacing := s.Replacing && s.CanReplace()
	if sr.File {
		el := wui.Row(c).Height(24).Padding(0, 4, 0, 4).Gap(5).AlignItems(wui.Center).Cursor(wui.CursorPointer).Tooltip(m.Repo + "/" + m.Path)
		ctxMenuRow(wsOf(win, wsp), c, row, el, menuOwner{"searchFile", m.Root + "\x00" + m.Path}, func(mn menu) {
			if searchRowLive(s, sr, m, true) {
				searchFileMenu(win.Proc, wsp.SearchView(), actSearch, actApp, mn, sr, menuDo)
			}
		})
		hover := el.Hovered()
		if hover {
			wsOf(win, wsp).searchHover = row.Index
		}
		clicked = !el.RowDoubleClicked() && el.RowClicked()
		el.Children(func() {
			ic := wui.Icon(c, iconChevronRight).FontSize(iconRow).TextColor(muted).Shrink(0)
			if sr.Open {
				ic.Rotate(90)
			}
			fileGlyph(win.Settings(), c, m.Path, sel).Shrink(0)
			wui.Text(c, path.Base(m.Path)).FontSize(sideFont()).FontWeight(600).SingleLine().Ellipsis("…").MinWidth(0).Shrink(1)
			where := m.Repo
			if dir := path.Dir(m.Path); dir != "." {
				where += " · " + dir
			}
			if m.Enc != "" && m.Enc != textenc.UTF8BOM { // 不是 UTF-8、按认出的编码解了再搜的
				where += " · " + m.Enc.Label()
			}
			wui.Text(c, where).FontSize(sideSub).TextColor(muted).SingleLine().Ellipsis("…").MinWidth(0).Shrink(2)
			wui.Spacer(c).Grow(1)
			if !hover {
				pill(c, strconv.Itoa(sr.Count), t.TextMuted, sel)
				return
			}
			if replacing {
				label := i18n.Tn("替换这个文件里的 %d 处", sr.Count)
				rowButton(c, iconReplace, label, label, func() { do(func() { actSearch.ReplaceFile(sr.Match) }) })
			}
			rowButton(c, iconClose, i18n.T("排除这个文件"), i18n.T("排除这个文件（不显示，全部替换时跳过）"), func() { do(func() { actSearch.DismissFile(sr.Match) }) })
		})
		return clicked
	}
	el := wui.Row(c).Height(22).Padding(0, 4, 0, 24).Gap(8).AlignItems(wui.Center)
	ctxMenuRow(wsOf(win, wsp), c, row, el, menuOwner{"searchMatch", strconv.Itoa(sr.Match)}, func(mn menu) {
		if searchRowLive(s, sr, m, false) {
			searchMatchMenu(win.Proc, wsp.SearchView(), actSearch, mn, sr, menuDo)
		}
	})
	hover := el.Hovered()
	if hover {
		wsOf(win, wsp).searchHover = row.Index
	}
	clicked = !el.RowDoubleClicked() && el.RowClicked()
	el.Children(func() {
		wui.Text(c, strconv.Itoa(m.Line+1)).Font(mono()).FontSize(sideSub).TextColor(muted).SingleLine().Shrink(0)
		before, hit, after := previewParts(m)
		font := mono()
		spans := []wui.Span{{Text: before, Font: font, Size: sideMono}}
		if s.Replacing {
			spans = append(spans, wui.Span{Text: hit, Font: font, Size: sideMono, Background: del, Radius: 3, Strikethrough: true})
			if repl := s.Preview(sr.Match); repl != "" {
				spans = append(spans, wui.Span{Text: repl, Font: font, Size: sideMono, Background: add, Radius: 3})
			}
		} else {
			spans = append(spans, wui.Span{Text: hit, Font: font, Size: sideMono, Background: hl, Radius: 3})
		}
		spans = append(spans, wui.Span{Text: after, Font: font, Size: sideMono})
		wui.RichText(c, spans...).SingleLine().Ellipsis("…").Grow(1).MinWidth(0).Shrink(1)
		if !hover {
			return
		}
		if replacing {
			rowButton(c, iconReplace, i18n.T("替换这一处"), app.Tip(i18n.T("替换这一处"), "search.replaceOne"), func() { do(func() { actSearch.ReplaceOne(sr.Match) }) })
		}
		rowButton(c, iconClose, i18n.T("排除"), app.Tip(i18n.T("排除这一处（不显示，全部替换时跳过）"), "search.dismiss"), func() { do(func() { actSearch.DismissMatch(sr.Match) }) })
	})
	return clicked
}

// searchRowLive 报打开菜单时的那一行（want 是当时 sr.Match 上的那一处）还在：Grove 菜单每帧用打开时的 sr 重建，
// 菜单开着时结果变了（替换、撤销替换、排除、重搜）下标就可能越界或指到别处。不在了建菜单的函数什么也不加，
// 菜单关掉（PopMenu.Refresh），选中的项也不执行。文件行只比文件，一处还要比行列。
func searchRowLive(s *app.SearchState, sr app.SearchRow, want search.Match, file bool) bool {
	if sr.Match < 0 || sr.Match >= len(s.Res.Matches) {
		return false
	}
	got := s.Res.Matches[sr.Match]
	if got.Root != want.Root || got.Path != want.Path {
		return false
	}
	return file || got.Line == want.Line && got.Col == want.Col && got.Len == want.Len
}

// searchMatchMenuSearchActs 是 searchMatchMenu 要搜索模块做的事（app.SearchMod 满足它）。
type searchMatchMenuSearchActs interface {
	DismissFile(i int)
	DismissMatch(i int)
	OpenSearchMatchSide(i int)
	PreviewReplace(i int, at bool)
	ReplaceFile(i int)
	ReplaceOne(i int)
}

// searchMatchMenu 是结果里一处的右键菜单；改结果的动作经 do 等列表建完再做（Grove 菜单传 menuDo）。
func searchMatchMenu(proc *app.Process, s *app.SearchState, actSearch searchMatchMenuSearchActs, m menu, sr app.SearchRow, do func(func())) {
	mt := s.Res.Matches[sr.Match]
	if s.Replacing {
		if shortcut(m.Item(i18n.T("替换这一处")), "search.replaceOne").Disabled(!s.CanReplace()).Chosen() {
			do(func() { actSearch.ReplaceOne(sr.Match) })
		}
		if m.Item(i18n.Tn("替换这个文件里的 %d 处", s.FileCount(sr.Match))).Disabled(!s.CanReplace()).Chosen() {
			do(func() { actSearch.ReplaceFile(sr.Match) })
		}
		if m.Item(i18n.T("预览替换…")).Disabled(!s.CanReplace()).Chosen() {
			actSearch.PreviewReplace(sr.Match, true)
		}
	}
	if shortcut(m.Item(i18n.T("排除这一处")), "search.dismiss").Chosen() {
		do(func() { actSearch.DismissMatch(sr.Match) })
	}
	if m.Item(i18n.T("排除这个文件")).Chosen() {
		do(func() { actSearch.DismissFile(sr.Match) })
	}
	m.Separator()
	if m.Item(i18n.T("在侧边打开")).Chosen() {
		actSearch.OpenSearchMatchSide(sr.Match)
	}
	if m.Item(i18n.T("复制路径")).Chosen() {
		proc.CopyText(filepath.Join(mt.Root, filepath.FromSlash(mt.Path)))
	}
}

// searchFileMenuSearchActs 是 searchFileMenu 要搜索模块做的事（app.SearchMod 满足它）。
type searchFileMenuSearchActs interface {
	DismissFile(i int)
	PreviewReplace(i int, at bool)
	ReplaceFile(i int)
	SearchIn(r *app.Repo, dir string)
}

// searchFileMenuAppActs 是 searchFileMenu 要应用做的事（*app.App 满足它）。
type searchFileMenuAppActs interface {
	RepoFor(root string) *app.Repo
}

// searchFileMenu 是结果里文件行的右键菜单；改结果的动作经 do 等列表建完再做（Grove 菜单传 menuDo）。
func searchFileMenu(proc *app.Process, s *app.SearchState, actSearch searchFileMenuSearchActs, actApp searchFileMenuAppActs, m menu, sr app.SearchRow, do func(func())) {
	mt := s.Res.Matches[sr.Match]
	if s.Replacing {
		if shortcut(m.Item(i18n.Tn("替换这个文件里的 %d 处", sr.Count)), "search.replaceOne").Disabled(!s.CanReplace()).Chosen() {
			do(func() { actSearch.ReplaceFile(sr.Match) })
		}
		if m.Item(i18n.T("预览替换…")).Disabled(!s.CanReplace()).Chosen() {
			actSearch.PreviewReplace(sr.Match, false)
		}
	}
	if shortcut(m.Item(i18n.T("排除这个文件")), "search.dismiss").Chosen() {
		do(func() { actSearch.DismissFile(sr.Match) })
	}
	m.Separator()
	r := actApp.RepoFor(mt.Root)
	if m.Item(i18n.T("只在这个目录里搜")).Disabled(r == nil).Chosen() {
		dir := path.Dir(mt.Path)
		if dir == "." {
			dir = ""
		}
		do(func() { actSearch.SearchIn(r, dir) })
	}
	if m.Item(i18n.T("复制路径")).Chosen() {
		proc.CopyText(filepath.Join(mt.Root, filepath.FromSlash(mt.Path)))
	}
}

// previewParts 把一处结果的预览切成命中前、命中的字、命中后三段。
func previewParts(m search.Match) (before, hit, after string) {
	p := m.Preview
	lo := min(m.PreviewCol, len(p))
	hi := min(lo+m.Len, len(p))
	return p[:lo], p[lo:hi], p[hi:]
}
