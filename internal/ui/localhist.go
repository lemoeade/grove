package ui

import (
	"path/filepath"
	"slices"
	"strconv"

	"github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	lhist "github.com/lemoeade/grove/internal/history" // ui 里已经有 history（右栏）
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/workspace"
)

// 这个文件是右栏里的本地历史（app/localhist.go）：文件历史里和提交混排的本地行，和仓库外、未跟踪的文件
// "查看本地历史"时的路径模式（只列本地行）。本地行长得像提交行：左边时钟代替圆点，标题是"保存""保存前磁盘上的"……，
// 第二行时间和大小，右端一个淡的"本地"小胶囊代替哈希。单击开只读比较（预览标签），回车 / 双击固定。

// localRow 是文件历史里的一条本地历史。圆点模式下左边一格画时钟（clockCell），上下两个提交连着就一条竖线穿过去。
func (p *histPage) localRow(k histKey, row wui.ListRow, on func() bool) {
	r := k.repo
	e := wui.Untrack(func() (e lhist.Entry) {
		if at, ok := p.at(k); ok {
			e = app.HistOf(r).Local[at.file]
		}
		return e
	})
	localName(row, e)
	dots := func() bool { return p.geo.Get().dots }
	el := wui.Row().Style(style.Align(style.Stretch))
	ctxMenu(el, func(m menu) { localMenu(p.hist, m, p.hist.LocalAbs(r), e) })
	el.Children(func() {
		graphBox(func() float32 { return p.geo.Get().w }, read(func() graphCell {
			if !dots() {
				return graphCell{}
			}
			return clockCell(app.LocalPass(r, app.HistRows(r), p.rows.Get().find(k)))
		}), on)
		wui.Row().Style(style.Padding(6, 8, 6, 0), style.PaddingLeft(func() float32 {
			if dots() {
				return 4
			}
			return 8
		}), style.Gap(8), style.Align(style.Center), style.Grow(1), style.MinWidth(0)).Children(func() {
			wui.Show(func() bool { return !dots() }, func() { localClock(on) })
			localBody(e, on)
		})
	})
}

// localLabel 是读屏念的一条本地历史，localName 让行 r 的名字跟着时钟走（列表的 RowLabel 只在建行时念一次）。
func localLabel(e lhist.Entry) string { return app.LocalTitle(e) + " · " + app.LocalMeta(e) }

func localName(r wui.ListRow, e lhist.Entry) {
	r.Element().Label(read(func() string { followAgo(e.Time()); return localLabel(e) }))
}

// localClock 是没有图格时本地行左边的时钟。
func localClock(on func() bool) {
	wui.Icon(iconClock).Style(style.FontSize(iconRow), mutedText(on), style.NoShrink(true))
}

// localBody 是本地行的内容：标题和第二行"5 分钟前 · 1.2 KB"、右端"本地"胶囊。
func localBody(e lhist.Entry, on func() bool) {
	wui.Column().Style(style.Gap(3), style.Grow(1), style.MinWidth(0)).Children(func() {
		wui.Text(app.LocalTitle(e)).Style(style.FontSize(bodyFont), style.FontWeight(500), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0)).Tooltip(e.From)
		wui.Text(read(func() string { followAgo(e.Time()); return app.LocalMeta(e) })).Style(style.FontSize(10.5), mutedText(on), style.SingleLine(true)).
			Tooltip(e.Time().Local().Format("2006-01-02 15:04:05"))
	})
	pill(i18n.T("本地"), style.Palette.TextMuted, on).Tooltip(i18n.T("本地历史：保存时留的一份，不是提交"))
}

// localMenu 是本地行的右键菜单。
func localMenu(act app.HistMod, m menu, abs string, e lhist.Entry) {
	m.Item(i18n.T("恢复到这一份")).Do(func() {
		act.RestoreLocal(abs, e)
	})
	m.Item(i18n.T("与当前比较")).Do(func() {
		act.OpenLocalCompare(abs, e, true)
	})
	m.Item(i18n.T("打开")).Do(func() {
		act.OpenLocalFile(abs, e)
	})
	m.Separator()
	m.Item(i18n.T("删除这一条")).Danger().Do(func() {
		act.DeleteLocal(abs, e)
	})
	m.Item(i18n.T("清除这个文件的本地历史…")).Do(func() {
		act.ClearLocal(abs)
	})
}

