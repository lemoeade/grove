package ui

import (
	"strings"

	"github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/i18n"
)

// 右栏：提交历史。这个文件是它的头部、搜索框、条件胶囊和几种空着的样子；两页列表在 histlist.go（当前仓库）和
// histall.go（所有仓库），一个提交的行和卡片在 histcommit.go，提交图在 graph.go，本地历史在 localhist.go。

// 右栏历史的几何，单位 DIP。
const (
	histNarrow = 300 // 右栏（Layout.RightW，不算盖着拖条的 grabW）比这窄：卡片的按钮只留"更多"
	histRoomy  = 380 // 右栏比这窄（默认宽 320 也算）：分支胶囊只写最后一段、更窄

	histSubjectMin = 0.5 // 收起的提交行里标题至少占右栏宽的这么多：先挤分支胶囊，再挤标题
)

// rightBar 是右栏：提交历史。头部一行是"历史"和灰字的范围（哪个仓库），右边是图标按钮：搜索（点开在下面展开搜索框）、
// "显示"菜单、所有仓库（记进 state.json），竖线后是关闭；能去掉的条件（工作树、标签、文件、只看 agent 写的）是头部下面的胶囊。"当前仓库"工作区有改动时第一行是"未提交的改动"，然后一个提交一行、
// 按日期分段，段头滚动时钉在顶上；"所有仓库"先是有改动的仓库各一行，再是各仓库的提交按时间合并、每行右边写着仓库名。
// 点提交在它下面展开：标题读全、作者 / agent / 时间、分支、正文、短哈希、几个按钮，和它改的文件（点文件在主区开 Diff 标签）。
func rightBar(a *app.App, mn *ctxMenus) {
	size := panelSize(a, app.PanelRight, defaultRightW)
	width := read(func() float32 { return size.Get() + grabW }) // 左边多出来的 grabW 上面盖着拖条（center），和侧栏一样
	p := histPage{win: a.W, wsp: a.Ws, app: a, ed: a.Ed(), git: a.Git(), hist: a.Hist(), focus: a.Win(), menus: mn, width: width}
	local := func() string { return a.Ws.Hist.LocalPath }
	// 自己不铺底，直接画在窗口底上：标题栏底下那道线从上面接着画过去。主题的底色还是要换成侧栏的：钉着的段头拿它铺底
	panel := wui.Themed(themeWithBg(theme(), sideBg(theme())))
	onBeat(func() { p.hist.NoteHistFocus(panel.FocusWithin()) })
	panel.Style(style.Width(width), style.MarginLeft(-grabW), style.NoShrink(true), style.MinHeight(0), style.Background(style.Transparent), style.Overflow(style.Clip)).Children(func() {
		p.histHeader()
		when(func() bool { return local() == "" }, func() {
			p.histSearch()
			p.histPills()
		})
		type page struct {
			local, title string // 本地历史的路径模式盖过别的；title 是空着时的那句话
			none, all    bool
			r            *app.Repo
		}
		remake(func() page {
			r := a.Ws.Current()
			switch {
			case local() != "":
				return page{local: local()}
			case r == nil && a.Ws.WsPath == "":
				return page{none: true} // 中间写着，还有打开的按钮
			case r == nil:
				return page{title: i18n.T("没有仓库")}
			case p.hist.All():
				return page{all: true}
			case r.Plain:
				return page{title: i18n.T("这个文件夹不是 Git 仓库"), r: r}
			}
			return page{r: r}
		}, func(v page) {
			switch {
			case v.none:
			case v.local != "":
				p.localPathView(v.local)
			case v.title != "" && v.r != nil:
				message(iconFolder, v.title, "")
			case v.title != "":
				message(iconHistory, v.title, "")
			default:
				commitTipTheme().Children(func() {
					if v.all {
						p.allRepos()
					} else {
						p.oneRepo(v.r)
					}
				})
			}
		})
	})
}

