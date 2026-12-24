package ui

import (
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/files"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/i18n"
)

// Git 栏仓库段里的"工作树"块：在改动分组下面、贮藏上面，展开后每个别的工作树一行。
// 每行是 Git 栏列表里能选中的一行：单击或 ↑↓ 停上去在右栏看它的分支历史，单击、回车、← → 展开 / 收起它，
// 双击在工作区中打开，右键是锁定 / 移除 / 清理之类。

// worktreesHeader 是工作树组头（高 26）：箭头、"工作树"、个数，和已暂存 / 改动两组一样；收起时右边写组里
// 最靠前的那一档（运行中 / 待审查 / 可合并，没有就不写）。新建和更多两个按钮指针在这一行上才出来，和别的组一样。
func (p *gitPanel) worktreesHeader(row wui.ListRow, r *app.Repo) {
	open := func() bool { return p.git.WtShown(r) }
	hot := rowHot(row)
	ctxMenu(row.Element(), func(m menu) { p.worktreesMenu(m, r) })
	p.foldHeader(row.Element(), i18n.T("工作树"), func() int { return len(r.Wt.List) }, open, func() { p.git.ToggleWorktrees(r) }, func() {
		type top struct {
			st app.WtState
			ok bool
		}
		remake(func() top {
			if st, ok := p.git.WtGroupTop(r); ok && !open() {
				return top{st, true}
			}
			return top{}
		}, func(v top) {
			if v.ok {
				wtWord(v.st, nil)
			}
		})
		when(func() bool { return r.Wt.Loading }, func() { spinner(iconRow) })
		hotActions(p.lk, hot, func() {
			squareButton(iconPlus, i18n.T("新建工作树…"), app.Tip(i18n.T("新建工作树…（git worktree add）"), "git.newWorktree"),
				rowToolSize, iconRow, func() bool { return r.Err != nil || !r.Loaded }, func() { p.wt.NewWorktree(r) })
			more := wui.ButtonBase().Style(toolStyle(false), s.Width(rowToolSize), s.Height(rowToolSize)).Label(i18n.T("工作树操作")).Tooltip(i18n.T("更多工作树操作")).Children(func() {
				wui.Icon(iconMore).Style(s.FontSize(iconRow))
			})
			menuButton(more, func(m menu) {
				p.worktreesMenu(m, r)
			})
		}, nil)
	})
}

// wtMarkBox 是放在 16 见方的格子里的状态符号：各种符号大小不一，占的地方一样。
func wtMarkBox(st app.WtState) {
	wui.Box().Style(s.Width(16), s.Height(16), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true)).Children(func() { wtMark(st) })
}

// worktreesMenu 是工作树块头的右键菜单，和它的"更多"按钮。
func (p *gitPanel) worktreesMenu(m menu, r *app.Repo) {
	busy, reading := "", ""
	switch {
	case r.Err != nil || !r.Loaded:
		busy = i18n.T("仓库还没读好")
	case r.Loading:
		reading = i18n.T("正在读")
	}
	cmdItem(m, "git.newWorktree", busy).Do(func() { p.wt.NewWorktree(r) })
	m.Separator()
	cmdItem(m, "git.refreshWorktrees", reading).Do(func() { p.wt.RefreshWorktrees(r) })
	cmdItem(m, "git.pruneWorktrees", "").Do(func() { p.wt.PruneWorktrees(r) })
	m.Separator()
	label := i18n.T("展开工作树")
	if app.PanelOf(r).WtOpen {
		label = i18n.T("收起工作树")
	}
	m.Item(label).Do(func() { p.git.ToggleWorktrees(r) })
}