// localPathView 是右栏的本地历史路径模式，看 abs 这个文件：胶囊"本地历史 · a.go ×"，下面只有本地行（新的在前）。
func localPathView(set *workspace.Settings, hist *app.HistPanel, ws *wsView, actHist app.HistMod, actApp listSelActs, actWin app.WinMod, abs string) {
	wui.Row().Style(style.Padding(6, 8, 2, 8), style.Gap(6), style.NoShrink(true)).Children(func() {
		filterPill(iconClock, i18n.Tf("本地历史 · %s", filepath.Base(abs)), abs, i18n.T("不再看本地历史"), actHist.ClearLocalPath)
	})
	es := readList(func() []lhist.Entry {
		rows := slices.Clone(hist.LocalRows)
		slices.Reverse(rows)
		return rows
	})
	wui.Show(func() bool { return len(es.Get()) > 0 }, func() {
		localList(set, ws, actHist, actApp, actWin, abs, es)
		wui.Text(read(func() string {
			return i18n.Tn("%d 条，留 %s 天", len(es.Get()), strconv.Itoa(set.LocalHistoryDays()))
		})).Style(style.FontSize(11), style.TextColor(style.Palette.TextMuted), style.Padding(6, 14), style.NoShrink(true))
	}, func() {
		message(iconClock, i18n.T("还没有本地历史"), i18n.T("保存过的文件每次保存都会留一份"), style.Palette.TextMuted)
	})
}

// localList 是路径模式的列表。选中一行（点、方向键）开预览，点已经选着的那行也再开一次；双击、回车固定。
func localList(set *workspace.Settings, ws *wsView, actHist app.HistMod, actApp listSelActs, actWin app.WinMod, abs string, es *wui.Memo[[]lhist.Entry]) {
	key := func(e lhist.Entry) int64 { return e.T }
	open := func(e lhist.Entry, pin bool) { actHist.OpenLocalCompare(abs, e, pin) }
	lk := newListLook(set, 0)
	row := func(e lhist.Entry, r wui.ListRow) {
		on := lk.on(r)
		localName(r, e)
		el := wui.Row().Style(style.Padding(6, 8), style.Gap(8), style.Align(style.Center))
		ctxMenu(el, func(m menu) { localMenu(actHist, m, abs, e) })
		again := false
		r.Element().OnPointer(func(ev wui.PointerEvent) {
			if ev.Kind == wui.PointerPress {
				again = ev.Button == 0 && ev.Clicks == 1 && r.Selected()
			}
		}).OnClick(func() {
			if again {
				open(e, false)
			}
		})
		el.Children(func() { localClock(on); localBody(e, on) })
	}
	list := lookList(lk, wui.List(es, key, func(e lhist.Entry, r wui.ListRow) { lk.row(r, func() { row(e, r) }) }), true)
	sel := func() *int { return actApp.ListSel(app.ListLocal, nil) }
	chosen := wui.NewSignal(int64(0))
	list.Select(chosen).OnActivate(func(e lhist.Entry) { open(e, true) }).
		RowLabel(localLabel)
	list.Style(style.Grow(1), style.MinHeight(0), style.Padding(2, 6)).TrackScroll(ws.scroll(app.ListLocal))
	list.OnChange(func() {
		rows := es.Peek()
		if i := slices.IndexFunc(rows, func(e lhist.Entry) bool { return e.T == chosen.Peek() }); i >= 0 {
			*sel() = i
			open(rows[i], false)
		}
	})
	onBeat(func() {
		t := int64(0)
		if rows, i := es.Peek(), *sel(); i >= 0 && i < len(rows) {
			t = rows[i].T
		}
		chosen.Set(t)
	})
	listReqs(actWin.TakeListReq, app.ListLocal, list)
}