// histHeader 是右栏的头部：左边是标题，右边一排图标按钮（开着是灰底）：搜索、"显示"菜单、所有仓库，竖线后是关闭。
func (p histPage) histHeader() {
	head := wui.Row().Style(style.Height(headerHeight), style.Padding(0, headToolR, 0, sideTextX), style.Gap(2), style.Align(style.Center), style.NoShrink(true)).Label(i18n.T("历史")).
		Draw(drawBottomLine)
	head.Children(func() {
		p.histTitle()
		// 只管读历史：展开一个提交时读它的文件很快，在这转一下圈会挤动标题
		when(func() bool {
			if p.hist.All() {
				return p.hist.AllLogLoading()
			}
			r := p.wsp.Current()
			return r != nil && app.HistOf(r).Loading
		}, func() { spinner(iconRow) })
		finding := func() bool { return p.wsp.Hist.LocalPath == "" && p.hist.HistFinding() } // 看仓库外文件的本地历史时没有搜索框
		searchTip := read(func() string {                                                    // 开着时说得短：按完指针还在按钮上，提示别盖住下面框里的字
			if finding() {
				return i18n.T("关闭搜索")
			}
			return i18n.T("在历史里找提交信息、作者或哈希")
		})
		histToggle(iconSearch, i18n.T("搜索历史"), searchTip, finding, func(on bool) {
			if on {
				p.hist.OpenHistSearch()
			} else {
				p.hist.CloseHistSearch()
			}
		})
		p.histShow()
		when(func() bool { return p.wsp.OneRepo() == nil }, func() {
			histToggle(iconLayers, i18n.T("所有仓库"), i18n.T("所有仓库：各仓库的提交按时间合并（否则只看当前仓库）"), p.hist.All, p.hist.SetHistAll)
		})
		wui.Box().Style(style.Width(1), style.Height(16), style.Margin(0, 2), style.Background(lineColor(theme())), style.NoShrink(true))
		closeTip := app.Tip(i18n.T("关闭右栏"), "view.right")
		iconButton(iconClose, closeTip, func() { p.app.Exec("view.right") })
	})
}

// histTitle 是头部左边：总是"历史"，后面灰字是在看哪里（histScope）。工作树、标签、文件不写在这里，下面的胶囊写着。
func (p histPage) histTitle() {
	wui.Row().Style(style.Gap(6), style.Align(style.Baseline), style.Grow(1), style.Basis(0), style.MinWidth(0)).Children(func() { // 宽是按钮剩下的地方，和里面写了什么无关
		wui.Text(i18n.T("历史")).Style(style.FontSize(bodyFont), style.FontWeight(600), style.SingleLine(true), style.NoShrink(true))
		scope := read(p.histScope)
		wui.Show(func() bool { return scope.Get() != "" }, func() {
			wui.Text(scope).Style(style.FontSize(noteFont), style.TextColor(style.Palette.TextMuted), oneLine(), style.Shrink(1)).Tooltip(scope)
		})
	})
}

// histScope 是标题后面那几个字：几个仓库时是仓库名（或"全部仓库"），开着"所有分支"时也写上。只有一个仓库、只看当前分支时没有：
// 是哪个仓库、哪个分支，标题栏上写着。
func (p histPage) histScope() string {
	r := p.wsp.Current()
	if r == nil || p.wsp.Hist.LocalPath != "" {
		return ""
	}
	var parts []string
	at := app.RefNone
	switch {
	case p.hist.All():
		parts = append(parts, i18n.T("全部仓库"))
	case p.wsp.OneRepo() == nil:
		parts = append(parts, r.Name)
		fallthrough
	default:
		at = app.HistOf(r).At.Kind
	}
	if p.win.Lay.HistBranches && at == app.RefNone { // 看工作树、标签时只从那个提交往前
		parts = append(parts, i18n.T("所有分支"))
	}
	return strings.Join(parts, " · ")
}

// headTool 是头部的一个图标按钮的样子：toolSize 见方，on 为真（开着）时灰底、图标字色。
func headTool(on func() bool) style.Attr {
	return style.Of(style.Width(toolSize), style.Height(toolSize), style.Dynamic(func() style.Attr { return toolStyle(on()) }))
}

