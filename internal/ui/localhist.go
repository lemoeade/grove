package ui

import (
	"path/filepath"
	"strconv"
	"strings"
	"time"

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

// localRow 是一条本地历史，文件历史和路径模式共用。左边总是留一格画时钟，关了提交图也一样，和提交分得开；圆点模式下
// 上下两个提交连着就一条竖线穿过时钟。
func (p *histPage) localRow(k app.HistKey, row wui.ListRow, on func() bool) {
	e, _ := p.hist.RowLocal(k)
	abs := p.hist.LocalAbs(k.Repo)
	row.Element().Label(read(func() string { followAgo(e.Time()); return localLabel(e) })) // 列表的 RowLabel 只在建行时念一次
	el := wui.Row().Style(style.Height(histRowH), style.Align(style.Stretch), style.NoShrink(true))
	ctxMenu(el, func(m menu) { p.localMenu(m, abs, e) })
	treeTip(el, sideRowX, func() treeTipText { return treeTipText{text: localTip(e)} })
	el.Children(func() {
		w := graphWidth(1)
		graphBox(func() float32 { return w }, read(func() graphCell { return clockCell(p.localPass(k.Repo, e.Time())) }), on)
		wui.Row().Style(style.PaddingRight(sidePadR), style.PaddingLeft(histLeft(w)), style.Gap(lineGap), style.Align(style.Center), style.Grow(1), style.MinWidth(0)).Children(func() {
			wui.Text(app.LocalTitle(e)).Style(style.FontSize(bodyFont), oneLine(), style.Grow(1))
			wui.Text(func() string { return localWhen(e.Time(), p.day.Get()) }).Style(mutedText(on), style.FontSize(noteFont), style.SingleLine(true), style.NoShrink(true))
		})
	})
}

// localPass 是圆点模式下 r 的文件历史里时刻 t 的一条上下两个提交连着：竖线从它穿过去。
func (p *histPage) localPass(r *app.Repo, t time.Time) bool {
	return p.geo.Get().dots && app.HistOf(r).LocalPass(t)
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
	m.Item(i18n.T("与当前比较")).Do(func() {
		p.hist.OpenLocalCompare(abs, e, true)
	})
	m.Item(i18n.T("打开")).Do(func() {
		p.hist.OpenLocalFile(abs, e)
	})
	m.Item(i18n.T("恢复到这一份")).Do(func() {
		p.hist.RestoreLocal(abs, e)
	})
	m.Separator()
	m.Item(i18n.T("删除这一条…")).Danger().Do(func() {
		p.hist.DeleteLocal(abs, e)
	})
	cmdItem(m, "file.clearLocalHistory", "").Do(func() {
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
	some := read(func() int { return len(p.wsp.HistState().Local) })
	p.geo, p.rows = noGraph(sideRowX), readSame(p.hist.LocalRows)
	p.tail = read(func() string {
		return i18n.Tn("%d 条，留 %s 天", some.Get(), strconv.Itoa(p.win.Settings().LocalHistoryDays()))
	})
	wui.Show(func() bool { return some.Get() > 0 }, func() {
		p.list(app.ListLocal, nil, wsOf(p.win, p.wsp).scroll(app.ListLocal))
	}, func() {
		message(iconClock, i18n.T("还没有本地历史"), i18n.T("保存过的文件每次保存都会留一份"))
	})
}
