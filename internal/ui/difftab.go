package ui

import (
	"fmt"
	"path/filepath"

	"github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/workspace"
)

// Diff 标签、替换预览、比较的内容：提示条、diff 本身、底下一行（统计、比较的两侧），和标签条右端它们的控件。

// diffViewOf 是 Diff 标签画什么。
func diffViewOf(d *docs.Doc) docView {
	switch {
	case d.Loading:
		return viewLoading
	case d.Info == app.GoneNote:
		return viewGone
	case d.Info != "" && d.Submodule:
		return viewSubmodule
	case d.Info != "":
		return viewInfo
	case d.ImgDiff != nil:
		return viewImageDiff
	case d.DiffModel != nil:
		return viewDiff
	}
	return viewNone
}

// diffContent 是 Diff 标签的内容和它底部的一行。
func (m *area) diffContent(k contentKey) {
	d, muted := k.d, theme().TextMuted
	switch k.view {
	case viewLoading:
		loadingSlow(d)
	case viewGone:
		message(iconCheck, i18n.T(k.info), d.Where(), muted)
	case viewSubmodule:
		subDiff(m.ops.AddSubmoduleRepo, m.ed.RepoOf, m.ops.SubmoduleWindow, d)
	case viewInfo:
		message(iconAlert, k.info, d.Where(), muted)
	case viewImageDiff:
		imageDiff(m.md, d)
	case viewDiff:
		m.diffConflict(d)
		m.gedDiff(d, func() bool { stage, unstage, discard := app.HunkOps(d); return stage || unstage || discard })
		linesBar(m.ops, d)
	default:
		wui.Spacer()
	}
	diffFooter(m.ed.RepoOf, d)
}

// diffDocView 是替换预览、比较共用的内容与底栏：没有暂存 / 丢弃按钮、不能选行。比较右边是文件的能改。
func (m *area) diffDocView(d *docs.Doc) {
	m.plainDiff(d, d.Where)
	diffFooter(m.ed.RepoOf, d)
}

// plainDiff 是没有动作的 diff；出错时写为什么（sub 是第二行）。
func (m *area) plainDiff(d *docs.Doc, sub func() string) (focus func()) {
	type key struct {
		info string
		diff bool
	}
	var el wui.Element
	remake(func() key { return key{d.Info, d.DiffModel != nil} }, func(k key) {
		el = wui.Element{}
		switch {
		case k.info != "":
			message(iconAlert, k.info, sub(), theme().TextMuted)
		case k.diff:
			m.diffConflict(d)
			el = m.gedDiff(d, nil)
		default:
			wui.Spacer()
		}
	})
	return func() {
		if el != (wui.Element{}) {
			el.Focus()
		}
	}
}

// diffFooter 是 Diff 标签底部的状态行：左边是 +/− 统计和比较的两侧，右边是第几处改动。
func diffFooter(repoOf func(d *docs.Doc) *app.Repo, d *docs.Doc) {
	type stats struct {
		on             bool
		added, deleted int
	}
	t := theme()
	st := read(func() stats {
		if d.DiffModel == nil {
			return stats{}
		}
		added, deleted := d.DiffModel.Stats()
		return stats{true, added, deleted}
	})
	count := func(text func() string, c style.Color) {
		wui.Text(text).Style(style.Font(mono()), style.FontSize(capFont), style.FontWeight(600), style.TextColor(c), style.NoShrink(true))
	}
	sides := read(func() compared { return comparedOf(repoOf, d) })
	hunk := read(func() string { // 局部 | 全文、并排 | 统一在标签条上（diffTools）
		cur, n, _ := app.HunkPos(d)
		switch {
		case n == 0:
			return ""
		case cur >= 0:
			return i18n.Tf("第 %d / %d 处改动", cur+1, n)
		}
		return i18n.Tn("%d 处改动", n)
	})
	wui.Row().Style(style.Height(26), style.Padding(0, 8, 0, 10), style.Gap(8), style.Align(style.Center), style.NoShrink(true), style.BorderColor(t.Border), style.BorderWidth(1, 0, 0, 0)).Children(func() {
		wui.Show(func() bool { return st.Get().on }, func() {
			count(func() string { return fmt.Sprintf("+%d", st.Get().added) }, t.Success)
			count(func() string { return fmt.Sprintf("−%d", st.Get().deleted) }, t.Danger)
		})
		wui.Text(func() string { return sides.Get().label }).Style(style.FontSize(capFont), style.TextColor(t.TextMuted), oneLine(), style.Shrink(1)).
			Tooltip(func() string { return sides.Get().tip })
		wui.Spacer()
		wui.Show(func() bool { return hunk.Get() != "" }, func() {
			wui.Text(hunk).Style(style.FontSize(capFont), style.TextColor(t.TextMuted), style.SingleLine(true), style.NoShrink(true))
		})
	})
}

