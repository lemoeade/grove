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

// problemsTabLabel 是底栏标签上的字：“问题 N”，N 是错误 + 警告（提示不算）；没有为“问题”。
func problemsTabLabel(problemList func() (list []problems.Problem, errs int, warns int)) string {
	_, errs, warns := problemList()
	if n := errs + warns; n > 0 {
		return i18n.Tf("问题 %d", n)
	}
	return i18n.T("问题")
}

// problemsHeader 是在问题页时标题行右边的：在跑时一句“正在检查 go…”，重新检查当前文件、清空。
func (b *bottomPanel) problemsHeader() {
	running := read(func() string {
		if run := b.probs.LintRunning(); len(run) > 0 {
			return i18n.Tf("正在检查 %s…", i18n.List(run))
		}
		return ""
	})
	wui.Show(func() bool { return running.Get() != "" }, func() {
		wui.Text(running).Style(style.FontSize(capFont), style.TextColor(style.Palette.TextMuted), oneLine(), style.Shrink(1), style.Margin(0, 6, 0, 0))
	})
	toolButton(iconRefresh, app.Tip(i18n.T("重新检查当前文件"), "lint.run"), func() bool {
		cur := b.ed.CurrentDoc()
		return !problems.CanLint(cur) || b.probs.Linting(cur)
	}, func() { b.app.Exec("lint.run") })
	when(b.probs.HasProblems, func() { iconButton(iconTrash, i18n.T("清空"), b.probs.ClearProblems) })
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

// problemRowsOf 把问题按文件分段，每段前面一行标题。list 已经按 仓库 → 文件 → 行 排好。
func problemRowsOf(list []problems.Problem, dir func(problems.Problem) string) []probRow {
	var out []probRow
	seen, head := map[problems.Problem]int{}, 0
	for i, q := range list {
		if i == 0 || q.Root != list[i-1].Root || q.Rel != list[i-1].Rel {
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
// 单击开到那一行（预览标签），双击 / 回车固定。
// 选中的行号记在应用里（sel）。
func problemsPanel(set *workspace.Settings, ws *wsView, sel func() *int, actProbs problems.Mod) {
	when(func() bool { list, _, _ := actProbs.ProblemList(); return len(list) == 0 }, func() {
		sub := app.KeyHint("lint.run", "开着“保存时检查”时保存后列在这里，或按 %s 检查当前文件", "开着“保存时检查”（设置 → 格式化）时保存后列在这里，或用命令面板“检查当前文件”")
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
		return problemRowsOf(list, actProbs.ProblemDir)
	}, slices.Equal)
	cur := wui.NewSignal(probKey{})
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
			wui.Row().Style(style.Height(treeRowH), style.Padding(0, 8, 0, 22), style.Gap(6), style.Align(style.Center)).Children(func() {
				wui.Icon(ic).Style(style.FontSize(iconRow), onAccentText(on, col), style.NoShrink(true))
				msg, _, _ := strings.Cut(q.Msg, "\n")
				wui.Text(msg).Style(style.FontSize(noteFont), onAccentText(on, t.Text), oneLine(), style.Shrink(1))
				if q.Source != "" {
					wui.Text(q.Source).Style(style.FontSize(capFont), muted, style.SingleLine(true), style.NoShrink(true))
				}
				wui.Text(q.At()).Style(style.FontSize(capFont), muted, style.SingleLine(true), style.NoShrink(true))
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
	lookList(lk, list, true).Style(style.Width(style.Fill), style.Height(style.Fill), style.Padding(4))
	list.TrackScroll(ws.scroll(app.ListProblems))
	// 应用记的是第几条问题，列表记的是键
	indexOf := func(k probKey) int {
		for _, r := range rows.Peek() {
			if !r.head && r.key() == k {
				return r.i
			}
		}
		return -1
	}
	keyAt := func(i int) probKey {
		for _, r := range rows.Peek() {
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
	was, of := -1, which.Peek()
	onBeat(func() { // 应用换了选中的行；或者列表变了，选中的还是原来那一条
		if i := *sel(); i != was {
			cur.Set(keyAt(i))
		} else if i >= 0 && of != which.Peek() {
			*sel() = indexOf(cur.Peek())
		}
		was, of = *sel(), which.Peek()
	})
}

// problemHead 是一个文件的标题行：图标、文件名、在哪、几条。贴在顶上时要不透明的底。
func problemHead(set *workspace.Settings, it probRow) {
	t := theme()
	name := path.Base(filepath.ToSlash(it.q.Abs()))
	wui.Row().Style(style.Height(treeRowH), style.Padding(0, 8, 0, 4), style.Gap(5), style.Align(style.Center), style.Background(sideBg(t))).Children(func() {
		fileGlyph(set, name, nil)
		wui.Text(name).Style(style.FontSize(noteFont), style.FontWeight(600), oneLine(), style.Shrink(1))
		if it.dir != "" {
			wui.Text(it.dir).Style(style.FontSize(capFont), style.TextColor(t.TextMuted), oneLine(), style.Shrink(2))
		}
		pill(strconv.Itoa(it.n), t.TextMuted, nil)
	})
}

// problemStatus 是状态栏左边的问题计数（有错误或警告才有）：错误时红、只有警告时灰，点开问题面板。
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
		col := style.Palette.TextMuted
		if c.errs > 0 {
			col = style.Palette.Danger
		}
		wui.Row().Style(style.Gap(3), style.Align(style.Center), style.NoShrink(true), style.Hover(style.Opacity(0.8))).
			Label(i18n.Tn("%d 个问题", n)).Tooltip(app.Tip(i18n.Tn("%d 个问题 · 点开问题面板", n), "view.problems")).Children(func() {
			wui.Icon(iconAlert).Style(style.FontSize(iconInline), style.TextColor(col))
			wui.Text(strconv.Itoa(n)).Style(style.FontSize(capFont), style.FontWeight(500), style.TextColor(col), style.SingleLine(true))
		}).OnClick(func() { exec("view.problems") })
	})
}
