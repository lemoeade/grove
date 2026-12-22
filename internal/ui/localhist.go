package ui

import (
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	lhist "github.com/lemoeade/grove/internal/history" // ui 里已经有 history（右栏）
	"github.com/lemoeade/grove/internal/i18n"
)

// 这个文件是右栏里的本地历史（app/localhist.go）：文件历史里和提交混排的本地行，和仓库外、未跟踪的文件
// "查看本地历史"时的路径模式（只列本地行）。本地行和提交行一样高、一样归在日期段下面，左边时钟代替圆点，标题是
// "保存""保存前磁盘上的"……，时间一直写在右边（标题都差不多，要靠时间认）；大小、多久以前在悬停提示里。
// 单击开只读比较（预览标签），回车 / 双击固定。

// localRow 是文件历史里的一条本地历史。圆点模式下上下两个提交连着就一条竖线穿过时钟。
func (p *histPage) localRow(k histKey, row wui.ListRow, on func() bool) {
	e := wui.Untrack(func() lhist.Entry { e, _ := p.local(k); return e })
	p.localEntry(row, p.hist.LocalAbs(k.repo), e, read(func() graphCell { return clockCell(p.localPass(k)) }), on)
}

// local 是行 k（一条本地历史，或它打头的日期段头）的条目；不在了是 false。
func (p *histPage) local(k histKey) (lhist.Entry, bool) {
	if at, ok := p.at(k); ok {
		if es := app.HistOf(k.repo).Local; at.file >= 0 && at.file < len(es) && es[at.file].T == k.t {
			return es[at.file], true
		}
	}
	return lhist.Entry{}, false
}

// localPass 是圆点模式下行 k 的上下两个提交连着：竖线从它穿过去。
func (p *histPage) localPass(k histKey) bool {
	return p.geo.Get().dots && app.LocalPass(k.repo, app.HistRows(k.repo), p.rows.Get().find(k))
}

// localEntry 是文件 abs 的一条本地历史那一行，文件历史和路径模式共用。cell 是左边的图格：这一格总是留着画时钟，
// 关了提交图也一样，和提交分得开。
func (p *histPage) localEntry(row wui.ListRow, abs string, e lhist.Entry, cell *wui.Memo[graphCell], on func() bool) {
	row.Element().Label(read(func() string { followAgo(e.Time()); return localLabel(e) })) // 列表的 RowLabel 只在建行时念一次
	el := wui.Row().Style(style.Height(histRowH), style.Align(style.Stretch), style.NoShrink(true))
	ctxMenu(el, func(m menu) { p.localMenu(m, abs, e) })
	treeTip(el, sideRowX, func() treeTipText { return treeTipText{text: localTip(e)} })
	el.Children(func() {
		w := graphWidth(1)
		graphBox(func() float32 { return w }, cell, on)
		wui.Row().Style(style.PaddingRight(sidePadR), style.PaddingLeft(histLeft(w)), style.Gap(lineGap), style.Align(style.Center), style.Grow(1), style.MinWidth(0)).Children(func() {
			wui.Text(app.LocalTitle(e)).Style(style.FontSize(bodyFont), oneLine(), style.Grow(1))
			wui.Text(func() string { return localWhen(e.Time(), p.day.Get()) }).Style(mutedText(on), style.FontSize(noteFont), style.SingleLine(true), style.NoShrink(true))
		})
	})
}

// localLabel 是读屏念的一条本地历史。
func localLabel(e lhist.Entry) string { return app.LocalTitle(e) + " · " + app.LocalMeta(e) }

// localTip 是一条本地历史的悬停提示：到秒的时间、多久以前、多大，改名的从哪来，和它是什么。在 read 的函数里调。
func localTip(e lhist.Entry) string {
	followAgo(e.Time())
	lines := []string{e.Time().Local().Format("2006-01-02 15:04:05") + " · " + app.LocalMeta(e)}
	if e.From != "" {
		lines = append(lines, e.From)
	}
	return strings.Join(append(lines, i18n.T("本地历史：保存时留的一份，不是提交")), "\n")
}

// localMenu 是本地行的右键菜单。
func (p histPage) localMenu(m menu, abs string, e lhist.Entry) {
	m.Item(i18n.T("恢复到这一份")).Do(func() {
		p.hist.RestoreLocal(abs, e)
	})
	m.Item(i18n.T("与当前比较")).Do(func() {
		p.hist.OpenLocalCompare(abs, e, true)
	})
	m.Item(i18n.T("打开")).Do(func() {
		p.hist.OpenLocalFile(abs, e)
	})
	m.Separator()
	m.Item(i18n.T("删除这一条")).Danger().Do(func() {
		p.hist.DeleteLocal(abs, e)
	})
	m.Item(i18n.T("清除这个文件的本地历史…")).Do(func() {
		p.hist.ClearLocal(abs)
	})
}

