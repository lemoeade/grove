package ui

import (
	"slices"
	"strconv"

	"github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/app/problems"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/text"
	"github.com/lemoeade/grove/internal/workspace"
)

// 问题：检查命令（app/problems）报的问题。底栏第三页列所有仓库的，按 仓库 → 文件 → 行 排；
// 状态栏左边一个计数，点开这一页；编辑器里的波浪线、悬停、滚动条标记是 mygo 编辑器自带的诊断（problems.Mod.SyncProblems 交过去）。

// problemsTabLabel 是底栏标签上的字：“问题 N”，N 是错误 + 警告（提示不算）；没有为“问题”。
func problemsTabLabel(problemList func() (list []problems.Problem, errs int, warns int)) string {
	_, errs, warns := problemList()
	if n := errs + warns; n > 0 {
		return i18n.Tf("问题 %d", n)
	}
	return i18n.T("问题")
}

// problemsHeader 是在问题页时标题行右边的：在跑时一句“正在检查 go…”，重新检查当前文件、清空。
func problemsHeader(actProbs problems.Mod, actEd app.EdMod, actApp execActs) {
	running := read(func() string {
		if run := actProbs.LintRunning(); len(run) > 0 {
			return i18n.Tf("正在检查 %s…", i18n.List(run))
		}
		return ""
	})
	wui.Show(func() bool { return running.Get() != "" }, func() {
		wui.Text(running).Style(style.FontSize(11), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.Shrink(1), style.Margin(0, 6, 0, 0))
	})
	toolButton(iconRefresh, app.Tip(i18n.T("重新检查当前文件"), "lint.run"), func() bool {
		cur := actEd.CurrentDoc()
		return !problems.CanLint(cur) || actProbs.Linting(cur)
	}, func() { actApp.Exec("lint.run") })
	when(actProbs.HasProblems, func() { iconButton(iconTrash, i18n.T("清空"), actProbs.ClearProblems) })
}

// probRow 是问题列表的一行：nth 是前面有几条一模一样的（键要各不相同），place 是它在哪。
type probRow struct {
	q     problems.Problem
	nth   int
	place string
}

type probKey struct {
	q   problems.Problem
	nth int
}

func (r probRow) key() probKey { return probKey{r.q, r.nth} }

// sevIcon 是问题严重程度的图标和颜色：错误红叉、警告黄三角（圆里的感叹号）、提示灰 i。
func sevIcon(t *wui.Theme, s text.Severity) (*wui.SVG, style.Color) {
	switch s {
	case text.SeverityError:
		return iconCircleX, t.Danger
	case text.SeverityWarning:
		return iconAlert, t.Warning
	}
	return iconInfo, t.TextMuted
}

// problemsPanel 是底栏的问题页：一条一行，图标、位置（灰）、信息、命令名（右边，灰）。单击开到那一行（预览标签），双击 / 回车固定。
// 选中的行号记在应用里（sel）。
func problemsPanel(set *workspace.Settings, ws *wsView, sel func() *int, actProbs problems.Mod) {
	when(func() bool { list, _, _ := actProbs.ProblemList(); return len(list) == 0 }, func() {
		sub := app.KeyHint("lint.run", "开着“保存时检查”时保存后列在这里，或按 %s 检查当前文件", "开着“保存时检查”（设置 → 格式化）时保存后列在这里，或右键编辑器“检查”")
		message(iconCheck, i18n.T("没有问题"), sub, style.Palette.TextMuted)
	}, func() { problemRows(set, ws, sel, actProbs) })
}

func problemRows(set *workspace.Settings, ws *wsView, sel func() *int, actProbs problems.Mod) {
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
		out, seen := make([]probRow, len(list)), map[problems.Problem]int{}
		for i, q := range list {
			out[i] = probRow{q, seen[q], actProbs.ProblemPlace(q)}
			seen[q]++
		}
		return out
	}, slices.Equal)
	cur := wui.NewSignal(probKey{})
	t := theme()
	lk := newListLook(set, 0)
	list := wui.List(rows, probRow.key, func(it probRow, r wui.ListRow) {
		q := it.q
		on := lk.on(r)
		muted := onColor(on, t.TextMuted, t.AccentText.Alpha(0.75))
		ic, col := sevIcon(t, q.Sev)
		r.Element().Tooltip(q.Msg).OnClick(func() { actProbs.OpenProblem(q, false) }) // 点已经选着的那行也再开一次
		lk.row(r, func() {
			wui.Row().Style(style.Padding(3, 8), style.Gap(8), style.Align(style.Center)).Children(func() {
				wui.Icon(ic).Style(style.FontSize(iconRow), onAccentText(on, col), style.NoShrink(true))
				wui.Text(it.place).Style(style.FontSize(11), muted, style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.NoShrink(true), style.MaxWidth(360))
				wui.Text(q.Msg).Style(style.FontSize(noteFont), onAccentText(on, t.Text), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.Grow(1), style.Basis(0))
				if q.Source != "" {
					wui.Text(q.Source).Style(style.FontSize(10.5), muted, style.SingleLine(true), style.NoShrink(true))
				}
			})
		})
	}).Select(cur).RowLabel(func(it probRow) string { return it.place + " " + it.q.Msg }).
		OnActivate(func(it probRow) { actProbs.OpenProblem(it.q, true) })
	lookList(lk, list, true).Style(style.Width(style.Fill), style.Height(style.Fill), style.Padding(4))
	list.TrackScroll(ws.scroll(app.ListProblems))
	indexOf := func(k probKey) int {
		return slices.IndexFunc(rows.Peek(), func(r probRow) bool { return r.key() == k })
	}
	list.OnChange(func() { // 方向键、点击换了行
		if i := indexOf(cur.Peek()); i >= 0 {
			*sel() = i
			actProbs.OpenProblem(rows.Peek()[i].q, false)
		}
	})
	was, of := -1, which.Peek()
	onBeat(func() { // 应用换了选中的行；或者列表变了，选中的还是原来那一条
		if i := *sel(); i != was {
			k := probKey{}
			if l := rows.Peek(); i >= 0 && i < len(l) {
				k = l[i].key()
			}
			cur.Set(k)
		} else if i >= 0 && of != which.Peek() {
			*sel() = indexOf(cur.Peek())
		}
		was, of = *sel(), which.Peek()
	})
}

// problemStatus 是状态栏左边的问题计数（有错误或警告才有）：错误时红、只有警告时黄，点开问题面板。
func problemStatus(exec func(id string), problemList func() (list []problems.Problem, errs int, warns int)) {
	type count struct{ errs, warns int }
	remake(func() count {
		_, errs, warns := problemList()
		return count{errs, warns}
	}, func(c count) {
		n := c.errs + c.warns
		if n == 0 {
			return
		}
		col := style.Palette.Warning
		if c.errs > 0 {
			col = style.Palette.Danger
		}
		wui.Row().Style(style.Gap(3), style.Align(style.Center), style.NoShrink(true), style.Hover(style.Opacity(0.8))).
			Label(i18n.Tn("%d 个问题", n)).Tooltip(app.Tip(i18n.Tn("%d 个问题 · 点开问题面板", n), "view.problems")).Children(func() {
			wui.Icon(iconAlert).Style(style.FontSize(iconInline), style.TextColor(col))
			wui.Text(strconv.Itoa(n)).Style(style.FontSize(10.5), style.FontWeight(500), style.TextColor(col), style.SingleLine(true))
		}).OnClick(func() { exec("view.problems") })
	})
}
