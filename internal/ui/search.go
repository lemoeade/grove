package ui

import (
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	s "github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/repo"
	"github.com/lemoeade/grove/internal/search"
	"github.com/lemoeade/grove/internal/textenc"
	"github.com/lemoeade/grove/internal/workspace"
)

// searchViewAppActs 是搜索页用到的 App 方法。
type searchViewAppActs interface {
	Exec(id string)
	RepoFor(root string) *app.Repo
	panelSizeActs
}

// searchPage 是侧栏的搜索页：最上面是搜索框（里面右边是区分大小写、全字匹配、正则三个开关）、替换框、范围和可展开的包含 / 排除，
// 下面一行摘要，再下面是按文件分组的结果。点一处在预览标签里打开并选中它，双击 / 回车固定标签；点文件行收起 / 展开，← → 也行；
// 在搜索框里按 ↓ 进结果列表（在第一行按 ↑ 回来），↑ 翻最近搜索。替换框开着时（⇧⌘H）结果里画出换成什么，行上的按钮逐处 / 逐个文件替换、排除，
// "全部替换"先问。搜索框空着时下面是最近搜索。这一页的按钮在页签那一行的右边（pageTools）。
type searchPage struct {
	win   *app.Window
	wsp   *app.Workspace
	app   searchViewAppActs
	ops   app.OpsMod
	repos app.ReposMod
	act   app.SearchMod
	focus app.WinMod
	none  emptySide
	width *wui.Memo[float32] // 侧栏多宽
	given bool               // 显示的是找到的引用、实现（places.go），没有搜索框、不能替换

	toList func() // 从搜索框按 ↓：键盘到下面的列表，选中第一条；没有列表是 nil
}

// pageTools 是搜索页的按钮：替换、包含 / 排除、收起 / 展开所有文件、在编辑器中打开、重新搜索（正在搜时转圈）。
// 显示着找到的引用时，替换和包含 / 排除不在，重新搜索换成再找一次。
func (p *searchPage) pageTools() []pageTool {
	st := func() *app.SearchState { return p.act.Shown().State() }
	has := func() bool { return len(p.wsp.Repos) > 0 }
	own := func() bool { return has() && !p.act.PlacesOpen() }
	given := func() bool { return has() && p.act.PlacesOpen() }
	folded := func() bool { return st().AllSearchFilesFolded() }
	return []pageTool{
		{icon: iconReplace, name: i18n.T("替换"), id: "view.replace", tip: func() string { return i18n.T("搜索并替换") }, show: own,
			on: func() bool { return st().Replacing }, run: func() {
				p.act.SetReplacing(!st().Replacing)
				if st().Replacing {
					p.focus.RequestFocus(app.FocusReplace)
				}
			}},
		{icon: iconFilter, name: i18n.T("包含 / 排除的文件"), tip: func() string { return i18n.T("只搜 / 不搜哪些文件") }, show: own,
			on: func() bool { return st().Globs }, run: p.act.ToggleSearchGlobs},
		{icon: iconCollapseAll, name: i18n.T("收起所有文件"), show: func() bool { return has() && !folded() }, off: func() bool { return len(st().Rows) == 0 }, why: "没有结果",
			run: func() { p.act.Shown().FoldAllSearchFiles(true) }},
		{icon: iconExpandAll, name: i18n.T("展开所有文件"), show: func() bool { return has() && folded() }, run: func() { p.act.Shown().FoldAllSearchFiles(false) }},
		{icon: iconSearchDoc, name: app.MenuLabel("search.openInEditor"), id: "search.openInEditor", tip: func() string {
			return i18n.T("在编辑器中打开搜索结果：整页的纯文本，每处带上下文（⌥回车）")
		}, show: has, off: func() bool { return !st().CanOpenSearchEditor() }, why: "没有结果", run: func() { p.act.Shown().OpenSearchEditor() }},
		{icon: iconRefresh, name: i18n.T("重新搜索"), tip: func() string {
			return i18n.T("按同样的条件再搜一遍：结果里的文件改了会自己跟着变，新配上的文件要重新搜")
		}, show: own, off: func() bool { return !st().Done }, why: "还没搜过", spin: func() bool { return st().Running }, run: p.act.Research},
		{icon: iconRefresh, name: i18n.T("再找一次"), tip: func() string { return i18n.T("再找一次：文件改过以后，列出来的位置会旧") },
			show: given, spin: func() bool { return st().Running }, run: p.act.FindPlacesAgain},
	}
}

// view 建这一页。
func (p *searchPage) view() {
	when(func() bool { return len(p.wsp.Repos) == 0 }, p.none.view, func() {
		when(p.act.PlacesOpen, p.places, p.own)
	})
}

// own 是用户自己的搜索。
func (p *searchPage) own() {
	st := p.act.State()
	wui.Column().Style(s.Grow(1), s.MinWidth(0), s.MinHeight(0)).Children(func() {
		p.inputs()
		searchSummary(p.act)
		const (
			recent = iota
			hint
			none
			changed
			list
		)
		remake(func() int {
			switch idle := !st.Done && !st.Running; {
			case idle && st.Query.Text == "" && len(p.win.Shared.SearchHistory) > 0:
				return recent
			case idle:
				return hint
			case st.ShowsChanged():
				return changed
			case st.Done && len(st.Rows) == 0:
				return none
			}
			return list
		}, func(page int) {
			p.toList = nil
			switch page {
			case recent:
				recentSearches(p.win.Settings(), p.win.Shared, p.act)
			case hint:
				remake(func() bool { return p.wsp.OneRepo() != nil }, func(one bool) {
					title := i18n.T("在所有仓库里搜文字")
					if one {
						title = i18n.T("在所有文件里搜文字")
					}
					message(iconSearch, title, i18n.T("敲字就搜，回车立刻搜"))
				})
			case none:
				p.nothingFound()
			case changed:
				p.changed()
			case list:
				p.list()
			}
		})
	})
}

