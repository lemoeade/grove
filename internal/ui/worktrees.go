package ui

import (
	"path/filepath"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/i18n"
)

// Git 栏仓库段里的"工作树"块：块头在段头下面、改动分组上面，展开后每个别的工作树一行。
// 每行是 Git 栏列表里能选中的一行：单击或 ↑↓ 停上去在右栏看它的分支历史，双击或回车在工作区中打开，
// 右键是锁定 / 移除 / 清理之类。

// worktreesHeader 是工作树组头（高 26）：箭头、"工作树"、个数，和已暂存 / 改动两组一样；收起时右边放组里
// 最需要你的那一档的符号（等你 / 运行中 / 可合并，没有就不放），右边是新建和更多。
func worktreesHeader(actGit app.GitMod, actWt app.WtMod, el wui.Element, r *app.Repo) {
	open := func() bool { return actGit.WtShown(r) }
	foldHeader(el, i18n.T("工作树"), func() int { return len(r.Wt.List) }, open, func() { actGit.ToggleWorktrees(r) }, nil, func() {
		type top struct {
			st app.WtState
			ok bool
		}
		remake(func() top {
			if st, ok := actGit.WtGroupTop(r); ok && !open() {
				return top{st, true}
			}
			return top{}
		}, func(v top) {
			if v.ok {
				wtMarkBox(v.st)
			}
		})
		when(func() bool { return r.Wt.Loading }, func() { wui.Spinner() })
		squareButton(iconPlus, i18n.T("新建工作树…"), app.Tip(i18n.T("新建工作树…（git worktree add）"), "git.newWorktree"),
			toolSize, iconRow, func() bool { return r.Err != nil || !r.Loaded }, func() { actWt.NewWorktree(r) })
		more := wui.ButtonBase().Style(toolStyle(false), s.Width(toolSize), s.Height(toolSize)).Label(i18n.T("工作树操作")).Tooltip(i18n.T("更多工作树操作")).Children(func() {
			wui.Icon(iconMore).Style(s.FontSize(iconRow))
		})
		menuButton(more, func(m menu) {
			worktreesMenu(actWt.PruneWorktrees, actWt.RefreshWorktrees, actGit.ToggleWorktrees, m, r)
		})
	})
}

// wtMarkBox 是放在 16 见方的格子里的状态符号：各种符号大小不一，占的地方一样。
func wtMarkBox(st app.WtState) {
	wui.Box().Style(s.Width(16), s.Height(16), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true)).Children(func() { wtMark(st) })
}

// worktreesMenu 是工作树块头"更多"的菜单。
func worktreesMenu(pruneWorktrees, refreshWorktrees, toggleWorktrees func(r *app.Repo), m menu, r *app.Repo) {
	m.Item(i18n.T("刷新工作树")).Disabled(r.Loading).Do(func() { refreshWorktrees(r) })
	m.Item(i18n.T("清理失效的工作树…")).Do(func() { pruneWorktrees(r) })
	m.Separator()
	label := i18n.T("展开工作树")
	if app.PanelOf(r).WtOpen {
		label = i18n.T("收起工作树")
	}
	m.Item(label).Do(func() { toggleWorktrees(r) })
}

