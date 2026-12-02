package ui

import (
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/workspace"
)

// 右栏历史的几何，单位 DIP。
const (
	histHeadH = 46 // 头部一行
	histDayH  = 26 // 日期段头（一个提交一行的高见 histRowH）
	histFileH = 24 // 卡片里的一个文件
	histDotD  = 7  // "所有仓库"每行左边的仓库圆点

	histNarrow = 300 // 右栏比这窄：卡片的按钮只留"更多"
	histRoomy  = 380 // 右栏比这窄（默认宽 320 也算）：行尾时间只写星期几，分支胶囊只写最后一段、更窄

	histSubjectMin = 0.45                   // 收起的提交行里标题至少占右栏宽的这么多：先挤分支胶囊，再挤标题
	histChipMax    = 110                    // 分支 / 标签胶囊里名字的最大宽
	histChipTight  = 64                     // 窄栏时的
	histSubMin     = 56                     // 头部的分支名至少露出这么宽才写
	filesWait      = 300 * time.Millisecond // 展开的提交的文件读了这么久还没读完，才写"读取文件…"
)

// histTight 是右栏窄（histRoomy 以下）：行尾时间和分支胶囊收紧。
func histTight(lay *workspace.Panels) bool { return lay.RightW < histRoomy }

// rightBar 是右栏：提交历史。头部一行是仓库名和分支（"所有仓库"时是层叠图标和"全部仓库"），右边是图标开关：
// 搜索（点开在下面展开搜索框）、所有分支、只看 agent 写的、所有仓库（记进 state.json），竖线后是关闭；
// 文件历史、工作树、比较的胶囊在头部下面。"当前仓库"工作区有改动时第一行是"未提交的改动"，然后一个提交一行、
// 按日期分段，段头滚动时钉在顶上；"所有仓库"先是有改动的仓库各一行，再是各仓库的提交按时间合并、每行左边一个仓库圆点。
// 选中的提交展开成一张卡片：标题读全、作者 / agent / 时间、分支、正文、短哈希、几个按钮，和它改的文件（点文件在主区开 Diff 标签）。
func rightBar(a *app.App, c *wui.Context) {
	r := a.Ws.Current()
	panelCard(c, wui.Column(c).Width(a.W.Lay.RightW).Shrink(0), func() {
		t := c.Theme()
		histHeader(a.W, a.Ws, a, a.Hist(), a.Win(), c, r)
		if a.Ws.Hist.LocalPath == "" {
			histSearch(a.Ws.HistState(), wsOf(a.W, a.Ws), a.Hist(), a, a.Win(), c)
			if r != nil && !a.W.Lay.HistAll {
				histPills(a.Hist().ClearCompare, a.Hist().ClearFileHistory, a.Hist().ClearRefHistory, c, r)
			}
		}
		switch {
		case a.Ws.Hist.LocalPath != "": // 本地历史的路径模式盖过下面几条提示
			localPathView(a.W.Settings(), a.Ws.HistState(), wsOf(a.W, a.Ws), a.Hist(), a, c)
		case r == nil && a.Ws.WsPath == "":
			message(c, iconHistory, i18n.T("没有打开的工作区"), "", t.TextMuted)
		case r == nil:
			message(c, iconHistory, i18n.T("没有仓库"), "", t.TextMuted)
		case r.Plain && !a.W.Lay.HistAll:
			message(c, iconFolder, i18n.T("这个文件夹不是 Git 仓库"), "", t.TextMuted)
		case a.W.Lay.HistAll:
			allHistory(a.W, a.Ws, a, a.Ed(), a.Git(), a.Hist(), a.Ops(), a.Repos(), a.Search(), a.Term(), a.Tree(), a.Wt(), c.Key("all"))
		default:
			history(a.W, a.Ws, a, a.Ed(), a.Git(), a.Hist(), a.Ops(), a.Win(), c.Key("one"), r)
		}
	})
}

// histHeaderAppActs 是 histHeader（连同它传下去的函数）用到的 App 方法。
type histHeaderAppActs interface {
	Exec(id string)
}

// histHeader 是右栏的头部：左边是看的是什么，右边一排 26 见方的图标按钮（开着是灰底）：搜索、筛选（所有分支 /
// 只看 agent 写的，收在一个菜单里，开着哪个按钮都是灰底）、所有仓库，竖线后是关闭。右键头部能开关提交图。
func histHeader(win *app.Window, wsp *app.Workspace, actApp histHeaderAppActs, actHist app.HistMod, actWin app.WinMod, c *wui.Context, r *app.Repo) {
	t := c.Theme()
	line := cardLine(t)
	head := wui.Row(c).Height(histHeadH).Padding(0, 8, 0, 14).Gap(4).AlignItems(wui.Center).Shrink(0).Label(i18n.T("历史")).
		Draw(func(p *wui.Painter, rc wui.Rect) {
			p.Fill(wui.Rect{X: rc.X, Y: rc.Y + rc.H - 1, W: rc.W, H: 1}, line, 0)
		})
	ctxMenu(wsOf(win, wsp), c, head, menuOwner{"histHeader", ""}, func(m menu) {
		if m.Item(i18n.T("提交图")).Checked(!win.Lay.HistNoGraph).Chosen() {
			actHist.ToggleHistGraph()
		}
	})
	head.Children(func() {
		title := wui.Row(c).Gap(6).AlignItems(wui.Center).Grow(1).MinWidth(0)
		tb := title.LayoutBounds() // Grow(1)：宽度是按钮剩下的地方，和里面写了什么无关
		if tb.H == 0 {             // 新出来的：还没有上一帧，先不写分支名、再要一帧
			c.AnimationFrame()
		}
		avail := tb.W
		title.Children(func() { histTitle(win.Layout(), wsp.HistState(), c, r, avail) })
		// 只管读历史：展开一个提交时读它的文件很快，在这转一下圈会挤动标题（窄时分支名一隐一现）
		if win.Lay.HistAll && actHist.AllLogLoading() || !win.Lay.HistAll && r != nil && app.HistOf(r).Loading {
			wui.Spinner(c)
		}
		find := wsOf(win, wsp).histFind || wsp.Hist.Query != ""
		if histToggle(c, "find", iconSearch, i18n.T("搜索历史"), i18n.T("在历史里找提交信息、作者或哈希"), find) {
			if find {
				closeHistSearch(wsOf(win, wsp), actHist.ClearHistQuery)
			} else {
				wsOf(win, wsp).histFind = true
				actWin.RequestFocus(app.FocusHistory)
			}
		}
		histFilter(win.Layout(), wsp.HistState(), wsOf(win, wsp), actHist.ToggleHistAgent, actHist.ToggleHistBranches, c)
		if histToggle(c, "all", iconLayers, i18n.T("所有仓库"), i18n.T("所有仓库：各仓库的提交按时间合并（否则只看当前仓库）"), win.Lay.HistAll) {
			actHist.SetHistAll(!win.Lay.HistAll)
		}
		wui.Box(c).Size(1, 16).Margin(0, 4).Background(line).Shrink(0)
		closeTip := app.Tip(i18n.T("关闭右栏"), "view.right")
		squareButton(c, iconClose, closeTip, closeTip, headToolSize, iconRow, false, func() { actApp.Exec("view.right") })
	})
}

// histTitle 是头部左边：仓库名（repoFont() 半粗）加灰色的分支图标和分支名；看工作树 / 标签时是它们；"所有仓库"是层叠图标和"全部仓库"。
// avail 是这一块上一帧的宽：仓库名写全以后分支名放不下 histSubMin（短的放不下全名）就不写，
// 免得只剩一个图标和"…"（标题栏的分支胶囊里有分支名；看工作树 / 标签时下面的胶囊里还写着）。
func histTitle(lay *workspace.Panels, hist *app.HistPanel, c *wui.Context, r *app.Repo, avail float32) {
	t := c.Theme()
	var nameW float32
	name := func(s string) {
		nameW, _ = c.MeasureText(0, wui.Span{Text: s, Size: repoFont(), Weight: 600})
		wui.Text(c, s).FontSize(repoFont()).FontWeight(600).SingleLine().Ellipsis("…").MinWidth(0).Shrink(1)
	}
	sub := func(ic *wui.SVG, s, tip string) {
		w, _ := c.MeasureText(0, wui.Span{Text: s, Size: sideSub})
		if avail-nameW-6-iconRow-6 < min(w, histSubMin) {
			return
		}
		wui.Icon(c, ic).FontSize(iconRow).TextColor(t.TextMuted).Shrink(0)
		wui.Text(c, s).FontSize(sideSub).TextColor(t.TextMuted).SingleLine().Ellipsis("…").MinWidth(0).Shrink(2).Tooltip(tip)
	}
	switch {
	case lay.HistAll && hist.LocalPath == "":
		wui.Icon(c, iconLayers).FontSize(iconRow).TextColor(t.TextMuted).Shrink(0)
		name(i18n.T("全部仓库"))
	case r == nil || hist.LocalPath != "":
		name(i18n.T("历史"))
	default:
		name(r.Name)
		switch h := app.HistOf(r); {
		case h.At.Kind == app.RefWorktree:
			sub(iconWorktree, i18n.Tf("%s（工作树）", h.At.Name), h.At.Path)
		case h.At.Kind == app.RefTag:
			sub(iconTag, i18n.Tf("%s（标签）", h.At.Name), "")
		case r.Loaded && r.Err == nil && !r.Plain:
			sub(iconBranch, r.Status.Branch, "")
		}
	}
}