// nothingFound 是搜完了一行都没有时列表中间的话。下面可以有一个按钮：都排除了的恢复（在列表里按 ⌫ 排除到最后一行时键盘交给它，
// ⌘Z 照样一步步退）；有让结果变少的条件时去掉它们再搜。
func (p *searchPage) nothingFound() {
	actSearch, st := p.act, p.act.State()
	back := func(fn func()) func() { // 放回来以后键盘在列表上
		return func() {
			fn()
			p.focus.RequestFocus(app.FocusResults)
		}
	}
	type empty struct {
		title, why       string
		bad, narrow, out bool
	}
	remake(func() empty {
		e := empty{out: st.Dismissed() > 0}
		e.narrow = st.SearchNarrowed() && !e.out && !p.given
		e.title, e.why, e.bad = actSearch.SearchEmpty()
		return e
	}, func(e empty) {
		if e.bad {
			messageBad(iconAlert, e.title, e.why)
			return
		}
		var more func()
		switch {
		case e.out:
			more = func() {
				btn := pushButton(i18n.T("恢复"), btnPlain).Tooltip(i18n.T("把排除的都放回列表")).OnClick(back(actSearch.RestoreDismissed))
				onKey(btn, "search.undoDismiss", back(actSearch.UndoDismiss))
				takeFocus(btn, func() bool { return p.focus.TakeFocus(app.FocusResults) })
			}
		case e.narrow:
			more = func() {
				pushButton(i18n.T("去掉条件再搜"), btnPlain).Tooltip(i18n.T("去掉区分大小写、全字匹配、包含 / 排除的文件和范围，再搜一遍")).OnClick(actSearch.WidenSearch)
			}
		}
		emptyNote(iconSearch, e.title, e.why, faintIcon(theme()), more)
	})
}

// searchSummary 是结果上面那一行：搜到几处（放不下就折行，范围、超时这些不能截掉）、"再读""撤销上次替换"。
// 一行结果都没有时中间写着（nothingFound），这里不重复。
func searchSummary(actSearch app.SearchMod) {
	st := actSearch.State()
	type summary struct {
		text, undo, undoTip string
		more, max           bool
	}
	sum := read(func() summary {
		v := summary{more: st.CanSearchMore(), max: st.AtMaxLimit()}
		if !st.Done || len(st.Rows) > 0 || st.ShowsChanged() {
			v.text, _ = actSearch.SearchSummary()
		}
		if st.CanUndoReplace() { // 撤销上次替换在搜索框清空之后也还在
			v.undo, v.undoTip = i18n.T("撤销上次替换"), st.UndoReplaceTip()
			switch {
			case st.UndoIsRefactor():
				v.undo = i18n.T("撤销上次重构")
			case st.UndoesChanged(): // 前面就写着换了多少
				v.undo = i18n.T("撤销")
			}
		}
		return v
	})
	has := func(fn func(v summary) bool, then func()) { wui.Show(func() bool { return fn(sum.Get()) }, then) }
	has(func(v summary) bool { return v.text != "" || v.undo != "" }, func() {
		row := wui.Row().Style(s.Padding(0, sidePadR, 4, sideTextX), s.Gap(6), s.Align(s.Center), s.NoShrink(true))
		ctxMenu(row, func(m menu) {
			if st.CanOpenSearchEditor() {
				cmdItem(m, "search.openInEditor", "").Do(actSearch.OpenSearchEditor)
				if st.Done {
					m.Item(i18n.T("复制全部结果")).Do(actSearch.CopySearchResults)
				}
			}
		})
		row.Children(func() {
			wui.Text(func() string { return sum.Get().text }).Style(s.FontSize(noteFont), s.MinWidth(0), s.Shrink(1), s.Grow(1), s.TextColor(s.Palette.TextMuted))
			has(func(v summary) bool { return v.more }, func() {
				textButton(i18n.Tf("再读 %d", app.MoreStep), i18n.Tf("再多搜 %d 处（最多 %d 处）", app.MoreStep, search.MaxLimit), actSearch.SearchMore).Style(endText())
			})
			has(func(v summary) bool { return v.max }, func() {
				wui.Text(i18n.T("最多 50 000 处")).Style(s.FontSize(noteFont), s.TextColor(s.Palette.TextMuted), s.SingleLine(true), s.NoShrink(true))
			})
			has(func(v summary) bool { return v.undo != "" }, func() {
				textButton(func() string { return sum.Get().undo }, func() string { return sum.Get().undoTip }, actSearch.UndoReplace).Style(endText())
			})
		})
	})
}

// searchTogglesW：侧栏比这窄时搜索框里放不下三个开关（剩下的地方写不了几个字），开关换到框下面一行，"全部替换"只剩图标。
const searchTogglesW = 190

// inputs 是搜索页顶上的搜索框、替换框、范围胶囊和包含 / 排除。
func (p *searchPage) inputs() {
	st := p.act.State()
	narrow := read(func() bool { return p.width.Get() < searchTogglesW })
	wui.Column().Style(s.Padding(8, sidePadR, 6, sidePadR), s.Gap(6), s.NoShrink(true)).Children(func() {
		p.queryField(narrow)
		wui.Show(narrow, func() { wui.Row().Children(func() { searchToggles(p.act) }) })
		when(func() bool { return st.Replacing }, func() { replaceField(p.act, p.focus, narrow) })
		p.pills()
		when(func() bool { return st.Globs }, func() { searchGlobs(p.act) })
	})
}

// pills 是搜索框下面的小标签：范围，和包含 / 排除收着时还开着的条件；× 去掉那一个。
func (p *searchPage) pills() {
	type on struct {
		scope  app.SearchScope
		limits app.SearchLimits
	}
	st := p.act.State()
	remake(func() (v on) {
		if sc := st.Scope; sc != nil {
			v.scope = *sc
		}
		if !st.Globs {
			v.limits = st.Limits()
		}
		return v
	}, func(v on) {
		if v == (on{}) {
			return
		}
		wui.Row().Style(s.Wrap(true), s.Gap(4), s.MinWidth(0)).Children(func() {
			if sc := v.scope; sc.Root != "" {
				full := filepath.Join(sc.Root, filepath.FromSlash(sc.Dir))
				filterPill(iconFolder, sc.Label(p.wsp.Repos), i18n.Tf("只在 %s 里搜", full), i18n.T("清除范围"), p.act.ClearScope)
			}
			limit := func(on bool, which app.SearchLimit, text, tip string) {
				if on {
					filterPill(nil, text, tip, i18n.Tf("去掉条件：%s", text), func() { p.act.DropLimit(which) })
				}
			}
			l := v.limits
			limit(l.Include != "", app.LimitInclude, l.Include, i18n.Tf("只搜 %s", l.Include))
			limit(l.Exclude != "", app.LimitExclude, i18n.Tf("不含 %s", l.Exclude), i18n.Tf("不搜 %s", l.Exclude))
			limit(l.Ignored, app.LimitIgnored, i18n.T("忽略的文件"), i18n.T("也搜被忽略的文件（.gitignore）"))
			limit(l.Big, app.LimitBig, i18n.T("大文件"), i18n.T("也搜 2 MB 以上的大文件"))
		})
	})
}