// worktreeRow 是一个工作树（高 28，一个词都不写）：状态符号（16 的格子，wtMark）、名字、右边一个灰色的小数字
// （等了 / 跑了多久、↑N、改动数徽标、↑N ↓M）；分支、路径、主 / 已打开 / 已锁定写在悬停提示里，已打开、已锁定另有小图标。
// 已合并的整行半透明。指针在上面（或列表有键盘时选中它）右边出 22 见方的按钮：终端（有 agent 的终端）、
// 审查（可合并、有改动）、移除工作树（已合并）。单击选中并展开，双击在工作区中打开，右键是锁定 / 移除之类。
func worktreeRow(win *app.Window, actGit app.GitMod, actHist app.HistMod, actTerm app.TermMod, actWt app.WtMod, lk *listLook, row wui.ListRow, r *app.Repo, w app.Worktree, press *gitPress) {
	t, on, hot := theme(), lk.on(row), rowHot(lk, row)
	st := read(func() app.WtState { return app.WtStateOf(actGit.WtAgent(r, w).State, w, r.Wt.Info[w.Path]) })
	row.Element().OnClick(func() { // 点已经选着的那行：展开着就收起、收着就展开（点别的行是列表去选中、展开）
		if !press.chose && !w.Main {
			actGit.ToggleWorktree(r, w)
		}
	})
	ctxMenu(row.Element(), func(m menu) { worktreeMenu(win.Proc, win.Hooks(), actWt, actTerm, actHist, m, r, w) })
	expanded := read(func() bool { return actGit.WtExpanded(r, w) && !w.Main })
	viewed := read(func() bool { return app.HistOf(r).At.Path == w.Path }) // 右栏在看它的分支历史
	wui.Row().Style(s.Height(28), s.Padding(0, 6, 0, 26), s.Gap(6), s.Align(s.Center), s.Radius(6), s.Dynamic(func() s.Attr {
		var a s.Attr
		switch {
		case on != nil && on():
		case expanded.Get(): // 展开着：强调色 20% 的底加左边 3px 的竖条
			a = s.Of(s.Background(t.Accent.Alpha(0.2)), s.BorderWidth(0, 0, 0, 3), s.BorderColor(t.Accent))
		case viewed.Get():
			a = s.Background(t.Accent.Alpha(0.12))
		}
		if st.Get() == app.WtMerged {
			a = s.Of(a, s.Opacity(0.5))
		}
		return a
	})).Tooltip(func() string { return wtTip(w, st.Get()) }).Children(func() {
		wui.DynamicOn(st.Get, wtMarkBox)
		wui.Text(wtTitle(w)).Style(s.FontSize(sideFont()), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0), s.Shrink(1), s.Dynamic(func() s.Attr {
			if st.Get() == app.WtWaiting {
				return s.FontWeight(600)
			}
			return s.Attr{}
		}))
		wtBadges(actWt, w, on)
		wui.Spacer().Style(s.Grow(1))
		acts := read(func() wtActs { return wtActsOf(actGit.WtAgent(r, w), w, st.Get()) })
		wui.Show(func() bool { return hot() && acts.Get() != wtActs{} }, func() {
			wtButtons(actTerm.GoToPane, actWt.RemoveWorktree, actGit, r, w, acts)
		}, func() { wtTrailing(actGit, r, w, st, on) })
	})
}

// wtBadges 是名字后面的小图标：主工作树、已经在工作区里打开、已锁定。
func wtBadges(actWt app.WtMod, w app.Worktree, on func() bool) {
	badge := func(ic *wui.SVG, label, tip string) {
		wui.Icon(ic).Style(s.FontSize(iconInline), mutedText(on), s.NoShrink(true)).Label(label).Tooltip(tip)
	}
	if w.Main {
		badge(iconHome, i18n.T("主工作树"), i18n.T("主工作树"))
	}
	when(func() bool { return actWt.WtRepo(w) != nil }, func() {
		badge(iconLink, i18n.T("已打开"), i18n.T("已经是工作区里的一段：双击跳过去"))
	})
	if w.Locked {
		tip := i18n.T("已锁定")
		if w.LockReason != "" {
			tip = i18n.Tf("已锁定：%s", w.LockReason)
		}
		badge(iconLock, tip, tip)
	}
}

// wtTrail 是工作树一行右边的小数字：text 是灰字，badge 是徽标（改动数，出错是"!"），都空是没有。
type wtTrail struct{ text, badge, tip string }

// wtTrailing 是工作树一行右边灰色的小数字：等你 / 运行中是多久，可合并是 ↑N，有改动是改动数徽标，没有 agent 是 ↑N ↓M。
func wtTrailing(actGit app.GitMod, r *app.Repo, w app.Worktree, st *wui.Memo[app.WtState], on func() bool) {
	t := theme()
	remake(func() wtTrail { return wtTrailOf(actGit, r, w, st.Get()) }, func(v wtTrail) {
		switch {
		case v.badge == "!":
			pill(v.badge, t.Danger, on).Tooltip(v.tip)
		case v.badge != "":
			pill(v.badge, t.Warning, on).Tooltip(v.tip).Label(v.tip)
		case v.text != "":
			wui.Text(v.text).Style(s.FontSize(sideSub), mutedText(on), s.SingleLine(true), s.NoShrink(true), s.FontFeatures("tnum")).Tooltip(v.tip)
		}
	})
}

