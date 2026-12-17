package ui

import (
	"math"
	"sort"
	"time"

	"github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/app/langclient"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/i18n"
)

// blame 装订线的宽：标签宽到 blameWideTab 时多放短哈希和摘要，窄的只放作者和时间。
const (
	blameWide    = 240
	blameNarrow  = 170
	blameWideTab = 760
)

// blameStaleBar 在改了没保存时在编辑器上面提醒行号可能对不上（blame 由 blameColumn 要）。
func blameStaleBar(d *docs.Doc) {
	when(func() bool { return app.BlameStale(d) }, func() {
		wui.Row().Style(style.Padding(4, 10), style.Align(style.Center), style.NoShrink(true), style.Background(style.Palette.Warning.Alpha(0.1)), style.BorderColor(style.Palette.Border), style.BorderWidth(0, 0, 1, 0)).Children(func() {
			wui.Text(i18n.T("改了没保存，blame 的行号可能对不上；保存后重算")).Style(style.FontSize(11.5), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0))
		})
	})
}

// blameWidth 是装订线多宽：标签宽 tab 够宽时放短哈希和摘要。
func blameWidth(tab float32) float32 {
	if tab >= blameWideTab {
		return blameWide
	}
	return blameNarrow
}

// blameColumn 是装订线那一列，叠在编辑器左边，宽 w。top 是第 line 行的顶在这一列里的 y（line 到末尾是最后一行的底；
// 折起来藏着的行和它后面露着的那行一样）；w 和 top 都在绑定里读，要读得到信号：编辑器滚了、折叠了、行高变了，各段跟着挪。
func blameColumn(actHist app.HistMod, actEd app.EdMod, d *docs.Doc, w func() float32, top func(line int) float32) {
	onBeat(func() { actHist.EnsureBlame(d) })
	col := wui.Box().Style(style.Position(style.Absolute), style.Left(0), style.Top(0), style.Bottom(0), style.Width(w), style.Overflow(style.Clip), style.BorderColor(style.Palette.Border), style.BorderWidth(0, 1, 0, 0),
		look(func() style.Attr {
			if app.BlameDim(d) {
				return style.Opacity(0.5)
			}
			return style.Attr{}
		})).Label(i18n.T("blame 装订线"))
	size := col.Size()
	small := style.Of(style.FontSize(11.5), style.TextColor(style.Palette.TextMuted))
	col.Children(func() {
		when(func() bool { return app.BlameOf(d).Blame != nil }, func() {
			blameSegs(actHist, actEd, d, w, top, func() float32 { return size.Get().Height })
		}, func() {
			bad := read(func() string { return app.BlameOf(d).Err })
			wui.Show(func() bool { return bad.Get() != "" }, func() {
				wui.Text(bad).Style(small, style.Padding(8, 10))
			}, func() {
				wui.Row().Style(style.Padding(8, 10), style.Gap(6), style.Align(style.Center)).Children(func() {
					wui.Spinner()
					wui.Text(i18n.T("正在算 blame…")).Style(small)
				})
			})
		})
	})
}

// blameRow 是装订线上的一段：从内容的 y 起（不减滚动）高 h，第一行高 line。
type blameRow struct {
	cm         *git.BlameCommit
	start, end int
	y, h, line float32
	shade      float32
	cur        bool // 光标在这一段里
}

// blameSegs 摆看得见的各段。它们放在一个跟着滚动挪的盒子里，按内容的 y 摆：滚动时留在视图里的段不用重做。
func blameSegs(actHist app.HistMod, actEd app.EdMod, d *docs.Doc, w func() float32, top func(line int) float32, height func() float32) {
	rows := readList(func() []blameRow {
		b := app.BlameOf(d).Blame
		h := height()
		if b == nil || h <= 0 { // 还没量过自己多高
			return nil
		}
		y0 := top(0)
		shown, line := blameVisible(b.Segments(), d.Buf.LineCount(), h, top)
		oldest, newest := b.Span()
		cur := d.CaretPos().Line
		var out []blameRow
		for _, v := range shown {
			if v.s.Commit == nil {
				continue
			}
			out = append(out, blameRow{v.s.Commit, v.s.Start, v.s.End, px8(v.top - y0), px8(v.bot - v.top), px8(line), blameShade(v.s.Commit, oldest, newest), v.s.Start <= cur && cur < v.s.End})
		}
		return out
	})
	wide := read(func() bool { return w() >= blameWide })
	wui.Box().Style(style.Position(style.Absolute), style.Left(0), style.Top(func() float32 { return top(0) }), style.Width(w)).Children(func() {
		wui.For(rows, func(r blameRow) int { return r.start }, func(r blameRow) { blameSeg(actHist, actEd, d, r, w, wide.Get) })
	})
}