// histToggle 是头部的一个图标开关（headToolSize 见方，开着灰底、图标字色）；读屏念"开 / 关"。返回点了。
func histToggle(c *wui.Context, key string, ic *wui.SVG, label, tip string, on bool) bool {
	v := on
	b := wui.ToggleBase(c.Key(key), &v).Size(headToolSize, headToolSize).Label(label)
	tooltip(c, b, tip)
	fg := toolStyle(c, b, on, false)
	b.Children(func() { wui.Icon(c, ic).FontSize(iconRow).TextColor(fg) })
	return b.Changed()
}

// histFilter 是头部的筛选按钮：点开一个菜单，勾"所有分支""只看 agent 写的"；开着哪个按钮都是灰底。
// 悬停提示一条一行说明两个筛选，开着的前面打 ✓。
func histFilter(lay *workspace.Panels, hist *app.HistPanel, ws *wsView, toggleHistAgent func(), toggleHistBranches func(), c *wui.Context) {
	tip := []string{i18n.T("筛选历史")}
	for _, f := range []struct {
		on  bool
		tip string
	}{
		{lay.HistBranches, i18n.T("所有分支：也列出其他本地分支、远程分支和标签上的提交（否则只当前分支）")},
		{hist.Agent, i18n.T("只看 agent 写的：正文里有编码 agent（Claude、Codex、Copilot、Gemini……）的 Co-Authored-By 的提交")},
	} {
		mark := "    "
		if f.on {
			mark = "✓ "
		}
		tip = append(tip, mark+f.tip)
	}
	on := lay.HistBranches || hist.Agent
	b := wui.Box(c.Key("filter")).Size(headToolSize, headToolSize).Label(i18n.T("筛选历史"))
	tooltip(c, b, strings.Join(tip, "\n"))
	fg := toolStyle(c, b, on, false)
	b.Children(func() { wui.Icon(c, iconFilter).FontSize(iconRow).TextColor(fg) })
	menuButton(ws, c, b, menuOwner{"histFilter", ""}, func(m menu) {
		if m.Item(i18n.T("所有分支")).Checked(lay.HistBranches).Chosen() {
			toggleHistBranches()
		}
		if m.Item(i18n.T("只看 agent 写的")).Checked(hist.Agent).Chosen() {
			toggleHistAgent()
		}
	})
}

// closeHistSearch 收起历史的搜索框；里面有字就清掉、按不筛重读。
func closeHistSearch(ws *wsView, clearHistQuery func()) {
	ws.histFind = false
	clearHistQuery()
}

// histSearchHistActs 是 histSearch 要历史模块做的事（app.HistMod 满足它）。
type histSearchHistActs interface {
	ClearHistQuery()
	HistQueryChanged()
	HistQueryErr() string
	ReloadHistories()
}

// histSearchAppActs 是 histSearch 要应用做的事（*app.App 满足它）。
type histSearchAppActs interface {
	HistQueryInput() *string
}

// histSearchWinActs 是 histSearch 要窗口模块做的事（app.WinMod 满足它）。
type histSearchWinActs interface {
	TakeFocus(to app.FocusTarget) bool
}

// histSearch 是头部下面展开的搜索框（点放大镜才有，有字时一直在）：Esc 收起，右边的 ? 是查询语法。
func histSearch(hist *app.HistPanel, ws *wsView, actHist histSearchHistActs, actApp histSearchAppActs, actWin histSearchWinActs, c *wui.Context) {
	if !ws.histFind && hist.Query == "" {
		return
	}
	wui.Row(c).Padding(6, 8, 2, 8).Gap(6).AlignItems(wui.Center).Shrink(0).Children(func() {
		f := wui.SearchField(c.Key("histq"), actApp.HistQueryInput()).Label(i18n.T("搜索提交")).Placeholder(i18n.T("提交信息、作者或哈希")).
			Tooltip(i18n.T("在历史里找提交信息或作者里有这些字的提交，或哈希以它开头的提交")).FontSize(sideSub).Grow(1).MinWidth(0).Bind(&ws.histField)
		if f.Changed() {
			actHist.HistQueryChanged()
		}
		if f.Submitted() {
			actHist.ReloadHistories()
		}
		wui.Icon(c, iconQuestion).FontSize(iconRow).TextColor(c.Theme().TextMuted).Shrink(0).Tooltip(histSyntaxTip())
	})
	ws.histField.OnShortcut(c, 0, wui.KeyEscape, func() { closeHistSearch(ws, actHist.ClearHistQuery) })
	if actWin.TakeFocus(app.FocusHistory) {
		ws.histField.Focus(c)
	}
	if msg := actHist.HistQueryErr(); msg != "" {
		wui.Text(c, msg).FontSize(11).TextColor(c.Theme().Danger).Padding(0, 10, 2, 10).Shrink(0).SingleLine().Ellipsis("…").Tooltip(msg)
	}
}