func wtTrailOf(actGit app.GitMod, r *app.Repo, w app.Worktree, st app.WtState) wtTrail {
	info := r.Wt.Info[w.Path]
	switch {
	case w.Bare:
	case info != nil && info.Err != nil:
		return wtTrail{badge: "!", tip: info.Err.Error()}
	case info == nil && r.Wt.Loading && st != app.WtWaiting && st != app.WtRunning:
		return wtTrail{text: "…"}
	}
	switch st {
	case app.WtWaiting:
		return wtTrail{text: sinceDur(actGit.Now, actGit.WtAgent(r, w).Since()), tip: i18n.T("等了多久")}
	case app.WtRunning:
		return wtTrail{text: sinceDur(actGit.Now, actGit.WtAgent(r, w).Since()), tip: i18n.T("跑了多久")}
	case app.WtMergeable:
		return wtTrail{text: "↑" + strconv.Itoa(info.Ahead), tip: i18n.T("比主分支领先的提交数")}
	case app.WtDirty, app.WtReview:
		n := strconv.Itoa(info.Dirty)
		return wtTrail{badge: n, tip: i18n.Tf("%s 处未提交的改动", n)}
	case app.WtPlain:
		if info != nil {
			return wtTrail{text: wtUpDown(info), tip: i18n.T("和主工作树的 HEAD 比：↑ 领先、↓ 落后")}
		}
	}
	return wtTrail{}
}

// wtActs 是指针在工作树一行上时右边有哪几个按钮：有 agent 的终端时是终端，可合并、有改动时是审查，已合并时是移除工作树。
type wtActs struct{ term, review, remove bool }

func wtActsOf(ag app.AgentState, w app.Worktree, st app.WtState) wtActs {
	return wtActs{
		term:   ag.Pane != nil,
		review: st == app.WtMergeable || st == app.WtDirty || st == app.WtReview,
		remove: st == app.WtMerged && !w.Main,
	}
}

// wtButtons 是这几个按钮（22 见方，图标加提示）。
func wtButtons(goToPane func(r *app.Repo, tab *app.TermTab, p *app.TermPane), removeWorktree func(r *app.Repo, w app.Worktree), actGit app.GitMod, r *app.Repo, w app.Worktree, acts *wui.Memo[wtActs]) {
	wui.Show(func() bool { return acts.Get().term }, func() {
		squareButton(iconTerminal, i18n.T("跳到终端"), i18n.T("跳到这个工作树上的 agent 终端"), smallToolSize, iconRow, nil, func() {
			if ag := actGit.WtAgent(r, w); ag.Pane != nil {
				goToPane(ag.Repo, ag.Tab, ag.Pane)
			}
		})
	})
	wui.Show(func() bool { return acts.Get().review }, func() {
		squareButton(iconEye, i18n.T("审查"), wtReviewTip(), smallToolSize, iconRow, nil, func() { actGit.ReviewWorktree(r, w) })
	})
	wui.Show(func() bool { return acts.Get().remove }, func() {
		why := read(func() string { return app.RemoveWorktreeWhy(r, w) })
		squareButton(iconTrash, i18n.T("移除工作树…"), func() string {
			if w := why.Get(); w != "" {
				return i18n.Tf("移除工作树：%s", w)
			}
			return i18n.T("移除工作树…（分支会留着）")
		}, smallToolSize, iconRow, func() bool { return app.RemoveWorktreeWhy(r, w) != "" }, func() { removeWorktree(r, w) })
	})
}