// px8 把 y 归到八分之一点：减滚动再加回来差的那一点零头不算变了。
func px8(y float32) float32 { return float32(math.Round(float64(y)*8) / 8) }

// blameVis 是一段看得见的：在列里从 top 到 bot。
type blameVis struct {
	s        git.BlameSeg
	top, bot float32
}

// blameVisible 挑出列高 h 里看得见的段，量出一行多高（软换行折了的行更高，取最矮的）。
// top 随行号不减，先二分找到第一段底边进了视图的，只从那里往下量到列底：每帧的量和滚到哪无关。
func blameVisible(segs []git.BlameSeg, n int, h float32, top func(line int) float32) (shown []blameVis, lh float32) {
	first := sort.Search(len(segs), func(i int) bool { return segs[i].Start >= n || top(min(segs[i].End, n)) > 0 })
	for _, s := range segs[first:] {
		if s.Start >= n {
			break
		}
		t := top(s.Start)
		bot := top(min(s.End, n))
		if t >= h {
			break
		}
		if bot <= 0 || bot-t < 0.5 { // 滚出去了，或整段折叠着
			continue
		}
		shown = append(shown, blameVis{s, t, bot})
		if one := top(s.Start+1) - t; one > 0 && (lh == 0 || one < lh) {
			lh = one
		}
	}
	return shown, lh
}

// blameShade 是一段的底色有多深：最新的提交最深、最早的最浅，按时间插值。
func blameShade(cm *git.BlameCommit, oldest, newest time.Time) float32 {
	if !newest.After(oldest) {
		return 0.16
	}
	f := float32(cm.Time.Sub(oldest)) / float32(newest.Sub(oldest))
	return 0.03 + 0.13*max(0, min(1, f))
}

// blameSeg 是装订线上的一段：第一行写短哈希、作者 · 多久前和摘要（窄的只写作者和时间），好几行的左边一道竖线连起来。
// 悬停看完整的提交，单击在右栏历史里选中它，右键可以打开这次提交的 diff、上一版、复制哈希。
func blameSeg(actHist app.HistMod, actEd app.EdMod, d *docs.Doc, r blameRow, w func() float32, wide func() bool) {
	cm := r.cm
	bg, fg, line := toolFill(theme(), r.shade*0.6), style.Palette.TextMuted, style.Palette.TextMuted.Alpha(0.35) // 越新越深的灰
	if cm.Uncommitted() {
		bg = style.Palette.Success.Alpha(0.12)
	}
	if r.cur {
		fg, line = style.Palette.Text, style.Palette.Accent
	}
	seg := wui.Box().Style(style.Position(style.Absolute), style.Left(0), style.Top(r.y), style.Width(w), style.Height(r.h), style.Background(bg))
	if r.start > 0 {
		seg.Style(style.BorderWidth(1, 0, 0, 0), style.BorderColor(style.Palette.Border.Alpha(0.6)))
	}
	who := read(func() string { return cm.Author + " · " + agoNow(cm.Time) })
	if cm.Uncommitted() {
		seg.Label(i18n.T("还没提交的改动")).Tooltip(i18n.T("还没提交的改动"))
	} else {
		seg.Style(style.Cursor(style.CursorPointer)).Label(func() string { return "blame" + i18n.Colon() + cm.Short + " " + who.Get() + " " + cm.Summary }).
			Tooltip(read(func() string { followAgo(cm.Time); return blameTip(cm) })).
			OnClick(func() { blameShow(actHist, actEd, d, cm) })
		ctxMenu(seg, func(m menu) { blameMenu(actHist, actEd, m, d, cm) })
	}
	text := func(s wui.Element, attrs ...style.Attr) {
		s.Style(style.FontSize(11.5), style.SingleLine(true), style.Of(attrs...))
	}
	seg.Children(func() {
		if r.h > r.line*1.5 {
			wui.Box().Style(style.Position(style.Absolute), style.Left(3), style.Top(4), style.Bottom(4), style.Width(1), style.Background(line))
		}
		wui.Row().Style(style.Height(r.line), style.Padding(0, 9), style.Gap(6), style.Align(style.Center)).Children(func() {
			if cm.Uncommitted() {
				text(wui.Text(i18n.T("未提交")), style.TextColor(style.Palette.Success))
				return
			}
			wui.Show(wide, func() {
				text(wui.Text(cm.Short), style.Font(mono()), style.FontSize(11), style.TextColor(fg), style.NoShrink(true))
			})
			text(wui.Text(who), style.TextColor(fg), style.Ellipsis("…"), style.MinWidth(0), style.NoShrink(true), style.MaxWidth(func() float32 { return w() - 76 }))
			wui.Show(wide, func() {
				text(wui.Text(cm.Summary), style.TextColor(style.Palette.TextMuted.Alpha(0.75)), style.Ellipsis("…"), style.MinWidth(0), style.Shrink(1))
			})
		})
	})
}