// worktreeRow 是一个工作树（高 sideHeadH）：状态符号（16 的格子，wtMark）、名字、右边是状态的词（wtWord，窄得放不下时先省掉它）
// 和一个灰色的小数字（跑了多久、↑N、改动数徽标、↑N ↓M）；分支、路径、主 / 已打开 / 已锁定写在悬停提示里，已打开、已锁定另有
// 小图标。已合并的、目录没了的整行半透明。指针在上面（或列表有键盘时选中它）右边出 22 见方的按钮（wtActs）。
// 单击选中并展开，双击在工作区中打开，右键是锁定 / 移除之类。
func (p *gitPanel) worktreeRow(row wui.ListRow, r *app.Repo, w app.Worktree) {
	t, on, hot := theme(), p.lk.on(row), rowHot(row)
	f := rowFills(t)
	st := read(func() app.WtState { return app.WtStateOf(p.git.WtAgent(r, w).State, w, r.Wt.Info[w.Path]) })
	row.Element().OnClick(func() { // 点已经选着的那行：展开着就收起、收着就展开（点别的行是列表去选中、展开）
		if !p.press.chose && !w.Main {
			p.git.ToggleWorktree(r, w)
		}
	})
	ctxMenu(row.Element(), func(m menu) { p.menus.worktreeMenu(m, r, w) })
	expanded := read(func() bool { return p.git.WtExpanded(r, w) && !w.Main })
	viewed := read(func() bool { return app.HistOf(r).At.Path == w.Path }) // 右栏在看它的分支历史
	line := wui.Row()
	line.Style(s.Height(sideHeadH), s.Padding(0, sidePadR, 0, 0), p.from(gitRowX), s.Gap(treeGap), s.Align(s.Center), s.Dynamic(func() s.Attr {
		var a s.Attr
		switch {
		case on != nil && on():
		case expanded.Get() || viewed.Get(): // 展开着、右栏在看它：和选中的行一样的底
			a = s.Background(f.selected)
		}
		if st.Get() >= app.WtMerged {
			a = s.Of(a, s.Opacity(0.5))
		}
		return a
	})).Tooltip(func() string { return wtTip(w, st.Get(), r.Wt.Info[w.Path]) }).Children(func() {
		wui.DynamicOn(st.Get, wtMarkBox)
		wui.Text(app.WtTitle(w)).Style(s.FontSize(bodyFont), oneLine(), s.Shrink(1))
		p.wtBadges(w, on)
		wui.Spacer()
		acts := read(func() wtActs { return p.wtActsOf(r, w, st.Get()) })
		word := read(func() app.WtState { // 放不下时没有词：先省掉它，名字留到最后
			if v := st.Get(); wtWordFits(line.Size().Get().Width, app.WtTitle(w), wtWordOf(v)) {
				return v
			}
			return app.WtPlain
		})
		hotActions(p.lk, func() bool { return hot() && acts.Get() != wtActs{} }, func() {
			p.wtButtons(r, w, acts)
		}, func() { p.wtTrailing(r, w, st, word, on) })
	})
}

// wtWordRest 是工作树一行上名字和状态的词以外的：左边的缩进和符号、右边的留白、一个小图标、一个小数字，和它们之间的空。
const wtWordRest = gitRowX + 16 + sidePadR + iconInline + 24 + 5*treeGap

// wtWordFits 是 width 宽的一行放得下整个名字 name 和状态的词 word；还没量过（0）当放得下。
func wtWordFits(width float32, name, word string) bool {
	return width <= 0 || textWidth(name, s.FontSize(bodyFont))+textWidth(word, s.FontSize(capFont))+wtWordRest <= width
}