// worktreeMenu 是一个工作树的右键菜单；主工作树只有打开、终端、访达、复制路径。
func worktreeMenu(proc *app.Process, host *app.Host, actWt app.WtMod, actTerm app.TermMod, actHist app.HistMod, m menu, r *app.Repo, w app.Worktree) {
	open := i18n.T("在工作区中打开")
	if actWt.WtRepo(w) != nil {
		open = i18n.T("跳到区块")
	}
	m.Item(open).Disabled(w.Bare || w.Prunable && actWt.WtRepo(w) == nil).Do(func() { actWt.OpenWorktree(w) })
	if !w.Main {
		m.Item(i18n.T("查看分支历史")).Checked(app.HistOf(r).At.Path == w.Path).Disabled(w.Head == "").Do(func() { actHist.ShowWorktreeHistory(r, w) })
	}
	m.Separator()
	m.Item(i18n.T("在此打开终端")).Disabled(w.Prunable).Do(func() { actTerm.NewTerminal(r, w.Path) })
	m.Item(i18n.T("在 Finder 中显示")).Disabled(w.Prunable).Do(func() { host.InFinder(w.Path) })
	m.Item(i18n.T("复制路径")).Do(func() { proc.CopyText(w.Path) })
	if w.Main {
		return
	}
	m.Separator()
	if w.Locked {
		m.Item(i18n.T("解锁")).Do(func() { actWt.UnlockWorktree(r, w) })
	} else {
		m.Item(i18n.T("锁定…")).Do(func() { actWt.LockWorktree(r, w) })
	}
	whyItem(m, i18n.T("移除工作树…"), app.RemoveWorktreeWhy(r, w)).Danger().Do(func() { actWt.RemoveWorktree(r, w) })
	if w.Prunable {
		m.Item(i18n.T("清理")).Do(func() { actWt.PruneWorktrees(r) })
	}
}

// wtTitle 是工作树一行的名字：分支，分离 HEAD 是"分离 HEAD · 短哈希"，bare 是目录名。
func wtTitle(w app.Worktree) string {
	switch {
	case w.Branch != "":
		return w.Branch
	case w.Head != "":
		return app.WtDetachedName(w.Head)
	}
	return filepath.Base(w.Path)
}

// wtUpDown 是"↑3 ↓1"：只写不为 0 的。
func wtUpDown(info *app.WtInfo) string {
	var parts []string
	if info.Ahead > 0 {
		parts = append(parts, "↑"+strconv.Itoa(info.Ahead))
	}
	if info.Behind > 0 {
		parts = append(parts, "↓"+strconv.Itoa(info.Behind))
	}
	return strings.Join(parts, " ")
}

// wtTip 是工作树一行的悬停说明：状态、分支（分离 HEAD 写短哈希）、路径、主工作树、锁定和可清理的原因。
func wtTip(w app.Worktree, st app.WtState) string {
	lines := []string{wtStateName(st)}
	if w.Branch != "" {
		lines = append(lines, i18n.Tf("分支 %s", w.Branch))
	}
	if w.Main {
		lines = append(lines, i18n.T("主工作树"))
	}
	lines = append(lines, w.Path)
	if w.Head != "" {
		lines = append(lines, "HEAD "+git.Short(w.Head))
	}
	if w.Locked {
		if w.LockReason != "" {
			lines = append(lines, i18n.Tf("已锁定：%s", w.LockReason))
		} else {
			lines = append(lines, i18n.T("已锁定"))
		}
	}
	if w.Prunable {
		lines = append(lines, i18n.Tf("可清理：%s", w.PruneReason))
	}
	return strings.Join(lines, "\n")
}

// linkedTag 是链接工作树的段头 / 根行上的"工作树"标签，悬停说主仓库在哪。
func linkedTag(r *app.Repo, on func() bool) {
	pill(i18n.T("工作树"), theme().TextMuted, on).Tooltip(read(func() string {
		if r.Wt.MainRoot != "" {
			return i18n.Tf("主仓库 %s", r.Wt.MainRoot)
		}
		return i18n.T("这是一个链接的工作树")
	})).Label(i18n.T("链接的工作树"))
}

