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
)

// Git 栏里"工作树就是 agent 的工位"的界面：状态符号、展开的工作树（摘要、main...分支 的文件、终端）、"需要你"条。
// 只有“等你”带颜色（waitBlock），别的状态都是次要灰的字（stateWord）。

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

// wtMark 画工作树状态 st 的符号（放在 16 见方的格子里），都是次要灰：运行中是中间有点的圆环（不动），空闲是空心圆，
// 已合并是合并图标，别的是文件夹——等你、待审查、可合并写在这一行的右边（wtWord）。
func wtMark(st app.WtState) {
	c, name := theme().TextMuted, wtStateName(st)
	icon := func(ic *wui.SVG) {
		wui.Icon(ic).Style(s.FontSize(iconRow), s.TextColor(c), s.NoShrink(true)).Label(name).Tooltip(name)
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

// wtWord 是工作树状态 st 的词：“等你”是琥珀的实心块，运行中、待审查、可合并是灰字，别的不写。on 见 listLook.on。
func wtWord(st app.WtState, on func() bool) {
	word := ""
	switch st {
	case app.WtWaiting:
		agentWord(app.AgentWaiting, on)
		return
	case app.WtRunning:
		word = i18n.T("运行中")
	case app.WtReview:
		word = i18n.T("待审查")
	case app.WtMergeable:
		word = i18n.T("可合并")
	default:
		return
	}
	stateWord(word, on).Label(wtStateName(st)).Tooltip(wtStateName(st))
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
func (p *gitPanel) wtSummaryRow(r *app.Repo, w app.Worktree) {
	t := theme()
	wui.Row().Style(s.Height(36), s.Padding(0, 6, 0, 48), s.Gap(8), s.Align(s.Center)).Children(func() {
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
					wui.Textf("+%d", v.add).Style(s.FontSize(noteFont), s.TextColor(t.Success), s.SingleLine(true), s.FontFeatures("tnum"))
					wui.Textf("−%d", v.del).Style(s.FontSize(noteFont), s.TextColor(t.Danger), s.SingleLine(true), s.FontFeatures("tnum"))
				})
			}
		})
		wui.Spacer()
		squareButton(iconEye, i18n.T("审查"), wtReviewTip(), midToolSize, iconRow, nil, func() { p.git.ReviewWorktree(r, w) })
		// 合并：普通图标按钮、强调色的图标（不再是实心的方底）；不能合并时灰着、提示里写原因
		remake(func() string { return r.Status.Branch }, func(into string) {
			if into == "" {
				into = "main"
			}
			label := i18n.Tf("合并到 %s…", into)
			iconActionSize(midToolSize, iconMerge, label, label, func() string { return app.MergeWorktreeWhy(r, w) }, accentInk(t), func() { p.git.MergeWorktree(r, w) })
		})
	})
}

// wtReviewTip 是"审查"按钮的提示。
func wtReviewTip() string {
	return i18n.T("审查：在主区看它比主分支多出的改动（main...分支，加上没提交的）")
}

// wtFileRow 是展开的工作树比主分支多出的一个文件：状态徽标、文件名、灰色的目录、+/− 计数；
// 有没提交改动的最左边一个蓝的小点（别的行留着那个位置，图标对得齐）。选中开它的 Diff。
func (p *gitPanel) wtFileRow(ch git.Change, on func() bool) {
	dirty := ch.Work != ""
	tip := ch.Path
	if dirty {
		tip += "\n" + i18n.T("有没提交的改动")
	}
	wui.Row().Style(s.Height(treeRowH()), s.Padding(0, 8, 0, 34), s.Gap(8), s.Align(s.Center)).Tooltip(tip).Children(func() { // 34 + 点 6 + 间隔 8 = 48
		dot := wui.Box().Style(s.Width(6), s.Height(6), s.Radius(pillRadius), s.NoShrink(true))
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

// wtTermRow 是展开的工作树上 agent 的终端：终端图标、前台进程名、状态（空闲是“做完了”），加多久以前；点它跳到那个终端。
func (p *gitPanel) wtTermRow(r *app.Repo, w app.Worktree) {
	t := theme()
	wui.Row().Style(plainRow(nil, false), s.Height(treeRowH()), s.Padding(0, 8, 0, 48), s.Gap(6)).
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
		})).Style(s.FontSize(sideFont()), oneLine(), s.Shrink(1))
		remake(func() app.AgentKind { return p.git.WtAgent(r, w).State }, func(k app.AgentKind) {
			if k == app.AgentIdle {
				stateWord(i18n.T("做完了"), nil)
				return
			}
			agentWord(k, nil)
		})
		wui.Spacer()
		wui.Text(read(func() string {
			if at := p.git.WtAgent(r, w).Since(); !at.IsZero() {
				return sinceDur(p.git.Now, at)
			}
			return ""
		})).Style(s.FontSize(noteFont), s.TextColor(t.TextMuted), s.SingleLine(true), s.FontFeatures("tnum"))
	})
}

