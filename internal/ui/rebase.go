package ui

import (
	"slices"
	"strconv"

	s "github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/workspace"
)

// 这个文件是交互式变基向导标签（app/rebase.go 跑它）：每个提交一行，最老的在上面；行上是动作按钮、哈希、标题、
// 推送过的胶囊、上移 / 下移，reword / squash 下面一个信息框。底下一栏是摘要和"开始变基 / 重置 / 关闭"，
// 跑着、停下时上面一栏说现在怎样，停下以后的按钮和 Git 栏的横幅一样（ongoing.go）。

// rebaseKeys 是向导列表有键盘时设动作的字母键（和 git 的 todo 里一样的首字母）。
var rebaseKeys = []struct {
	key wui.Key
	x   docs.RebaseAction
}{
	{wui.KeyP, docs.RebasePick}, {wui.KeyR, docs.RebaseReword}, {wui.KeyS, docs.RebaseSquash},
	{wui.KeyF, docs.RebaseFixup}, {wui.KeyD, docs.RebaseDrop}, {wui.KeyE, docs.RebaseEdit},
}

// rebaseKeyNames 是菜单里每个动作后面括的键。
var rebaseKeyNames = [...]string{"P", "R", "S", "F", "D", "E"}

// rebaseContent 是交互式变基向导标签的内容；focused 是它在有键盘的那组。
func rebaseContent(set *workspace.Settings, actEd app.EdMod, actOps app.OpsMod, actGit app.GitMod, actWin app.WinMod, d *docs.Doc, focused func() bool) {
	remake(func() *docs.RebasePlan { return d.Rebase }, func(p *docs.RebasePlan) { // 从历史里重新开一次会换成新的计划
		if p == nil {
			return
		}
		p.Defaults()
		rebaseBar(actEd, actOps, actGit, d, p)
		list := rebaseList(set, actOps, p)
		takeFocus(list, func() bool { return focused() && actWin.TakeFocus(app.FocusEditor) })
		rebaseFooter(actEd, actOps, d, p)
	})
}

// rebaseList 是计划的列表：一行一个提交，按哈希认，挪行时信息框和里面的焦点跟着它的提交。
func rebaseList(set *workspace.Settings, actOps app.OpsMod, p *docs.RebasePlan) wui.Element {
	hash := func(i int) string {
		if i < 0 || i >= len(p.Steps) {
			return ""
		}
		return p.Steps[i].Commit.Hash
	}
	keys := readList(func() []string {
		out := make([]string, len(p.Steps))
		for i := range out {
			out[i] = hash(i)
		}
		return out
	})
	locked := read(func() bool { return p.Running || p.Stopped })
	_, list := sideList(set, wui.NewScrollState(), keys, func(h string) string { return h }, func(lk *listLook, h string, row wui.ListRow) {
		lk.row(row, func() { rebaseRow(actOps, p, h, locked, lk.on(row)) })
	})
	sel := wui.NewSignal(hash(p.Sel))
	list.Select(sel).RowLabel(func(h string) string {
		if i := rebaseIndex(p, h); i >= 0 {
			return p.Steps[i].Commit.Subject
		}
		return ""
	})
	list.Label(i18n.T("交互式变基的提交")).Style(s.Padding(4, 6)).OnChange(act(func() { *p.SelRef() = rebaseIndex(p, sel.Peek()) }))
	onBeat(func() {
		if h := hash(p.Sel); h != sel.Peek() {
			sel.Set(h)
		}
	})
	// 只在列表自己有键盘时：信息框里打字时 P、S 是字
	free := func() bool { return !locked.Peek() }
	listKey(list.Element, wui.Alt, wui.KeyUp, free, func() { actOps.MoveRebaseStep(p, p.Sel, -1) })
	listKey(list.Element, wui.Alt, wui.KeyDown, free, func() { actOps.MoveRebaseStep(p, p.Sel, 1) })
	for _, k := range rebaseKeys {
		listKey(list.Element, 0, k.key, free, func() { actOps.SetRebaseAction(p, p.Sel, k.x) })
	}
	return list.Element
}

