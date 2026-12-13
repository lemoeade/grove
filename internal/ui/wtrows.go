package ui

import (
	"slices"
	"strconv"
	"time"

	s "github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/workspace"
)

// Git 栏里"工作树就是 agent 的工位"的界面：状态符号、展开的工作树（摘要、main...分支 的文件、终端）、"需要你"条。
// 只有琥珀点和绿勾带颜色（绿用主题的 t.Success，和 Git 栏已暂存的点、+N 一致），别的一律次要灰、更淡的灰。

// amberText 是"需要你"条上等你的名字的琥珀字；条的底是 agentWaitColor 的 11%。
func amberText(t *wui.Theme) s.Color {
	if t.Dark {
		return s.Hex("#F2B04A")
	}
	return s.Hex("#8A5000")
}

// wtStateName 是工作树状态的名字（悬停提示、读屏）。
func wtStateName(s app.WtState) string {
	switch s {
	case app.WtWaiting:
		return i18n.T("agent 在等你")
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
	}
	return i18n.T("没有 agent")
}

// wtMark 画工作树状态 s 的符号（放在 16 见方的格子里）：等你是 8px 的琥珀点加 3px 的淡琥珀光圈，运行中是 agentMark 的转圈，
// 待审查是琥珀色的眼睛，可合并是绿勾，有改动、没有 agent 是文件夹，空闲是灰色空心圆，已合并是合并图标。
func wtMark(st app.WtState) {
	t := theme()
	name := wtStateName(st)
	icon := func(ic *wui.SVG, c s.Color) {
		wui.Icon(ic).Style(s.FontSize(iconRow), s.TextColor(c), s.NoShrink(true)).Label(name).Tooltip(name)
	}
	switch st {
	case app.WtWaiting:
		amber := agentWaitColor(t)
		wui.Box().Style(s.Width(14), s.Height(14), s.Radius(999), s.Background(amber.Alpha(0.25)), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true)).
			Label(name).Tooltip(name).Children(func() {
			wui.Box().Style(s.Width(8), s.Height(8), s.Radius(999), s.Background(amber))
		})
	case app.WtRunning:
		agentGlyph(app.AgentRunning)
	case app.WtReview:
		icon(iconEye, amberText(t))
	case app.WtMergeable:
		icon(iconCheck, t.Success)
	case app.WtIdle:
		wui.Box().Style(s.Width(10), s.Height(10), s.Radius(999), s.BorderWidth(1.5), s.BorderColor(t.TextMuted), s.NoShrink(true)).Label(name).Tooltip(name)
	case app.WtMerged:
		icon(iconMerge, t.TextMuted)
	default:
		icon(iconFolder, t.TextMuted)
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

// shortDur 是"2m""12m""3h""2d"：等了 / 跑了多久，不到一分钟写秒。
func shortDur(d time.Duration) string {
	switch {
	case d < 0:
		d = 0
		fallthrough
	case d < time.Minute:
		return strconv.Itoa(int(d/time.Second)) + "s"
	case d < time.Hour:
		return strconv.Itoa(int(d/time.Minute)) + "m"
	case d < 24*time.Hour:
		return strconv.Itoa(int(d/time.Hour)) + "h"
	}
	return strconv.Itoa(int(d/(24*time.Hour))) + "d"
}

// wtSummaryRow 是展开的工作树下面的摘要行（高 36）：左边提交数、文件数和 +增 −删（main...分支，加上没提交的；其中几个没提交在提示里），右边是审查（灰底眼睛）
// 和合并到 main（强调色实心、白色合并图标；灰着时提示里写原因，点了先问）。
func wtSummaryRow(panel *app.GitPanel, actGit app.GitMod, r *app.Repo, w app.Worktree) {
	t := theme()
	wui.Row().Style(s.Height(36), s.Padding(0, 6, 0, 48), s.Gap(8), s.Align(s.Center)).Children(func() {
		remake(func() wtSummary { return wtSummaryOf(panel.WtExp) }, func(v wtSummary) {
			line := s.Of(s.FontSize(sideSub), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0), s.Shrink(1))
			switch {
			case v.loading:
				wui.Spinner()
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
					wui.Textf("+%d", v.add).Style(s.FontSize(sideSub), s.TextColor(t.Success), s.SingleLine(true), s.FontFeatures("tnum"))
					wui.Textf("−%d", v.del).Style(s.FontSize(sideSub), s.TextColor(t.Danger), s.SingleLine(true), s.FontFeatures("tnum"))
				})
			}
		})
		wui.Spacer().Style(s.Grow(1))
		squareButton(iconEye, i18n.T("审查"), wtReviewTip(), midToolSize, iconRow, nil, func() { actGit.ReviewWorktree(r, w) })
		// 合并：普通图标按钮、强调色的图标（不再是实心的方底）；不能合并时灰着、提示里写原因
		remake(func() string { return r.Status.Branch }, func(into string) {
			if into == "" {
				into = "main"
			}
			label := i18n.Tf("合并到 %s…", into)
			iconActionSize(midToolSize, iconMerge, label, label, func() string { return app.MergeWorktreeWhy(r, w) }, t.Accent, func() { actGit.MergeWorktree(r, w) })
		})
	})
}