// histToggle 是头部的一个图标开关；读屏念"开 / 关"。on 说现在开着没有，用户按了调 set。
func histToggle[V wui.StringValue](ic *wui.SVG, label string, tip V, on func() bool, set func(on bool)) {
	now, sig := read(on), wui.NewSignal(false)
	wui.Watch(now.Get, func(v, _ bool) { sig.Set(v) })
	b := wui.ToggleBase(sig).Style(headTool(sig.Get)).Label(label).OnChange(func() { set(sig.Peek()) })
	tooltip(b, tip).Children(func() { wui.Icon(ic).Style(style.FontSize(iconTool)) })
}

// histShow 是头部的"显示"按钮：点开一个菜单，勾列表里画什么、列哪些（提交图、所有分支、只看 agent 写的）。
// 按钮自己不变灰：开着所有分支写在标题里，只看 agent 写的是下面的胶囊。
func (p histPage) histShow() {
	b := wui.Box().Style(headTool(func() bool { return false })).Label(i18n.T("显示"))
	tooltip(b, i18n.T("显示：提交图、所有分支、只看 agent 写的")).Children(func() { wui.Icon(iconSettings).Style(style.FontSize(iconTool)) })
	menuButton(b, func(m menu) {
		m.Item(i18n.T("提交图")).Checked(!p.win.Lay.HistNoGraph).Do(p.hist.ToggleHistGraph)
		m.Item(i18n.T("所有分支")).Checked(p.win.Lay.HistBranches).Do(p.hist.ToggleHistBranches)
		m.Item(i18n.T("只看 agent 写的")).Checked(p.wsp.HistState().Agent).Do(p.hist.ToggleHistAgent)
	})
}

// histSearch 是头部下面展开的搜索框（点放大镜才有，有字时一直在）：Esc 收起（有字先清掉），框里右边的 ? 是查询语法。
func (p histPage) histSearch() {
	when(p.hist.HistFinding, func() {
		wui.Column().Style(style.Padding(6, sidePadR, 2, sidePadR), style.NoShrink(true)).Children(func() {
			boxedField(func() {
				f := searchBox(bound(p.app.HistQueryInput, p.hist.HistQueryChanged), i18n.T("搜索提交"), i18n.T("提交信息、作者或哈希")).OnSubmit(p.hist.ReloadHistories)
				f.Style(inBox(), style.Height(boxedLineH))
				takeFocus(f.Element, func() bool { return p.focus.TakeFocus(app.FocusHistory) })
			}, func() {
				wui.Box().Style(style.Width(rowToolSize), style.Height(rowToolSize), style.Align(style.Center), style.Justify(style.Center)).Label(i18n.T("查询语法")).Tooltip(histSyntaxTip()).Children(func() {
					wui.Icon(iconQuestion).Style(style.FontSize(iconRow), style.TextColor(style.Palette.TextMuted))
				})
			})
		}).OnShortcut(0, wui.KeyEscape, p.hist.CloseHistSearch)
		bad := read(p.hist.HistQueryErr)
		wui.Show(func() bool { return bad.Get() != "" }, func() {
			wui.Text(bad).Style(style.FontSize(capFont), style.TextColor(style.Palette.Danger), style.Padding(0, 8, 2, sideTextX), style.NoShrink(true), style.SingleLine(true), style.Ellipsis("…")).Tooltip(bad)
		})
	})
}

