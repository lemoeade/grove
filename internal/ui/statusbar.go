package ui

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/workspace"
)

// 状态栏两头和上面那一列的内容对齐（不跟着侧栏、右栏的显隐变）：
//   - 左边第一个字和侧栏里说明文字的左边（sideTextX）一条竖线；
//   - 右边最后一个字和右栏、底栏的头上最后一个图标（关闭）的右缘、右栏里每行的末尾（sidePadR）一条竖线。
const (
	statusPadL = sideTextX
	statusPadR = sidePadR
	statusPad  = 6 // 每一项左右各多点得到的：项挨着项摆，字和字隔两份
)

// statusItem 是状态栏上的一项，字和图标放在里面：整条状态栏那么高、灰字。press 是点得动的：指针变手，悬停垫一块浅灰
// （和标题栏上的按钮一样）；平时都没有底。
func statusItem(press bool) wui.Element {
	el := wui.Row().Style(style.Height(statusHeight), style.Padding(0, statusPad), style.Gap(4), style.Align(style.Center), style.NoShrink(true), style.TextColor(style.Palette.TextMuted))
	if press {
		t := theme()
		el.Style(style.Cursor(style.CursorPointer), style.Hover(style.Background(gray(t, grayHover))), style.Pressed(style.Background(gray(t, grayPress))))
	}
	return el
}

// statusText 是状态栏一项里的字。都是常规字重，只有等着处理的（statusUrgent）加粗。
func statusText[V wui.StringValue](text V) wui.Element {
	return wui.Text(text).Style(style.FontSize(capFont), style.SingleLine(true), style.NoShrink(true))
}

// statusUrgent 是等着处理的那几项的字：没保存、还有冲突、在等第二个键。
func statusUrgent() style.Attr {
	return style.Of(style.FontWeight(600), style.TextColor(style.Palette.Text))
}

// statusFit 是状态栏右边按多宽收：窗口最小 960 宽，可界面放大到 150% 以上时剩的点数就不够把每项都摆下了，
// 挤不下的项会被推出右缘（未保存、缩放这些最要紧的在最右边，先没）。
type statusFit int

const (
	statusFull    statusFit = iota // 全放
	statusCompact                  // 省掉光标所在行的 blame、缩进、换行、编码
	statusTight                    // 再省掉语言、blame、diff 比的是哪两边；光标位置写成 行:列，第几处改动写成 i / n，语言服务器只剩转圈 / 圆点
)

// statusRoomy / statusNarrow 是状态栏宽到多少（上一帧量的，缩放后的点）全放 / 收一档。
const (
	statusRoomy  = 760
	statusNarrow = 520
)

// statusFitFor 是宽 w 的状态栏怎么收；还没量过（0）当宽的，免得第一帧先收再放。
func statusFitFor(w float32) statusFit {
	switch {
	case w <= 0 || w >= statusRoomy:
		return statusFull
	case w >= statusNarrow:
		return statusCompact
	}
	return statusTight
}