// needYouBar 是 Git 栏顶上、所有仓库前面的"需要你"条（高 32，圆角 8）：只在有工作树等你、待审查或可合并时出现。有等你的才是
// 琥珀的淡底，不然是灰的。内容是状态和工作树名：“等你”加名字，灰字的“待审查”“可合并”加名字；接着的几个同一种状态
// 只写一遍。放不下的写"+N"；右边是上一个 / 下一个。
func (p *gitPanel) needYouBar() {
	type item struct {
		repo, root, title, path string
		state                   app.WtState
		first                   bool // 前一个不是这种状态：写上状态
	}
	const maxShown = 2 // 带着状态的词，再多名字就剩不下几个字
	t := theme()
	items := readList(func() []item {
		ns := p.git.NeedsYou()
		out := make([]item, len(ns))
		for i, n := range ns {
			out[i] = item{n.Repo.Name, n.Repo.Root, wtTitle(n.Wt), n.Wt.Path, n.State, i == 0 || ns[i-1].State != n.State}
		}
		return out
	})
	shown := wui.NewMemoFunc(func() []item { return items.Get()[:min(len(items.Get()), maxShown)] }, slices.Equal[[]item])
	step := func(ic *wui.SVG, label string, d int) {
		squareButton(ic, label, label, smallToolSize, iconRow, nil, func() { p.git.StepNeedsYou(d) })
	}
	wui.Show(func() bool { return len(items.Get()) > 0 }, func() {
		wui.Row().Style(s.Height(32), s.Margin(0, 8, 4, 8), s.Padding(0, 2, 0, 10), s.Gap(8), s.Radius(cardRadius), s.Align(s.Center),
			s.NoShrink(true), s.Background(func() s.Color {
				if slices.ContainsFunc(items.Get(), func(n item) bool { return n.state == app.WtWaiting }) {
					return waitTint(t)
				}
				return bannerFill(t)
			})).Label(i18n.T("需要你")).Children(func() {
			wui.Row().Style(s.Gap(10), s.Align(s.Center), s.MinWidth(0), s.Shrink(1)).Children(func() {
				wui.For(shown, func(n item) item { return n }, func(n item) { needYouName(n.title, n.repo, n.state, n.first) })
				wui.Show(func() bool { return len(items.Get()) > maxShown }, func() {
					wui.Text(func() string { return "+" + strconv.Itoa(len(items.Get())-maxShown) }).Style(s.FontSize(noteFont), s.TextColor(t.TextMuted), s.SingleLine(true), s.NoShrink(true))
				})
			})
			wui.Spacer()
			step(iconChevronUp, i18n.T("上一个需要你的工作树"), -1)
			step(iconChevron, i18n.T("下一个需要你的工作树"), 1)
		})
	})
}

// needYouName 是"需要你"条上的一个工作树：状态（first 时写）加名字，等你的名字半粗。
func needYouName(title, repo string, st app.WtState, first bool) {
	weight := s.Weight(400)
	if st == app.WtWaiting {
		weight = 600
	}
	wui.Row().Style(s.Gap(5), s.Align(s.Center), s.MinWidth(0), s.Shrink(1)).Tooltip(repo + " · " + title + " · " + wtStateName(st)).Children(func() {
		if first {
			wtWord(st, nil)
		}
		wui.Text(title).Style(s.FontSize(noteFont), s.FontWeight(weight), oneLine(), s.Shrink(1))
	})
}
