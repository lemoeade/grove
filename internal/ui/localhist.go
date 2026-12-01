package ui

import (
	"path/filepath"
	"strconv"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/docs"
	lhist "github.com/lemoeade/grove/internal/history" // ui 里已经有 history（右栏）
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/workspace"
)

// 这个文件是右栏里的本地历史（app/localhist.go）：文件历史里和提交混排的本地行，和仓库外、未跟踪的文件
// "查看本地历史"时的路径模式（只列本地行）。本地行长得像提交行：左边时钟代替圆点，标题是"保存""保存前磁盘上的"……，
// 第二行时间和大小，右端一个淡的"本地"小胶囊代替哈希。单击开只读比较（预览标签），回车 / 双击固定。

// localHistRowActs 是 localHistRow 要历史模块做的事（app.HistMod 满足它）。
type localHistRowActs interface {
	ClearLocal(abs string)
	DeleteLocal(abs string, e lhist.Entry)
	HistDots(r *app.Repo) bool
	LocalAbs(r *app.Repo) string
	OpenLocalCompare(abs string, e lhist.Entry, pin bool) *docs.Doc
	OpenLocalFile(abs string, e lhist.Entry) *docs.Doc
	RestoreLocal(abs string, e lhist.Entry)
}

// localHistRow 是文件历史里的一条本地历史（rows[i]）。圆点模式下左边一格画时钟，上下两个提交连着就一条竖线穿过去。
func localHistRow(set *workspace.Settings, ws *wsView, act localHistRowActs, row wui.ListRow, r *app.Repo, rows []app.HistRow, i int) {
	c := row.Context
	h := app.HistOf(r)
	e := h.Local[rows[i].File]
	abs := act.LocalAbs(r)
	sel := onAccent(set, row.Selected())
	muted := c.Theme().TextMuted
	if sel {
		muted = c.Theme().AccentText.Alpha(0.75)
	}
	el := wui.Row(c)
	ctxMenuRow(ws, c, row, el, menuOwner{"localHist", abs + "\x00" + e.SHA}, func(m menu) { localMenu(act, m, abs, e) })
	if el.RowDoubleClicked() {
		act.OpenLocalCompare(abs, e, true)
	}
	if !act.HistDots(r) {
		el.Padding(6, 8).Gap(8).AlignItems(wui.Center).Children(func() { localBody(c, e, sel, muted, true) })
		return
	}
	el.AlignItems(wui.Stretch).Children(func() {
		localGraph(c, app.LocalPass(r, rows, i), graphWidth(1), sel)
		wui.Row(c).Padding(6, 8, 6, 4).Gap(8).AlignItems(wui.Center).Grow(1).MinWidth(0).Children(func() {
			localBody(c, e, sel, muted, false)
		})
	})
}

// localBody 是本地行的内容：（icon 时）时钟、标题和第二行"5 分钟前 · 1.2 KB"、右端"本地"胶囊。
func localBody(c *wui.Context, e lhist.Entry, sel bool, muted wui.Color, icon bool) {
	if icon {
		wui.Icon(c, iconClock).FontSize(iconRow).TextColor(muted).Shrink(0)
	}
	wui.Column(c).Gap(3).Grow(1).MinWidth(0).Children(func() {
		wui.Text(c, app.LocalTitle(e)).FontSize(bodyFont).FontWeight(500).SingleLine().Ellipsis("…").MinWidth(0).Tooltip(e.From)
		wui.Text(c, app.LocalMeta(e)).FontSize(10.5).TextColor(muted).SingleLine().
			Tooltip(e.Time().Local().Format("2006-01-02 15:04:05"))
	})
	pill(c, i18n.T("本地"), c.Theme().TextMuted, sel).Tooltip(i18n.T("本地历史：保存时留的一份，不是提交"))
}

// localGraph 是圆点模式下本地行的图格：一个小时钟（圈 + 两根针）代替圆点；pass 时上下各一截竖线接到挨着的提交。
func localGraph(c *wui.Context, pass bool, w float32, sel bool) {
	wui.Box(c).Width(w).Shrink(0).Draw(func(p *wui.Painter, r wui.Rect) {
		t := p.Theme()
		col := thinColor(t, false, sel)
		x, y := r.X+graphX(0), r.Y+graphNodeY()
		const rad = graphRingR - thinStroke/2
		p.Clip(r, 0, func() {
			if pass {
				line := laneColor(t, 0, sel)
				graphLine(p, x, r.Y, x, y-graphRingR-1, line, 0, true)
				graphLine(p, x, y+graphRingR+1, x, r.Y+r.H, line, 0, true)
			}
			var ring wui.Path
			ring.Circle(x, y, rad)
			p.StrokePath(&ring, thinStroke, col)
			p.Line(x, y, x, y-rad*0.6, thinStroke, col)
			p.Line(x, y, x+rad*0.5, y+rad*0.3, thinStroke, col)
		})
	})
}