// diffTools 是 Diff 标签在标签条右端的控件：上一处 / 下一处改动（到头灰掉），
// 竖线，只看改动附近（开着 = 不是全文），并排 / 统一（图标画现在的样子，点了换），后面有"在编辑器打开"时再一道竖线。
func (m *area) diffTools(d *docs.Doc, in func(func()) func(), pencil bool) {
	type layout struct{ oneSided, unified, auto bool }
	lay, border := m.win.Layout(), theme().Border
	sep := func() {
		wui.Box().Style(style.Width(1), style.Height(14), style.Background(border), style.NoShrink(true), style.Margin(0, 3))
	}
	stuck := func(dir int) func() bool { return func() bool { return !app.CanGoToHunk(d, dir) } }
	toolButton(iconChevronUp, app.Tip(i18n.T("上一处改动"), "diff.prevHunk"), stuck(-1), in(func() { m.ops.GoToHunk(d, -1) }))
	toolButton(iconChevron, app.Tip(i18n.T("下一处改动"), "diff.nextHunk"), stuck(1), in(func() { m.ops.GoToHunk(d, 1) }))
	sep()
	toggleButton(iconFold, app.Tip(i18n.T("只看改动附近"), "diff.full"), func() bool { return !lay.FullDiff }, in(m.ed.ToggleScope))
	remake(func() layout {
		return layout{d.DiffModel.OneSided(), m.ed.DiffUnified(d), lay.Diff == workspace.DiffAuto}
	}, func(l layout) {
		switch {
		case l.oneSided: // 新文件 / 删掉的文件总是一栏，换不了
			toolButton(iconRows, i18n.T("只有一边有内容，只显示一栏"), func() bool { return true }, func() {})
		case l.unified && l.auto:
			iconButton(iconRows, app.Tip(i18n.T("放不下两栏，先排成统一；点了换成并排"), "diff.unified"), in(m.ed.ToggleLayout))
		case l.unified:
			iconButton(iconRows, app.Tip(i18n.T("统一，点了换成并排"), "diff.unified"), in(m.ed.ToggleLayout))
		default:
			iconButton(iconColumns, app.Tip(i18n.T("并排，点了换成统一"), "diff.unified"), in(m.ed.ToggleLayout))
		}
	})
	if pencil {
		sep()
	}
}

// compareLabel 说明 diff 比较的是哪两边：底栏写的字和悬停提示（空就是和字一样）。已暂存 / 未暂存写成大白话，
// git 的叫法（HEAD ↔ 索引）放进提示。
func compareLabel(ch git.Change) (string, string) {
	switch ch.Kind {
	case git.Staged:
		return i18n.T("已暂存的改动"), i18n.T("HEAD ↔ 索引")
	case git.Unstaged:
		return i18n.T("未暂存的改动"), i18n.T("索引 ↔ 工作区")
	case git.InCommit:
		if ch.Work != "" { // 审查工作树：右边是它磁盘上的文件
			return git.Short(ch.Parent) + " ↔ " + filepath.Base(ch.Work), i18n.T("和主分支分开的那个提交 ↔ 工作树里磁盘上的文件（包括没提交的改动）")
		}
		if ch.Range { // 比较两个提交：Parent 是起点
			return git.Short(ch.Parent) + " ↔ " + git.Short(ch.Commit), ""
		}
		return i18n.Tf("父提交 ↔ %s", git.Short(ch.Commit)), ""
	case git.Conflict:
		if ch.Code == 'S' {
			return i18n.T("HEAD 那边（:2）↔ 合进来的（:3）"), ""
		}
		return i18n.T("HEAD ↔ 工作区（有冲突）"), ""
	default:
		return i18n.T("新文件"), ""
	}
}