// blameShow 在右栏历史里选中 cm。
func blameShow(actHist app.HistMod, actEd app.EdMod, d *docs.Doc, cm *git.BlameCommit) {
	if r := actEd.RepoOf(d); r != nil {
		actHist.ShowInHistory(r, cm.Hash)
	}
}

// blameTip 是一次提交的悬停提示：哈希、作者、具体时间和摘要（装订线、状态栏）。
func blameTip(cm *git.BlameCommit) string {
	return cm.Hash + "\n" + cm.Author + " <" + cm.Email + ">\n" + git.AgoAt(cm.Time) + "\n" + cm.Summary
}

// blameStatus 是状态栏里光标所在行的 blame："作者，多久前"（VS Code 的 git.blame.statusBarItem），悬停看提交，
// 点了在右栏历史里选中它；没提交的行只写一句。画在语言服务器和行列的左边：换行时它变宽变窄，右边的几项不动。
func blameStatus(actHist app.HistMod, actEd app.EdMod, fit *wui.Memo[statusFit]) {
	type at struct {
		d  *docs.Doc
		cm *git.BlameCommit
	}
	remake(func() at {
		d := actEd.CurrentDoc()
		if d == nil || fit.Get() != statusFull {
			return at{}
		}
		return at{d, actHist.StatusBlame(d)}
	}, func(v at) {
		cm := v.cm
		if cm == nil {
			return
		}
		st := style.Of(style.FontSize(10.5), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.Ellipsis("…"), style.MaxWidth(blameStatusMax), style.NoShrink(true))
		if cm.Uncommitted() {
			wui.Text(i18n.T("未提交的改动")).Style(st)
			return
		}
		who := read(func() string { return cm.Author + i18n.Comma() + agoNow(cm.Time) })
		tip := read(func() string { followAgo(cm.Time); return blameTip(cm) + "\n" + i18n.T("点了在历史里显示") })
		wui.Text(who).Style(st, style.Cursor(style.CursorPointer), style.Hover(style.TextColor(style.Palette.Text))).
			Label(func() string { return "blame" + i18n.Colon() + who.Get() }).Tooltip(tip).OnClick(func() { blameShow(actHist, actEd, v.d, cm) })
	})
}

// blameStatusMax 是状态栏那一条最宽多少，作者名字太长的截断。
const blameStatusMax = 220

// blameCard 是停在行内 blame 上弹的卡片（悬停提示的 Body 是 *git.BlameCommit）：摘要、作者和时间，
// 再一行：哈希（在历史里显示）、这次提交里这个文件的 diff、复制哈希。
func blameCard(actHist app.HistMod, actEd app.EdMod, d *docs.Doc, cm *git.BlameCommit) {
	t := theme()
	size := style.Of(style.FontSize(t.FontSize-1), style.Shrink(1))
	wui.Text(cm.Summary).Style(size, style.FontWeight(600), style.TextColor(style.Palette.Text))
	wui.Text(cm.Author+" <"+cm.Email+">").Style(size, style.TextColor(style.Palette.TextMuted))
	wui.Text(read(func() string { followAgo(cm.Time); return git.AgoAt(cm.Time) })).Style(size, style.TextColor(style.Palette.TextMuted))
	link := func(label, tip string, fn func()) {
		linkButton(label, tip).OnClick(func() {
			langclient.PopupsOf(d).CloseTip()
			fn()
		})
	}
	wui.Row().Style(style.Gap(t.Space(1)), style.Align(style.Center)).Children(func() {
		link(cm.Short, i18n.T("在历史里显示"), func() { blameShow(actHist, actEd, d, cm) })
		link(i18n.T("打开 diff"), i18n.T("打开这次提交里这个文件的 diff"), func() { actHist.BlameDiff(d, cm) })
		link(i18n.T("复制哈希"), cm.Hash, func() { actHist.CopyBlameHash(cm) })
	})
}

// blameMenu 是 blame 一段的右键菜单。
func blameMenu(actHist app.HistMod, actEd app.EdMod, m menu, d *docs.Doc, cm *git.BlameCommit) {
	m.Item(i18n.T("在历史里显示")).Do(func() { blameShow(actHist, actEd, d, cm) })
	m.Item(i18n.T("打开这次提交里这个文件的 diff")).Do(func() {
		actHist.BlameDiff(d, cm)
	})
	m.Item(i18n.T("查看上一版")).Disabled(cm.Previous == "").Do(func() {
		actHist.BlamePrevious(d, cm)
	})
	m.Separator()
	m.Item(i18n.T("复制哈希")).Do(func() {
		actHist.CopyBlameHash(cm)
	})
}
