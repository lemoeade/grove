package ui

import (
	"strconv"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/app/problems"
	"github.com/lemoeade/grove/internal/docs"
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

// problemsHeaderProbsActs 是 problemsHeader 要问题模块做的事（problems.Mod 满足它）。
type problemsHeaderProbsActs interface {
	ClearProblems()
	HasProblems() bool
	LintRunning() []string
	Linting(d *docs.Doc) bool
}

// problemsHeaderEdActs 是 problemsHeader 要编辑器模块做的事（app.EdMod 满足它）。
type problemsHeaderEdActs interface {
	CurrentDoc() *docs.Doc
}

// problemsHeaderAppActs 是 problemsHeader 要应用做的事（*app.App 满足它）。
type problemsHeaderAppActs interface {
	Exec(id string)
}

// problemsHeader 是在问题页时标题行右边的：在跑时一句“正在检查 go…”，重新检查当前文件、清空。
func problemsHeader(actProbs problemsHeaderProbsActs, actEd problemsHeaderEdActs, actApp problemsHeaderAppActs, c *wui.Context) {
	t := c.Theme()
	if run := actProbs.LintRunning(); len(run) > 0 {
		wui.Text(c, i18n.Tf("正在检查 %s…", i18n.List(run))).FontSize(11).TextColor(t.TextMuted).SingleLine().Ellipsis("…").
			MinWidth(0).Shrink(1).Margin(0, 6, 0, 0)
	}
	cur := actEd.CurrentDoc()
	toolButton(c, iconRefresh, app.Tip(i18n.T("重新检查当前文件"), "lint.run"), !problems.CanLint(cur) || actProbs.Linting(cur), func() { actApp.Exec("lint.run") })
	if actProbs.HasProblems() {
		iconButton(c, iconTrash, i18n.T("清空"), actProbs.ClearProblems)
	}
}

// sevIcon 是问题严重程度的图标和颜色：错误红叉、警告黄三角（圆里的感叹号）、提示灰 i。
func sevIcon(t *wui.Theme, s text.Severity) (*wui.SVG, wui.Color) {
	switch s {
	case text.SeverityError:
		return iconCircleX, t.Danger
	case text.SeverityWarning:
		return iconAlert, t.Warning
	}
	return iconInfo, t.TextMuted
}

// problemsAppActs 是 problemsPanel 要应用做的事（*app.App 满足它）。
type problemsAppActs interface {
	ListSel(l app.ListID, r *app.Repo) *int
}

// problemsProbsActs 是 problemsPanel 要问题模块做的事（problems.Mod 满足它）。
type problemsProbsActs interface {
	OpenProblem(q problems.Problem, pin bool)
	ProblemList() (list []problems.Problem, errs int, warns int)
	ProblemPlace(q problems.Problem) string
}

// problemsPanel 是底栏的问题页：一条一行，图标、位置（灰）、信息、命令名（右边，灰）。单击开到那一行（预览标签），双击 / 回车固定。
func problemsPanel(set *workspace.Settings, ws *wsView, probs *problems.State, actApp problemsAppActs, actProbs problemsProbsActs, c *wui.Context) {
	t := c.Theme()
	list, _, _ := actProbs.ProblemList()
	n := len(list)
	if n == 0 {
		sub := app.KeyHint("lint.run", "开着“保存时检查”时保存后列在这里，或按 %s 检查当前文件", "开着“保存时检查”（设置 → 格式化）时保存后列在这里，或右键编辑器“检查”")
		message(c, iconCheck, i18n.T("没有问题"), sub, t.TextMuted)
		return
	}
	ws.probList.Key = func(i int) any { return list[i] }
	ws.probList.Label = func(i int) string { return actProbs.ProblemPlace(list[i]) + " " + list[i].Msg }
	ws.probList.Selected = actApp.ListSel(app.ListProblems, nil)
	l := newListLook(set, c, 0)
	var el wui.Element
	again := false // 这一帧单击了某一行（点已经选着的那行不算 Changed，也要再开一次）
	l.build(c, func() {
		el = wui.List(c.Key("problems"), &ws.probList, n).Fill().PaddingX(4).PaddingY(4).Rows(l.rows(func(row wui.ListRow) {
			q := list[row.Index]
			c := row.Context
			sel := onAccent(set, row.Selected())
			muted, fg := c.Theme().TextMuted, c.Theme().Text
			if sel {
				muted, fg = c.Theme().AccentText.Alpha(0.75), c.Theme().AccentText
			}
			ic, col := sevIcon(t, q.Sev)
			if sel {
				col = fg
			}
			r := wui.Row(c).Padding(3, 8).Gap(8).AlignItems(wui.Center).Tooltip(q.Msg)
			if r.RowDoubleClicked() {
				actProbs.OpenProblem(q, true)
			} else if r.RowClicked() {
				again = true
			}
			r.Children(func() {
				wui.Icon(c, ic).FontSize(iconRow).TextColor(col).Shrink(0)
				wui.Text(c, actProbs.ProblemPlace(q)).FontSize(11).TextColor(muted).SingleLine().Ellipsis("…").MinWidth(0).Shrink(0).MaxWidth(360)
				wui.Text(c, q.Msg).FontSize(noteFont).TextColor(fg).SingleLine().Ellipsis("…").MinWidth(0).Grow(1).Basis(0)
				if q.Source != "" {
					wui.Text(c, q.Source).FontSize(10.5).TextColor(muted).SingleLine().Shrink(0)
				}
			})
		}))
	})
	if i := probs.Sel; i >= 0 && i < n && (el.Changed() || el.Submitted() || again) {
		actProbs.OpenProblem(list[i], el.Submitted())
	}
}

// problemStatus 是状态栏左边的问题计数（有错误或警告才有）：错误时红、只有警告时黄，点开问题面板。
func problemStatus(exec func(id string), problemList func() (list []problems.Problem, errs int, warns int), c *wui.Context) {
	_, errs, warns := problemList()
	n := errs + warns
	if n == 0 {
		return
	}
	t := c.Theme()
	col := t.Warning
	if errs > 0 {
		col = t.Danger
	}
	tip := app.Tip(i18n.Tn("%d 个问题 · 点开问题面板", n), "view.problems")
	x := wui.Row(c).Gap(3).AlignItems(wui.Center).Shrink(0).Label(i18n.Tn("%d 个问题", n)).Tooltip(tip)
	x.Children(func() {
		wui.Icon(c, iconAlert).FontSize(iconInline).TextColor(col)
		wui.Text(c, strconv.Itoa(n)).FontSize(10.5).FontWeight(500).TextColor(col).SingleLine()
	})
	if x.Hovered() {
		x.Opacity(0.8)
	}
	if x.Clicked() {
		exec("view.problems")
	}
}