// wtBadges 是名字后面的小图标：主工作树、已经在工作区里打开、已锁定。
func (p *gitPanel) wtBadges(w app.Worktree, on func() bool) {
	badge := func(ic *wui.SVG, label, tip string) {
		wui.Icon(ic).Style(s.FontSize(iconInline), mutedText(on), s.NoShrink(true)).Label(label).Tooltip(tip)
	}
	if w.Main {
		badge(iconHome, i18n.T("主工作树"), i18n.T("主工作树"))
	}
	when(func() bool { return p.wt.WtRepo(w) != nil }, func() {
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

// wtTrailing 是工作树一行右边灰色的状态的词（word 的，放不下时是 WtPlain，不写）和小数字：运行中是多久，可合并是 ↑N，
// 有改动是改动数徽标，没有 agent 是 ↑N ↓M。
func (p *gitPanel) wtTrailing(r *app.Repo, w app.Worktree, st, word *wui.Memo[app.WtState], on func() bool) {
	t := theme()
	remake(word.Get, func(st app.WtState) { wtWord(st, on) })
	remake(func() wtTrail { return p.wtTrailOf(r, w, st.Get()) }, func(v wtTrail) {
		switch {
		case v.badge == "!":
			pill(v.badge, t.Danger, on).Tooltip(v.tip)
		case v.badge != "":
			pill(v.badge, t.TextMuted, on).Tooltip(v.tip).Label(v.tip)
		case v.text != "":
			wui.Text(v.text).Style(s.FontSize(noteFont), mutedText(on), s.SingleLine(true), s.NoShrink(true), s.FontFeatures("tnum")).Tooltip(v.tip)
		}
	})
}

func (p *gitPanel) wtTrailOf(r *app.Repo, w app.Worktree, st app.WtState) wtTrail {
	info := r.Wt.Info[w.Path]
	switch {
	case w.Bare, w.Prunable:
	case info != nil && info.Err != nil:
		return wtTrail{badge: "!", tip: info.Err.Error()}
	case info == nil && r.Wt.Loading && st != app.WtRunning:
		return wtTrail{text: "…"}
	}
	switch st {
	case app.WtRunning:
		return wtTrail{text: sinceDur(p.git.Now, p.git.WtAgent(r, w).RunSince), tip: i18n.T("跑了多久")}
	case app.WtMergeable:
		return wtTrail{text: "↑" + strconv.Itoa(info.Ahead), tip: i18n.T("比主分支领先的提交数")}
	case app.WtDirty, app.WtReview:
		return wtTrail{badge: strconv.Itoa(info.Dirty), tip: i18n.Tn("%d 处未提交的改动", info.Dirty)}
	case app.WtPlain:
		if info != nil {
			return wtTrail{text: app.UpDown(git.Status{Ahead: info.Ahead, Behind: info.Behind}), tip: i18n.T("和主工作树的 HEAD 比：↑ 领先、↓ 落后")}
		}
	}
	return wtTrail{}
}

// wtActs 是指针在工作树一行上时右边有哪几个按钮：有 agent 的终端时是终端，可合并、有改动时是审查（展开着的不要：下面那行有），
// 已合并时是移除工作树，最右边总是在工作区中打开（目录没了、bare 的没有）。
type wtActs struct{ term, review, remove, open bool }

func (p *gitPanel) wtActsOf(r *app.Repo, w app.Worktree, st app.WtState) wtActs {
	return wtActs{
		term:   p.git.WtAgent(r, w).Pane != nil,
		review: (st == app.WtMergeable || st == app.WtDirty || st == app.WtReview) && !p.git.WtExpanded(r, w),
		remove: st == app.WtMerged && !w.Main,
		open:   p.wt.OpenWorktreeWhy(w) == "",
	}
}

// wtButtons 是这几个按钮（22 见方，图标加提示）。
func (p *gitPanel) wtButtons(r *app.Repo, w app.Worktree, acts *wui.Memo[wtActs]) {
	wui.Show(func() bool { return acts.Get().term }, func() {
		squareButton(iconTerminal, i18n.T("跳到终端"), i18n.T("跳到这个工作树上的 agent 终端"), smallToolSize, iconRow, nil, func() {
			if ag := p.git.WtAgent(r, w); ag.Pane != nil {
				p.term.GoToPane(ag.Repo, ag.Tab, ag.Pane)
			}
		})
	})
	wui.Show(func() bool { return acts.Get().review }, func() {
		tip, why, review := p.reviewAct(r, w)
		iconActionSize(smallToolSize, iconEye, i18n.T("审查"), tip, why, s.Color{}, review)
	})
	wui.Show(func() bool { return acts.Get().remove }, func() {
		why := read(func() string { return app.RemoveWorktreeWhy(r, w) })
		squareButton(iconTrash, i18n.T("移除工作树…"), func() string {
			if w := why.Get(); w != "" {
				return i18n.Tf("移除工作树：%s", w)
			}
			return i18n.T("移除工作树…（分支会留着）")
		}, smallToolSize, iconRow, func() bool { return app.RemoveWorktreeWhy(r, w) != "" }, func() { p.wt.RemoveWorktree(r, w) })
	})
	wui.Show(func() bool { return acts.Get().open }, func() {
		label := read(func() string { return wtOpenLabel(p.wt, w) })
		squareButton(iconExternal, label, label, smallToolSize, iconRow, nil, func() { p.wt.OpenWorktree(w) })
	})
}

// wtOpenLabel 是打开工作树 w 的那一项、那个按钮的名字：已经打开着的是跳过去。
func wtOpenLabel(wt app.WtMod, w app.Worktree) string {
	if wt.WtRepo(w) != nil {
		return i18n.T("跳到区块")
	}
	return i18n.T("在工作区中打开")
}

// worktreeMenu 是一个工作树的右键菜单；主工作树只有打开、终端、访达、复制路径。
func (c *ctxMenus) worktreeMenu(m menu, r *app.Repo, w app.Worktree) {
	gone, noHead := "", ""
	if w.Prunable {
		gone = i18n.T("目录没了")
	}
	if w.Head == "" {
		noHead = i18n.T("还没有提交")
	}
	whyItem(m, wtOpenLabel(c.wt, w), c.wt.OpenWorktreeWhy(w)).Do(func() { c.wt.OpenWorktree(w) })
	if !w.Main {
		whyItem(m, i18n.T("查看分支历史"), noHead).Checked(app.HistOf(r).At.Path == w.Path).Do(func() { c.hist.ShowWorktreeHistory(r, w) })
	}
	m.Separator()
	whyItem(m, i18n.T("在此打开终端"), gone).Do(func() { c.term.NewTerminal(r, w.Path) })
	whyItem(m, i18n.T("在 Finder 中显示"), gone).Do(func() { c.win.Hooks().InFinder(w.Path) })
	m.Item(i18n.T("复制路径")).Do(func() { c.win.Proc.CopyText(w.Path) })
	if w.Main {
		return
	}
	m.Separator()
	if w.Locked {
		m.Item(i18n.T("解锁")).Do(func() { c.wt.UnlockWorktree(r, w) })
	} else {
		m.Item(i18n.T("锁定…")).Do(func() { c.wt.LockWorktree(r, w) })
	}
	whyItem(m, i18n.T("移除工作树…"), app.RemoveWorktreeWhy(r, w)).Danger().Do(func() { c.wt.RemoveWorktree(r, w) })
	if w.Prunable {
		cmdItem(m, "git.pruneWorktrees", "").Do(func() { c.wt.PruneWorktrees(r) })
	}
}

// worktreeFileMenu 是展开的工作树下面一个文件的右键菜单：说的都是那个工作树目录里的文件，不是这个仓库自己的。
func (c *ctxMenus) worktreeFileMenu(m menu, r *app.Repo, w app.Worktree, ch git.Change) {
	full, gone := filepath.Join(w.Path, filepath.FromSlash(ch.Path)), ""
	if ch.Code == 'D' {
		gone = i18n.T("这个文件已经删掉了")
	}
	whyItem(m, i18n.T("打开文件"), gone).Do(func() { c.ed.OpenPath(full) })
	if ch.Work == "" && ch.Sub == "" {
		whyItem(m, i18n.T("查看此版本"), gone).Do(func() { c.ed.OpenVersion(r, ch) })
	}
	m.Separator()
	whyItem(m, i18n.T("在 Finder 中显示"), gone).Do(func() { c.win.Hooks().InFinder(full) })
	m.Item(i18n.T("复制路径")).Do(func() { c.win.Proc.CopyText(full) })
	m.Item(i18n.T("复制仓库内路径")).Do(func() { c.win.Proc.CopyText(ch.Path) })
	m.Separator()
	whyItem(m, i18n.T("用默认应用打开"), gone).Do(func() { openWithDefault(c.win.Hooks(), c.app.Fail, full) })
}

// wtTip 是工作树一行的悬停说明：状态（没什么可说的不写）、分支、主工作树、目录、HEAD、几处没提交、领先和落后几个提交、
// 锁定和目录没了的原因。
func wtTip(w app.Worktree, st app.WtState, info *app.WtInfo) string {
	var lines []string
	switch {
	case w.Prunable:
		lines = append(lines, w.PruneText())
	case st != app.WtPlain:
		lines = append(lines, wtStateName(st))
	}
	if w.Branch != "" {
		lines = append(lines, i18n.Tf("分支 %s", w.Branch))
	}
	if w.Main {
		lines = append(lines, i18n.T("主工作树"))
	}
	lines = append(lines, files.Tilde(w.Path))
	if w.Head != "" {
		lines = append(lines, "HEAD "+git.Short(w.Head))
	}
	if info != nil && info.Err == nil && !w.Prunable {
		if info.Dirty > 0 {
			lines = append(lines, i18n.Tn("%d 处未提交的改动", info.Dirty))
		}
		if info.Ahead+info.Behind > 0 {
			lines = append(lines, i18n.Tf("比主工作树领先 %d、落后 %d 个提交", info.Ahead, info.Behind))
		}
	}
	if w.Locked {
		if w.LockReason != "" {
			lines = append(lines, i18n.Tf("已锁定：%s", w.LockReason))
		} else {
			lines = append(lines, i18n.T("已锁定"))
		}
	}
	return strings.Join(lines, "\n")
}

// linkedTag 是链接工作树的段头 / 根行上的"工作树"标签，悬停说主仓库在哪。
func linkedTag(r *app.Repo, on func() bool) {
	pill(i18n.T("工作树"), theme().TextMuted, on).Tooltip(read(func() string { return app.LinkedTip(r) })).Label(i18n.T("链接的工作树"))
}

// worktreeDialog 是新建 / 锁定 / 移除工作树的对话框（app.WtDialog，dialogFrame 420 宽）。
func worktreeDialog(wsp *app.Workspace, actApp repoForActs, actWin app.WinMod, actWt app.WtMod, d *app.WorktreeDialog) {
	r := d.Repo
	cancel := func() { actWin.Dismiss(d) }
	if closeWhen(func() bool { return r == nil || actApp.RepoFor(r.Root) != r || actWt.WtGone(d) }, cancel) { // 仓库关了、要锁 / 移除的工作树已经没了
		return
	}
	o := dialogOpts{Width: dlgWide} // 都写着目录
	switch d.Kind {
	case app.WtNew:
		o.Title = wsp.InRepo(r, i18n.T("新建工作树"))
		newWorktreeDlg(actWt, o, cancel, d, r)
	case app.WtLock:
		o.Title = wsp.InRepo(r, i18n.Tf("锁定工作树 %s", app.WtTitle(d.Wt)))
		lockWorktreeDlg(actWt.DoLockWorktree, o, cancel, d)
	case app.WtRemove:
		o.Title = wsp.InRepo(r, i18n.Tf("移除工作树 %s？", app.WtTitle(d.Wt)))
		removeWorktreeDlg(actWt, o, cancel, d, r)
	}
}

// newWorktreeDlg 是"新建工作树"：新分支（名字、起点）或已有的分支，目录（默认跟着分支名），建好后打开的勾。
// 名字、目录框里 ⏎ 是新建；还不能建时"新建"的提示里写缺什么。
func newWorktreeDlg(actWt app.WtMod, o dialogOpts, cancel func(), d *app.WorktreeDialog, r *app.Repo) {
	o.Note = i18n.T("再检出一份，在另一个目录里同时改另一个分支")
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
		when(func() bool { return d.NewBranch }, func() { wtNewBranchFields(actWt, d, r, submit) }, func() { wtOldBranchField(actWt, d, r) })
		dlgField(i18n.T("目录"), read(actWt.WtDirErr), func() {
			pathField(bound(func() *string { return in.Dir }, actWt.WtDirEdited), i18n.T("目录"), submit)
		})
		checkBox(bound(func() *bool { return in.OpenAfter }, nil), i18n.T("建好后在工作区中打开")).Style(s.FontSize(noteFont))
		dlgCommand(read(func() string { return newWorktreeCmd(d) }))
	}, func() {
		dlgCancel(cancel)
		dlgButtonWhy(func() string { return i18n.T("新建") }, btnPrimary, actWt.WtCreateWhy, false, actWt.CreateWorktree)
	})
}

// wtNewBranchFields 是建新分支时的两项：分支名、起点（当前 HEAD、本地和远程的分支，点开时才列，跟着仓库变）。
func wtNewBranchFields(actWt app.WtMod, d *app.WorktreeDialog, r *app.Repo, submit func()) {
	dlgField(i18n.T("分支名"), read(d.WtNameErr), func() {
		name := bound(func() *string { return d.Inputs().Name }, actWt.WtDirFollow)
		textField(name).Keyboard(wui.KeyboardASCII).Placeholder(i18n.T("如 wt/fix-io")).OnSubmit(submit).Label(i18n.T("分支名")).AutoFocus()
	})
	head := read(func() string { return i18n.Tf("当前 HEAD（%s）", r.HeadName()) }) // 开着对话框时切了分支也跟着
	dlgField(i18n.T("起点"), read(d.WtBaseErr), func() {
		selectBox(bound(func() *string { return d.Inputs().Base }, nil), func() []string { return app.WtBases(r) }, func(v string) string {
			if v == "" {
				return head.Get()
			}
			return v
		}).Label(i18n.T("起点"))
	})
}

// wtOldBranchField 是检出已有分支时的那一项：空着的本地分支、本地还没有的远程分支里选一个，点开时才列。
func wtOldBranchField(actWt app.WtMod, d *app.WorktreeDialog, r *app.Repo) {
	dlgField(i18n.T("分支"), read(d.WtBranchErr), func() {
		when(func() bool { return d.Existing != "" || len(app.WtBranches(r)) > 0 }, func() {
			selectBox(bound(func() *string { return d.Inputs().Existing }, actWt.WtDirFollow), func() []string { return app.WtBranches(r) }, nil).Label(i18n.T("分支"))
		}, func() {
			wui.Text(i18n.T("没有能检出的分支：都在工作树里检出了")).Style(s.FontSize(capFont), s.TextColor(s.Palette.TextMuted))
		})
	})
}

// newWorktreeCmd 是对话框底下灰字写的、点"新建"会跑的命令。
func newWorktreeCmd(d *app.WorktreeDialog) string {
	dir := orBlank(files.Tilde(d.WtDir()), true)
	switch {
	case d.WtRemote():
		return "git worktree add --track -b " + d.WtBranch() + " " + dir + " " + d.Existing
	case !d.NewBranch:
		return "git worktree add " + dir + " " + orBlank(d.Existing, true)
	}
	add := "git worktree add "
	if d.WtBaseRemote() {
		add += "--no-track "
	}
	return strings.TrimSpace(add + "-b " + orBlank(d.WtBranch(), d.WtNameErr() == "") + " " + dir + " " + d.Base)
}

// lockWorktreeDlg 是"锁定工作树"：原因可空。
func lockWorktreeDlg(lock func(), o dialogOpts, cancel func(), d *app.WorktreeDialog) {
	o.Note = i18n.T("锁着的工作树清理时不会被清掉（比如它在拔掉的 U 盘上），移除时要多确认一次。")
	dialogFrame(o, cancel, func() {
		reason := bound(func() *string { return d.Inputs().Reason }, nil)
		dlgField(i18n.T("原因（可不填）"), "", func() { textField(reason).OnSubmit(lock).Label(i18n.T("锁定的原因")).AutoFocus() })
	}, func() {
		dlgCancel(cancel)
		dlgButton(i18n.T("锁定"), btnPrimary, nil, false, lock)
	})
}

// wtLossNote 是移除对话框说的会丢掉什么：没提交的改动、别处都没有的提交；还没看完时先写列表里算过的那个数。
func wtLossNote(d *app.WorktreeDialog, r *app.Repo) string {
	l := d.Loss
	if !l.Read {
		info := r.Wt.Info[d.Wt.Path]
		if info == nil || info.Dirty == 0 {
			return i18n.T("正在看里面有什么会丢…")
		}
		l.Dirty = info.Dirty
	}
	var lines []string
	if l.Dirty > 0 {
		lines = append(lines, i18n.Tn("里面有 %d 处没提交的改动，移除就丢了，不能撤销。", l.Dirty))
	}
	for i, sub := range l.Subs {
		if i == maxSubLoss {
			lines = append(lines, i18n.Tn("还有 %d 个子模块里也有。", len(l.Subs)-i))
			break
		}
		lines = append(lines, subLossLine(sub))
	}
	switch {
	case l.Err == nil:
	case l.Force:
		lines = append(lines, i18n.Tf("里面有子模块，没能看清有没有会丢的，不能移除：%s", l.Err.Error()))
	case d.Wt.Locked:
		lines = append(lines, i18n.Tf("没能看清里面有没有改动，锁着时不能强制移除，先解锁：%s", l.Err.Error()))
	default:
		lines = append(lines, i18n.Tf("没能看清里面有没有改动，有的话 git 不会移除：%s", l.Err.Error()))
	}
	if l.Loose > 0 {
		lines = append(lines, i18n.Tn("它不在分支上，有 %d 个提交哪个分支、标签里都没有，移除后就找不回来了。要留着就先在上面建个分支。", l.Loose))
	}
	if l.LooseErr != nil {
		lines = append(lines, i18n.Tf("没能数出有几个提交只在这里：%s", l.LooseErr.Error()))
	}
	if len(lines) == 0 {
		note := i18n.T("会删掉这个目录，被忽略的文件（.env 之类）也在内；分支和提交还在。")
		if l.Force {
			note = i18n.Sentences(note, i18n.T("里面有子模块，git 要 --force 才移除；看过了，没有会丢的。"))
		}
		return note
	}
	return i18n.Sentences(lines...)
}

// maxSubLoss 是最多写几个子模块里会丢的东西，再多的只说个数。
const maxSubLoss = 3

// subLossLine 是移除对话框里说的、一个子模块里会丢的东西。
func subLossLine(l git.SubLoss) string {
	var lost []string
	if l.Dirty > 0 {
		lost = append(lost, i18n.Tn("%d 处没提交的改动", l.Dirty))
	}
	if l.Commits > 0 {
		lost = append(lost, i18n.Tn("%d 个没推送的提交", l.Commits))
	}
	if l.Stashes > 0 {
		lost = append(lost, i18n.Tn("%d 个贮藏", l.Stashes))
	}
	return i18n.Tf("子模块 %s 里会丢、不能撤销的：%s。", l.Path, i18n.List(lost))
}

// removeWorktreeDlg 是"移除工作树"：会丢掉什么、跟着关掉什么，"同时删除分支"默认不勾，要跑的命令（路径在里面）；红的，⏎ 移除。
func removeWorktreeDlg(actWt app.WtMod, o dialogOpts, cancel func(), d *app.WorktreeDialog, r *app.Repo) {
	w, remove := d.Wt, actWt.DoRemoveWorktree
	o.Kind, o.Enter = dlgDanger, remove
	o.LiveNote = func() string { return wtLossNote(d, r) }
	dialogFrame(o, cancel, func() {
		line := s.Of(s.FontSize(noteFont), s.TextColor(theme().Text))
		closes := read(func() string { return actWt.WtCloses(w) })
		when(func() bool { return closes.Get() != "" }, func() { wui.Text(closes).Style(line) })
		if w.Locked {
			wui.Text(i18n.T("它锁着：点了移除还会再确认一次。")).Style(line)
		}
		if w.Branch != "" {
			also := bound(func() *bool { return d.Inputs().DeleteBranch }, nil)
			checkBox(also, i18n.Tf("同时删除分支 %s", w.Branch)).Style(s.FontSize(noteFont)).Tooltip(i18n.T("git branch -d：没合并的分支会再问一次"))
		}
		dlgCommand(read(func() string {
			cmd := "git worktree remove " + strings.Repeat("--force ", d.WtForce()) + files.Tilde(w.Path)
			if d.DeleteBranch && w.Branch != "" {
				cmd += " && git branch -d " + w.Branch
			}
			return cmd
		}))
	}, func() {
		dlgCancel(cancel)
		dlgButtonWhy(func() string {
			if d.Loss.Dirty > 0 || slices.ContainsFunc(d.Loss.Subs, func(l git.SubLoss) bool { return l.Dirty > 0 }) {
				return i18n.T("移除并丢掉改动")
			}
			return i18n.T("移除")
		}, btnDanger, actWt.WtRemoveWhy, true, remove)
	})
}