// wtReviewTip 是"审查"按钮的提示。
func wtReviewTip() string {
	return i18n.T("审查：在主区看它比主分支多出的改动（main...分支，加上没提交的）")
}

// wtFileRow 是展开的工作树比主分支多出的一个文件（高 26）：状态徽标、文件名、灰色的目录、+/− 计数；
// 有没提交改动的最左边一个小点（别的行留着那个位置，图标对得齐）。选中开它的 Diff。
func wtFileRow(set *workspace.Settings, ch git.Change, on func() bool) {
	dirty := ch.Work != ""
	tip := ch.Path
	if dirty {
		tip += "\n" + i18n.T("有没提交的改动")
	}
	wui.Row().Style(s.Height(26), s.Padding(0, 8, 0, 34), s.Gap(8), s.Align(s.Center)).Tooltip(tip).Children(func() { // 34 + 点 6 + 间隔 8 = 48
		dot := wui.Box().Style(s.Width(6), s.Height(6), s.Radius(999), s.NoShrink(true))
		if dirty {
			t := theme()
			dot.Style(s.Background(func() s.Color {
				if on != nil && on() {
					return t.AccentText
				}
				return amberText(t)
			})).Label(i18n.T("有没提交的改动"))
		}
		commitFileLabel(set, ch, on)
	})
}

// wtTermRow 是展开的工作树上 agent 的终端：终端图标、前台进程名，做完了（空闲）是绿勾，加多久以前；点它跳到那个终端。
func wtTermRow(actTerm app.TermMod, actGit app.GitMod, r *app.Repo, w app.Worktree) {
	t := theme()
	wui.Row().Style(s.Height(26), s.Padding(0, 8, 0, 48), s.Gap(6), s.Align(s.Center), s.Cursor(s.CursorPointer), s.Radius(6), s.Hover(s.Background(toolFill(t, 0.06)))).
		Label(i18n.T("跳到终端")).Tooltip(i18n.T("跳到这个工作树上的 agent 终端")).OnClick(func() {
		if ag := actGit.WtAgent(r, w); ag.Pane != nil {
			actTerm.GoToPane(ag.Repo, ag.Tab, ag.Pane)
		}
	}).Children(func() {
		wui.Icon(iconTerminal).Style(s.FontSize(iconRow), s.TextColor(t.TextMuted), s.NoShrink(true))
		wui.Text(read(func() string {
			if ag := actGit.WtAgent(r, w); ag.Pane != nil {
				return ag.Pane.AgentJob()
			}
			return ""
		})).Style(s.FontSize(sideFont()), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0), s.Shrink(1))
		remake(func() app.AgentKind { return actGit.WtAgent(r, w).State }, func(k app.AgentKind) {
			if k == app.AgentIdle {
				wui.Icon(iconCheck).Style(s.FontSize(iconInline), s.TextColor(t.Success), s.NoShrink(true)).Label(i18n.T("做完了")).Tooltip(i18n.T("做完了"))
				return
			}
			agentGlyph(k)
		})
		wui.Spacer().Style(s.Grow(1))
		wui.Text(read(func() string {
			if at := actGit.WtAgent(r, w).Since(); !at.IsZero() {
				return sinceDur(actGit.Now, at)
			}
			return ""
		})).Style(s.FontSize(sideSub), s.TextColor(t.TextMuted), s.SingleLine(true), s.FontFeatures("tnum"))
	})
}