// searchGlobs 是展开的包含 / 排除：两个框，和一行两个"也搜"（字短，全的在提示里）。
func searchGlobs(actSearch app.SearchMod) {
	for _, g := range []struct {
		v            func() *string
		label, place string
	}{
		{func() *string { return actSearch.SearchInputs().Include }, i18n.T("包含的文件"), i18n.T("包含，如 *.go, docs/")},
		{func() *string { return actSearch.SearchInputs().Exclude }, i18n.T("排除的文件"), i18n.T("排除，如 *_test.go, vendor/")},
	} {
		textField(bound(g.v, actSearch.SearchChanged)).Placeholder(g.place).OnSubmit(actSearch.SearchNow).Label(g.label).
			Tooltip(i18n.T("逗号分开；不带 / 的比文件名或任一级目录名，带 / 的比路径；支持 * ** ? {a,b}")).Style(s.FontSize(noteFont))
	}
	wui.Row().Style(s.Wrap(true), s.GapX(16), s.GapY(4), s.Padding(0, 2)).Children(func() {
		for _, o := range []struct {
			on               func() *bool
			text, label, tip string
		}{
			{func() *bool { return actSearch.SearchInputs().Ignored }, i18n.T("忽略的文件"), i18n.T("也搜被忽略的文件（.gitignore）"), i18n.T("也搜被 .gitignore 忽略的文件：一个个列出来一起搜（node_modules 那些，会慢）；不是 Git 仓库的文件夹没有这一说")},
			{func() *bool { return actSearch.SearchInputs().Big }, i18n.T("大文件"), i18n.T("也搜 2 MB 以上的大文件"), i18n.T("也搜 2 MB 以上、32 MB 以下的大文件；再大的照旧跳过")},
		} {
			checkBox(bound(o.on, actSearch.SearchNow), o.text).Label(o.label).Style(s.FontSize(noteFont)).Tooltip(o.tip)
		}
	})
}

// queryField 是搜索框，里面右边是三个开关（narrow 时不在里面）：↓ 进结果列表（翻最近搜索时是往回翻），↑ 翻最近搜索；
// ⇧⏎ 换行（growField），⌥⏎ 开成搜索编辑器。多行时没有 ↑ ↓ 翻最近搜索。正则写错了边是红的。
func (p *searchPage) queryField(narrow *wui.Memo[bool]) {
	st := p.act.State()
	text := bound(func() *string { return p.act.SearchInputs().Text }, p.act.SearchEdited)
	bad := read(st.BadRegexp)
	badField(boxedField(func() {
		growField{
			text: text, label: i18n.T("搜索文字"),
			tip:  app.Tip(i18n.T("在所有文件里搜文字，回车立刻搜，⇧回车换行，⌥回车开成搜索编辑器"), "view.search"),
			line: func() *wui.TextInputElement { return searchBox(text, i18n.T("搜索文字"), i18n.T("搜索")) },
			keys: func(k wui.TextKey) bool {
				switch {
				case k.Mods != 0:
					return false
				case k.Key == wui.KeyUp && len(p.win.Shared.SearchHistory) > 0:
					p.act.StepSearch(1)
				case k.Key == wui.KeyDown:
					if !p.act.StepSearch(-1) && p.toList != nil {
						p.toList()
					}
				default:
					return false
				}
				return true
			},
			enter: p.act.SearchSubmitted, altEnter: p.act.SearchToEditor,
			take: func() bool { return p.focus.TakeFocus(app.FocusSearch) },
		}.build()
	}, func() {
		wui.Show(narrow, nil, func() { searchToggles(p.act) })
	}), bad.Get)
}

// growField 是 boxedField 里平时一行的输入框：⇧⏎ 在光标处换行，有了换行就换成多行的框（等宽，最多 4 行；⏎ 还是提交、⇧⏎ 换行），
// 清空了回到一行。
type growField struct {
	text       *wui.Signal[string]
	label, tip string
	line       func() *wui.TextInputElement // 一行的框（名字、提示、提交由 build 装）
	keys       func(k wui.TextKey) bool     // 一行的框里先看的键；可以没有
	enter      func()                       // ⏎
	altEnter   func()                       // ⌥⏎；可以没有
	take       func() bool                  // 应用要把键盘给这个框（TakeFocus）：里面的字也选上，直接打就换掉
}

func (g growField) build() {
	multi := wui.NewSignal(strings.Contains(g.text.Peek(), "\n"))
	var el wui.Element
	var choose func(from, to int) // 选中框里的字（按字数）
	focused, caret := false, -1   // 换框时：原来的有没有键盘，光标放到第几个字后面（-1 不管）
	wui.Watch(g.text.Get, func(v, _ string) {
		if want := strings.Contains(v, "\n") || multi.Peek() && v != ""; want != multi.Peek() {
			focused = el.Focused()
			multi.Set(want)
		}
	})
	alt := func(k wui.TextKey) bool {
		if g.altEnter == nil || k.Key != wui.KeyEnter || k.Mods != wui.Alt {
			return false
		}
		g.altEnter()
		return true
	}
	made := func(f wui.Element) {
		el = f.Label(g.label).Tooltip(g.tip)
		if focused {
			el.AutoFocus()
		}
	}
	wui.Show(multi, func() {
		f := textArea(g.text).Lines(1, 4).OnTextKey(func(k wui.TextKey) bool {
			if k.Key == wui.KeyEnter && k.Mods == 0 {
				g.enter()
				return true
			}
			return alt(k) // ⇧⏎ 换行
		})
		made(f.Style(inBox(), s.MinHeight(0), s.FontSize(noteFont), s.Font(mono()), s.Grow(1), s.MinWidth(0)))
		choose = func(from, to int) { f.SetTextSelection(from, to) }
		if caret >= 0 {
			f.SetTextSelection(caret, caret)
			caret = -1
		}
	}, func() {
		f := g.line()
		f.Style(inBox(), s.Height(boxedLineH))
		choose = func(from, to int) { f.SetTextSelection(from, to) }
		made(f.OnSubmit(g.enter).OnTextKey(func(k wui.TextKey) bool {
			if k.Key != wui.KeyEnter || k.Mods != wui.Shift {
				return alt(k) || g.keys != nil && g.keys(k)
			}
			r := []rune(k.Text())
			from, to := f.TextSelection()
			if from > to {
				from, to = to, from
			}
			caret = from + 1
			g.text.Set(string(r[:from]) + "\n" + string(r[to:]))
			return true
		}).Element)
	})
	onBeat(func() {
		if g.take() {
			el.Focus()
			choose(0, utf8.RuneCountInString(g.text.Peek()))
		}
	})
}

