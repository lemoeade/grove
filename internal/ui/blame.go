package ui

import (
	"sort"
	"time"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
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

type blameSegKey struct{ start int }

// blameStaleBar 在改了没保存时在编辑器上面提醒行号可能对不上（blame 由 blameColumn 要）。
func blameStaleBar(c *wui.Context, d *docs.Doc) {
	t := c.Theme()
	if app.BlameStale(d) {
		wui.Row(c).Padding(4, 10).Gap(8).AlignItems(wui.Center).Shrink(0).Background(t.Warning.Alpha(0.1)).
			BorderWidth(0, 0, 1, 0).BorderColor(t.Border).Children(func() {
			wui.Text(c, i18n.T("改了没保存，blame 的行号可能对不上；保存后重算")).FontSize(11.5).TextColor(t.TextMuted).SingleLine().Ellipsis("…").MinWidth(0)
		})
	}
}

// blameWidth 是装订线多宽：标签（row 上一帧的宽）够宽时放短哈希和摘要。
func blameWidth(row wui.Element) float32 {
	if row.Bounds().W >= blameWideTab {
		return blameWide
	}
	return blameNarrow
}

// blameGeom 是装订线怎么对上编辑器的行：mygo 的编辑器和 ged 的各给一份。
type blameGeom struct {
	top    func(line int) float32 // 第 line 行顶在列里的 y（line 到末尾是最后一行的底；折起来藏着的行和它后面露着的那行一样）
	scroll func() float32         // 编辑器滚到哪（画的时候又滚了、行高变了，这一列要再建一帧）
}

// edBlameGeom 是 ged 编辑器的：LineTop 已经减了滚动。
func edBlameGeom(d *docs.Doc) blameGeom {
	g := viewOf(d).ed
	return blameGeom{top: g.Viewport().LineTop, scroll: func() float32 { return g.ScrollY }}
}

// blameColumn 是装订线那一列。编辑器画的时候还会滚（光标跳出视图、拖选到边上、软换行量出行高），
// 画到这一列时核对一下用的滚动和行高，变了就再建一帧，各段跟上。
func blameColumn(actHist app.HistMod, actEd app.EdMod, c *wui.Context, d *docs.Doc, w float32, geo blameGeom) {
	t := c.Theme()
	actHist.EnsureBlame(d)
	col := wui.Box(c).Absolute().Left(0).Top(0).Bottom(0).Width(w).Clip().
		BorderWidth(0, 1, 0, 0).BorderColor(t.Border).Label(i18n.T("blame 装订线"))
	b := app.BlameOf(d).Blame
	if b == nil {
		col.Children(func() {
			if app.BlameOf(d).Err != "" {
				wui.Text(c, app.BlameOf(d).Err).FontSize(11.5).TextColor(t.TextMuted).Padding(8, 10)
				return
			}
			wui.Row(c).Padding(8, 10).Gap(6).AlignItems(wui.Center).Children(func() {
				wui.Spinner(c)
				wui.Text(c, i18n.T("正在算 blame…")).FontSize(11.5).TextColor(t.TextMuted)
			})
		})
		return
	}
	if app.BlameDim(d) {
		col.Opacity(0.5)
	}
	n := d.Buf.LineCount()
	y0, total := geo.scroll(), geo.top(n)
	h := col.Bounds().H
	if h <= 0 {
		h = blameFirstH
	}
	svc := c.Services()
	col.Draw(func(*wui.Painter, wui.Rect) {
		if geo.scroll() != y0 || geo.top(n) != total {
			svc.Invalidate()
		}
	})
	shown, lh := blameVisible(b.Segments(), n, h, geo.top)
	oldest, newest := b.Span()
	cur := d.CaretPos().Line
	wide := w >= blameWide
	col.Children(func() {
		for _, v := range shown {
			blameSeg(actHist, actEd, c, d, v.s, v.top, v.bot-v.top, lh, w, wide, v.s.Start <= cur && cur < v.s.End, blameShade(v.s.Commit, oldest, newest))
		}
	})
}

// blameFirstH 是装订线头一帧（还没量过自己多高）按多高挑段：比任何屏幕都高，又不至于把几千行全建出来。
const blameFirstH = 4000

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
func blameSeg(actHist app.HistMod, actEd app.EdMod, c *wui.Context, d *docs.Doc, s git.BlameSeg, top, h, lh, w float32, wide, current bool, shade float32) {
	t := c.Theme()
	cm := s.Commit
	if cm == nil {
		return
	}
	bg := toolFill(t, shade*0.6) // 越新越深的灰
	if cm.Uncommitted() {
		bg = t.Success.Alpha(0.12)
	}
	fg := t.TextMuted
	if current {
		fg = t.Text
	}
	seg := wui.Box(c.Key(blameSegKey{s.Start})).Absolute().Left(0).Top(top).Width(w).Height(h).Background(bg)
	if s.Start > 0 {
		seg.BorderWidth(1, 0, 0, 0).BorderColor(t.Border.Alpha(0.6))
	}
	who := cm.Author + " · " + git.Ago(cm.Time)
	if cm.Uncommitted() {
		seg.Label(i18n.T("还没提交的改动")).Tooltip(i18n.T("还没提交的改动"))
	} else {
		seg.Label("blame" + i18n.Colon() + cm.Short + " " + who + " " + cm.Summary).
			Tooltip(blameTip(cm)).
			Cursor(wui.CursorPointer)
		ctxMenu(seg, func(m menu) { blameMenu(actHist, actEd, m, d, cm) })
	}
	seg.Children(func() {
		if h > lh*1.5 {
			line := t.TextMuted.Alpha(0.35)
			if current {
				line = t.Accent
			}
			wui.Box(c).Absolute().Left(3).Top(4).Bottom(4).Width(1).Background(line)
		}
		wui.Row(c).Height(lh).PaddingX(9).Gap(6).AlignItems(wui.Center).Children(func() {
			if cm.Uncommitted() {
				wui.Text(c, i18n.T("未提交")).FontSize(11.5).TextColor(t.Success).SingleLine()
				return
			}
			if wide {
				wui.Text(c, cm.Short).Font(mono()).FontSize(11).TextColor(fg).SingleLine().Shrink(0)
			}
			wui.Text(c, who).FontSize(11.5).TextColor(fg).SingleLine().Ellipsis("…").MinWidth(0).Shrink(0).MaxWidth(w - 76)
			if wide {
				wui.Text(c, cm.Summary).FontSize(11.5).TextColor(t.TextMuted.Alpha(0.75)).SingleLine().Ellipsis("…").MinWidth(0).Shrink(1)
			}
		})
	})
	if !cm.Uncommitted() && seg.Clicked() {
		if r := actEd.RepoOf(d); r != nil {
			actHist.ShowInHistory(r, cm.Hash)
		}
	}
}

// blameTip 是一次提交的悬停提示：哈希、作者、具体时间和摘要（装订线、状态栏）。
func blameTip(cm *git.BlameCommit) string {
	return cm.Hash + "\n" + cm.Author + " <" + cm.Email + ">\n" + git.AgoAt(cm.Time) + "\n" + cm.Summary
}

// blameStatus 是状态栏里光标所在行的 blame："作者，多久前"（VS Code 的 git.blame.statusBarItem），悬停看提交，
// 点了在右栏历史里选中它；没提交的行只写一句。画在语言服务器和行列的左边：换行时它变宽变窄，右边的几项不动。
func blameStatus(st *winState, actHist app.HistMod, actEd app.EdMod, c *wui.Context, d *docs.Doc, fit statusFit) {
	if fit != statusFull {
		return
	}
	cm := actHist.StatusBlame(d)
	if cm == nil {
		return
	}
	t := c.Theme()
	item := func(s string) wui.Element {
		return wui.Text(c, s).FontSize(10.5).TextColor(t.TextMuted).SingleLine().Ellipsis("…").MaxWidth(blameStatusMax).Shrink(0)
	}
	if cm.Uncommitted() {
		item(i18n.T("未提交的改动"))
		return
	}
	ago := git.Ago(cm.Time)
	s := st.cachedFmt(fmtBlameStatus, cm.Hash, ago, func() string { return cm.Author + i18n.Comma() + ago })
	tip := st.cachedFmt(fmtBlameTip, cm.Hash, ago, func() string { return blameTip(cm) + "\n" + i18n.T("点了在历史里显示") })
	x := item(s).Label("blame" + i18n.Colon() + s).Tooltip(tip).Cursor(wui.CursorPointer)
	if x.Hovered() {
		x.TextColor(t.Text)
	}
	if x.Clicked() {
		if r := actEd.RepoOf(d); r != nil {
			actHist.ShowInHistory(r, cm.Hash)
		}
	}
}

// blameStatusMax 是状态栏那一条最宽多少，作者名字太长的截断。
const blameStatusMax = 220

// blameCard 是停在行内 blame 上弹的卡片（悬停提示的 Body 是 *git.BlameCommit）：摘要、作者和时间，
// 再一行：哈希（在历史里显示）、这次提交里这个文件的 diff、复制哈希。
func blameCard(actHist app.HistMod, actEd app.EdMod, c *wui.Context, d *docs.Doc, cm *git.BlameCommit) {
	t := c.Theme()
	wui.Text(c, cm.Summary).FontSize(t.FontSize - 1).FontWeight(600).TextColor(t.Text).Shrink(1)
	wui.Text(c, cm.Author+" <"+cm.Email+">").FontSize(t.FontSize - 1).TextColor(t.TextMuted).Shrink(1)
	wui.Text(c, git.AgoAt(cm.Time)).FontSize(t.FontSize - 1).TextColor(t.TextMuted).Shrink(1)
	done := func(fn func()) {
		app.PopupsOf(d).CloseTip()
		fn()
		c.Invalidate()
	}
	wui.Row(c).Gap(t.Space(1)).AlignItems(wui.Center).Children(func() {
		if linkButton(c, cm.Short, i18n.T("在历史里显示")).Clicked() {
			if r := actEd.RepoOf(d); r != nil {
				done(func() { actHist.ShowInHistory(r, cm.Hash) })
			}
		}
		if linkButton(c, i18n.T("打开 diff"), i18n.T("打开这次提交里这个文件的 diff")).Clicked() {
			done(func() { actHist.BlameDiff(d, cm) })
		}
		if linkButton(c, i18n.T("复制哈希"), cm.Hash).Clicked() {
			done(func() { actHist.CopyBlameHash(cm) })
		}
	})
}

// blameMenu 是 blame 一段的右键菜单。
func blameMenu(actHist app.HistMod, actEd app.EdMod, m menu, d *docs.Doc, cm *git.BlameCommit) {
	if m.Item(i18n.T("在历史里显示")).Chosen() {
		if r := actEd.RepoOf(d); r != nil {
			actHist.ShowInHistory(r, cm.Hash)
		}
	}
	if m.Item(i18n.T("打开这次提交里这个文件的 diff")).Chosen() {
		actHist.BlameDiff(d, cm)
	}
	if m.Item(i18n.T("查看上一版")).Disabled(cm.Previous == "").Chosen() {
		actHist.BlamePrevious(d, cm)
	}
	m.Separator()
	if m.Item(i18n.T("复制哈希")).Chosen() {
		actHist.CopyBlameHash(cm)
	}
}