// rebaseIndex 是提交 hash 现在排在第几步，不在了是 -1。
func rebaseIndex(p *docs.RebasePlan, hash string) int {
	return slices.IndexFunc(p.Steps, func(st docs.RebaseStep) bool { return st.Commit.Hash == hash })
}

// rebaseStep 是一步里会变的：排在第几（从 0 起）、是不是最后一步、做什么。
type rebaseStep struct {
	i    int
	last bool
	x    docs.RebaseAction
}

// rebaseNumW 是一行前面序号的宽，下面的信息框让开它。
const rebaseNumW = 20

// rebaseRow 是计划里的一步：提交 hash 那一行。
func rebaseRow(actOps app.OpsMod, p *docs.RebasePlan, hash string, locked *wui.Memo[bool], on func() bool) {
	at := rebaseIndex(p, hash)
	if at < 0 {
		return
	}
	cm, pushed := p.Steps[at].Commit, p.Steps[at].Pushed
	st := read(func() rebaseStep {
		i := rebaseIndex(p, hash)
		if i < 0 {
			return rebaseStep{} // 计划刚换，这一行马上就没了
		}
		return rebaseStep{i, i == len(p.Steps)-1, p.Steps[i].Action}
	})
	small := s.Of(s.FontSize(capFont), mutedText(on), s.SingleLine(true))
	wui.Column().Style(s.Padding(4, 6, 4, 8), s.Gap(4)).Children(func() {
		wui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
			wui.Text(func() string { return strconv.Itoa(st.Get().i + 1) }).Style(s.Font(mono()), s.FontSize(capFont), mutedText(on), s.Width(rebaseNumW), s.NoShrink(true))
			rebaseAction(actOps.SetRebaseAction, p, hash, st, locked)
			wui.Text(cm.Short).Style(s.Font(mono()), s.FontSize(capFont), onAccentText(on, theme().TextMuted), s.SingleLine(true), s.NoShrink(true))
			wui.Text(cm.Subject).Style(s.FontSize(bodyFont), s.FontWeight(500), oneLine(), s.Grow(1), s.Dynamic(func() s.Attr {
				if st.Get().x == docs.RebaseDrop {
					return s.Of(s.Strikethrough(true), mutedText(on))
				}
				return s.Attr{}
			}))
			if pushed {
				pill(i18n.T("已推送"), theme().TextMuted, on).Tooltip(i18n.T("已经推送到远程：改写以后要强制推送"))
			}
			wui.Text(cm.Author).Style(small, s.Ellipsis("…"), s.MaxWidth(120))
			wui.Text(read(func() string { return agoNow(cm.Date) })).Style(small, s.NoShrink(true)).Tooltip(cm.Date.Local().Format("2006-01-02 15:04"))
			move := func(ic *wui.SVG, label, tip string, by int, off func() bool) {
				squareButton(ic, func() string { return i18n.Tf(label, st.Get().i+1) }, tip, rowToolSize, iconRow,
					func() bool { return locked.Get() || off() }, func() { actOps.MoveRebaseStep(p, rebaseIndex(p, hash), by) })
			}
			move(iconChevronUp, "把第 %d 行上移", i18n.T("上移一行（⌥↑）"), -1, func() bool { return st.Get().i == 0 })
			move(iconChevron, "把第 %d 行下移", i18n.T("下移一行（⌥↓）"), 1, func() bool { return st.Get().last })
		})
		wui.DynamicOn(func() docs.RebaseAction { return st.Get().x }, func(x docs.RebaseAction) {
			switch {
			case x.HasMsg():
				rebaseMsg(p, hash, x, st, locked)
			case x == docs.RebaseEdit:
				wui.Text(i18n.T("会停在这里等你改，改完再继续")).Style(s.FontSize(capFont), mutedText(on), s.Margin(0, 0, 0, rebaseNumW+8))
			}
		})
	})
}

