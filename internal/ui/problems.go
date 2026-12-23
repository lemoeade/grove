package ui

import (
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/app/problems"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/text"
	"github.com/lemoeade/grove/internal/workspace"
)

// 问题：检查命令和语言服务器报的（app/problems）。底栏第三页列所有仓库的，一个文件一段，按 仓库 → 文件 → 行 排；
// 状态栏左边一个计数，点开这一页；编辑器里的波浪线、悬停、滚动条标记是 mygo 编辑器自带的诊断（problems.Mod.SyncProblems 交过去）。

// problemsHeader 是在问题页时标题行右边的：在跑时一句“正在检查 go…”（text 为假是没地方写），只看错误，重新检查当前文件，清空。
// 标题行太窄时这几个在“更多”里（problemItems）。
func (b *bottomPanel) problemsHeader(text func() bool) {
	running := read(func() string {
		if run := b.probs.LintRunning(); len(run) > 0 {
			return i18n.Tf("正在检查 %s…", i18n.List(run))
		}
		return ""
	})
	wui.Show(func() bool { return text() && running.Get() != "" }, func() {
		wui.Text(running).Style(style.FontSize(capFont), style.TextColor(style.Palette.TextMuted), oneLine(), style.Shrink(1), style.Margin(0, 6, 0, 0))
	})
	errsOnly := b.errsOnly()
	when(func() bool { return b.probs.HasProblems() || errsOnly.Get() }, func() {
		toggleButton(iconCircleX, i18n.T("只看错误"), errsOnly.Get, func() { errsOnly.Set(!errsOnly.Peek()) })
	})
	toolButton(iconRefresh, app.Tip(i18n.T("重新检查当前文件"), "lint.run"), b.noLint, func() { b.app.Exec("lint.run") })
	when(b.probs.HasProblems, func() { iconButton(iconTrash, i18n.T("清空"), b.probs.ClearProblems) })
}

// problemItems 是标题行太窄时“更多”里的那几个，和 problemsHeader 的按钮一样。
func (b *bottomPanel) problemItems(m menu) {
	errsOnly := b.errsOnly()
	m.Item(i18n.T("只看错误")).Checked(errsOnly.Peek()).Do(func() { errsOnly.Set(!errsOnly.Peek()) })
	shortcut(m.Item(i18n.T("重新检查当前文件")).Disabled(b.noLint()), "lint.run").Do(func() { b.app.Exec("lint.run") })
	m.Item(i18n.T("清空问题")).Disabled(!b.probs.HasProblems()).Do(b.probs.ClearProblems)
}

// errsOnly 是问题页“只看错误”开没开。
func (b *bottomPanel) errsOnly() *wui.Signal[bool] { return wsOf(b.win, b.wsp).probs.errsOnly }

// noLint 是当前文件现在检查不了：没有文件、没有检查它的命令，或者正在检查。
func (b *bottomPanel) noLint() bool {
	cur := b.ed.CurrentDoc()
	return !problems.CanLint(cur) || b.probs.Linting(cur)
}

// probRow 是问题列表的一行：一条问题，或者（head）一个文件的标题行，q 是这个文件的第一条，n 是它有几条。
// i 是这条在 ProblemList 里的下标，nth 是前面有几条一模一样的（键要各不相同）。
type probRow struct {
	head bool
	q    problems.Problem
	i    int
	nth  int
	n    int
	dir  string // 标题行：在哪个仓库、哪个目录
}

type probKey struct {
	head bool
	q    problems.Problem
	nth  int
}

func (r probRow) key() probKey {
	if r.head {
		return probKey{head: true, q: problems.Problem{Root: r.q.Root, Rel: r.q.Rel}}
	}
	return probKey{q: r.q, nth: r.nth}
}

// problemRowsOf 把问题按文件分段，每段前面一行标题。list 已经按 仓库 → 文件 → 行 排好；errsOnly 时只要错误，标题行上的数也只数错误。
func problemRowsOf(list []problems.Problem, dir func(problems.Problem) string, errsOnly bool) []probRow {
	var out []probRow
	seen, head := map[problems.Problem]int{}, -1
	for i, q := range list {
		if errsOnly && q.Sev != text.SeverityError {
			continue
		}
		if head < 0 || q.Root != out[head].q.Root || q.Rel != out[head].q.Rel {
			head = len(out)
			out = append(out, probRow{head: true, q: q, dir: dir(q)})
		}
		out[head].n++
		out = append(out, probRow{q: q, i: i, nth: seen[q]})
		seen[q]++
	}
	return out
}