// localPathView 是右栏的本地历史路径模式，看 abs 这个文件：胶囊"本地历史 · a.go ×"，下面只有本地行（新的在前），
// 按日期分段，最后一行写着一共几条、留多久。
func (p histPage) localPathView(abs string) {
	p.day = today()
	wui.Row().Style(style.Padding(6, sidePadR, 2, sidePadR), style.NoShrink(true)).Children(func() {
		filterPill(iconClock, i18n.Tf("本地历史 · %s", filepath.Base(abs)), abs, i18n.T("不再看本地历史"), p.hist.ClearLocalPath)
	})
	es := readList(func() []lhist.Entry {
		rows := slices.Clone(p.wsp.HistState().LocalRows)
		slices.Reverse(rows)
		return rows
	})
	wui.Show(func() bool { return len(es.Get()) > 0 }, func() { p.localList(abs, es) }, func() {
		message(iconClock, i18n.T("还没有本地历史"), i18n.T("保存过的文件每次保存都会留一份"))
	})
}

// localList 是路径模式的列表。选中一行（点、方向键）开预览，点已经选着的那行也再开一次；双击、回车固定。
func (p *histPage) localList(abs string, es *wui.Memo[[]lhist.Entry]) {
	rows := wui.NewMemoFunc(func() []histKey {
		var ks []histKey
		prev := -1
		for _, e := range es.Get() {
			if b, _ := app.Bucket(e.Time(), p.day.Get()); b != prev {
				ks, prev = append(ks, histKey{kind: rowDay, t: e.T}), b
			}
			ks = append(ks, histKey{kind: rowLocal, t: e.T})
		}
		return append(ks, histKey{kind: rowTail})
	}, slices.Equal)
	find := func(es []lhist.Entry, k histKey) int { // k 是第几条
		return slices.IndexFunc(es, func(e lhist.Entry) bool { return e.T == k.t })
	}
	tail := read(func() string {
		return i18n.Tn("%d 条，留 %s 天", len(es.Get()), strconv.Itoa(p.win.Settings().LocalHistoryDays()))
	})
	open := func(e lhist.Entry, pin bool) { p.hist.OpenLocalCompare(abs, e, pin) }
	left := func() float32 { return sideRowX }
	lk := newListLook(p.win.Settings())
	label := func(k histKey) string {
		return wui.Untrack(func() string {
			i := find(es.Get(), k)
			switch {
			case k.kind == rowTail:
				return tail.Get()
			case i < 0:
				return ""
			case k.kind == rowDay:
				return groupLabel(es.Get()[i].Time(), p.day.Get())
			}
			return localLabel(es.Get()[i])
		})
	}
	row := func(k histKey, r wui.ListRow) {
		i := find(es.Peek(), k)
		switch {
		case k.kind == rowTail:
			r.Element().Label(tail)
			tailLine(tail, left, nil)
			return
		case i < 0:
			return
		}
		e := es.Peek()[i]
		if k.kind == rowDay {
			text := wui.NewMemo(func() string { return groupLabel(e.Time(), p.day.Get()) })
			r.Element().Label(text)
			dayHead(text.Get, left, nil)
			return
		}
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
		lk.row(r, func() { p.localEntry(r, abs, e, wui.NewMemo(func() graphCell { return clockCell(false) }), lk.on(r)) })
	}
	chosen := wui.NewSignal(histKey{})
	list := wui.List(rows, func(k histKey) histKey { return k }, row).
		Select(chosen).RowLabel(label).EstimatedRowHeight(histRowH).
		Header(func(k histKey) bool { return k.kind != rowLocal }). // 选不中
		OnActivate(func(k histKey) {
			if i := find(es.Peek(), k); i >= 0 {
				open(es.Peek()[i], true)
			}
		})
	lookList(lk, list, true).Style(style.Grow(1), style.MinHeight(0), style.PaddingY(2)).TrackScroll(wsOf(p.win, p.wsp).scroll(app.ListLocal))
	sel := func() *int { return p.app.ListSel(app.ListLocal, nil) } // 记的是第几条（新的在前），不是第几行
	list.OnChange(func() {
		if i := find(es.Peek(), chosen.Peek()); i >= 0 {
			*sel() = i
			open(es.Peek()[i], false)
		}
	})
	onBeat(func() {
		k := histKey{}
		if es, i := es.Peek(), *sel(); i >= 0 && i < len(es) {
			k = histKey{kind: rowLocal, t: es[i].T}
		}
		chosen.Set(k)
	})
	listReqs(p.focus.TakeListReq, app.ListLocal, list)
}