// worktreeDialog 是新建 / 锁定 / 移除工作树的对话框（app.WtDialog，dialogFrame 420 宽）。
func worktreeDialog(wsp *app.Workspace, actApp repoForActs, actWin app.WinMod, actWt app.WtMod, d *app.WorktreeDialog) {
	r := d.Repo
	cancel := func() { actWin.Dismiss(d) }
	if closeWhen(func() bool { return r == nil || actApp.RepoFor(r.Root) != r || actWt.WtGone(d) }, cancel) { // 仓库关了、要锁 / 移除的工作树已经没了
		return
	}
	o := dialogOpts{Width: 420}
	if len(wsp.Repos) > 1 && d.Kind != app.WtNew { // 新建的说明里有仓库名
		o.Repo = r.Name
	}
	switch d.Kind {
	case app.WtNew:
		newWorktreeDlg(actWt, o, cancel, d, r)
	case app.WtLock:
		lockWorktreeDlg(actWt.DoLockWorktree, o, cancel, d)
	case app.WtRemove:
		removeWorktreeDlg(actWt.DoRemoveWorktree, o, cancel, d, r)
	}
}

// newWorktreeDlg 是"新建工作树"：新分支（名字、起点）或已有的本地分支，目录（默认跟着分支名），建好后打开的勾。
// 名字、目录框里 ⏎ 是新建。
func newWorktreeDlg(actWt app.WtMod, o dialogOpts, cancel func(), d *app.WorktreeDialog, r *app.Repo) {
	o.Title, o.Note, o.Hint = i18n.T("新建工作树"), i18n.Tf("给 %s 再检出一份，在另一个目录里同时改另一个分支", r.Name), i18n.T("新建")
	submit := func() {
		if actWt.WtCanCreate() {
			actWt.CreateWorktree()
		}
	}
	in := d.Inputs()
	dialogFrame(o, cancel, func() {
		mode := wui.NewSignal(0)
		if !d.NewBranch {
			mode.Set(1)
		}
		segTabs(mode, seg{label: i18n.T("新分支")}, seg{label: i18n.T("已有分支")}).Label(i18n.T("分支从哪来")).
			OnChange(act(func() { actWt.WtSetNewBranch(mode.Peek() == 0) }))
		when(func() bool { return d.NewBranch }, func() { wtNewBranchFields(actWt, d, r, submit) }, func() { wtOldBranchField(actWt, in.Existing, r) })
		dlgField(i18n.T("目录"), read(func() string { return wtDirErr(actWt, d.Dir) }), func() {
			dlgInput(wui.TextInput(bound(func() *string { return in.Dir }, actWt.WtDirEdited)).OnSubmit(submit)).Label(i18n.T("目录"))
		})
		wui.Checkbox(bound(func() *bool { return in.OpenAfter }, nil), i18n.T("建好后在工作区中打开")).Style(s.FontSize(noteFont))
		when(actWt.WtCanCreate, func() { dlgCommand(read(func() string { return newWorktreeCmd(d) })) })
	}, func() {
		dlgButton(i18n.T("取消"), btnPlain, nil, false, cancel)
		dlgButton(i18n.T("新建"), btnPrimary, func() bool { return !actWt.WtCanCreate() }, false, actWt.CreateWorktree)
	})
}

// wtNewBranchFields 是建新分支时的两项：分支名、起点。
func wtNewBranchFields(actWt app.WtMod, d *app.WorktreeDialog, r *app.Repo, submit func()) {
	dlgField(i18n.T("分支名"), "", func() {
		name := bound(func() *string { return d.Inputs().Name }, actWt.WtDirFollow)
		dlgInput(wui.TextInput(name).Placeholder(i18n.T("如 wt/fix-io")).OnSubmit(submit)).Label(i18n.T("分支名")).AutoFocus()
	})
	head := i18n.Tf("当前 HEAD（%s）", r.Status.Branch)
	opts := []string{head}
	for _, b := range r.Branches {
		if !b.Remote {
			opts = append(opts, b.Name)
		}
	}
	from := wui.NewSignal(head)
	if d.Base != "" {
		from.Set(d.Base)
	}
	dlgField(i18n.T("起点"), "", func() {
		dlgSelect(from, opts, i18n.T("起点"), func() {
			base := from.Peek()
			if base == head {
				base = ""
			}
			actWt.WtSetBase(base)
		})
	})
}

// wtOldBranchField 是检出已有分支时的那一项：空着的本地分支里选一个。
func wtOldBranchField(actWt app.WtMod, existing *string, r *app.Repo) {
	dlgField(i18n.T("分支"), "", func() {
		free := r.WtFreeBranches()
		if len(free) == 0 {
			wui.Text(i18n.T("没有空着的本地分支：都在别的工作树里检出了")).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
			return
		}
		dlgSelect(bound(func() *string { return existing }, actWt.WtDirFollow), free, i18n.T("分支"), nil)
	})
}

