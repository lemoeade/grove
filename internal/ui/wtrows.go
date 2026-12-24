package ui

import (
	"strconv"
	"time"

	s "github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/i18n"
)

// Git 栏里工作树的界面：状态符号、展开的工作树（摘要、main...分支 的文件、终端）。状态都是次要灰的字（stateWord）。

// wtStateName 是工作树状态的名字（悬停提示、读屏）；没什么可说的（还没读到、读不出来的也是）是空的。
func wtStateName(s app.WtState) string {
	switch s {
	case app.WtRunning:
		return i18n.T("agent 运行中")
	case app.WtReview:
		return i18n.T("agent 停下了，有没提交的改动")
	case app.WtMergeable:
		return i18n.T("可合并")
	case app.WtDirty:
		return i18n.T("有改动")
	case app.WtIdle:
		return i18n.T("agent 空闲")
	case app.WtMerged:
		return i18n.T("已合并")
	case app.WtGone:
		return i18n.T("目录没了")
	}
	return ""
}

// wtMark 画工作树状态 st 的符号（放在 16 见方的格子里），都是次要灰：运行中是中间有点的圆环（不动），空闲是空心圆，
// 已合并是合并图标，别的是文件夹——待审查、可合并写在这一行的右边（wtWord）。
func wtMark(st app.WtState) {
	c, name := theme().TextMuted, wtStateName(st)
	icon := func(ic *wui.SVG) {
		el := wui.Icon(ic).Style(s.FontSize(iconRow), s.TextColor(c), s.NoShrink(true))
		if name != "" {
			el.Label(name).Tooltip(name)
		}
	}
	ring := func(fn func()) {
		wui.Box().Style(s.Width(10), s.Height(10), s.Radius(pillRadius), s.BorderWidth(1.5), s.BorderColor(c), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true)).
			Label(name).Tooltip(name).Children(fn)
	}
	switch st {
	case app.WtRunning:
		ring(func() { wui.Box().Style(s.Width(4), s.Height(4), s.Radius(pillRadius), s.Background(c)) })
	case app.WtIdle:
		ring(func() {})
	case app.WtMerged:
		icon(iconMerge)
	default:
		icon(iconFolder)
	}
}

// wtWordOf 是工作树状态 st 的词：运行中、待审查、可合并、目录没了，别的没有。
func wtWordOf(st app.WtState) string {
	switch st {
	case app.WtRunning:
		return i18n.T("运行中")
	case app.WtReview:
		return i18n.T("待审查")
	case app.WtMergeable:
		return i18n.T("可合并")
	case app.WtGone:
		return i18n.T("目录没了")
	}
	return ""
}

// wtWord 写状态 st 的词（灰字），没有的不写。on 见 listLook.on。
func wtWord(st app.WtState, on func() bool) {
	if word := wtWordOf(st); word != "" {
		stateWord(word, on).Label(wtStateName(st)).Tooltip(wtStateName(st))
	}
}

// sinceDur 是从 t 到现在多久的短写（shortDur），到下一次变的时候再看一遍。在绑定里调。
func sinceDur(now func() time.Time, t time.Time) string {
	d := max(now().Sub(t), 0)
	unit := time.Second
	if d >= time.Minute {
		unit = time.Minute // 小时、天也按分钟看：一分钟一次不费什么
	}
	hook().wakeIn(unit - d%unit)
	return shortDur(d)
}

// wtSummary 是摘要行上写的：读着、出错，或提交数、文件数、增删行数。
type wtSummary struct {
	loading   bool
	err       string
	text, tip string
	add, del  int
}