// replaceField 是替换框，里面右边是"全部替换"和预览（开第一个文件的替换预览）；几处写在摘要里。框里回车也是全部替换（都先问）；
// ⇧⏎ 换行，和搜索框一样换成多行的框。narrow 时"全部替换"只剩图标。
func replaceField(actSearch app.SearchMod, actWin app.WinMod, narrow *wui.Memo[bool]) {
	st := actSearch.State()
	count := read(func() int { n, _ := st.Count(); return n })
	regexp := read(func() bool { return st.Query.Regexp })
	text := bound(func() *string { return actSearch.SearchInputs().Replace }, nil)
	why := func() string {
		switch n, _ := st.Count(); {
		case n == 0:
			return i18n.T("没有要替换的")
		case !st.CanReplace():
			return i18n.T("等搜索完成")
		}
		return ""
	}
	boxedField(func() {
		growField{
			text: text, label: i18n.T("替换为"), tip: i18n.T("空着就是删掉；⇧回车换行；开着的文件改编辑器里的，没开的直接写盘"),
			line: func() *wui.TextInputElement {
				f := textField(text).Placeholder(func() string {
					if regexp.Get() {
						return i18n.T("替换为…（$1 是第一个括号）")
					}
					return i18n.T("替换为…")
				})
				f.Style(s.FontSize(noteFont), s.Grow(1), s.MinWidth(0))
				return f
			},
			enter: func() {
				if n, _ := st.Count(); n > 0 && st.CanReplace() {
					actSearch.ReplaceAll()
				}
			},
			take: func() bool { return actWin.TakeFocus(app.FocusReplace) },
		}.build()
	}, func() {
		keepCaseToggle(actSearch, nil)
		all := func() string { return i18n.Tf("全部替换（%d 处）", count.Get()) }
		tip := app.Tip(i18n.T("全部替换…"), "search.replaceAll")
		wui.Show(narrow, func() { iconAction(iconReplace, all, tip, why, accentInk(theme()), actSearch.ReplaceAll) }, func() {
			wordAction(i18n.T("全部替换"), all, tip, why, actSearch.ReplaceAll)
		})
		iconAction(iconEye, i18n.T("预览"), i18n.T("先在一个 diff 标签里看选中的文件换完的样子，不写盘；没选就是第一个"), why, s.Color{}, actSearch.PreviewReplaceSelected)
	})
}

// searchToggles 是搜索页的三个开关。
func searchToggles(actSearch app.SearchMod) {
	matchToggles(func() *bool { return actSearch.SearchInputs().Case }, func() *bool { return actSearch.SearchInputs().Word },
		func() *bool { return actSearch.SearchInputs().Regexp }, actSearch.SearchNow)
}

// matchToggles 是搜索框里怎么找的三个开关：区分大小写、全字匹配、正则（搜索页、编辑器的查找条）；改了以后调 edited（nil 不调）。
func matchToggles(byCase, word, regexp func() *bool, edited func()) {
	for _, o := range []struct {
		on          func() *bool
		text, label string
	}{
		{byCase, "Aa", i18n.T("区分大小写")},
		{word, "ab", i18n.T("全字匹配")},
		{regexp, ".*", i18n.T("正则表达式")},
	} {
		filterToggle(bound(o.on, edited), o.label, o.label, func() {
			wui.Text(o.text).Style(s.Font(mono()), s.FontSize(capFont), s.SingleLine(true))
		})
	}
}

