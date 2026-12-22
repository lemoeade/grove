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
	histSubMin     = 56  // 头部的分支名至少露出这么宽才写
	histHeadR      = 2   // 头部最后一个按钮离右边多远：里面的图标正好停在 sidePadR
)

// rightBar 是右栏：提交历史。头部一行是仓库名和分支（"所有仓库"时是层叠图标和"全部仓库"），右边是图标开关：
// 搜索（点开在下面展开搜索框）、所有分支、只看 agent 写的、所有仓库（记进 state.json），竖线后是关闭；
// 文件历史、工作树、比较的胶囊在头部下面。"当前仓库"工作区有改动时第一行是"未提交的改动"，然后一个提交一行、
// 按日期分段，段头滚动时钉在顶上；"所有仓库"先是有改动的仓库各一行，再是各仓库的提交按时间合并、每行右边写着仓库名。
// 选中的提交展开成一张卡片：标题读全、作者 / agent / 时间、分支、正文、短哈希、几个按钮，和它改的文件（点文件在主区开 Diff 标签）。
func rightBar(a *app.App, mn *ctxMenus) {
	size := panelSize(a, app.PanelRight, defaultRightW)
	width := read(func() float32 { return size.Get() + grabW }) // 左边多出来的 grabW 上面盖着拖条（center），和侧栏一样
	p := histPage{win: a.W, wsp: a.Ws, app: a, ed: a.Ed(), git: a.Git(), hist: a.Hist(), focus: a.Win(), menus: mn, width: width}
	local := func() string { return a.Ws.Hist.LocalPath }
	// 自己不铺底，直接画在窗口底上：标题栏底下那道线从上面接着画过去。主题的底色还是要换成侧栏的：钉着的段头、展开的卡片拿它铺底
	wui.Themed(themeWithBg(theme(), sideBg(theme()))).Style(style.Width(width), style.MarginLeft(-grabW), style.NoShrink(true), style.MinHeight(0), style.Background(style.Transparent), style.Overflow(style.Clip)).Children(func() {
		p.histHeader()
		when(func() bool { return local() == "" }, func() {
			p.histSearch()
			when(func() bool { return !p.hist.All() }, func() { p.histPills() })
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
			case v.all:
				p.allRepos()
			default:
				p.oneRepo(v.r)
			}
		})
	})
}

// histHeader 是右栏的头部：左边是看的是什么，右边一排图标按钮（开着是灰底）：搜索、筛选（所有分支 /
// 只看 agent 写的，收在一个菜单里，开着哪个按钮都是灰底）、所有仓库，竖线后是关闭。右键头部能开关提交图。
func (p histPage) histHeader() {
	head := wui.Row().Style(style.Height(headerHeight), style.Padding(0, histHeadR, 0, sideTextX), style.Gap(2), style.Align(style.Center), style.NoShrink(true)).Label(i18n.T("历史")).
		Draw(drawBottomLine)
	ctxMenu(head, func(m menu) {
		m.Item(i18n.T("提交图")).Checked(!p.win.Lay.HistNoGraph).Do(p.hist.ToggleHistGraph)
	})
	head.Children(func() {
		p.histTitle()
		// 只管读历史：展开一个提交时读它的文件很快，在这转一下圈会挤动标题（窄时分支名一隐一现）
		when(func() bool {
			if p.hist.All() {
				return p.hist.AllLogLoading()
			}
			r := p.wsp.Current()
			return r != nil && app.HistOf(r).Loading
		}, func() { spinner(iconRow) })
		ws := wsOf(p.win, p.wsp)
		histToggle(iconSearch, i18n.T("搜索历史"), i18n.T("在历史里找提交信息、作者或哈希"), func() bool { return ws.histFind || p.wsp.Hist.Query != "" }, func(on bool) {
			if !on {
				p.closeHistSearch()
				return
			}
			ws.histFind = true
			p.focus.RequestFocus(app.FocusHistory)
		})
		p.histFilter()
		when(func() bool { return p.wsp.OneRepo() == nil }, func() {
			histToggle(iconLayers, i18n.T("所有仓库"), i18n.T("所有仓库：各仓库的提交按时间合并（否则只看当前仓库）"), p.hist.All, p.hist.SetHistAll)
		})
		wui.Box().Style(style.Width(1), style.Height(16), style.Margin(0, 2), style.Background(lineColor(theme())), style.NoShrink(true))
		closeTip := app.Tip(i18n.T("关闭右栏"), "view.right")
		iconButton(iconClose, closeTip, func() { p.app.Exec("view.right") })
	})
}