func wtSummaryOf(x *app.WtExpand) wtSummary {
	switch {
	case x == nil:
		return wtSummary{}
	case x.Loading:
		return wtSummary{loading: true}
	case x.Err != nil:
		return wtSummary{err: x.Err.Error()}
	}
	// "2 个提交 · 2 个文件 +6 −0"：写字，不用图标
	v := wtSummary{text: i18n.Tn("%d 个提交", x.Commits) + " · " + i18n.Tn("%d 个文件", len(x.Files))}
	v.tip = v.text
	if x.Uncommitted > 0 { // 写不下，放提示里：几处没提交上一行的徽标已经写着
		v.tip += " · " + i18n.Tn("%d 个没提交", x.Uncommitted)
	}
	v.add, v.del = lineTotals(x.Files)
	return v
}

// shortDur 是"2m""12m""3h""2d"：跑了多久，不到一分钟写秒。
func shortDur(d time.Duration) string {
	switch {
	case d < time.Minute:
		return strconv.Itoa(int(d/time.Second)) + "s"
	case d < time.Hour:
		return strconv.Itoa(int(d/time.Minute)) + "m"
	case d < 24*time.Hour:
		return strconv.Itoa(int(d/time.Hour)) + "h"
	}
	return strconv.Itoa(int(d/(24*time.Hour))) + "d"
}

// wtSummaryRow 是展开的工作树下面的摘要行（高 headerHeight）：左边提交数、文件数和 +增 −删（main...分支，加上没提交的；其中几个没提交在提示里），
// 右边是审查和合并到 main（强调色的图标，点了先问）；不能点的灰着、提示里写原因。目录没了的只有一句说明和"清理…"。
// 右键和上面那一行一样。
func (p *gitPanel) wtSummaryRow(row wui.ListRow, r *app.Repo, w app.Worktree) {
	t := theme()
	ctxMenu(row.Element(), func(m menu) { p.menus.worktreeMenu(m, r, w) })
	box := wui.Row().Style(s.Height(headerHeight), s.Padding(0, sidePadR, 0, 0), p.from(gitNestX), s.Gap(8), s.Align(s.Center))
	if w.Prunable {
		box.Children(func() {
			wui.Text(w.PruneText()).Tooltip(w.PruneText()).Style(s.FontSize(noteFont), oneLine(), s.Shrink(1), s.TextColor(t.TextMuted))
			wui.Spacer()
			textButton(i18n.T("清理…"), i18n.T("清理失效的工作树…"), func() { p.wt.PruneWorktrees(r) }).Style(endText())
		})
		return
	}
	box.Children(func() {
		remake(func() wtSummary { return wtSummaryOf(p.wsp.GitView().WtExp) }, func(v wtSummary) {
			line := s.Of(s.FontSize(noteFont), oneLine(), s.Shrink(1))
			switch {
			case v.loading:
				spinner(iconRow)
				return
			case v.err != "":
				wui.Text(v.err).Style(line, s.TextColor(t.Danger))
				return
			case v.text == "":
				return
			}
			wui.Text(v.text).Tooltip(v.tip).Style(line, s.TextColor(t.TextMuted), s.FontFeatures("tnum"))
			if v.add+v.del > 0 {
				wui.Row().Style(s.Gap(4), s.Align(s.Center), s.NoShrink(true)).Children(func() {
					plusMinus(v.add, v.del, nil, 400)
				})
			}
		})
		wui.Spacer()
		endTools(p.lk, midToolSize, func() {
			tip, why, review := p.reviewAct(r, w)
			iconActionSize(midToolSize, iconEye, i18n.T("审查"), tip, why, s.Color{}, review)
			// 合并：普通图标按钮、强调色的图标；不能合并时灰着、提示里写原因
			remake(r.HeadName, func(into string) {
				if into == "" {
					into = "main"
				}
				label := i18n.Tf("合并到 %s…", into)
				iconActionSize(midToolSize, iconMerge, label, label, func() string { return app.MergeWorktreeWhy(r, w) }, accentInk(t), func() { p.git.MergeWorktree(r, w) })
			})
		})
	})
}