// keepCaseToggle 是替换框里的"保留大小写"（搜索页、查找条是同一个开关，记住）；改了以后调 edited（nil 不调）。
func keepCaseToggle(act app.SearchMod, edited func()) {
	on := boundTo(act.KeepCase, func(v bool) {
		act.SetKeepCase(v)
		if edited != nil {
			edited()
		}
	})
	filterToggle(on, i18n.T("保留大小写"), i18n.T("保留大小写：原来全大写的换成全大写，首字母大写的换成首字母大写"), func() {
		wui.Text("Ab").Style(s.Font(mono()), s.FontSize(capFont), s.SingleLine(true))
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

// recentSearches 是搜索框空着时的最近搜索：点一条拿它来搜，× 去掉一条，"清除"全清。
func recentSearches(set *workspace.Settings, shared *workspace.Shared, act app.SearchMod) {
	wui.Row().Style(s.Height(sideHeadH), s.Padding(0, sidePadR, 0, sideTextX), s.Gap(6), s.Align(s.Center), s.NoShrink(true)).Children(func() {
		wui.Text(i18n.T("最近搜索")).Style(s.FontSize(noteFont), s.FontWeight(600), s.TextColor(s.Palette.TextMuted), s.SingleLine(true), s.Grow(1))
		textButton(i18n.T("清除"), i18n.T("清除最近搜索"), act.ClearSearches).Label(i18n.T("清除最近搜索")).Style(endText())
	})
	at := func(e workspace.SearchEntry) int { return slices.Index(shared.SearchHistory, e) } // 每条都不一样（noteSearch 去重）
	lk, scroll := newListLook(set), wui.NewScrollState()
	lk.scrolls(scroll)
	wui.ScrollView().TrackScroll(scroll).Style(s.Grow(1), s.MinHeight(0), s.Padding(0, 0, 4, 0)).Children(func() {
		wui.For(readList(func() []workspace.SearchEntry { return shared.SearchHistory }), func(e workspace.SearchEntry) workspace.SearchEntry { return e }, func(e workspace.SearchEntry) {
			recentRow(lk, e, func() { act.UseSearch(at(e)) }, func() { act.ForgetSearch(at(e)) })
		})
	})
}

// recentRow 是最近搜索的一条；× 只在指针停在上面时有。
func recentRow(lk *listLook, e workspace.SearchEntry, use, forget func()) {
	q, tail := strings.ReplaceAll(e.Text, "\n", "⏎"), searchTail(e)
	label := q
	if tail != "" {
		label += "  " + tail
	}
	hover := wui.NewSignal(false)
	wui.Row().Style(plainRow(nil, false), s.Height(treeRowH), s.Padding(0, sidePadR, 0, sideTextX), s.Gap(6)).
		Label(i18n.Tf("最近搜索 %s", label)).Tooltip(label).OnHover(hover.Set).OnClick(use).Children(func() {
		wui.Icon(iconHistory).Style(s.FontSize(iconRow), s.TextColor(s.Palette.TextMuted), s.NoShrink(true))
		wui.Text(q).Style(s.Font(mono()), s.FontSize(noteFont), oneLine(), s.NoShrink(true), s.MaxWidth(320))
		if tail != "" {
			wui.Text(tail).Style(s.Font(mono()), s.FontSize(noteFont), s.TextColor(s.Palette.TextMuted), oneLine(), s.Shrink(1))
		}
		wui.Spacer()
		wui.Show(hover, func() {
			rowTools(lk, func() {
				rowButton(iconClose, i18n.Tf("从最近搜索里去掉 %s", q), i18n.T("从最近搜索里去掉"), forget)
			})
		})
	})
}

// searchItem 是结果列表的一行：app.SearchRow 和它指着的那一处（文件行是第一处），行上画的都在里面。
type searchItem struct {
	app.SearchRow
	m      search.Match
	last   search.Match // 一行里不止一处时的最后一处：它变了，行要重画
	one    bool         // 工作区里只有一个仓库：行里不写仓库。加了、移除了仓库以后行要重画
	digits int          // 这个文件里最大的行号几位：行号右对齐
	decl   bool         // 找到的引用里，定义那一行
}

// key 是行的键：重搜、排除别的行以后没变的行不重做，打开着的右键菜单不会错位到别处。
func (it searchItem) key() app.SearchKey { return it.SearchRow.Key(it.m) }

// label 是屏幕阅读器念的：哪个文件，第几行第几列。
func (sr searchRow) label(it searchItem) string {
	file := app.MatchPath(sr.wsp.Repos, it.m)
	if it.File {
		return i18n.Tf("结果文件 %s", file)
	}
	if it.decl {
		return i18n.Tf("定义 %s:%s", file, strconv.Itoa(it.m.Line+1))
	}
	if it.Count > 1 {
		return i18n.Tn("结果 %s:%s，%d 处", file, strconv.Itoa(it.m.Line+1), it.Count)
	}
	return i18n.Tf("结果 %s:%s:%s", file, strconv.Itoa(it.m.Line+1), strconv.Itoa(it.m.Col+1))
}

// list 是按文件分组的结果列表，一行代码占一行。键盘在列表上时 ⌘↩ 替换选中的一行 / 文件（替换框开着时），⌫ 排除它，⌘Z 一步步放回来。
func (p *searchPage) list() {
	actSearch, st := p.act, p.act.State()
	// 结果可以有几万处：版本变了才重读，不是每次跳都读一遍
	rev, one := read(st.Rev), read(func() bool { return p.wsp.OneRepo() != nil })
	var starts []int // 文件行都在第几行
	items := wui.NewMemoFunc(func() []searchItem {
		rev.Get()
		out := make([]searchItem, len(st.Rows))
		starts = starts[:0]
		digits := 0
		for i := len(st.Rows) - 1; i >= 0; i-- { // 从后往前：一个文件里最后一处的行号最大
			r := st.Rows[i]
			m := st.Res.Matches[r.Match]
			if !r.File {
				digits = max(digits, len(strconv.Itoa(m.Line+1)))
			}
			out[i] = searchItem{SearchRow: r, m: m, one: one.Get(), digits: digits, decl: !r.File && actSearch.IsDecl(r.Match)}
			if !r.File && r.Count > 1 {
				hits := st.LineHits(r.Match)
				out[i].last = st.Res.Matches[hits[len(hits)-1]]
			}
			if r.File {
				starts, digits = append(starts, i), 0
			}
		}
		slices.Reverse(starts)
		return out
	}, func(a, b []searchItem) bool { return false })
	row := searchRow{wsp: p.wsp, set: p.win.Settings(), win: p.win, st: st, act: actSearch, repos: p.app, width: p.width, given: p.given, rows: map[app.SearchKey]wui.ListRow{},
		replacing: read(func() bool { return st.Replacing }), can: read(func() bool { return st.Replacing && st.CanReplace() })}
	pin := &searchPin{row: row, items: items, starts: &starts, rows: row.rows}
	box := wui.Column().Style(s.Grow(1), s.MinHeight(0), s.Overflow(s.Clip)) // 钉着的那一行叠在列表上面
	box.Children(func() {
		pin.lk, pin.list = sideList(p.win.Settings(), wsOf(p.win, p.wsp).scroll(actSearch.List()), items, searchItem.key, row.build)
	})
	list := pin.list
	clearGrab(pin.lk)

	sel := wui.NewSignal(st.Sel())
	onBeat(func() { sel.Set(st.Sel()) })
	list.Select(sel).OnChange(func() { actSearch.PickSearchRow(sel.Peek()) })
	list.RowLabel(row.label).OnActivate(func(searchItem) { actSearch.OnSearchRow(false, true) })
	listReqs(p.focus.TakeListReq, actSearch.List(), list)
	pin.sel = sel
	box.Children(pin.attach)

	list.OnShortcut(0, wui.KeyLeft, func() { actSearch.FoldSearchFile(false) })
	list.OnShortcut(0, wui.KeyRight, func() { actSearch.FoldSearchFile(true) })
	chosen := func(fn func(r app.SearchRow)) func() {
		return func() {
			if r, ok := st.CurRow(); ok {
				fn(r)
			}
		}
	}
	takeFocus(list.Element, func() bool { return p.focus.TakeFocus(app.FocusResults) })
	onKey(list.Element, "search.dismiss", chosen(func(r app.SearchRow) {
		if row.dismiss(r); len(st.Rows) == 0 {
			p.focus.RequestFocus(app.FocusResults)
		}
	}))
	onKey(list.Element, "search.undoDismiss", actSearch.UndoDismiss)
	list.OnKey(func(ev wui.KeyEvent) bool { // 第一行再往上是搜索框
		if p.given || ev.Key != wui.KeyUp || ev.Mods != 0 || st.SelRow() > 0 {
			return false
		}
		p.focus.RequestFocus(app.FocusSearch)
		return true
	})
	replaceOne := chosen(row.replace)
	list.OnKey(func(ev wui.KeyEvent) bool { // 替换框收着时这个键不归这里，所以不用 onKey
		mods, key, ok := app.KeyOf("search.replaceOne")
		if !ok || ev.Mods != mods || ev.Key != key || !row.can.Peek() {
			return false
		}
		replaceOne()
		return true
	})
	p.toList = func() {
		if len(st.Rows) < 2 || !list.Element.Valid() {
			return
		}
		list.Element.Focus()
		p.act.SelectSearchRow(1) // 第一处（第 0 行是它的文件）
		p.act.OpenSearchMatch(st.Rows[1].Match, false)
	}
}

// changed 是全部替换以后列的：这次搜索换过的文件和处数，点开看 Diff。
func (p *searchPage) changed() {
	st, repos := p.act.State(), p.wsp.Repos
	type key struct{ root, rel string }
	keyOf := func(f app.ChangedFile) key { return key{f.Repo.Root, f.Rel} }
	double := false
	_, list := sideList(p.win.Settings(), wui.NewScrollState(), readList(st.Changed), keyOf, func(lk *listLook, f app.ChangedFile, r wui.ListRow) {
		el := r.Element().Style(s.Cursor(s.CursorPointer)).Tooltip(repo.Path(repos, f.Repo.Name, f.Rel))
		el.OnPointer(func(ev wui.PointerEvent) {
			if ev.Kind == wui.PointerPress {
				double = ev.Clicks > 1
			}
		})
		el.OnClick(func() { // 双击的第二下是 OnActivate
			if !double {
				p.act.OpenChanged(f)
			}
		})
		on := lk.on(r)
		lk.row(r, func() {
			t := theme()
			wui.Row().Style(s.Height(treeRowH), s.Padding(0, sidePadR, 0, sideTextX), s.Gap(treeGap), s.Align(s.Center)).Children(func() {
				fileGlyphSize(p.win.Settings(), f.Rel, on, false, iconTool)
				namePlace(path.Base(f.Rel), 400, placeOf(repos, f.Repo.Name, f.Rel, ""), on)
				pill(strconv.Itoa(f.N), t.TextMuted, on)
			})
		})
	})
	list.RowLabel(func(f app.ChangedFile) string {
		return i18n.Tn("换过的文件 %s，%d 处", repo.Path(repos, f.Repo.Name, f.Rel), f.N)
	})
	sel := wui.NewSignal(key{})
	list.Select(sel).OnActivate(p.act.OpenChanged)
	list.OnKey(func(ev wui.KeyEvent) bool { // 第一行再往上是搜索框
		if fs := st.Changed(); ev.Key != wui.KeyUp || ev.Mods != 0 || len(fs) > 0 && sel.Peek() != (key{}) && sel.Peek() != keyOf(fs[0]) {
			return false
		}
		p.focus.RequestFocus(app.FocusSearch)
		return true
	})
	p.toList = func() {
		if fs := st.Changed(); len(fs) > 0 && list.Element.Valid() {
			list.Element.Focus()
			sel.Set(keyOf(fs[0]))
		}
	}
}

// searchRow 建结果列表的行，也是行上的动作。
type searchRow struct {
	wsp            *app.Workspace
	set            *workspace.Settings
	win            *app.Window
	st             *app.SearchState
	act            app.SearchMod
	repos          repoForActs
	replacing, can *wui.Memo[bool]               // 替换框开着；开着而且能换（搜完了）
	width          *wui.Memo[float32]            // 侧栏多宽
	given          bool                          // 找到的引用、实现
	rows           map[app.SearchKey]wui.ListRow // 建着的行，钉文件行时看它们在哪（searchPin）
}

// replace 替换一行：文件行是这个文件里没排除的全部，一行代码是它的几处。
func (sr searchRow) replace(r app.SearchRow) {
	if r.File {
		sr.act.ReplaceFile(r.Match)
	} else {
		sr.act.ReplaceLine(r.Match)
	}
}

// dismiss 排除一行：文件行排除整个文件。
func (sr searchRow) dismiss(r app.SearchRow) {
	if r.File {
		sr.act.DismissFile(r.Match)
	} else {
		sr.act.DismissLine(r.Match)
	}
}

// build 建一行：文件（箭头、名字、目录和仓库、处数），或一处（行号和那一行，命中的字高亮；替换框开着时命中的字划掉、
// 后面跟着换成的字）。指针在上面时右边是替换 / 排除按钮。
func (sr searchRow) build(lk *listLook, it searchItem, r wui.ListRow) {
	k := it.key()
	sr.rows[k] = r
	wui.OnCleanup(func() {
		if sr.rows[k] == r {
			delete(sr.rows, k)
		}
	})
	hover, double := wui.NewSignal(false), false
	el := r.Element().OnHover(hover.Set)
	el.OnPointer(func(ev wui.PointerEvent) {
		if ev.Kind == wui.PointerPress {
			double = ev.Clicks > 1
		}
	})
	el.OnClick(func() { // 单击，已经选着的那一行也算；双击的第二下是 OnActivate
		if !double {
			sr.act.OnSearchRow(true, false)
		}
	})
	on := lk.on(r)
	if it.File {
		el.Style(s.Cursor(s.CursorPointer)).Tooltip(app.MatchPath(sr.wsp.Repos, it.m))
		ctxMenu(el, func(m menu) { sr.fileMenu(m, it) })
		lk.row(r, func() { sr.file(lk, it, on, hover, nil) })
		return
	}
	ctxMenu(el, func(m menu) { sr.matchMenu(m, it) })
	lk.row(r, func() { sr.match(lk, it, on, hover) })
}

// file 画文件行。fold 不是 nil 时三角自己是按钮（钉在顶上的，点整行是滚回去）。
func (sr searchRow) file(lk *listLook, it searchItem, on func() bool, hover *wui.Signal[bool], fold func()) wui.Element {
	t, m := theme(), it.m
	muted, open := mutedText(on), func() bool { return it.Open }
	return wui.Row().Style(s.Height(treeRowH), s.Padding(0, sidePadR, 0, sideArrowX), s.Gap(treeGap), s.Align(s.Center)).Children(func() {
		if fold != nil {
			chevron(iconRow, open, path.Base(m.Path), muted, fold)
		} else {
			arrowBox(iconRow, open, muted)
		}
		fileGlyphSize(sr.set, m.Path, on, false, iconTool)
		enc := ""
		if m.Enc != "" && m.Enc != textenc.UTF8BOM { // 不是 UTF-8、按认出的编码解了再搜的
			enc = m.Enc.Label()
		}
		namePlace(path.Base(m.Path), 600, matchPlace(sr.wsp.Repos, m, enc), on)
		wui.Show(hover, func() {
			rowTools(lk, func() {
				wui.Show(sr.can, func() {
					label := i18n.Tn("替换这个文件里的 %d 处", it.Count)
					rowButton(iconReplace, label, label, func() { sr.act.ReplaceFile(it.Match) })
				})
				rowButton(iconClose, i18n.T("排除这个文件"), sr.dismissTip(i18n.T("排除这个文件")), func() { sr.act.DismissFile(it.Match) })
			})
		}, func() { pill(strconv.Itoa(it.Count), t.TextMuted, on) })
	})
}

// match 画一行代码：行号、这一行，里面的几处都标出来，不止一处时右边写有几处。
func (sr searchRow) match(lk *listLook, it searchItem, on func() bool, hover *wui.Signal[bool]) {
	t := theme()
	idx := sr.st.LineHits(it.Match)
	ms := make([]search.Match, len(idx))
	for k, i := range idx {
		ms[k] = sr.st.Res.Matches[i]
	}
	if len(ms) == 0 {
		return
	}
	full, parts := search.LineParts(ms)
	line, code := strconv.Itoa(it.m.Line+1), s.Of(s.Font(mono()), s.FontSize(noteFont))
	const gap, newGap = 8, 4
	width := func(t string) float32 { return wui.ShapeText(t, code, 0).Width }
	lineW := width(strings.Repeat("0", max(3, it.digits))) // 一个文件里的行号右对齐；至少三位宽，小文件之间代码也对得齐
	other := sideRowX + sidePadR + gap + lineW             // 代码以外占的宽
	if it.Count > 1 {
		other += gap + pillWidth(strconv.Itoa(it.Count))
	}
	decl := ""
	if it.decl {
		decl = i18n.T("定义")
		other += gap + wui.ShapeText(decl, s.Of(s.FontSize(noteFont)), 0).Width
	}
	with := read(func() string { // 每一处换成什么，\x00 隔开；替换框收着是空的
		if !sr.st.Replacing {
			return ""
		}
		out := make([]string, len(parts))
		for k := range parts {
			out[k] = sr.act.Preview(idx[k])
		}
		return strings.Join(out, "\x00")
	})
	type head struct{ before, hit string }
	first := read(func() head { // 放不下时先截旁边的字：命中的字、换成的字总看得见
		new, _, _ := strings.Cut(with.Get(), "\x00")
		other := other
		if new != "" {
			other += newGap
		}
		var rest strings.Builder
		rest.WriteString(parts[0].After)
		for _, p := range parts[1:] {
			rest.WriteString(p.Hit + p.After)
		}
		before, hit := fitHit(full, parts[0].Hit, new, rest.String(), sr.width.Get()+grabW-other, width)
		return head{before, hit}
	})
	mark := func(c s.Color, more ...s.Attr) s.Attr { // 一段字的底；在强调色的选中块上换成 AccentText 的一层
		if on != nil && on() {
			c = onAccentFill(t)
		}
		return s.Of(append(more, s.Background(c), s.Radius(tinyRadius))...)
	}
	wui.Row().Style(s.Height(treeRowH), s.Padding(0, sidePadR, 0, sideRowX), s.Gap(gap), s.Align(s.Center)).Children(func() {
		wui.Text(line).Style(code, mutedText(on), s.SingleLine(true), s.NoShrink(true), s.Width(lineW), s.TextAlign(s.End))
		wui.Spans(func() []wui.Span {
			replacing, news := sr.replacing.Get(), strings.Split(with.Get(), "\x00")
			spans := make([]wui.Span, 0, 1+3*len(parts))
			spans = append(spans, wui.Span{Text: first.Get().before})
			for k, p := range parts {
				hit := p.Hit
				if k == 0 {
					hit = first.Get().hit
				}
				if !replacing {
					spans = append(spans, wui.Span{Text: hit, Style: mark(gray(t, grayPress), s.FontWeight(600))}, wui.Span{Text: p.After})
					continue
				}
				spans = append(spans, wui.Span{Text: hit, Style: mark(changeWord(t, t.Danger), s.Strikethrough(true))})
				if k < len(news) && news[k] != "" { // 空开一点：底比字宽，挨着的两块会叠
					spans = append(spans, wui.Span{Text: news[k], Style: mark(changeWord(t, t.Success), s.MarginLeft(newGap))})
				}
				spans = append(spans, wui.Span{Text: p.After})
			}
			return spans
		}).Style(code, onAccentText(on, t.Text), oneLine(), s.Grow(1), s.Shrink(1))
		if decl != "" {
			wui.Text(decl).Style(s.FontSize(noteFont), mutedText(on), s.SingleLine(true), s.NoShrink(true))
		}
		wui.Show(hover, func() {
			replace, dismiss := sr.lineWords(it)
			rowTools(lk, func() {
				wui.Show(sr.can, func() {
					rowButton(iconReplace, replace, app.Tip(replace, "search.replaceOne"), func() { sr.act.ReplaceLine(it.Match) })
				})
				rowButton(iconClose, i18n.T("排除"), app.Tip(sr.dismissTip(dismiss), "search.dismiss"), func() { sr.act.DismissLine(it.Match) })
			})
		}, func() {
			if it.Count > 1 {
				pill(strconv.Itoa(it.Count), t.TextMuted, on)
			}
		})
	})
}

// lineWords 是替换、排除 it 那一行叫什么：一行里不止一处时写明几处，它们一起换、一起排除。
func (sr searchRow) lineWords(it searchItem) (replace, dismiss string) {
	if it.Count > 1 {
		return i18n.Tf("替换这一行的 %d 处", it.Count), i18n.Tf("排除这一行的 %d 处", it.Count)
	}
	return i18n.T("替换这一处"), i18n.T("排除这一处")
}

// dismissTip 是 × 的提示：dismiss 是排除什么；找到的引用不能替换，不提替换。
func (sr searchRow) dismissTip(dismiss string) string {
	if sr.given {
		return i18n.Tf("%s（不显示）", dismiss)
	}
	return i18n.Tf("%s（不显示，全部替换时跳过）", dismiss)
}

// matchMenu 是结果里一行代码的右键菜单。结果变了、这一行没了或换了，菜单跟着行一起关掉。
func (sr searchRow) matchMenu(m menu, it searchItem) {
	why := sr.st.ReplaceWhy()
	replace, dismiss := sr.lineWords(it)
	if sr.st.Replacing {
		cmdItemAs(m, "search.replaceOne", replace, why).Do(func() { sr.act.ReplaceLine(it.Match) })
		m.Item(i18n.Tn("替换这个文件里的 %d 处", sr.st.FileCount(it.Match))).Why(why).Do(func() { sr.act.ReplaceFile(it.Match) })
		m.Item(i18n.T("预览替换…")).Why(why).Do(func() { sr.act.PreviewReplace(it.Match, true) })
	}
	cmdItemAs(m, "search.dismiss", dismiss, "").Do(func() { sr.act.DismissLine(it.Match) })
	m.Item(i18n.T("排除这个文件")).Do(func() { sr.act.DismissFile(it.Match) })
	m.Separator()
	sr.sideItem(m, it)
	m.Separator()
	m.Item(i18n.T("复制这一行")).Do(func() { sr.act.CopySearchLine(it.Match) })
	m.Item(i18n.T("复制路径")).Do(func() { sr.win.Proc.CopyText(sr.full(it.m)) })
	m.Item(i18n.T("复制全部结果")).Do(sr.act.CopySearchResults)
}

// fileMenu 是结果里文件行的右键菜单。
func (sr searchRow) fileMenu(m menu, it searchItem) {
	why := sr.st.ReplaceWhy()
	m.Item(i18n.T("打开")).Do(func() { sr.act.OpenSearchMatch(it.Match, true) })
	sr.sideItem(m, it)
	m.Separator()
	if sr.st.Replacing {
		cmdItemAs(m, "search.replaceOne", i18n.Tn("替换这个文件里的 %d 处", it.Count), why).Do(func() { sr.act.ReplaceFile(it.Match) })
		m.Item(i18n.T("预览替换…")).Why(why).Do(func() { sr.act.PreviewReplace(it.Match, false) })
	}
	cmdItemAs(m, "search.dismiss", i18n.T("排除这个文件"), "").Do(func() { sr.act.DismissFile(it.Match) })
	if r := sr.repos.RepoFor(it.m.Root); !sr.given {
		m.Item(i18n.T("在此搜索")).Why(emptyWhy(r == nil, notInRepo)).Do(func() {
			dir := path.Dir(it.m.Path)
			if dir == "." {
				dir = ""
			}
			sr.act.SearchIn(r, dir)
		})
	}
	m.Separator()
	rel := it.m.Path
	if it.m.Repo == "" {
		rel = ""
	}
	placeItems(m, sr.win, sr.full(it.m), rel)
	m.Separator()
	m.Item(i18n.T("复制全部结果")).Do(sr.act.CopySearchResults)
}

// notInRepo 是一处结果在哪个仓库里都不在（找到的引用、实现可以在标准库里）。
const notInRepo = "不在工作区的仓库里"

// sideItem 是在侧边的组里打开这一处；这里没有它的键。
func (sr searchRow) sideItem(m menu, it searchItem) {
	cmdItemHere(m, "tree.openSide", app.MenuLabel("tree.openSide"), emptyWhy(it.m.Repo == "", notInRepo), false).
		Do(func() { sr.act.OpenSearchMatchSide(it.Match) })
}

// full 是 m 那个文件在磁盘上的路径。
func (sr searchRow) full(m search.Match) string {
	return filepath.Join(m.Root, filepath.FromSlash(m.Path))
}

// fitHit 是一行代码在 room 里放不下时怎么截：先截第一处前面的字（最多占剩下的 hitBeforeMax，从开头截，多的换成"…"），
// 后面的字由排版从尾巴截；命中的字和换成的字 with 都放不下时再截命中的字，换成的字留到最后。width 量一段字多宽。
func fitHit(before, hit, with, rest string, room float32, width func(string) float32) (b, h string) {
	if width(before+hit+with+rest) <= room {
		return before, hit
	}
	if rest != "" {
		room -= width("…") // 尾巴上的"…"不占换成的字
	}
	left := room - width(hit+with)
	if left < 0 {
		return "", cutTo(hit, room-width(with), width)
	}
	if most := left * hitBeforeMax; width(before) > most {
		return cutHead(before, most, width), hit
	}
	return before, hit
}

// cutHead 把 t 从开头截到 w 宽，前面加"…"；连"…"都放不下是空的。
func cutHead(t string, w float32, width func(string) float32) string {
	if width("…") > w {
		return ""
	}
	var at []int // 从哪些字起可以接着写
	for i := range t {
		at = append(at, i)
	}
	k := sort.Search(len(at), func(k int) bool { return width("…"+t[at[k]:]) <= w })
	if k == len(at) {
		return "…"
	}
	return "…" + strings.TrimLeft(t[at[k]:], " ")
}

// cutTo 把 t 从尾巴截到 w 宽，后面加"…"，至少留一个字。
func cutTo(t string, w float32, width func(string) float32) string {
	r := []rune(t)
	k := sort.Search(len(r), func(k int) bool { return width(string(r[:k+1])+"…") > w })
	if k = max(k, 1); k >= len(r) {
		return t
	}
	return string(r[:k]) + "…"
}

// hitBeforeMax 是放不下的结果行里，命中前面的字最多占命中以外的几成：后面的字更能说明这一行是什么。
const hitBeforeMax = 0.4