// rebaseAction 是一行上的动作选择：点开是弹出菜单（当前的打勾，不能合并的灰着）。
func rebaseAction(setRebaseAction func(p *docs.RebasePlan, i int, x docs.RebaseAction), p *docs.RebasePlan, hash string, st *wui.Memo[rebaseStep], locked *wui.Memo[bool]) {
	t := theme()
	b := wui.ButtonBase().Style(s.Width(84), s.Height(barCtlHeight), s.NoShrink(true), s.Padding(0, 4, 0, 8), s.Gap(4), s.Align(s.Center),
		s.Radius(ctlRadius), s.BorderWidth(1), s.BorderColor(t.Border), s.Dynamic(func() s.Attr {
			if locked.Get() {
				return s.Attr{}
			}
			return s.Hover(s.Background(gray(t, grayHover)))
		})).
		Label(func() string { return i18n.Tf("第 %d 行做什么：%s", st.Get().i+1, st.Get().x) }).Tooltip(func() string { return st.Get().x.Text() }).Disabled(locked).Children(func() {
		wui.Text(func() string { return st.Get().x.String() }).Style(s.Font(mono()), s.FontSize(noteFont), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
		wui.Icon(iconChevron).Style(s.FontSize(iconInline), s.TextColor(t.TextMuted))
	})
	menuButton(b, func(m menu) {
		i := rebaseIndex(p, hash)
		if i < 0 {
			return
		}
		for k, x := range docs.RebaseActions {
			m.Item(i18n.Tf("%s — %s（按 %s）", x, x.Text(), rebaseKeyNames[k])).Checked(p.Steps[i].Action == x).
				Disabled(x.Melds() && !app.CanMeld(p, i)).Do(func() { setRebaseAction(p, rebaseIndex(p, hash), x) })
		}
	})
}

// rebaseMsg 是 reword / squash 下面的信息框。
func rebaseMsg(p *docs.RebasePlan, hash string, x docs.RebaseAction, st *wui.Memo[rebaseStep], locked *wui.Memo[bool]) {
	label := "第 %d 行的新提交信息"
	if x == docs.RebaseSquash {
		label = "第 %d 行合在一起的提交信息"
	}
	gone := ""
	text := bound(func() *string {
		if i := rebaseIndex(p, hash); i >= 0 {
			return p.Step(i).MsgRef()
		}
		return &gone
	}, p.Defaults) // 改了这一条，后面 squash 的默认信息要跟着变
	ta := textArea(text).Lines(2, 8).Placeholder(i18n.T("提交信息")).ReadOnly(locked)
	ta.Label(func() string { return i18n.Tf(label, st.Get().i+1) }).Style(s.Font(mono()), s.FontSize(noteFont), s.Margin(0, 0, 0, rebaseNumW+8))
}

// rebaseBar 是向导上面说现在怎样的一栏：跑着、停下了（第几步、为什么，和横幅一样的按钮）、停下以后结束了。没开始时没有。
func rebaseBar(actEd app.EdMod, actOps app.OpsMod, actGit app.GitMod, d *docs.Doc, p *docs.RebasePlan) {
	type state struct {
		text    string
		stopped *app.Repo // 停着：条上是第几步、为什么、按钮
	}
	remake(func() state {
		switch r := actEd.RepoOf(d); {
		case p.Running:
			return state{text: i18n.T("正在变基…（底栏的输出里有 git 说的）")}
		case p.Stopped && p.Ended:
			return state{text: i18n.T("这次变基已经结束了，可以关掉这个标签")}
		case p.Stopped && r != nil:
			return state{stopped: r}
		}
		return state{}
	}, func(st state) {
		switch {
		case st.stopped != nil:
			rebaseStopped(st.stopped, stopButtons{ops: actOps, git: actGit, r: st.stopped, tab: d})
		case st.text != "":
			noticeBar(barNote, iconRebase, st.text, nil)
		}
	})
}

// rebaseStopped 是变基停着时的那一条：第几步、为什么停下（app.OngoingNote），右边是和横幅一样的按钮。
func rebaseStopped(r *app.Repo, b stopButtons) {
	t := theme()
	where := read(func() string {
		if at := r.Extra.Progress; r.Extra.Ongoing == git.Rebasing && at.Total > 0 {
			return i18n.Tf("停在第 %d / %d 步", at.Step, at.Total)
		}
		return i18n.T("变基停下了") // 刚停下，状态还没重读
	})
	why := read(func() string {
		if r.Extra.Ongoing != git.Rebasing {
			return ""
		}
		return app.OngoingNote(r)
	})
	bar := wui.Row().Style(barLook(barAlert, false))
	size := bar.Size()
	bar.Children(func() {
		wui.Icon(iconAlert).Style(s.FontSize(iconRow), s.TextColor(barAlert.ink(t)), s.NoShrink(true))
		wui.Text(where).Style(s.FontSize(noteFont), s.FontWeight(600), s.SingleLine(true), s.NoShrink(true))
		wui.Text(why).Style(s.FontSize(noteFont), s.TextColor(t.TextMuted), oneLine(), s.Grow(1)).Tooltip(why)
		b.build(func() float32 { // 按钮先让着字：原因写全了还剩多少
			w := size.Get().Width
			if w <= 0 {
				return 0
			}
			words := textWidth(where.Get(), s.FontSize(noteFont), s.FontWeight(600)) + min(textWidth(why.Get(), s.FontSize(noteFont)), stopWhyMax)
			return max(1, w-2*barPadX-iconRow-3*barGap-words)
		})
	})
}

// stopWhyMax 是停下的原因最多占多宽，再长的截断，不让按钮都收起来。
const stopWhyMax = 220

// rebaseFooter 是向导底下一栏：几个提交变几个、推送过几个、要不要自动贮藏，"开始变基 / 重置 / 关闭"。
func rebaseFooter(actEd app.EdMod, actOps app.OpsMod, d *docs.Doc, p *docs.RebasePlan) {
	t := theme()
	line := s.Of(s.FontSize(capFont), oneLine())
	wui.Row().Style(s.Padding(6, 8, 6, 12), s.Gap(8), s.Align(s.Center), s.NoShrink(true), s.BorderWidth(1, 0, 0, 0), s.BorderColor(t.Border)).Children(func() {
		wui.Column().Style(s.Gap(2), s.Grow(1), s.MinWidth(0)).Children(func() {
			wui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
				wui.Text(read(func() string { return i18n.Tn("%d 个提交 → %d 个", len(p.Steps), app.RebaseResult(p)) })).
					Style(s.FontSize(noteFont), s.FontWeight(600), s.SingleLine(true), s.NoShrink(true))
				pushed, color := app.RebasePushed(p), t.TextMuted
				if pushed > 0 {
					color = t.Text
				}
				wui.Text(i18n.Tf("%d 个已推送，完成后要强制推送（Git 菜单 → 强制推送）", pushed)).Style(line, s.TextColor(color))
			})
			when(func() bool {
				r := actEd.RepoOf(d)
				return r != nil && r.Status.Staged+r.Status.Unstaged > 0 && !p.Stopped
			}, func() {
				wui.Text(i18n.T("有未提交的改动：先自动贮藏，做完恢复（--autostash）")).Style(line, s.TextColor(t.TextMuted))
			})
		})
		busy := func() string {
			if p.Running {
				return i18n.T("正在变基")
			}
			return ""
		}
		when(func() bool { return !p.Stopped }, func() {
			iconAction(iconPlay, i18n.T("开始变基"), i18n.T("先问一次，再跑 git rebase -i --autostash"), func() string { return app.RebaseProblem(p) }, accentInk(t),
				func() { actOps.StartRebase(d) })
			iconAction(iconUndo, i18n.T("重置"), i18n.T("换回全是 pick、原来的顺序"), func() string {
				if why := busy(); why != "" || p.Changed() {
					return why
				}
				return i18n.T("还没改过")
			}, s.Color{}, func() { actOps.ResetRebase(p) })
		})
		iconAction(iconClose, i18n.T("关闭"), i18n.T("关掉向导（什么都不改）"), busy, s.Color{}, func() { actEd.CloseDoc(d) })
	})
}