// histPills 是看工作树 / 标签 / 文件历史 / 比较时头部下面的胶囊（× 去掉）。
func histPills(clearCompare func(r *app.Repo), clearFileHistory func(r *app.Repo), clearRefHistory func(r *app.Repo), c *wui.Context, r *app.Repo) {
	if app.HistOf(r).Path == "" && app.HistOf(r).At.Kind == app.RefNone && app.HistOf(r).Compare == nil {
		return
	}
	wui.Row(c).Padding(6, 8, 2, 8).Gap(6).Shrink(0).Children(func() {
		switch h := app.HistOf(r); h.At.Kind {
		case app.RefWorktree:
			filterPill(c, iconWorktree, i18n.Tf("工作树：%s", h.At.Name), h.At.Path, i18n.T("回到这个仓库自己的历史"), func() { clearRefHistory(r) })
		case app.RefTag:
			filterPill(c, iconTag, i18n.Tf("标签：%s", h.At.Name), h.At.Name+"  "+git.Short(h.At.Ref), i18n.T("回到这个仓库自己的历史"), func() { clearRefHistory(r) })
		}
		if p := app.HistOf(r).Path; p != "" {
			filterPill(c, iconFile, i18n.Tf("文件历史：%s", p), p, i18n.T("不再只看这个文件"), func() { clearFileHistory(r) })
		}
		if cp := app.HistOf(r).Compare; cp != nil {
			text := i18n.Tf("比较：%s → %s", cp.From.Short, cp.To.Short)
			if !cp.Loading {
				text = i18n.Tn("比较：%s → %s · %d 个文件", cp.From.Short, cp.To.Short, len(cp.Files))
			}
			filterPill(c, iconDiff, text, compareTip(cp), i18n.T("不再比较这两个提交"), func() { clearCompare(r) })
		}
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

// compareTitle 是比较段的标题："比较 abc1234 → def5678（3 个文件，+12 −4）"。
func compareTitle(cp *app.Compare) string {
	from, to := cp.From.Short, cp.To.Short
	switch add, del := lineTotals(cp.Files); {
	case cp.Loading:
		return i18n.Tf("比较 %s → %s（读取中…）", from, to)
	case len(cp.Files) == 0:
		return i18n.Tf("比较 %s → %s（没有不同）", from, to)
	case add+del == 0:
		return i18n.Tn("比较 %s → %s（%d 个文件）", from, to, len(cp.Files))
	default:
		return i18n.Tn("比较 %s → %s（%d 个文件，+%d −%d）", from, to, len(cp.Files), add, del)
	}
}

// filterPill 是右栏历史筛选条下面的一个条件胶囊（文件历史、工作树）：图标、文字（悬停 tip），× 是 clear（读屏念 closeLabel）。
// 灰胶囊、正文色的字，× 次级色。
func filterPill(c *wui.Context, ic *wui.SVG, text, tip, closeLabel string, clear func()) {
	t := c.Theme()
	wui.Row(c).Gap(4).AlignItems(wui.Center).Padding(1, 2, 1, 8).Radius(999).Background(quietFill(t)).MinWidth(0).
		Shrink(1).Children(func() {
		wui.Icon(c, ic).FontSize(iconInline).TextColor(t.Text)
		wui.Text(c, text).FontSize(11).TextColor(t.Text).SingleLine().Ellipsis("…").MinWidth(0).Shrink(1).Tooltip(tip)
		b := wui.Box(c).Padding(2).Radius(999).Cursor(wui.CursorPointer).Label(closeLabel).Tooltip(closeLabel).Shrink(0)
		if b.Hovered() {
			b.Background(toolFill(t, 0.1))
		}
		b.Children(func() { wui.Icon(c, iconClose).FontSize(iconInline).TextColor(t.TextMuted) })
		if b.Clicked() {
			clear()
		}
	})
}

// historyAppActs 是 history（连同它传下去的函数）用到的 App 方法。
type historyAppActs interface {
	Fail(title string, err error)
	ListSel(l app.ListID, r *app.Repo) *int
	OpenNewBranch(r *app.Repo, from string)
	ShowToast(msg string)
	UseRepo(r *app.Repo)
}

// history 是右栏的"当前仓库"视图。
func history(win *app.Window, wsp *app.Workspace, actApp historyAppActs, actEd app.EdMod, actGit app.GitMod, actHist app.HistMod, actOps app.OpsMod, actWin app.WinMod, c *wui.Context, r *app.Repo) {
	t := c.Theme()
	h := app.HistOf(r)
	if r.Loaded {
		actHist.EnsureHistory(r)
	}
	switch {
	case h.Err != nil:
		message(c, iconAlert, i18n.T("读历史失败"), h.Err.Error(), t.Danger)
		return
	case !h.Loaded:
		wui.Spacer(c).Grow(1)
		return
	}
	rows, cp := app.HistRows(r), h.Compare // 列表在帧之间也可能调 Key：用这一帧的比较段，别读 h.Compare
	wsOf(win, wsp).histList.Key = func(i int) any {
		row := rows[i]
		switch {
		case row.CI == app.CompareRow && row.File < 0:
			return "compare"
		case row.CI == app.CompareRow:
			return "compare:" + cp.Files[row.File].Path
		case row.CI == app.LocalRow:
			return h.Local[row.File].T
		case row.CI == app.DayRow:
			return "day:" + h.Commits[row.File].Hash
		case row.CI < 0:
			return "uncommitted"
		case row.File < 0:
			return h.Commits[row.CI].Hash
		}
		return h.Commits[row.CI].Hash + ":" + h.FileAt(row.CI, row.File).Path
	}
	wsOf(win, wsp).histList.Label = func(i int) string {
		row := rows[i]
		switch {
		case row.CI == app.CompareRow && row.File < 0:
			return compareTitle(cp)
		case row.CI == app.CompareRow:
			return cp.Files[row.File].Path
		case row.CI == app.LocalRow:
			return app.LocalTitle(h.Local[row.File]) + " · " + app.LocalMeta(h.Local[row.File])
		case row.CI == app.DayRow:
			return groupLabel(h.Commits[row.File].Date, time.Now())
		case row.CI < 0:
			return i18n.T("未提交的改动")
		case row.File < 0:
			return h.Commits[row.CI].Subject
		}
		return h.FileAt(row.CI, row.File).Path
	}
	wsOf(win, wsp).histList.Header = func(i int) bool { return rows[i].CI == app.DayRow }
	wsOf(win, wsp).histList.Selected = actApp.ListSel(app.ListHistory, r)
	cmpDbl := false // 比较段的标题这一帧是双击的第二下：双击带来的 Submitted 不再切（第一下已经切过了）；回车不管指针在哪都切
	toggle := -1    // 这一帧点了哪个提交的标题（ci）：列表建完再展开 / 收起，别在建行时改行数
	dbl := false    // 这一帧双击了提交的标题：第一下已经切过，双击带来的 Submitted 不再切
	listReq(actWin.TakeListReq, c, app.ListHistory, &wsOf(win, wsp).histList, false)
	l := newListLook(win.Settings(), c, 0)
	var list wui.Element
	l.build(c, func() {
		list = wui.List(c, &wsOf(win, wsp).histList, len(rows)).Grow(1).MinHeight(0).PaddingX(6).PaddingY(2).
			Rows(func(row wui.ListRow) {
				switch hr := rows[row.Index]; {
				case hr.CI == app.CompareRow:
					l.row(row.Context, row.Selected(), row.ListFocused(), func() {
						cmpDbl = compareRow(win, wsp, actApp, actEd, actGit, actHist, actOps, row, r, cp, hr) == rowDouble || cmpDbl
					})
				case hr.CI == app.LocalRow:
					l.row(row.Context, row.Selected(), row.ListFocused(), func() { localHistRow(win.Settings(), wsOf(win, wsp), actHist, row, r, rows, row.Index) })
				case hr.CI == app.DayRow:
					histDayRow(actHist.HistDots, actHist.HistGraph, l, row, r, hr.File)
				case hr.CI < 0:
					l.row(row.Context, row.Selected(), row.ListFocused(), func() { uncommittedRow(win.Settings(), actHist.HistGraph, row, r) })
				case hr.File >= 0:
					histFileRow(win, wsp, actApp, actEd, actGit, actHist, actOps, l, row, r, h.FileAt(hr.CI, hr.File), histLeft(histGraphW(actHist.HistDots, actHist.HistGraph, r)), func() { histPass(actHist.HistDots, actHist.HistGraph, row.Context, r, hr.CI) })
				default:
					switch histCommitRow(win, wsp, actApp, actGit, actHist, actOps, l, row, r, hr.CI) {
					case rowClick:
						toggle = hr.CI
					case rowDouble:
						dbl = true
					}
				}
			})
	})
	if list.Changed() {
		actHist.OnHistSelected(r)
	}
	if toggle >= 0 {
		actHist.ToggleCommit(r, toggle)
	}
	if list.Submitted() {
		// 回车固定选中文件的 Diff 标签（Changed 可能刚展开了提交，行要重算）；比较段的标题展开 / 收起
		if rows := app.HistRows(r); h.Sel >= 0 && h.Sel < len(rows) {
			switch hr := rows[h.Sel]; {
			case hr.CI == app.CompareRow && hr.File < 0:
				if !cmpDbl {
					actHist.ToggleCompare(r)
				}
			case hr.CI == app.CompareRow:
				actEd.OpenDiff(r, h.Compare.Files[hr.File], true)
			case hr.CI == app.LocalRow:
				actHist.OpenLocalCompare(actHist.LocalAbs(r), h.Local[hr.File], true)
			case hr.CI == app.DayRow:
			case hr.CI >= 0 && hr.File < 0:
				if !dbl {
					actHist.ToggleCommit(r, hr.CI)
				}
			case hr.File >= 0:
				actEd.OpenDiff(r, h.FileAt(hr.CI, hr.File), true)
			}
		}
	}
	switch {
	case len(h.Commits) == 0 && actHist.HistFiltered(r):
		wui.Text(c, i18n.T("没有对得上的提交")).FontSize(11).TextColor(t.TextMuted).Padding(6, 14).Shrink(0)
	case len(h.Commits) == 0:
		wui.Text(c, i18n.T("还没有提交")).FontSize(11).TextColor(t.TextMuted).Padding(6, 14).Shrink(0)
	}
	if !h.Done {
		moreRow(c, len(h.Commits), h.Loading, "", func() { actHist.LoadHistory(r, false) })
	}
}

// moreRow 是列表底下的"已显示 N 条 · 再读 200 条"。
func moreRow(c *wui.Context, shown int, loading bool, tip string, more func()) {
	t := c.Theme()
	wui.Row(c).Padding(6, 10).Gap(8).AlignItems(wui.Center).Shrink(0).BorderWidth(1, 0, 0, 0).BorderColor(t.Border).Children(func() {
		wui.Textf(c, i18n.T("已显示 %d 条"), shown).FontSize(11).TextColor(t.TextMuted).Grow(1).Tooltip(tip)
		if linkButton(c, i18n.Tf("再读 %s 条", strconv.Itoa(git.LogPage)), "").Clicked() && !loading {
			more()
		}
	})
}

// histParts 建历史列表的一行：body 在选中的底里面（listLook.row），tail（展开的提交的详情）在下面、底的外面。
// 展开的提交像 VS Code 的源代码管理图那样平铺：没有卡片框，选中的底只在标题那行，详情和文件缩进到标题的位置。
// mygo 的列表把悬停（实心时还有选中）的底铺满整行，tail 铺一层面板的底色（和日期段头一样）盖住它：
// 指针停在展开的提交上时只有标题那行变灰，不会连详情一起成一大块。
// 收起时也套同样一层 Column：标题行在树里的位置开着收着都一样，mygo 才认它是同一个元素，
// 点开以后紧跟着的第二下还算双击（换了元素点击次数从 1 数起）。
func histParts(l *listLook, row wui.ListRow, body, tail func()) {
	c := row.Context
	sel := row.Selected()
	wui.Column(c).Shrink(0).Children(func() {
		l.row(c, sel, row.ListFocused(), body)
		if tail != nil {
			withTheme(c, l.real, func() {
				wui.Column(c).Shrink(0).Background(c.Theme().Background).Children(tail)
			})
		}
	})
}

// histGraphW 是这个仓库的历史左边图格的宽：画提交图按最宽的一行，画圆点一条泳道，都不画是 0。
func histGraphW(histDots func(r *app.Repo) bool, histGraph func(r *app.Repo) bool, r *app.Repo) float32 {
	switch {
	case histGraph(r):
		return graphWidth(app.HistOf(r).GraphW)
	case histDots(r):
		return graphWidth(1)
	}
	return 0
}

// histPass 是提交 ci 下面（卡片、文件行）左边的图格：这个提交连到下一个的线竖着穿过去。
func histPass(histDots func(r *app.Repo) bool, histGraph func(r *app.Repo) bool, c *wui.Context, r *app.Repo, ci int) {
	h := app.HistOf(r)
	switch w := histGraphW(histDots, histGraph, r); {
	case histGraph(r):
		dirty := [2]int{}
		dirty[0], dirty[1] = dirtyLine(r)
		passGraph(c, h, ci, dirty, false, w)
	case histDots(r):
		_, down := h.DotLinks(ci)
		dotPass(c, down, w, false)
	}
}

// dayLabel 是日期段头的字："今天""昨天""11 月 3 日"，不是今年的带年份。
func dayLabel(d, now time.Time) string {
	d, now = d.Local(), now.Local()
	switch {
	case app.SameDay(d, now):
		return i18n.T("今天")
	case app.SameDay(d, now.AddDate(0, 0, -1)):
		return i18n.T("昨天")
	case d.Year() == now.Year():
		return i18n.Tf("%d 月 %d 日", int(d.Month()), d.Day())
	}
	return i18n.Tf("%d 年 %d 月 %d 日", d.Year(), int(d.Month()), d.Day())
}

// dayHead 是日期段头（高 26，11.5 半粗灰字）：列表的 Header，滚动时钉在顶上，所以有底色；
// graph 画左边的图格（线穿过去），可以为 nil。
func dayHead(c *wui.Context, text string, left float32, graph func()) {
	t := c.Theme()
	wui.Row(c).Height(histDayH).AlignItems(wui.Stretch).Shrink(0).Background(t.Background).Children(func() {
		if graph != nil {
			graph()
		}
		wui.Row(c).Padding(4, 8, 0, left).AlignItems(wui.Center).Grow(1).MinWidth(0).Children(func() {
			wui.Text(c, text).FontSize(11.5).FontWeight(600).TextColor(t.TextMuted).SingleLine()
		})
	})
}

// histLeft 是"当前仓库"视图里标题离图格多远（没有图格时离行左边多远）。
func histLeft(w float32) float32 {
	if w == 0 {
		return 10
	}
	return 4
}

// histDayRow 是"当前仓库"视图的日期段头，下面第一个提交是 ci；左边的图格接着上一行的线。
func histDayRow(histDots func(r *app.Repo) bool, histGraph func(r *app.Repo) bool, l *listLook, row wui.ListRow, r *app.Repo, ci int) {
	c := row.Context
	h := app.HistOf(r)
	w := histGraphW(histDots, histGraph, r)
	withTheme(c, l.real, func() {
		dayHead(c, groupLabel(h.Commits[ci].Date, time.Now()), histLeft(w), func() {
			switch {
			case histGraph(r):
				var dirty [2]int
				dirty[0], dirty[1] = dirtyLine(r)
				headGraph(c, h, ci, dirty, w)
			case histDots(r):
				up, _ := h.DotLinks(ci)
				dotPass(c, up, w, false)
			}
		})
	})
}

// rowClickKind 说提交那一行的标题这一帧被点了一下（rowClick：展开 / 收起它）还是双击了
// （rowDouble：第一下已经切过，双击的第二下和它带来的 Submitted 不再切）。
type rowClickKind int

const (
	rowNone rowClickKind = iota
	rowClick
	rowDouble
)

// titleClick 看提交标题那一行这一帧的点击：RowClicked 不算方向键和 ⇧ / ⌘ 点，点到已经选着的行也算；
// 点在下面的详情上不算（选字、按钮）。双击的第一下报成 RowClicked（已经切过），第二下报成 RowDoubleClicked
// （不再切）——要标题行开着收着是同一个元素（histParts），不然第二下从 1 数起，双击成了开了又收。
func titleClick(el wui.Element) rowClickKind {
	switch {
	case el.RowDoubleClicked():
		return rowDouble
	case el.RowClicked():
		return rowClick
	}
	return rowNone
}

// histCommitRowAppActs 是 histCommitRow（连同它传下去的函数）用到的 App 方法。
type histCommitRowAppActs interface {
	OpenNewBranch(r *app.Repo, from string)
	ShowToast(msg string)
	UseRepo(r *app.Repo)
}

// histCommitRow 是"当前仓库"视图的一个提交：一行 30 高；展开着标题读全，详情和文件跟在下面。返回标题这一帧的点击。
func histCommitRow(win *app.Window, wsp *app.Workspace, actApp histCommitRowAppActs, actGit app.GitMod, actHist app.HistMod, actOps app.OpsMod, l *listLook, row wui.ListRow, r *app.Repo, ci int) (click rowClickKind) {
	c := row.Context
	h := app.HistOf(r)
	cm := h.Commits[ci]
	g, dots := actHist.HistGraph(r), actHist.HistDots(r)
	w := histGraphW(actHist.HistDots, actHist.HistGraph, r)
	var dirty [2]int
	lane := -1
	if g {
		dirty[0], dirty[1] = dirtyLine(r)
		lane = h.Graph[ci].Lane
	}
	head, _ := histHead(r)
	left := histLeft(w)
	open := h.Exp.Open[cm.Hash]
	var tail func()
	if open {
		tail = func() {
			wui.Row(c).AlignItems(wui.Stretch).Shrink(0).Children(func() {
				histPass(actHist.HistDots, actHist.HistGraph, c, r, ci)
				commitCard(win, wsp, actApp, actGit, actHist, actOps, c, r, cm, left, false, lane)
			})
		}
	}
	histParts(l, row, func() {
		sel := onAccent(win.Settings(), row.Selected())
		el := commitRowBox(c, open)
		ctxMenuRow(wsOf(win, wsp), c, row, el, menuOwner{"commit", r.Root + "\x00" + cm.Hash}, func(m menu) { commitMenu(win, actApp, actGit, actHist, actOps, m, r, cm) })
		click = titleClick(el)
		hover := el.Hovered()
		el.Children(func() {
			switch {
			case g:
				commitGraph(c, h, ci, head, dirty, sel)
			case dots:
				up, down := h.DotLinks(ci)
				dotGraph(c, cm, head, up, down, w, sel)
			}
			if open {
				commitTitle(c, cm, left)
				return
			}
			commitLine(wsp.Repos, c, r, cm, commitLook{sel: sel, hover: hover, left: left, lane: lane, tight: histTight(win.Layout()), minSubject: win.Lay.RightW * histSubjectMin,
				unpushed: actHist.Unpushed(r, cm.Hash)})
		})
	}, tail)
	return click
}

// commitRowBox 是提交那一行的外框：展开着标题可能折行，高度跟着字。
func commitRowBox(c *wui.Context, open bool) wui.Element {
	el := wui.Row(c).AlignItems(wui.Stretch)
	if open {
		return el.MinHeight(histRowH())
	}
	return el.Height(histRowH())
}

// commitTitle 是展开的提交的标题：读全（会折行），半粗，和收起时的标题在一个位置（left 同 commitLook）。
// 上下留的是收起时一行字在 histRowH 里居中留的那么多：点开时第一行字不上下挪，只多出下面几行。
// 在选中的行里建，字色跟着行（实心的选中是强调色上的字）。
func commitTitle(c *wui.Context, cm git.Commit, left float32) {
	_, lh := c.MeasureText(0, wui.Span{Text: "Ag", Size: 13, Weight: 600})
	pad := max(0, (histRowH()-lh)/2)
	wui.Column(c).Padding(pad, 8, pad, left).Grow(1).MinWidth(0).Children(func() {
		wui.Text(c, cm.Subject).FontSize(13).FontWeight(600).MinWidth(0)
	})
}

// commitLook 是 commitLine 怎么画一行提交。
type commitLook struct {
	sel, hover bool
	all        bool    // 所有仓库：左边仓库圆点
	repoName   bool    // 所有仓库：右边写仓库名（和上一行不是一个仓库时）
	left       float32 // 标题离行左边 / 图格多远
	lane       int     // 提交图里的泳道，没有提交图是 -1
	tight      bool    // 右栏窄（histTight）：时间只写星期几、分支胶囊收紧
	minSubject float32 // 标题至少这么宽，挤的时候先缩分支胶囊
	unpushed   bool    // 还没推送（HistMod.Unpushed）：右边画没推送的箭头
}

// commitLine 是收起的提交那一行：（所有仓库时仓库圆点）标题（合并提交次要色），右边依次是分支 / 标签、
// 没推送的箭头、（所有仓库时仓库名）、时间（悬停时换成短哈希）。agent 写在展开的卡片里。
// 标题有 minSubject 的最小宽：放不下时先截分支胶囊的名字，不让一个长分支名把标题挤成"docs: 同步…"。
func commitLine(repos []*app.Repo, c *wui.Context, r *app.Repo, cm git.Commit, k commitLook) {
	t := c.Theme()
	muted := t.TextMuted
	if k.sel {
		muted = t.AccentText.Alpha(0.75)
	}
	wui.Row(c).Padding(0, 8, 0, k.left).Gap(6).AlignItems(wui.Center).Grow(1).MinWidth(0).Children(func() {
		if k.all {
			repoDot(repos, c, r, k.sel)
		}
		s := wui.Text(c, cm.Subject).FontSize(13).SingleLine().Ellipsis("…").Grow(1).MinWidth(k.minSubject)
		if len(cm.Parents) > 1 {
			s.TextColor(muted)
		}
		refChips(c, r, cm, k.lane, k.sel, k.tight, muted)
		if k.unpushed {
			col := t.Warning
			if k.sel {
				col = muted
			}
			unpushedMark(c, col)
		}
		if k.repoName {
			repoChip(repos, c, r, k.sel)
		}
		wui.Row(c).MinWidth(48).Justify(wui.End).Shrink(0).Children(func() {
			if k.hover {
				wui.Text(c, cm.Short).Font(mono()).FontSize(11).TextColor(muted).SingleLine()
				return
			}
			wui.Text(c, rowWhen(cm.Date, k.tight)).FontSize(11.5).TextColor(muted).SingleLine().
				Tooltip(cm.Date.Local().Format("2006-01-02 15:04"))
		})
	})
}

// unpushedMark 是没推送的箭头。
func unpushedMark(c *wui.Context, col wui.Color) {
	wui.Icon(c, iconArrowUp).FontSize(iconInline).TextColor(col).Shrink(0).Label(i18n.T("未推送")).Tooltip(i18n.T("还没推送到任何远程分支"))
}

// remoteBranch 是远程分支 ref（origin/main 这种，按已有的远程认）的分支名；不是远程分支为 false。
func remoteBranch(r *app.Repo, ref string) (string, bool) {
	for _, x := range r.Extra.Remotes {
		if name, ok := strings.CutPrefix(ref, x.Name+"/"); ok {
			return name, true
		}
	}
	return "", false
}

// commitRef 是提交上的一个分支 / 标签标记；twin 是折进这个本地分支的同名远程分支（几个时一行一个）。
type commitRef struct{ name, twin string }

// tip 是这个标记的悬停提示。
func (x commitRef) tip() string {
	if x.twin == "" {
		return x.name
	}
	return x.name + "\n" + x.twin
}

// foldRefs 把和本地分支同名的远程分支折进本地分支：main 和 origin/main 在同一个提交上只占一个胶囊。
func foldRefs(r *app.Repo, refs []string) []commitRef {
	out := make([]commitRef, 0, len(refs))
	twins := map[string][]string{}
	for _, ref := range refs {
		if name, ok := remoteBranch(r, ref); ok && slices.Contains(refs, name) {
			twins[name] = append(twins[name], ref)
			continue
		}
		out = append(out, commitRef{name: ref})
	}
	for i := range out {
		out[i].twin = strings.Join(twins[out[i].name], "\n")
	}
	return out
}

// refChips 是提交的分支 / 标签标记：最多两个，多的写 +N、名字在悬停提示里；tight 见 refChip。
func refChips(c *wui.Context, r *app.Repo, cm git.Commit, lane int, onAccent, tight bool, muted wui.Color) {
	refs := foldRefs(r, cm.Refs)
	for i, ref := range refs {
		if i >= 2 {
			var rest []string
			for _, x := range refs[2:] {
				rest = append(rest, x.tip())
			}
			wui.Textf(c, "+%d", len(refs)-2).FontSize(10.5).TextColor(muted).Shrink(0).Tooltip(strings.Join(rest, "\n"))
			break
		}
		refChip(c, r, ref, lane, onAccent, tight)
	}
}

// refChip 是一个分支 / 标签标记：本地分支是灰底胶囊（分支图标加名字），当前分支（HEAD）强调色字配强调色 12% 的底，
// 同名的远程分支在同一个提交上时名字后面一朵云；远程分支只一个云朵图标（名字在悬停提示里）；标签是标签图标加名字。
// lane > 0（提交图里不在主线上）时胶囊的底和图标用泳道的颜色，一眼对得上是哪条线。
// tight（右栏窄）时分支只写最后一段（codex/achievement → achievement）、名字最宽 histChipTight，全名在悬停提示里。
func refChip(c *wui.Context, r *app.Repo, ref commitRef, lane int, onAccent, tight bool) {
	t := c.Theme()
	if _, ok := remoteBranch(r, ref.name); ok {
		col := t.TextMuted
		if onAccent {
			col = t.AccentText
		}
		wui.Icon(c, iconCloud).FontSize(iconInline).TextColor(col).Shrink(0).Tooltip(ref.name)
		return
	}
	name := ref.name
	bg, fg, ic := quietFill(t), t.TextMuted, iconBranch
	switch {
	case strings.HasPrefix(name, "tag: "):
		name, ic = strings.TrimPrefix(name, "tag: "), iconTag
	case app.HistOf(r).At.Kind == app.RefNone && name == r.Status.Branch:
		bg, fg = t.Accent.Alpha(0.12), t.Accent
	}
	maxW := float32(histChipMax)
	if tight {
		maxW = histChipTight
		if ic == iconBranch {
			name = path.Base(name)
		}
	}
	icCol := fg
	switch {
	case onAccent:
		bg, fg, icCol = t.AccentText.Alpha(0.22), t.AccentText, t.AccentText
	case lane > 0:
		icCol = laneColor(t, lane, false)
		bg = icCol.Alpha(0.16)
	}
	wui.Row(c).Gap(3).AlignItems(wui.Center).Padding(1, 6).Radius(999).Background(bg).Shrink(1).MinWidth(0).ClipX().Tooltip(ref.tip()).Children(func() {
		wui.Icon(c, ic).FontSize(iconInline).TextColor(icCol)
		wui.Text(c, name).FontSize(10.5).FontWeight(500).TextColor(fg).SingleLine().Ellipsis("…").MinWidth(0).MaxWidth(maxW)
		if ref.twin != "" {
			wui.Icon(c, iconCloud).FontSize(iconInline).TextColor(fg).Shrink(0)
		}
	})
}

// commitCardAppActs 是 commitCard（连同它传下去的函数）用到的 App 方法。
type commitCardAppActs interface {
	OpenNewBranch(r *app.Repo, from string)
	ShowToast(msg string)
	UseRepo(r *app.Repo)
}

// commitCard 是展开的提交标题下面的详情（left 同 commitTitle，lane 同 commitLook）：一行作者 / agent / 时间
// 和分支、正文、一行短哈希（点了复制完整哈希）/ 文件数 / 增删行和按钮；没有框和底色，和标题左对齐，
// 下面接着是文件行（histFileRow）。all 是"所有仓库"视图：信息行开头写仓库名。
func commitCard(win *app.Window, wsp *app.Workspace, actApp commitCardAppActs, actGit app.GitMod, actHist app.HistMod, actOps app.OpsMod, c *wui.Context, r *app.Repo, cm git.Commit, left float32, all bool, lane int) {
	t := c.Theme()
	h := app.HistOf(r)
	muted := t.TextMuted
	fs, read := h.FilesOf(cm.Hash)
	since, loading := h.LoadingOf(cm.Hash)
	files := read && len(fs) > 0
	el := wui.Column(c).Grow(1).MinWidth(0).Gap(6).Padding(0, 8, 8, left)
	if files {
		el.Padding(0, 8, 2, left)
	}
	el.Children(func() {
		commitMeta(c, r, cm, all, lane, actHist.Unpushed(r, cm.Hash))
		commitBody(win.Layout(), actHist.ToggleCommitBody, c, r, cm)
		wui.Row(c).Gap(6).AlignItems(wui.Center).MinWidth(0).Children(func() {
			hash := wui.Row(c).AlignItems(wui.Center).Padding(2, 0).Shrink(0).
				Cursor(wui.CursorPointer).Label(i18n.T("复制提交哈希")).Tooltip(i18n.T("复制提交哈希") + "\n" + cm.Hash)
			hash.Children(func() { wui.Text(c, cm.Short).Font(mono()).FontSize(11).TextColor(muted).SingleLine() })
			if hash.Clicked() {
				win.Proc.CopyText(cm.Hash)
				actApp.ShowToast(i18n.T("已复制提交哈希"))
			}
			if files {
				add, del := lineTotals(fs)
				wui.Text(c, i18n.Tn("%d 个文件", len(fs))).FontSize(11).TextColor(muted).Shrink(0)
				if add > 0 {
					wui.Textf(c, "+%d", add).FontSize(11).TextColor(t.Success).Shrink(0)
				}
				if del > 0 {
					wui.Textf(c, "−%d", del).FontSize(11).TextColor(t.Danger).Shrink(0)
				}
			}
			wui.Spacer(c).Grow(1)
			wui.Row(c).AlignItems(wui.Center).Shrink(0).Children(func() {
				if win.Lay.RightW >= histNarrow { // 窄了放不下，它们都在"更多"里
					headCm, ok := histHeadCommit(r)
					same := ok && headCm.Hash == cm.Hash
					squareButton(c, iconDiff, i18n.T("和 HEAD 比较"), i18n.T("和 HEAD 比较：在历史上面一段列出这个提交到 HEAD 改了的文件"),
						midToolSize, iconRow, !ok || same, func() { actHist.CompareCommits(r, cm, headCm) })
					w := actGit.WebOf(r)
					web := i18n.T("在网页打开")
					if w.OK() {
						web = i18n.Tf("在 %s 打开", w.Site())
					}
					squareButton(c, iconExternal, web, web, midToolSize, iconRow, !w.OK() || !actHist.Pushed(r, cm.Hash), func() { actGit.OpenWeb(w.Commit(cm.Hash)) })
				}
				more := squareButton(c, iconMore, i18n.T("更多"), i18n.T("更多：完整哈希、邮箱、时间、父提交和提交的操作"), midToolSize, iconRow, false, func() {})
				menuButton(wsOf(win, wsp), c, more, menuOwner{"commitMore", r.Root + "\x00" + cm.Hash}, func(m menu) { commitMoreMenu(win, actApp, actGit, actHist, actOps, m, r, cm) })
			})
		})
		switch {
		case loading && time.Since(since) < filesWait:
			c.AnimationFrame() // 一般几十毫秒就读完：先不写"读取文件…"，免得一闪
		case loading:
			wui.Text(c, i18n.T("读取文件…")).FontSize(11).TextColor(muted)
		case read && len(fs) == 0:
			wui.Text(c, i18n.T("没有改动文件")).FontSize(11).TextColor(muted)
		}
	})
}

// commitMeta 是卡片的信息行："作者 · agent · 今天 08:32"（悬停是邮箱、agent 和完整时间），右边是分支 / 标签和没推送的箭头。
func commitMeta(c *wui.Context, r *app.Repo, cm git.Commit, all bool, lane int, unpushed bool) {
	t := c.Theme()
	muted := t.TextMuted
	var meta, tip []string
	if all {
		meta = append(meta, r.Name)
	}
	meta = append(meta, cm.Author)
	if cm.Email != "" {
		tip = append(tip, cm.Email)
	}
	if cm.Agent != "" {
		meta = append(meta, cm.Agent)
		tip = append(tip, cm.Agent+" · Co-Authored-By")
	}
	d := cm.Date.Local()
	meta = append(meta, dayLabel(cm.Date, time.Now())+" "+d.Format("15:04"))
	tip = append(tip, d.Format("2006-01-02 15:04"))
	wui.Row(c).Gap(6).AlignItems(wui.Center).MinWidth(0).Children(func() {
		wui.Text(c, strings.Join(meta, " · ")).FontSize(11.5).TextColor(muted).SingleLine().Ellipsis("…").MinWidth(0).Shrink(1).
			Tooltip(strings.Join(tip, "\n"))
		wui.Spacer(c).Grow(1)
		wui.Row(c).Gap(4).AlignItems(wui.Center).Shrink(0).MaxWidth(150).Children(func() {
			refChips(c, r, cm, lane, false, false, muted)
			if unpushed {
				unpushedMark(c, t.Warning)
			}
		})
	})
}

// bodyItems 把提交正文拆成一条条：一个"- "/"* "开头的列表项或一段是一条，折行的接回去；末尾的
// Co-Authored-By、Signed-off-by 不要（信息行写了 agent）。
func bodyItems(body string) []string {
	ls := strings.Split(strings.TrimSpace(body), "\n")
	for len(ls) > 0 {
		l := strings.ToLower(strings.TrimSpace(ls[len(ls)-1]))
		if l != "" && !strings.HasPrefix(l, "co-authored-by:") && !strings.HasPrefix(l, "signed-off-by:") {
			break
		}
		ls = ls[:len(ls)-1]
	}
	var items []string
	gap := true
	for _, l := range ls {
		l = strings.TrimSpace(l)
		switch {
		case l == "":
			gap = true
			continue
		case gap, strings.HasPrefix(l, "- "), strings.HasPrefix(l, "* "):
			items = append(items, l)
		default:
			items[len(items)-1] += " " + l
		}
		gap = false
	}
	return items
}

// bodyFits 是 items 收起时放不放得下：最多三条，一条时三行，别的一条一行。列表里量不了字，按字宽估：
// 一个汉字算 1，ASCII 算 0.55，右栏宽减去图格和卡片的边是能放的字数。
func bodyFits(items []string, rightW float32) bool {
	if len(items) > 3 {
		return false
	}
	room := (rightW - 70) / 12.5
	if len(items) == 1 {
		room *= 3
	}
	for _, it := range items {
		var w float32
		for _, ch := range it {
			if ch < 0x80 {
				w += 0.55
			} else {
				w++
			}
		}
		if w > room {
			return false
		}
	}
	return true
}

// commitBody 是卡片里的正文：列表项是悬挂缩进的小圆点。收起时最多三条，放不下有"展开全文"。
func commitBody(lay *workspace.Panels, toggleCommitBody func(r *app.Repo, cm git.Commit), c *wui.Context, r *app.Repo, cm git.Commit) {
	items := bodyItems(cm.Body)
	if len(items) == 0 {
		return
	}
	t := c.Theme()
	muted := t.TextMuted
	open := app.HistOf(r).Exp.BodyOpen == cm.Hash
	fits := bodyFits(items, lay.RightW)
	shown, lines := items, 1
	if !open {
		shown = items[:min(len(items), 3)]
		if len(items) == 1 {
			lines = 3
		}
	}
	wui.Column(c).Gap(3).MinWidth(0).Children(func() {
		for _, it := range shown {
			wui.Row(c).Gap(6).AlignItems(wui.Start).MinWidth(0).Children(func() {
				text := it
				if strings.HasPrefix(it, "- ") || strings.HasPrefix(it, "* ") {
					text = it[2:]
					wui.Box(c).Width(3).Height(3).Margin(7, 0, 0, 1).Radius(2).Background(muted.Alpha(0.7)).Shrink(0)
				}
				b := wui.Text(c, text).FontSize(bodyFont).TextColor(muted).Grow(1).MinWidth(0)
				if !open {
					b.MaxLines(lines).Ellipsis("…")
				}
			})
		}
	})
	if fits {
		return
	}
	s := i18n.T("展开全文")
	if open {
		s = i18n.T("收起")
	}
	b := wui.ButtonBase(c).Label(s).AlignSelf(wui.Start).Shrink(0)
	b.Children(func() { wui.Text(c, s).FontSize(11.5).FontWeight(500).TextColor(t.Accent).SingleLine() })
	if b.Clicked() {
		toggleCommitBody(r, cm)
	}
}

// histHeadCommit 是读到的历史里 HEAD 那个提交（看工作树 / 标签时是它们的），没读到为 false。
func histHeadCommit(r *app.Repo) (git.Commit, bool) {
	head, _ := histHead(r)
	if i := app.HistOf(r).HeadIndex(head); i >= 0 {
		return app.HistOf(r).Commits[i], true
	}
	return git.Commit{}, false
}

// commitMoreMenuAppActs 是 commitMoreMenu（连同它传下去的函数）用到的 App 方法。
type commitMoreMenuAppActs interface {
	OpenNewBranch(r *app.Repo, from string)
	ShowToast(msg string)
	UseRepo(r *app.Repo)
}

// commitMoreMenu 是卡片上"更多"的菜单：完整哈希、作者和邮箱、精确时间、父提交（点了复制），然后是提交的右键菜单。
func commitMoreMenu(win *app.Window, actApp commitMoreMenuAppActs, actGit app.GitMod, actHist app.HistMod, actOps app.OpsMod, m menu, r *app.Repo, cm git.Commit) {
	copyItem := func(label, text string) {
		if m.Item(label).Chosen() {
			win.Proc.CopyText(text)
			actApp.ShowToast(i18n.T("已复制"))
		}
	}
	copyItem(cm.Hash, cm.Hash)
	who := cm.Author
	if cm.Email != "" {
		who += " <" + cm.Email + ">"
	}
	copyItem(who, who)
	date := cm.Date.Local().Format("2006-01-02 15:04:05 -0700")
	copyItem(date, date)
	if len(cm.Parents) > 0 {
		ps := make([]string, len(cm.Parents))
		for i, p := range cm.Parents {
			ps[i] = git.Short(p)
		}
		copyItem(i18n.Tf("父提交 %s", strings.Join(ps, " ")), strings.Join(cm.Parents, " "))
	}
	m.Separator()
	headCm, ok := histHeadCommit(r)
	if m.Item(i18n.T("和 HEAD 比较")).Disabled(!ok || headCm.Hash == cm.Hash).Chosen() {
		actHist.CompareCommits(r, cm, headCm)
	}
	commitMenu(win, actApp, actGit, actHist, actOps, m, r, cm)
}

// histFileLabel 是历史里的一个文件：commitFileLabel 的小一号，行数不加粗，让文件名先被看到。
// 状态字母只写不是 M 的（A / D / R……）：提交里的文件大多是改的，+/− 已经说了，省下一列给路径。
func histFileLabel(set *workspace.Settings, c *wui.Context, ch git.Change, sel bool, muted wui.Color) {
	changeLabel(set, c, ch, sel, muted, 12.5)
	lineCounts(c, ch, sel, muted, 400)
	if ch.Code != 'M' {
		codeLetter(c, c.Theme(), ch.Code, sel)
	}
}

// histFileRowAppActs 是 histFileRow（连同它传下去的函数）用到的 App 方法。
type histFileRowAppActs interface {
	Fail(title string, err error)
}

// histFileRow 是展开的提交改的一个文件，一行高 24：文件图标、文件名、灰色的目录、+/− 计数。图标和标题左对齐
// （left 同 commitCard），像 VS Code 的源代码管理图里提交下面的文件。graph 画左边的图格。
// 选中的底和列表的悬停一样铺满整行（连图格），不是从图格右边起：两种底叠在相邻两行上时左边对得齐。
func histFileRow(win *app.Window, wsp *app.Workspace, actApp histFileRowAppActs, actEd app.EdMod, actGit app.GitMod, actHist app.HistMod, actOps app.OpsMod, l *listLook, row wui.ListRow, r *app.Repo, ch git.Change, left float32, graph func()) {
	c := row.Context
	l.row(c, row.Selected(), row.ListFocused(), func() {
		sel := onAccent(win.Settings(), row.Selected())
		muted := c.Theme().TextMuted
		if sel {
			muted = c.Theme().AccentText.Alpha(0.75)
		}
		el := wui.Row(c).Height(histFileH).AlignItems(wui.Stretch).Shrink(0)
		ctxMenuRow(wsOf(win, wsp), c, row, el, menuOwner{"change", r.Root + "\x00" + ch.Path}, func(m menu) { changeMenu(win, actApp, actEd, actGit, actHist, actOps, m, r, ch) })
		if el.RowDoubleClicked() {
			actEd.OpenDiff(r, ch, true)
		}
		el.Children(func() {
			graph()
			wui.Row(c).Grow(1).MinWidth(0).Padding(0, 8, 0, left).Gap(8).AlignItems(wui.Center).Children(func() {
				histFileLabel(win.Settings(), c, ch, sel, muted)
			})
		})
	})
}

// uncommittedRow 是历史列表的第一行：工作区里还没提交的改动，字加改动数；有提交图时左边是虚线圈，连到 HEAD。
// 工作区干净时没有这一行，看工作树 / 标签时还在（圈是空的）。
func uncommittedRow(set *workspace.Settings, histGraph func(r *app.Repo) bool, row wui.ListRow, r *app.Repo) {
	c := row.Context
	t := c.Theme()
	sel := onAccent(set, row.Selected())
	g := histGraph(r)
	el := wui.Row(c).Height(histRowH()).Tooltip(app.Tip(i18n.T("未提交的改动：在侧栏的 Git 栏里看"), "view.git"))
	body := func() {
		_, n := histHead(r)
		ref := app.HistOf(r).At.Kind != app.RefNone
		wui.Text(c, i18n.T("未提交的改动")).FontSize(13).SingleLine().Shrink(0)
		switch {
		case !r.Loaded || n < 0:
		case n > 0:
			pill(c, strconv.Itoa(n), t.Warning, sel)
		default:
			wui.Icon(c, iconCheck).FontSize(iconInline).TextColor(t.TextMuted).Tooltip(i18n.T("工作区干净"))
		}
		wui.Spacer(c).Grow(1)
		if s := app.UpDown(r.Status); s != "" && !ref {
			muted := t.TextMuted
			if sel {
				muted = t.AccentText.Alpha(0.75)
			}
			wui.Text(c, s).FontSize(11).TextColor(muted).SingleLine().Shrink(0).Tooltip(i18n.T("领先 / 落后上游的提交数"))
		}
	}
	if g {
		var dirty [2]int
		dirty[0], dirty[1] = dirtyLine(r)
		el.AlignItems(wui.Stretch).Children(func() {
			uncommittedGraph(c, r, dirty, sel)
			wui.Row(c).Padding(0, 8, 0, 4).Gap(6).AlignItems(wui.Center).Grow(1).MinWidth(0).Children(body)
		})
		return
	}
	el.Padding(0, 8, 0, 10).Gap(6).AlignItems(wui.Center).Children(body)
}

// repoColor 是仓库的颜色（文件树、Git 栏的仓库行、"所有仓库"的历史、终端标签、起始页上的圆点和胶囊）：按仓库在工作区里的顺序
// 在灰蓝、灰绿、灰沙、灰紫、灰玫、灰青六个之间轮换。
func repoColor(repos []*app.Repo, t *wui.Theme, r *app.Repo) wui.Color {
	light := [...]string{"#6f86a0", "#7fa393", "#b79a73", "#9286a8", "#a7808f", "#6f9aa0"}
	dark := [...]string{"#8fa4bc", "#86b09d", "#c9ab82", "#a79cc0", "#c59aab", "#86b3b8"}
	i := max(0, slices.Index(repos, r)) % len(light)
	if t.Dark {
		return wui.Hex(dark[i])
	}
	return wui.Hex(light[i])
}

// repoDot 是"所有仓库"视图每行左边 7 px 的仓库圆点（悬停是仓库的路径）。
func repoDot(repos []*app.Repo, c *wui.Context, r *app.Repo, onAccent bool) {
	t := c.Theme()
	col := repoColor(repos, t, r)
	if onAccent {
		col = t.AccentText
	}
	wui.Box(c).Size(histDotD, histDotD).Radius(histDotD / 2).Background(col).Shrink(0).Tooltip(r.Name + "\n" + r.Root)
}

// allTitleLeft 是"所有仓库"视图里标题离行左边多远（左 padding 8、圆点、间距 6）：卡片和它对齐。
const allTitleLeft = 8 + histDotD + 6

// allHistoryAppActs 是 allHistory（连同它传下去的函数）用到的 App 方法。
type allHistoryAppActs interface {
	AfterFrame(fn func())
	Fail(title string, err error)
	ListSel(l app.ListID, r *app.Repo) *int
	OpenNewBranch(r *app.Repo, from string)
	ShowToast(msg string)
	UseRepo(r *app.Repo)
}

// allHistory 是右栏的"所有仓库"视图。没有提交图；每行左边一个仓库圆点。
func allHistory(win *app.Window, wsp *app.Workspace, actApp allHistoryAppActs, actEd app.EdMod, actGit app.GitMod, actHist app.HistMod, actOps app.OpsMod, actRepos app.ReposMod, actSearch app.SearchMod, actTerm app.TermMod, actTree app.TreeMod, actWt app.WtMod, c *wui.Context) {
	t := c.Theme()
	actHist.EnsureAllHistory()
	rows := actHist.AllHistRows()
	shown := app.AllHistShown(rows)
	if len(rows) == 0 {
		filtered := strings.TrimSpace(wsp.Hist.Query) != "" || wsp.Hist.Agent
		switch {
		case actHist.AllHistLoading() || wsp.AnyLoading():
			wui.Spacer(c).Grow(1)
		case filtered && !actHist.AllHistDone(): // 读到的几页里没有对得上的（只看 agent 的是读完一页再筛），后面还有：给"再读"
			wui.Text(c, i18n.T("没有对得上的提交")).FontSize(11).TextColor(t.TextMuted).Padding(6, 14).Shrink(0)
			wui.Spacer(c).Grow(1)
			moreRow(c, 0, false, i18n.T("每个仓库各读一页再按时间合并；有仓库那一页读完了，后面的等再读一页才排得准"), actHist.LoadMoreAllHistory)
		case filtered:
			message(c, iconHistory, i18n.T("没有对得上的提交"), "", t.TextMuted)
		default:
			message(c, iconHistory, i18n.T("还没有提交"), "", t.TextMuted)
		}
		return
	}
	wsOf(win, wsp).allHist.Key = func(i int) any { return rows[i].Key() }
	wsOf(win, wsp).allHist.Header = func(i int) bool { return rows[i].Kind == app.AllHeader || rows[i].Kind == app.AllDay }
	wsOf(win, wsp).allHist.Label = func(i int) string {
		row := rows[i]
		switch row.Kind {
		case app.AllDirty:
			return i18n.Tf("%s 未提交的改动", row.Repo.Name)
		case app.AllCommit:
			return row.Repo.Name + " " + row.Commit().Subject
		case app.AllFile:
			return app.HistOf(row.Repo).FileAt(row.CI, row.File).Path
		case app.AllDay:
			return groupLabel(row.Commit().Date, time.Now())
		}
		return row.Title
	}
	wsOf(win, wsp).allHist.Selected = actApp.ListSel(app.ListAllHist, nil)
	l := newListLook(win.Settings(), c, 0)
	var list wui.Element
	toggle, dbl := -1, false // 同"当前仓库"视图：点了哪一行（rows 下标）的提交标题、有没有双击
	l.build(c, func() {
		list = wui.List(c, &wsOf(win, wsp).allHist, len(rows)).Grow(1).MinHeight(0).PaddingX(6).PaddingY(2).
			Rows(func(row wui.ListRow) {
				switch allHistRow(win, wsp, actApp, actEd, actGit, actHist, actOps, actRepos, actSearch, actTerm, actTree, actWt, l, row, rows) {
				case rowClick:
					toggle = row.Index
				case rowDouble:
					dbl = true
				}
			})
	})
	if list.Changed() {
		actHist.OnAllHistSelected()
	}
	if toggle >= 0 {
		actHist.ToggleAllCommit(rows[toggle])
	}
	if list.Submitted() {
		if rows := actHist.AllHistRows(); wsp.Hist.AllSel >= 0 && wsp.Hist.AllSel < len(rows) {
			switch row := rows[wsp.Hist.AllSel]; row.Kind {
			case app.AllFile:
				actEd.OpenDiff(row.Repo, app.HistOf(row.Repo).FileAt(row.CI, row.File), true)
			case app.AllCommit:
				if !dbl {
					actHist.ToggleAllCommit(row)
				}
			}
		}
	}
	if !actHist.AllHistDone() {
		moreRow(c, shown, actHist.AllHistLoading(), i18n.T("每个仓库各读一页再按时间合并；有仓库那一页读完了，后面的等再读一页才排得准"), actHist.LoadMoreAllHistory)
	}
}

// allHistRowAppActs 是 allHistRow（连同它传下去的函数）用到的 App 方法。
type allHistRowAppActs interface {
	AfterFrame(fn func())
	Fail(title string, err error)
	OpenNewBranch(r *app.Repo, from string)
	ShowToast(msg string)
	UseRepo(r *app.Repo)
}

// allHistRow 画"所有仓库"视图的一行（rows[row.Index]），返回提交标题这一帧的点击。
func allHistRow(win *app.Window, wsp *app.Workspace, actApp allHistRowAppActs, actEd app.EdMod, actGit app.GitMod, actHist app.HistMod, actOps app.OpsMod, actRepos app.ReposMod, actSearch app.SearchMod, actTerm app.TermMod, actTree app.TreeMod, actWt app.WtMod, l *listLook, row wui.ListRow, rows []app.AllHistRow) (click rowClickKind) {
	hr := rows[row.Index]
	c := row.Context
	r := hr.Repo
	switch hr.Kind {
	case app.AllHeader:
		withTheme(c, l.real, func() {
			t := c.Theme()
			if hr.Title != i18n.T("未提交的改动") { // "提交"段头：一条细线和上面那段分开
				wui.Box(c).Height(9).Background(t.Background).Draw(func(p *wui.Painter, rc wui.Rect) {
					p.Fill(wui.Rect{X: rc.X + 8, Y: rc.Y + 4, W: rc.W - 16, H: 1}, cardLine(t), 0)
				})
				return
			}
			wui.Row(c).Height(histDayH).Padding(0, 8).AlignItems(wui.Center).Background(t.Background).Children(func() {
				wui.Text(c, hr.Title).FontSize(11.5).FontWeight(600).TextColor(t.TextMuted).SingleLine()
			})
		})
	case app.AllDay:
		withTheme(c, l.real, func() { dayHead(c, groupLabel(hr.Commit().Date, time.Now()), 10, nil) })
	case app.AllDirty:
		l.row(c, row.Selected(), row.ListFocused(), func() {
			t := c.Theme()
			sel := onAccent(win.Settings(), row.Selected())
			repoRow := wui.Row(c).Height(histRowH()).Padding(0, 8).Gap(6).AlignItems(wui.Center).Tooltip(i18n.T("在侧栏的 Git 栏里看这个仓库"))
			ctxMenuRow(wsOf(win, wsp), c, row, repoRow, menuOwner{"histRepo", r.Root}, func(m menu) {
				repoMenu(win, wsp, actApp, actGit, actHist, actOps, actRepos, actSearch, actTerm, actTree, actWt, m, r, false)
			})
			repoRow.Children(func() {
				repoDot(wsp.Repos, c, r, sel)
				wui.Text(c, r.Name).FontSize(13).SingleLine().Ellipsis("…").Grow(1).MinWidth(0).Tooltip(changeSummary(r.Status))
				pill(c, strconv.Itoa(r.Status.Count), t.Warning, sel)
			})
		})
	case app.AllFile:
		histFileRow(win, wsp, actApp, actEd, actGit, actHist, actOps, l, row, r, app.HistOf(r).FileAt(hr.CI, hr.File), allTitleLeft, func() {})
	default:
		cm := hr.Commit()
		prev := -1
		for j := row.Index - 1; j >= 0; j-- {
			if rows[j].Kind == app.AllCommit {
				prev = j
				break
			}
		}
		open := app.HistOf(r).Exp.Open[cm.Hash]
		var tail func()
		if open {
			tail = func() { commitCard(win, wsp, actApp, actGit, actHist, actOps, c, r, cm, allTitleLeft, true, -1) }
		}
		histParts(l, row, func() {
			sel := onAccent(win.Settings(), row.Selected())
			el := commitRowBox(c, open)
			ctxMenuRow(wsOf(win, wsp), c, row, el, menuOwner{"commit", r.Root + "\x00" + cm.Hash}, func(m menu) { commitMenu(win, actApp, actGit, actHist, actOps, m, r, cm) })
			click = titleClick(el)
			hover := el.Hovered()
			el.Children(func() {
				if open { // 圆点还在左边，标题和下面的卡片对齐
					wui.Row(c).Padding(0, 0, 0, 8).Gap(6).AlignItems(wui.Start).Grow(1).MinWidth(0).Children(func() {
						// 圆点在第一行的高度里居中，和收起时一样
						wui.Row(c).Height(histRowH()).AlignItems(wui.Center).Shrink(0).Children(func() { repoDot(wsp.Repos, c, r, sel) })
						commitTitle(c, cm, 0)
					})
					return
				}
				commitLine(wsp.Repos, c, r, cm, commitLook{sel: sel, hover: hover, all: true, repoName: prev < 0 || rows[prev].Repo != r, left: 8, lane: -1,
					tight: histTight(win.Layout()), minSubject: win.Lay.RightW * histSubjectMin, unpushed: actHist.Unpushed(r, cm.Hash)})
			})
		}, tail)
	}
	return click
}

// compareRowAppActs 是 compareRow（连同它传下去的函数）用到的 App 方法。
type compareRowAppActs interface {
	Fail(title string, err error)
}

// compareRow 是比较段的一行：标题（箭头、点它展开 / 收起，右键能清掉）或两个提交之间改了的一个文件。
// 有提交图时左边留一格同宽的空白，只让"未提交的改动"连到 HEAD 的虚线穿过去。返回标题这一帧的点击（titleClick：
// 单击切，双击的第二下不再切）。
func compareRow(win *app.Window, wsp *app.Workspace, actApp compareRowAppActs, actEd app.EdMod, actGit app.GitMod, actHist app.HistMod, actOps app.OpsMod, row wui.ListRow, r *app.Repo, cp *app.Compare, hr app.HistRow) rowClickKind {
	c := row.Context
	t := c.Theme()
	sel := onAccent(win.Settings(), row.Selected())
	muted, mark := t.TextMuted, t.TextMuted // mark：短哈希、计数、diff 图标（不上强调色）
	if sel {
		muted, mark = t.AccentText.Alpha(0.75), t.AccentText
	}
	g := actHist.HistGraph(r)
	var dirty [2]int
	if g {
		dirty[0], dirty[1] = dirtyLine(r)
	}
	line := func(el wui.Element, pad [4]float32, body func()) {
		if !g {
			el.Padding(pad[0], pad[1], pad[2], pad[3]).Gap(8).AlignItems(wui.Center).Children(body)
			return
		}
		el.AlignItems(wui.Stretch).Children(func() {
			gapGraph(c, app.HistOf(r), dirty, sel)
			wui.Row(c).Padding(pad[0], pad[1], pad[2], pad[3]-4).Gap(8).AlignItems(wui.Center).Grow(1).MinWidth(0).Children(body)
		})
	}
	if hr.File >= 0 {
		ch := cp.Files[hr.File]
		el := wui.Row(c)
		ctxMenuRow(wsOf(win, wsp), c, row, el, menuOwner{"change", r.Root + "\x00" + ch.Path}, func(m menu) { changeMenu(win, actApp, actEd, actGit, actHist, actOps, m, r, ch) })
		if el.RowDoubleClicked() {
			actEd.OpenDiff(r, ch, true)
		}
		line(el, [4]float32{3, 8, 3, 28}, func() { histFileLabel(win.Settings(), c, ch, sel, muted) })
		return rowNone
	}
	toggle := func() { actHist.ToggleCompare(r) }
	el := wui.Row(c).Tooltip(compareTip(cp))
	ctxMenuRow(wsOf(win, wsp), c, row, el, menuOwner{"compare", r.Root}, func(m menu) {
		if app.HistOf(r).Compare != cp { // 菜单开着时比较段没了 / 换了：什么也不加，菜单关掉
			return
		}
		look := i18n.T("收起")
		if !cp.Open {
			look = i18n.T("展开")
		}
		if m.Item(look).Chosen() {
			toggle()
		}
		if m.Item(i18n.T("不再比较")).Chosen() {
			actHist.ClearCompare(r)
		}
	})
	click := titleClick(el)
	if click == rowClick {
		toggle()
	}
	line(el, [4]float32{6, 8, 6, 8}, func() {
		chevron(c, iconRow, cp.Open, cp.From.Short+" → "+cp.To.Short, muted, toggle)
		wui.Icon(c, iconDiff).FontSize(iconRow).TextColor(mark)
		wui.Text(c, compareTitle(cp)).FontSize(bodyFont).FontWeight(500).SingleLine().Ellipsis("…").Grow(1).MinWidth(0)
	})
	return click
}

// groupLabel 是日期段头的字（app.Bucket 的段）："今天""昨天""本周""上周""本月"，再早的"10 月"，不是今年的"2025 年 10 月"。
func groupLabel(d, now time.Time) string {
	b, start := app.Bucket(d, now)
	switch b {
	case 0:
		return i18n.T("今天")
	case 1:
		return i18n.T("昨天")
	case 2:
		return i18n.T("本周")
	case 3:
		return i18n.T("上周")
	case 4:
		return i18n.T("本月")
	}
	switch {
	case i18n.Lang() == "en" && start.Year() == now.Year():
		return start.Format("January")
	case i18n.Lang() == "en":
		return start.Format("January 2006")
	case start.Year() == now.Year():
		return i18n.Tf("%d 月", int(start.Month()))
	}
	return i18n.Tf("%d 年 %d 月", start.Year(), int(start.Month()))
}

// weekdays 是"周日"…"周六"（time.Weekday 的顺序）。
var weekdays = [...]string{"周日", "周一", "周二", "周三", "周四", "周五", "周六"}

// rowWhen 是提交行行尾的时间，配着段头（groupLabel）看：今天、昨天"15:04"，本周、上周"周四 15:04"
// （tight 时只写"周四"，段头已经说了是哪一周），再早的"10-25"（悬停有完整的日期时间）。
func rowWhen(d time.Time, tight bool) string {
	d = d.Local()
	switch b, _ := app.Bucket(d, time.Now()); {
	case b <= 1:
		return d.Format("15:04")
	case b <= 3 && tight:
		return i18n.T(weekdays[d.Weekday()])
	case b <= 3:
		return i18n.T(weekdays[d.Weekday()]) + " " + d.Format("15:04")
	}
	return d.Format("01-02")
}

// repoChip 是"所有仓库"历史行尾的仓库名：仓库颜色（repoColor，和左边的圆点、文件树里的一样）的淡底胶囊、深一点的字。
func repoChip(repos []*app.Repo, c *wui.Context, r *app.Repo, sel bool) {
	t := c.Theme()
	col := repoColor(repos, t, r)
	fg, bg := col.MixOklab(t.Text, 0.35), col.Alpha(0.22)
	if sel {
		fg, bg = t.AccentText, t.AccentText.Alpha(0.18)
	}
	wui.Row(c).Padding(1, 6).Radius(999).Background(bg).Shrink(0).MaxWidth(96).Tooltip(r.Root).Children(func() {
		wui.Text(c, r.Name).FontSize(11).FontWeight(500).TextColor(fg).SingleLine().Ellipsis("…")
	})
}