// statusBar 是窗口最底下一行。左：所有仓库的总况（reposSummary，点了打开 Git 栏）、检查的问题、正在跑的 git 操作；
// 右：光标所在行的 blame、当前标签忽有忽无的几项（没保存、几处冲突……，docNotes）、语言服务器、行列、语言、换行、编码
// （diff 是第几处改动、统计、比的是哪两边）、缩放。会变的在左，常在的在右：打字时右边那几项不动。
// 高 statusHeight，顶上一道线。
func statusBar(a *app.App) {
	bar := wui.Row().Style(style.Height(statusHeight), style.Padding(0, statusPadR-statusPad, 0, statusPadL-statusPad), style.Align(style.Center), style.NoShrink(true)).Draw(drawTopLine)
	width := bar.Size()
	fit := wui.NewMemo(func() statusFit { return statusFitFor(width.Get().Width) })
	bar.Children(func() {
		wui.Row().Style(style.Align(style.Center), style.Grow(1), style.MinWidth(0)).Children(func() {
			batch := func() *app.Batch { return a.Ws.Net.Batch }
			when(func() bool { return batch() != nil }, func() { batchStatus(a.Ops().StopBatch, batch) })
			when(func() bool { return a.Ws.Current() == nil }, func() {
				statusItem(false).Children(func() { statusText(i18n.T("没有仓库")) })
			}, func() {
				// 所有仓库的总况（当前仓库和分支在标题栏、右栏头上已经有了）
				reposStatus(func() reposSum { return reposSummary(a.Ws.Repos) }, func() { a.Ed().ShowSidebar(workspace.ModeGit) })
				problemStatus(a.Exec, a.Probs().ProblemList) // 检查报的问题（所有仓库一起）
				state := read(func() string { return repoState(a.Ws.Current()) })
				wui.Show(func() bool { return state.Get() != "" }, func() {
					statusItem(false).Children(func() { statusText(state) })
				})
			})
		})
		doc := docBar{cur: a.Ed().CurrentDoc}
		doc.it = read(func() docItems {
			return docItemsOf(a.MD().IndentLabel, a.Ed().RepoOf, a.Term().TermTabOf, doc.cur(), fit.Get())
		})
		blameStatus(a.Hist(), a.Ed(), fit)
		doc.notes(a.Hist(), a.Ops())
		lspStatus(a.W.Proc, a, a.LSP(), fit) // 当前标签的语言服务器（开着时，lspstatus.go）
		doc.facts(a.Exec, a.Ed(), a.Repos())
		when(a.Prefs().Zoomed, func() { zoomStatus(a.W.Settings(), a.Prefs().SetZoom, a.Prefs().ZoomReset) })
	})
}

// zoomKeys 是放大 / 缩小 / 实际大小现在的键各一句（“⌘= 放大”），没绑键的那个不列。
func zoomKeys() []string {
	var keys []string
	for _, z := range []struct{ id, what string }{{"view.zoomIn", "%s 放大"}, {"view.zoomOut", "%s 缩小"}, {"view.zoomReset", "%s 回到 100%%"}} {
		if k := app.KeyText(z.id); k != "" {
			keys = append(keys, i18n.Tf(z.what, k))
		}
	}
	return keys
}

// zoomTip 是界面缩放的工具提示。
func zoomTip() string {
	if keys := zoomKeys(); len(keys) > 0 {
		return i18n.Tf("界面缩放：点开换一档；%s", i18n.List(keys))
	}
	return i18n.T("界面缩放：点开换一档")
}

// zoomStatus 是状态栏最右边的界面缩放（不是 100% 时才有）：点开是缩放的几档和“实际大小”。
func zoomStatus(set *workspace.Settings, setZoom func(p int), zoomReset func()) {
	x := statusItem(true).Label(read(func() string { return i18n.Tf("界面缩放 %d%%", set.ZoomPercent()) })).Tooltip(zoomTip())
	x.Children(func() { statusText(read(func() string { return fmt.Sprintf("%d%%", set.ZoomPercent()) })) })
	menuButton(x, func(m menu) {
		z := set.ZoomPercent()
		for _, s := range workspace.ZoomSteps {
			m.Item(fmt.Sprintf("%d%%", s)).Checked(s == z).Do(func() { setZoom(s) })
		}
		m.Separator()
		shortcut(m.Item(i18n.T("实际大小")), "view.zoomReset").Do(zoomReset)
	})
}

// reposSum 是 reposSummary 的结果。
type reposSum struct{ text, bad, tip string }

// line 是 text 和 bad 连成一行。
func (s reposSum) line() string {
	if s.text == "" || s.bad == "" {
		return s.text + s.bad
	}
	return s.text + " · " + s.bad
}