// needYouBar 是 Git 栏顶上、所有仓库前面的"需要你"条（高 32，圆角 8，琥珀色 11% 的底）：只在有工作树等你、待审查或可合并时出现。
// 内容只有工作树名：琥珀点加等你的（半粗琥珀字），眼睛加待审查的、绿勾加可合并的（次要色），放不下的写"+N"；右边是上一个 / 下一个。
func needYouBar(needsYou func() []app.NeedYou, stepNeedsYou func(d int)) {
	type item struct {
		repo, root, title, path string
		state                   app.WtState
	}
	const maxShown = 3
	t := theme()
	items := readList(func() []item {
		ns := needsYou()
		out := make([]item, len(ns))
		for i, n := range ns {
			out[i] = item{n.Repo.Name, n.Repo.Root, wtTitle(n.Wt), n.Wt.Path, n.State}
		}
		return out
	})
	shown := wui.NewMemoFunc(func() []item { return items.Get()[:min(len(items.Get()), maxShown)] }, slices.Equal[[]item])
	step := func(ic *wui.SVG, label string, d int) {
		squareButton(ic, label, label, smallToolSize, iconRow, nil, func() { stepNeedsYou(d) })
	}
	wui.Show(func() bool { return len(items.Get()) > 0 }, func() {
		wui.Row().Style(s.Height(32), s.Margin(0, 8, 4, 8), s.Padding(0, 2, 0, 10), s.Gap(8), s.Radius(8), s.Align(s.Center),
			s.NoShrink(true), s.Background(agentWaitColor(t).Alpha(0.11))).Label(i18n.T("需要你")).Children(func() {
			wui.Row().Style(s.Gap(10), s.Align(s.Center), s.MinWidth(0), s.Shrink(1)).Children(func() {
				wui.For(shown, func(n item) [2]string { return [2]string{n.root, n.path} }, func(n item) {
					needYouName(n.title, n.repo, n.state)
				})
				wui.Show(func() bool { return len(items.Get()) > maxShown }, func() {
					wui.Text(func() string { return "+" + strconv.Itoa(len(items.Get())-maxShown) }).Style(s.FontSize(sideSub), s.TextColor(t.TextMuted), s.SingleLine(true), s.NoShrink(true))
				})
			})
			wui.Spacer().Style(s.Grow(1))
			step(iconChevronUp, i18n.T("上一个需要你的工作树"), -1)
			step(iconChevron, i18n.T("下一个需要你的工作树"), 1)
		})
	})
}

// needYouName 是"需要你"条上的一个工作树：符号加名字。
func needYouName(title, repo string, st app.WtState) {
	t := theme()
	color, weight := t.TextMuted, s.Weight(400)
	wui.Row().Style(s.Gap(5), s.Align(s.Center), s.MinWidth(0), s.Shrink(1)).Tooltip(repo + " · " + wtStateName(st)).Children(func() {
		switch st {
		case app.WtWaiting:
			wui.Box().Style(s.Width(8), s.Height(8), s.Radius(999), s.Background(agentWaitColor(t)), s.NoShrink(true))
			color, weight = amberText(t), 600
		case app.WtReview:
			wui.Icon(iconEye).Style(s.FontSize(iconInline), s.TextColor(amberText(t)), s.NoShrink(true))
		default:
			wui.Icon(iconCheck).Style(s.FontSize(iconInline), s.TextColor(t.Success), s.NoShrink(true))
		}
		wui.Text(title).Style(s.FontSize(sideSub), s.FontWeight(weight), s.TextColor(color), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0), s.Shrink(1))
	})
}