// sevIcon 是问题严重程度的图标和颜色：错误红叉、警告灰的感叹号、提示灰 i（黄色只给编辑器里的波浪线）。
func sevIcon(t *wui.Theme, s text.Severity) (*wui.SVG, style.Color) {
	switch s {
	case text.SeverityError:
		return iconCircleX, t.Danger
	case text.SeverityWarning:
		return iconAlert, t.TextMuted
	}
	return iconInfo, t.TextMuted
}

// problemsPanel 是底栏的问题页：一个文件一段，标题行贴在顶上；一条一行，图标、信息，后面灰的是来源和行列。
// 单击开到那一行（预览标签），双击 / 回车固定。一条也没有时能检查当前文件、去设置里开“保存时检查”；只看错误又没有错误时说有几条没列。
// 选中的行号记在应用里（sel）。
func (b *bottomPanel) problemsPanel(sel func() *int) {
	errsOnly := b.errsOnly()
	type face struct {
		none bool
		rest int // 只看错误、没有错误时：别的有几条
	}
	remake(func() face {
		list, errs, _ := b.probs.ProblemList()
		if errsOnly.Get() && errs == 0 && len(list) > 0 {
			return face{rest: len(list)}
		}
		return face{none: len(list) == 0}
	}, func(f face) {
		switch {
		case f.none:
			emptyNote(iconCheck, i18n.T("没有问题"), i18n.T("检查命令和语言服务器发现的问题列在这里"), faintIcon(theme()), func() {
				wui.Row().Style(style.Gap(8)).Children(func() {
					pushButton(i18n.T("检查当前文件"), btnPlain).Tooltip(app.Tip(i18n.T("检查当前文件"), "lint.run")).Disabled(read(b.noLint)).OnClick(func() { b.app.Exec("lint.run") })
					pushButton(i18n.T("打开设置"), btnPlain).Tooltip(i18n.T("设置里的“格式化和检查”：保存时检查和检查命令")).OnClick(func() { openSettings(b.win.Proc, b.app, formatPageName) })
				})
			})
		case f.rest > 0:
			emptyNote(iconCheck, i18n.T("没有错误"), i18n.Tn("另有 %d 个警告和提示没列出来", f.rest), faintIcon(theme()), func() {
				pushButton(i18n.T("全部列出"), btnPlain).OnClick(func() { errsOnly.Set(false) })
			})
		default:
			problemRows(b.win.Settings(), wsOf(b.win, b.wsp), sel, b.probs)
		}
	})
}

// probView 是问题页的视图状态，跟着工作区，不存盘：换到别的页、收起底栏再回来都还在。
type probView struct {
	errsOnly *wui.Signal[bool]    // 只看错误
	cur      *wui.Signal[probKey] // 选中的是哪一条
	was      int                  // 上次对的时候应用记的是第几条（没有是 -1）
	of       *problems.Problem    // 上次对的时候是哪一份列表
}

