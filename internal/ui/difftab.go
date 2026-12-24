package ui

import (
	"path/filepath"

	"github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/workspace"
)

// Diff 标签、替换预览、比较的内容：提示条、diff 本身，和标签条右端它们的控件。统计、比较的两侧、第几处改动在状态栏上（statusdoc.go）。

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
	case d.DiffEmpty():
		return viewEmpty
	case d.DiffModel != nil:
		return viewDiff
	}
	return viewNone
}

// diffContent 是 Diff 标签的内容。focused 同 content。
func (m *area) diffContent(k contentKey, focused func() bool) {
	d := k.d
	if k.view != viewLoading && k.view != viewGone {
		m.wholeBar(d)
	}
	switch k.view {
	case viewLoading:
		loadingSlow(d)
	case viewGone:
		m.diffGone(d, k.info)
	case viewSubmodule:
		subDiff(m.ops.AddSubmoduleRepo, m.ed.RepoOf, m.ops.SubmoduleWindow, d)
	case viewInfo:
		m.unseenBar(d)
		message(iconAlert, k.info, d.Where())
	case viewImageDiff:
		m.unseenBar(d)
		imageDiff(m.md, d)
	case viewEmpty:
		m.unseenBar(d)
		message(iconFile, i18n.T("这个文件是空的"), d.Where())
	case viewDiff:
		m.diffConflict(d)
		m.unseenBar(d)
		m.namesBar(d)
		el := m.gedDiff(d, func() bool { stage, unstage, discard := app.HunkOps(d); return stage || unstage || discard })
		takeFocus(el, func() bool { return focused() && m.focus.TakeFocus(app.FocusEditor) }) // 走到这个文件的 J / K 接着用
		linesBar(m.ops, d)
	default:
		wui.Spacer()
	}
}

// unseenBar 是 diff 上面那一条：两边的行里看不出来的改动（改名、权限、换行符、编码……，docs.Doc.Unseen），没有就没有这一条。
// 只有空白不同、又忽略着空白时给“显示空白改动”。
func (m *area) unseenBar(d *docs.Doc) {
	type said struct {
		text   string
		spaces bool
	}
	remake(func() said { text, spaces := d.Unseen(); return said{text, spaces} }, func(is said) {
		if is.text == "" {
			return
		}
		var right func()
		if is.spaces {
			right = func() {
				linkAction(i18n.T("显示空白改动"), app.Tip(i18n.T("不再忽略行首行尾的空白，所有 Diff 都跟着"), "diff.ignoreTrim"), nil, m.ed.ToggleDiffTrim)
			}
		}
		noticeBar(barNote, iconInfo, is.text, right)
	})
}

// diffGone 是改动已经不在了的 Diff（暂存、丢弃了最后一处）：去哪了（why，没过 i18n），和接着看的下一个文件。不自己换过去：
// 换不换由用户说，J 也走过去。
func (m *area) diffGone(d *docs.Doc, why string) {
	type next struct {
		dir  int
		name string
	}
	emptyNote(iconCheck, i18n.T(why), d.Where(), faintIcon(theme()), func() {
		remake(func() next { dir, name := m.ops.AfterGone(d); return next{dir, name} }, func(n next) {
			label, id := i18n.Tf("下一个文件：%s", n.name), "diff.nextHunk"
			if n.dir < 0 {
				label, id = i18n.Tf("上一个文件：%s", n.name), "diff.prevHunk"
			}
			if n.dir != 0 {
				pushButton(app.Tip(label, id), btnPlain).OnClick(func() { m.ops.GoToHunk(d, n.dir) })
			}
		})
	})
}

// diffDocView 是替换预览、比较共用的内容：没有暂存 / 丢弃按钮、不能选行。比较右边是文件的能改。
func (m *area) diffDocView(d *docs.Doc) { m.plainDiff(d, d.Where) }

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
			message(iconAlert, k.info, sub())
		case k.diff:
			m.diffConflict(d)
			m.unseenBar(d)
			m.namesBar(d)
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

// diffTools 是 Diff 标签在标签条右端的控件：上一处 / 下一处改动（到头灰掉），
// 竖线，只看改动附近（开着 = 不是全文），并排 / 统一（图标画现在的样子，点了换），后面有"在编辑器打开"时再一道竖线。
func (m *area) diffTools(d *docs.Doc, in func(func()) func(), pencil bool) {
	type layout struct{ oneSided, unified, auto bool }
	lay, border := m.win.Layout(), theme().Border
	sep := func() {
		wui.Box().Style(style.Width(1), style.Height(16), style.Background(border), style.NoShrink(true), style.Margin(0, 4))
	}
	stuck := func(dir int) func() bool { return func() bool { return !m.ops.CanGoToHunk(d, dir) } }
	toolButton(iconChevronUp, app.Tip(i18n.T("上一处改动"), "diff.prevHunk"), stuck(-1), in(func() { m.ops.GoToHunk(d, -1) }))
	toolButton(iconChevron, app.Tip(i18n.T("下一处改动"), "diff.nextHunk"), stuck(1), in(func() { m.ops.GoToHunk(d, 1) }))
	sep()
	remake(func() layout {
		return layout{d.DiffModel.OneSided(), m.ed.DiffUnified(d), lay.Diff == workspace.DiffAuto}
	}, func(l layout) {
		if l.oneSided { // 新文件 / 删掉的文件整个都是改动
			toolButton(iconFold, i18n.T("整个文件都是改动，没有可折的行"), func() bool { return true }, func() {})
		} else {
			toggleButton(iconFold, app.Tip(i18n.T("只看改动附近"), "diff.full"), func() bool { return !lay.FullDiff }, in(m.ed.ToggleScope))
		}
		switch {
		case l.oneSided: // 总是一栏，换不了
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

// compareLabel 说明 diff 比较的是哪两边：状态栏写的字和悬停提示（空就是和字一样）。已暂存 / 未暂存写成大白话，
// git 的叫法（HEAD ↔ 索引）放进提示。
func compareLabel(ch git.Change) (string, string) {
	switch ch.Kind {
	case git.Staged:
		return i18n.T("已暂存的改动"), i18n.T("HEAD ↔ 索引")
	case git.Unstaged:
		only := i18n.T("未暂存的改动：索引 ↔ 工作区")
		switch ch.Code { // 只有一边有内容的和没跟踪的一样，说这个文件怎么了
		case 'D':
			return i18n.T("删掉的文件"), only
		case 'A': // git add -N
			return i18n.T("新文件"), only
		}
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