// histPills 是头部下面的胶囊：去掉就回到平时的历史的条件（工作树 / 标签、一个文件、只看 agent 写的），每个都有 ×。
// "所有仓库"里只有 agent 那一个。
func (p histPage) histPills() {
	type kind int
	const (
		ref kind = iota
		file
		agent
	)
	type pill struct {
		kind             kind
		icon             *wui.SVG
		text, tip, close string
	}
	pills := readList(func() []pill {
		r := p.wsp.Current()
		if r == nil {
			return nil
		}
		var ps []pill
		if h := app.HistOf(r); !p.hist.All() {
			switch h.At.Kind {
			case app.RefWorktree:
				ps = append(ps, pill{ref, iconWorktree, h.At.Name, i18n.Tf("工作树：%s", h.At.Path), i18n.T("回到这个仓库自己的历史")})
			case app.RefTag:
				ps = append(ps, pill{ref, iconTag, h.At.Name, i18n.Tf("标签：%s", h.At.Name+"  "+git.Short(h.At.Ref)), i18n.T("回到这个仓库自己的历史")})
			}
			if h.Path != "" {
				ps = append(ps, pill{file, iconFile, h.Path, i18n.Tf("文件历史：%s", h.Path), i18n.T("不再只看这个文件")})
			}
		}
		if p.wsp.HistState().Agent {
			ps = append(ps, pill{agent, iconSparkle, i18n.T("只看 agent 写的"),
				i18n.T("正文里有编码 agent（Claude、Codex、Copilot、Gemini……）的 Co-Authored-By 的提交"), i18n.T("不再只看 agent 写的")})
		}
		return ps
	})
	clear := func(k kind, r *app.Repo) {
		switch k {
		case ref:
			p.hist.ClearRefHistory(r)
		case file:
			p.hist.ClearFileHistory(r)
		case agent:
			p.hist.ToggleHistAgent()
		}
	}
	wui.Show(func() bool { return len(pills.Get()) > 0 }, func() {
		wui.Row().Style(style.Padding(6, sidePadR, 2, sidePadR), style.Gap(4), style.Wrap(true), style.NoShrink(true)).Children(func() {
			wui.For(pills, func(x pill) pill { return x }, func(x pill) {
				filterPill(x.icon, x.text, x.tip, x.close, func() {
					if r := p.wsp.Current(); r != nil {
						clear(x.kind, r)
					}
				})
			})
		})
	})
}

// histSyntaxTip 是搜索框右边 ? 的悬停提示：查询语法。
func histSyntaxTip() string {
	return strings.Join([]string{
		i18n.T("裸词：提交信息或作者里有，或哈希开头"),
		i18n.T("“带 空格 的词”：引号里算一个词"),
		i18n.T("/正则/：提交信息或作者匹配这个正则"),
		i18n.T("author:名字（作者:）：作者名或邮箱里有，可写几个"),
		i18n.T("after:2026-10-01（之后:）：这天起；也认 2026-10、yesterday、“2 weeks ago”"),
		i18n.T("before:2026-10（之前:）：这天（这个月）之前"),
		i18n.T("path:internal/app（路径:）：动过这个目录或文件，可写几个"),
	}, "\n")
}

// compareTip 是比较段标题的悬停提示：起点和终点的短哈希、标题。
func compareTip(cp *app.Compare) string {
	return cp.From.Short + "  " + cp.From.Subject + "\n" + cp.To.Short + "  " + cp.To.Subject
}

// filterPill 是右栏头部下面的一个条件胶囊（histPills）：图标、文字（悬停 tip），× 是 clear（读屏念 closeLabel）。
// 灰胶囊、正文色的字，× 次级色。
func filterPill(ic *wui.SVG, text, tip, closeLabel string, clear func()) {
	t := theme()
	wui.Row().Style(chipLook(), style.PaddingRight(2), style.Background(gray(t, grayOn)), style.MinWidth(0), style.Shrink(1)).Children(func() {
		wui.Icon(ic).Style(style.FontSize(iconInline), style.TextColor(t.Text))
		wui.Text(text).Style(style.FontSize(capFont), style.TextColor(t.Text), oneLine(), style.Shrink(1)).Tooltip(tip)
		wui.Box().Style(style.Padding(2), style.Radius(pillRadius), style.Cursor(style.CursorPointer), style.NoShrink(true), style.TextColor(t.TextMuted), style.Hover(style.Background(gray(t, grayOn)))).
			Label(closeLabel).Tooltip(closeLabel).OnClick(clear).Children(func() { wui.Icon(iconClose).Style(style.FontSize(iconInline)) })
	})
}