// localMenuActs 是 localMenu 要历史模块做的事（app.HistMod 满足它）。
type localMenuActs interface {
	ClearLocal(abs string)
	DeleteLocal(abs string, e lhist.Entry)
	OpenLocalCompare(abs string, e lhist.Entry, pin bool) *docs.Doc
	OpenLocalFile(abs string, e lhist.Entry) *docs.Doc
	RestoreLocal(abs string, e lhist.Entry)
}

// localMenu 是本地行的右键菜单。
func localMenu(act localMenuActs, m menu, abs string, e lhist.Entry) {
	if m.Item(i18n.T("恢复到这一份")).Chosen() {
		act.RestoreLocal(abs, e)
	}
	if m.Item(i18n.T("与当前比较")).Chosen() {
		act.OpenLocalCompare(abs, e, true)
	}
	if m.Item(i18n.T("打开")).Chosen() {
		act.OpenLocalFile(abs, e)
	}
	m.Separator()
	if m.Item(i18n.T("删除这一条")).Danger().Chosen() {
		act.DeleteLocal(abs, e)
	}
	if m.Item(i18n.T("清除这个文件的本地历史…")).Chosen() {
		act.ClearLocal(abs)
	}
}

// localPathViewHistActs 是 localPathView 要历史模块做的事（app.HistMod 满足它）。
type localPathViewHistActs interface {
	ClearLocal(abs string)
	ClearLocalPath()
	DeleteLocal(abs string, e lhist.Entry)
	OpenLocalCompare(abs string, e lhist.Entry, pin bool) *docs.Doc
	OpenLocalFile(abs string, e lhist.Entry) *docs.Doc
	RestoreLocal(abs string, e lhist.Entry)
}

// localPathViewAppActs 是 localPathView 要应用做的事（*app.App 满足它）。
type localPathViewAppActs interface {
	ListSel(l app.ListID, r *app.Repo) *int
}

// localPathView 是右栏的本地历史路径模式：胶囊"本地历史 · a.go ×"，下面只有本地行（新的在前）。
func localPathView(set *workspace.Settings, hist *app.HistPanel, ws *wsView, actHist localPathViewHistActs, actApp localPathViewAppActs, c *wui.Context) {
	t := c.Theme()
	abs := hist.LocalPath
	wui.Row(c).Padding(6, 8, 2, 8).Gap(6).Shrink(0).Children(func() {
		filterPill(c, iconClock, i18n.Tf("本地历史 · %s", filepath.Base(abs)), abs, i18n.T("不再看本地历史"), actHist.ClearLocalPath)
	})
	es := hist.LocalRows
	n := len(es)
	if n == 0 {
		message(c, iconClock, i18n.T("还没有本地历史"), i18n.T("保存过的文件每次保存都会留一份"), t.TextMuted)
		return
	}
	at := func(i int) lhist.Entry { return es[n-1-i] }
	ws.localList.Key = func(i int) any { return at(i).T }
	ws.localList.Label = func(i int) string { return app.LocalTitle(at(i)) + " · " + app.LocalMeta(at(i)) }
	ws.localList.Selected = actApp.ListSel(app.ListLocal, nil)
	l := newListLook(set, c, 0)
	var list wui.Element
	again := false // 这一帧单击了某一行（点已经选着的那行不算 Changed，也要再开一次）
	l.build(c, func() {
		list = wui.List(c.Key("local"), &ws.localList, n).Grow(1).MinHeight(0).PaddingX(6).PaddingY(2).
			Rows(l.rows(func(row wui.ListRow) {
				c := row.Context
				e := at(row.Index)
				sel := onAccent(set, row.Selected())
				muted := c.Theme().TextMuted
				if sel {
					muted = c.Theme().AccentText.Alpha(0.75)
				}
				el := wui.Row(c).Padding(6, 8).Gap(8).AlignItems(wui.Center)
				ctxMenuRow(ws, c, row, el, menuOwner{"localHist", abs + "\x00" + e.SHA}, func(m menu) { localMenu(actHist, m, abs, e) })
				if el.RowDoubleClicked() {
					actHist.OpenLocalCompare(abs, e, true)
				} else if el.RowClicked() {
					again = true
				}
				el.Children(func() { localBody(c, e, sel, muted, true) })
			}))
	})
	if i := hist.LocalSel; i >= 0 && i < n && (list.Changed() || list.Submitted() || again) {
		actHist.OpenLocalCompare(abs, at(i), list.Submitted())
	}
	wui.Text(c, i18n.Tn("%d 条，留 %s 天", n, strconv.Itoa(set.LocalHistoryDays()))).FontSize(11).TextColor(t.TextMuted).
		Padding(6, 14).Shrink(0)
}