// reposSummary 是状态栏左边所有仓库的总况：text 如 "4 个仓库 · 2 个有改动 · 1 个要推送 · infra 合并中"，
// 只有一个仓库时是它的 changeSummary（合并中之类标题栏上写在分支后面，这里不重复）；bad 是读取失败的（红字，
// "1 个读取失败"，只有一个仓库时不写数），
// tip 是每个仓库一行的明细。不是 git 仓库的文件夹不算；一个都没有时三个都空。
func reposSummary(repos []*app.Repo) reposSum {
	var rs []*app.Repo
	for _, r := range repos {
		if !r.Plain {
			rs = append(rs, r)
		}
	}
	if len(rs) == 0 {
		return reposSum{}
	}
	var parts, ongoing, lines []string
	changed, ahead, failed, loaded := 0, 0, 0, 0
	for _, r := range rs {
		line := r.Name + "  "
		switch {
		case r.Err != nil:
			failed++
			line += i18n.T("读取失败")
		case !r.Loaded:
			line += i18n.T("读取中…")
		default:
			loaded++
			if r.Status.Count > 0 {
				changed++
			}
			if r.Status.Ahead > 0 {
				ahead++
			}
			line += changeSummary(r.Status)
			if s := app.UpDown(r.Status); s != "" {
				line += " · " + s
			}
			if op := r.Extra.Ongoing; op != git.NoOp {
				ongoing = append(ongoing, i18n.Tf("%s %s中", r.Name, op.String()))
				line += " · " + i18n.Tf("%s中", op.String())
			}
		}
		lines = append(lines, line)
	}
	if len(rs) == 1 {
		r := rs[0]
		if r.Loaded && r.Err == nil {
			parts = append(parts, changeSummary(r.Status))
		}
	} else {
		parts = append(parts, i18n.Tn("%d 个仓库", len(rs)))
		switch {
		case changed > 0:
			parts = append(parts, i18n.Tn("%d 个有改动", changed))
		case loaded == len(rs):
			parts = append(parts, i18n.T("都干净"))
		}
		if ahead > 0 {
			parts = append(parts, i18n.Tn("%d 个要推送", ahead))
		}
		if len(ongoing) > 2 {
			ongoing = append(ongoing[:2], i18n.Tn("另 %d 个进行中", len(ongoing)-2))
		}
		parts = append(parts, ongoing...)
	}
	bad := ""
	switch {
	case failed > 0 && len(rs) == 1:
		bad = i18n.T("读取失败")
	case failed > 0:
		bad = i18n.Tn("%d 个读取失败", failed)
	}
	return reposSum{strings.Join(parts, " · "), bad, strings.Join(lines, "\n") + "\n" + app.Tip(i18n.T("点了打开 Git 栏"), "view.git")}
}

// changeSummary 是 "冲突 1 · 已暂存 2 · 改动 4"（和 Git 栏的几组同名同数：改动含未跟踪的），没有改动时是 "工作区干净"。
func changeSummary(st git.Status) string {
	var parts []string
	for _, p := range []struct {
		name string
		n    int
	}{{i18n.T("冲突"), st.Conflicts}, {i18n.T("已暂存"), st.Staged}, {i18n.T("改动"), st.Unstaged + st.Untracked}} {
		if p.n > 0 {
			parts = append(parts, fmt.Sprintf("%s %d", p.name, p.n))
		}
	}
	if len(parts) == 0 {
		return i18n.T("工作区干净")
	}
	return strings.Join(parts, " · ")
}

// reposStatus 是所有仓库的总况，点了打开 Git 栏（open）；没有 git 仓库时不画。
func reposStatus(sum func() reposSum, open func()) {
	v := read(sum)
	wui.Show(func() bool { return v.Get().text != "" || v.Get().bad != "" }, func() {
		statusItem(true).Style(style.MinWidth(0), style.Shrink(1)).
			Label(func() string { return i18n.Tf("所有仓库：%s", v.Get().line()) }).
			Tooltip(func() string { return v.Get().tip }).OnClick(open).Children(func() {
			wui.Show(func() bool { return v.Get().text != "" }, func() {
				wui.Text(func() string { return v.Get().text }).Style(style.FontSize(capFont), oneLine(), style.Shrink(1))
			})
			wui.Show(func() bool { return v.Get().bad != "" }, func() {
				statusText(func() string { return v.Get().bad }).Style(style.TextColor(style.Palette.Danger))
			})
		})
	})
}

// repoState 是当前仓库正在跑的 git 操作，没有时是 ""。读状态不在这说：在读时列表头上转圈，读失败时左边是红字。在 read 的函数里调。
func repoState(r *app.Repo) string {
	if r == nil || r.Ops.Busy == "" {
		return ""
	}
	return i18n.Tf("正在%s…", r.Ops.Busy)
}