// histTitle 是头部左边：仓库名（bodyFont 半粗）加灰色的分支图标和分支名；看工作树 / 标签时是它们；"所有仓库"是层叠图标和"全部仓库"。
// 只有一个仓库时只写"历史"，看工作树 / 标签时后面跟着它。
// 仓库名写全以后分支名放不下 histSubMin（短的放不下全名）就不写，免得只剩一个图标和"…"（标题栏的分支胶囊里有分支名；
// 看工作树 / 标签时下面的胶囊里还写着）。
func (p histPage) histTitle() {
	type title struct {
		all       bool
		name      string
		icon      *wui.SVG // 分支、工作树、标签；nil 是没有
		sub, hint string
	}
	box := wui.Row().Style(style.Gap(6), style.Align(style.Center), style.Grow(1), style.Basis(0), style.MinWidth(0)) // 宽是按钮剩下的地方，和里面写了什么无关
	size := box.Size()
	muted := style.TextColor(style.Palette.TextMuted)
	box.Children(func() {
		remake(func() title {
			r := p.wsp.Current()
			switch {
			case p.hist.All() && p.wsp.Hist.LocalPath == "":
				return title{all: true, name: i18n.T("全部仓库")}
			case r == nil || p.wsp.Hist.LocalPath != "":
				return title{name: i18n.T("历史")}
			}
			v := title{name: r.Name}
			if p.wsp.OneRepo() != nil { // 是哪个仓库、哪个分支，标题栏上写着
				v.name = i18n.T("历史")
			}
			switch at := app.HistOf(r).At; {
			case at.Kind == app.RefWorktree:
				v.icon, v.sub, v.hint = iconWorktree, i18n.Tf("%s（工作树）", at.Name), at.Path
			case at.Kind == app.RefTag:
				v.icon, v.sub = iconTag, i18n.Tf("%s（标签）", at.Name)
			case p.wsp.OneRepo() == nil && r.Loaded && r.Err == nil && !r.Plain:
				v.icon, v.sub = iconBranch, r.Status.Branch
			}
			return v
		}, func(v title) {
			bold := style.Of(style.FontSize(bodyFont), style.FontWeight(600))
			if v.all {
				wui.Icon(iconLayers).Style(style.FontSize(iconRow), muted, style.NoShrink(true))
			}
			wui.Text(v.name).Style(bold, oneLine(), style.Shrink(1))
			if v.icon == nil {
				return
			}
			need := wui.ShapeText(v.name, bold, 0).Width + 6 + iconRow + 6 + min(wui.ShapeText(v.sub, style.FontSize(noteFont), 0).Width, histSubMin)
			wui.Show(func() bool { return size.Get().Width >= need }, func() {
				wui.Icon(v.icon).Style(style.FontSize(iconRow), muted, style.NoShrink(true))
				wui.Text(v.sub).Style(style.FontSize(noteFont), muted, oneLine(), style.Shrink(2)).Tooltip(v.hint)
			})
		})
	})
}

// headTool 是头部的一个图标按钮的样子：toolSize 见方，on 为真（开着）时灰底、图标字色。
func headTool(on func() bool) style.Attr {
	return style.Of(style.Width(toolSize), style.Height(toolSize), style.Dynamic(func() style.Attr { return toolStyle(on()) }))
}

// histToggle 是头部的一个图标开关；读屏念"开 / 关"。on 说现在开着没有，用户按了调 set。
func histToggle(ic *wui.SVG, label, tip string, on func() bool, set func(on bool)) {
	now, sig := read(on), wui.NewSignal(false)
	wui.Watch(now.Get, func(v, _ bool) { sig.Set(v) })
	b := wui.ToggleBase(sig).Style(headTool(sig.Get)).Label(label).OnChange(func() { set(sig.Peek()) })
	tooltip(b, tip).Children(func() { wui.Icon(ic).Style(style.FontSize(iconTool)) })
}

// histFilter 是头部的筛选按钮：点开一个菜单，勾"所有分支""只看 agent 写的"；开着哪个按钮都是灰底。
// 悬停提示一条一行说明两个筛选，开着的前面打 ✓。
func (p histPage) histFilter() {
	branches, agent := read(func() bool { return p.win.Lay.HistBranches }), read(func() bool { return p.wsp.HistState().Agent })
	mark := func(on bool) string {
		if on {
			return "✓ "
		}
		return "    "
	}
	b := wui.Box().Style(headTool(func() bool { return branches.Get() || agent.Get() })).Label(i18n.T("筛选历史"))
	tooltip(b, func() string {
		return i18n.T("筛选历史") + "\n" +
			mark(branches.Get()) + i18n.T("所有分支：也列出其他本地分支、远程分支和标签上的提交（否则只当前分支）") + "\n" +
			mark(agent.Get()) + i18n.T("只看 agent 写的：正文里有编码 agent（Claude、Codex、Copilot、Gemini……）的 Co-Authored-By 的提交")
	}).Children(func() { wui.Icon(iconFilter).Style(style.FontSize(iconTool)) })
	menuButton(b, func(m menu) {
		m.Item(i18n.T("所有分支")).Checked(p.win.Lay.HistBranches).Do(p.hist.ToggleHistBranches)
		m.Item(i18n.T("只看 agent 写的")).Checked(p.wsp.HistState().Agent).Do(p.hist.ToggleHistAgent)
	})
}