// dlgSelect 是对话框里的下拉；changed（可以没有）在用户换了一项后跑。
func dlgSelect(sel *wui.Signal[string], opts []string, label string, changed func()) {
	el := wui.Select(sel, opts).Label(label).Style(s.FontSize(bodyFont), s.TextColor(s.Palette.Text))
	if changed != nil {
		el.OnChange(act(changed))
	}
}

// wtDirErr 是目录框下面的红字。
func wtDirErr(actWt app.WtMod, dir string) string {
	switch dir = strings.TrimSpace(dir); {
	case dir == "":
	case !filepath.IsAbs(dir):
		return i18n.T("要写绝对路径")
	case actWt.WtDirExists():
		return i18n.T("这个目录已经有了")
	}
	return ""
}

// newWorktreeCmd 是对话框底下灰字写的、点"新建"会跑的命令。
func newWorktreeCmd(d *app.WorktreeDialog) string {
	dir := filepath.Clean(strings.TrimSpace(d.Dir))
	if !d.NewBranch {
		return "git worktree add " + dir + " " + d.Existing
	}
	cmd := "git worktree add -b " + d.WtBranch() + " " + dir
	if d.Base != "" {
		cmd += " " + d.Base
	}
	return cmd
}

// lockWorktreeDlg 是"锁定工作树"：原因可空。
func lockWorktreeDlg(lock func(), o dialogOpts, cancel func(), d *app.WorktreeDialog) {
	o.Title, o.Hint = i18n.Tf("锁定工作树 %s", wtTitle(d.Wt)), i18n.T("锁定")
	o.Note = i18n.T("锁着的工作树清理时不会被清掉（比如它在拔掉的 U 盘上），移除时要多确认一次。")
	dialogFrame(o, cancel, func() {
		reason := bound(func() *string { return d.Inputs().Reason }, nil)
		dlgInput(wui.TextInput(reason).Placeholder(i18n.T("原因（可不填）")).OnSubmit(lock)).Label(i18n.T("锁定的原因")).AutoFocus()
	}, func() {
		dlgButton(i18n.T("取消"), btnPlain, nil, false, cancel)
		dlgButton(i18n.T("锁定"), btnPrimary, nil, false, lock)
	})
}

// removeWorktreeDlg 是"移除工作树"：路径、分支、有几处改动，"同时删除分支"默认不勾；红的，⏎ 移除。
func removeWorktreeDlg(remove func(), o dialogOpts, cancel func(), d *app.WorktreeDialog, r *app.Repo) {
	w := d.Wt
	o.Kind, o.Title, o.Hint, o.Enter = dlgDanger, i18n.Tf("移除工作树 %s？", wtTitle(w)), i18n.T("移除"), remove
	o.LiveNote = func() string {
		if info := r.Wt.Info[w.Path]; info != nil && info.Dirty > 0 {
			return i18n.Tf("这个工作树有 %s 处未提交的改动：git 会先拒绝，再问一次才强制移除，改动就丢了。", strconv.Itoa(info.Dirty))
		}
		return i18n.T("会删掉这个目录（git worktree remove）；分支和提交还在。")
	}
	dialogFrame(o, cancel, func() {
		wui.Text(w.Path).Style(s.Font(mono()), s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.MinWidth(0))
		if w.Locked {
			wui.Text(i18n.T("它锁着：也要再确认一次。")).Style(s.FontSize(11.5), s.TextColor(theme().Warning))
		}
		if w.Branch != "" {
			also := bound(func() *bool { return d.Inputs().DeleteBranch }, nil)
			wui.Checkbox(also, i18n.Tf("同时删除分支 %s", w.Branch)).Style(s.FontSize(noteFont)).Tooltip(i18n.T("git branch -d：没合并的分支会再问一次"))
		}
	}, func() {
		dlgButton(i18n.T("取消"), btnPlain, nil, false, cancel)
		dlgButton(i18n.T("移除"), btnDanger, nil, true, remove)
	})
}