// reviewAct 是工作树 w 的"审查"按钮的提示、灰着的原因（没有文件可看）和点了做什么。
func (p *gitPanel) reviewAct(r *app.Repo, w app.Worktree) (tip string, why func() string, fn func()) {
	return i18n.T("在主区看它比主分支多出的改动（main...分支，加上没提交的）"),
		func() string { return p.git.ReviewWorktreeWhy(r, w) }, func() { p.git.ReviewWorktree(r, w) }
}

// wtFileRow 是展开的工作树比主分支多出的一个文件：状态徽标、文件名、灰色的目录、+/− 计数；
// 有没提交改动的最左边一个蓝的小点（别的行留着那个位置，图标对得齐）。选中开它的 Diff，右键是 worktreeFileMenu。
func (p *gitPanel) wtFileRow(row wui.ListRow, cr app.ChangeRow) {
	ch, on := cr.Change, p.lk.on(row)
	ctxMenu(row.Element(), func(m menu) { p.menus.worktreeFileMenu(m, cr.Repo, cr.Wt, ch) })
	dirty := ch.Work != ""
	tip := ch.Path
	if dirty {
		tip += "\n" + i18n.T("有没提交的改动")
	}
	const dotW = 6 // 点在图标前面的空里，图标还是从 gitNestX 开始
	wui.Row().Style(s.Height(treeRowH), s.Padding(0, sidePadR, 0, 0), p.from(gitNestX-dotW-treeGap), s.Gap(treeGap), s.Align(s.Center)).Tooltip(tip).Children(func() {
		dot := wui.Box().Style(s.Width(dotW), s.Height(dotW), s.Radius(pillRadius), s.NoShrink(true))
		if dirty {
			t := theme()
			dot.Style(s.Background(func() s.Color {
				if on != nil && on() {
					return t.AccentText
				}
				return modifiedColor(t)
			})).Label(i18n.T("有没提交的改动"))
		}
		commitFileLabel(p.win.Settings(), ch, on)
	})
}

// wtTermRow 是展开的工作树上 agent 的终端：终端图标、前台进程名、状态（空闲是“做完了”），加多久以前；点它跳到那个终端，
// 右键和工作树那一行一样。
func (p *gitPanel) wtTermRow(row wui.ListRow, r *app.Repo, w app.Worktree) {
	t := theme()
	ctxMenu(row.Element(), func(m menu) { p.menus.worktreeMenu(m, r, w) })
	wui.Row().Style(plainRow(nil, false), s.Height(treeRowH), s.Padding(0, sidePadR, 0, 0), p.from(gitNestX), s.Gap(treeGap)).
		Label(i18n.T("跳到终端")).Tooltip(i18n.T("跳到这个工作树上的 agent 终端")).OnClick(func() {
		if ag := p.git.WtAgent(r, w); ag.Pane != nil {
			p.term.GoToPane(ag.Repo, ag.Tab, ag.Pane)
		}
	}).Children(func() {
		wui.Icon(iconTerminal).Style(s.FontSize(iconRow), s.TextColor(t.TextMuted), s.NoShrink(true))
		wui.Text(read(func() string {
			if ag := p.git.WtAgent(r, w); ag.Pane != nil {
				return ag.Pane.AgentJob()
			}
			return ""
		})).Style(s.FontSize(bodyFont), oneLine(), s.Shrink(1))
		remake(func() app.AgentKind { return p.git.WtAgent(r, w).State }, func(k app.AgentKind) {
			if k == app.AgentIdle {
				stateWord(i18n.T("做完了"), nil)
				return
			}
			agentWord(k, nil)
		})
		wui.Spacer()
		wui.Text(read(func() string {
			if at := p.git.WtAgent(r, w).RunSince; !at.IsZero() {
				return sinceDur(p.git.Now, at)
			}
			return ""
		})).Style(s.FontSize(noteFont), s.TextColor(t.TextMuted), s.SingleLine(true), s.FontFeatures("tnum"))
	})
}