func problemRows(set *workspace.Settings, ws *wsView, sel func() *int, actProbs problems.Mod) {
	pv := &ws.probs
	// 列表排好就不改（变了换一份新的），所以看是不是同一份就知道要不要重来
	which := read(func() *problems.Problem {
		if list, _, _ := actProbs.ProblemList(); len(list) > 0 {
			return &list[0]
		}
		return nil
	})
	rows := wui.NewMemoFunc(func() []probRow {
		which.Get()
		list, _, _ := actProbs.ProblemList()
		return problemRowsOf(list, actProbs.ProblemDir, pv.errsOnly.Get())
	}, slices.Equal)
	cur := pv.cur
	t := theme()
	lk := newListLook(set)
	list := wui.List(rows, probRow.key, func(it probRow, r wui.ListRow) {
		if it.head {
			problemHead(set, it)
			return
		}
		q := it.q
		on := lk.on(r)
		muted := mutedText(on)
		ic, col := sevIcon(t, q.Sev)
		r.Element().Tooltip(q.Msg).OnClick(func() { actProbs.OpenProblem(q, false) }) // 点已经选着的那行也再开一次
		lk.row(r, func() {
			wui.Row().Style(style.Height(treeRowH), style.Padding(0, sidePadR, 0, sideRowX), style.Gap(6), style.Align(style.Center)).Children(func() {
				wui.Icon(ic).Style(style.FontSize(iconRow), onAccentText(on, col), style.NoShrink(true))
				msg, _, _ := strings.Cut(q.Msg, "\n")
				wui.Text(msg).Style(style.FontSize(bodyFont), onAccentText(on, t.Text), oneLine(), style.Shrink(1))
				if q.Source != "" {
					wui.Text(q.Source).Style(style.FontSize(noteFont), muted, style.SingleLine(true), style.NoShrink(true))
				}
				wui.Text(q.At()).Style(style.FontSize(noteFont), muted, style.SingleLine(true), style.NoShrink(true))
			})
		})
	}).Select(cur).Header(func(it probRow) bool { return it.head }).RowLabel(func(it probRow) string {
		if it.head {
			return path.Base(filepath.ToSlash(it.q.Abs())) + i18n.Comma() + i18n.Tn("%d 个问题", it.n)
		}
		return actProbs.ProblemPlace(it.q) + " " + it.q.Msg
	}).OnActivate(func(it probRow) {
		if !it.head {
			actProbs.OpenProblem(it.q, true)
		}
	})
	lookList(lk, list, true).Style(style.Width(style.Fill), style.Height(style.Fill), style.Padding(4, 0))
	list.TrackScroll(ws.scroll(app.ListProblems))
	// 应用记的是第几条问题，列表记的是键。两边对的时候都按整份列表：选中的那条没列出来（只看错误）时一行也不亮，再列出来还是它
	all := func() []probRow {
		if !pv.errsOnly.Peek() {
			return rows.Peek()
		}
		list, _, _ := actProbs.ProblemList()
		return problemRowsOf(list, actProbs.ProblemDir, false)
	}
	indexOf := func(k probKey) int {
		for _, r := range all() {
			if !r.head && r.key() == k {
				return r.i
			}
		}
		return -1
	}
	keyAt := func(i int) probKey {
		for _, r := range all() {
			if !r.head && r.i == i {
				return r.key()
			}
		}
		return probKey{}
	}
	list.OnChange(func() { // 方向键、点击换了行
		if i := indexOf(cur.Peek()); i >= 0 {
			*sel() = i
			actProbs.OpenProblem(cur.Peek().q, false)
		}
	})
	onBeat(func() { // 应用换了选中的行；或者列表变了（这一页没画着的时候也算），选中的还是原来那一条
		if i := *sel(); i != pv.was {
			cur.Set(keyAt(i))
		} else if i >= 0 && pv.of != which.Peek() {
			*sel() = indexOf(cur.Peek())
		}
		pv.was, pv.of = *sel(), which.Peek()
	})
}

// problemHead 是一个文件的标题行：图标、文件名、在哪、几条。贴在顶上时要不透明的底。
func problemHead(set *workspace.Settings, it probRow) {
	t := theme()
	name := path.Base(filepath.ToSlash(it.q.Abs()))
	wui.Row().Style(style.Height(treeRowH), style.Padding(0, sidePadR, 0, sideTextX), style.Gap(6), style.Align(style.Center), style.Background(editorBg(t))).Children(func() {
		fileGlyph(set, name, nil)
		wui.Text(name).Style(style.FontSize(bodyFont), style.FontWeight(600), oneLine(), style.Shrink(1))
		if it.dir != "" {
			wui.Text(it.dir).Style(style.FontSize(noteFont), style.TextColor(t.TextMuted), oneLine(), style.Shrink(2))
		}
		pill(strconv.Itoa(it.n), t.TextMuted, nil)
	})
}

// problemStatus 是状态栏左边的问题计数（有错误或警告才有）：错误和警告各数各的，图标和颜色跟问题面板里一样；点开问题面板。
func problemStatus(exec func(id string), problemList func() (list []problems.Problem, errs int, warns int)) {
	type count struct{ errs, warns int }
	remake(func() count {
		_, errs, warns := problemList()
		return count{errs, warns}
	}, func(c count) {
		var said []string
		if c.errs > 0 {
			said = append(said, i18n.Tn("%d 个错误", c.errs))
		}
		if c.warns > 0 {
			said = append(said, i18n.Tn("%d 个警告", c.warns))
		}
		if len(said) == 0 {
			return
		}
		what := i18n.List(said)
		statusItem(true).Label(what).Tooltip(app.Tip(i18n.Tf("%s · 点开问题面板", what), "view.problems")).Children(func() {
			count := func(sev text.Severity, n int) {
				if n > 0 {
					ic, col := sevIcon(theme(), sev)
					wui.Icon(ic).Style(style.FontSize(iconInline), style.TextColor(col), style.NoShrink(true))
					statusText(strconv.Itoa(n)).Style(style.TextColor(col))
				}
			}
			count(text.SeverityError, c.errs)
			count(text.SeverityWarning, c.warns)
		}).OnClick(func() { exec("view.problems") })
	})
}