// closeHistSearch 收起历史的搜索框；里面有字就清掉、按不筛重读。
func (p histPage) closeHistSearch() {
	wsOf(p.win, p.wsp).histFind = false
	p.hist.ClearHistQuery()
}

// histSearch 是头部下面展开的搜索框（点放大镜才有，有字时一直在）：Esc 收起（有字先清掉），右边的 ? 是查询语法。
func (p histPage) histSearch() {
	when(func() bool { return wsOf(p.win, p.wsp).histFind || p.wsp.HistState().Query != "" }, func() {
		wui.Row().Style(style.Padding(6, 8, 2, 8), style.Gap(6), style.Align(style.Center), style.NoShrink(true)).Children(func() {
			f := searchBox(bound(p.app.HistQueryInput, p.hist.HistQueryChanged), i18n.T("搜索提交"), i18n.T("提交信息、作者或哈希")).OnSubmit(p.hist.ReloadHistories)
			f.Tooltip(i18n.T("在历史里找提交信息或作者里有这些字的提交，或哈希以它开头的提交"))
			takeFocus(f.Element, func() bool { return p.focus.TakeFocus(app.FocusHistory) })
			wui.Icon(iconQuestion).Style(style.FontSize(iconRow), style.TextColor(style.Palette.TextMuted), style.NoShrink(true)).Tooltip(histSyntaxTip())
		}).OnShortcut(0, wui.KeyEscape, func() { p.closeHistSearch() })
		bad := read(p.hist.HistQueryErr)
		wui.Show(func() bool { return bad.Get() != "" }, func() {
			wui.Text(bad).Style(style.FontSize(capFont), style.TextColor(style.Palette.Danger), style.Padding(0, 8, 2, sideTextX), style.NoShrink(true), style.SingleLine(true), style.Ellipsis("…")).Tooltip(bad)
		})
	})
}

// histPills 是看工作树 / 标签 / 文件历史 / 比较时头部下面的胶囊（× 去掉）。
func (p histPage) histPills() {
	type kind int
	const (
		ref kind = iota
		file
		compare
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
		h := app.HistOf(r)
		switch h.At.Kind {
		case app.RefWorktree:
			ps = append(ps, pill{ref, iconWorktree, i18n.Tf("工作树：%s", h.At.Name), h.At.Path, i18n.T("回到这个仓库自己的历史")})
		case app.RefTag:
			ps = append(ps, pill{ref, iconTag, i18n.Tf("标签：%s", h.At.Name), h.At.Name + "  " + git.Short(h.At.Ref), i18n.T("回到这个仓库自己的历史")})
		}
		if h.Path != "" {
			ps = append(ps, pill{file, iconFile, i18n.Tf("文件历史：%s", h.Path), h.Path, i18n.T("不再只看这个文件")})
		}
		if cp := h.Compare; cp != nil {
			text := i18n.Tf("比较：%s → %s", cp.From.Short, cp.To.Short)
			if !cp.Loading {
				text = i18n.Tn("比较：%s → %s · %d 个文件", cp.From.Short, cp.To.Short, len(cp.Files))
			}
			ps = append(ps, pill{compare, iconDiff, text, compareTip(cp), i18n.T("不再比较这两个提交")})
		}
		return ps
	})
	clear := func(k kind, r *app.Repo) {
		switch k {
		case ref:
			p.hist.ClearRefHistory(r)
		case file:
			p.hist.ClearFileHistory(r)
		case compare:
			p.hist.ClearCompare(r)
		}
	}
	wui.Show(func() bool { return len(pills.Get()) > 0 }, func() {
		wui.Row().Style(style.Padding(6, 8, 2, 8), style.Gap(6), style.NoShrink(true)).Children(func() {
			wui.For(pills, func(x pill) kind { return x.kind }, func(x pill) {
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

// compareTip 是比较的胶囊和比较段标题的悬停提示：起点和终点的短哈希、标题。
func compareTip(cp *app.Compare) string {
	return cp.From.Short + "  " + cp.From.Subject + "\n" + cp.To.Short + "  " + cp.To.Subject
}

// filterPill 是右栏历史筛选条下面的一个条件胶囊（文件历史、工作树）：图标、文字（悬停 tip），× 是 clear（读屏念 closeLabel）。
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
